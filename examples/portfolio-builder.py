#!/usr/bin/env python3
"""Multi-Node Portfolio & Icon Library Builder for CommunityTokens.org.

Demonstrates a real multi-box developer workflow using Gateway MCP + tool use + reasoning:
  1. Discovers live boxes via Gateway MCP (POST /mcp -> ct_list_boxes, ct_network_stats).
  2. Uses a reasoning + tool-calling code model (default: qwen4:35b-a3b) on one box
     (or local Ollama) to plan new retro icons, badges, or stock artwork and write HTML/CSS.
  3. Calls a DIFFERENT community compute box advertising the `images` capability
     (/v1/images/generations) to generate each image.
  4. Accumulates every generated image and metadata in a local portfolio directory
     (./portfolio/manifest.json, ./portfolio/images/*.png, ./portfolio/index.html,
     and self-contained ./portfolio/bundle.html) so continuous --watch runs keep growing
     the library without duplicating earlier items.
  5. Optionally (--publish with CT_OWNER_KEY) pushes the live bundle to POST /api/showcase
     on the gateway so everyone can view and download it at /showcase in a script-free sandbox.

Usage (one-shot local build + live publish):
  CT_API_KEY="ctk_..." CT_OWNER_KEY="ctk_..." python3 examples/portfolio-builder.py \
      --server http://127.0.0.1:8080 --theme icons --count 2 --publish

Usage (continuous growing library):
  CT_API_KEY="ctk_..." CT_OWNER_KEY="ctk_..." python3 examples/portfolio-builder.py \
      --server https://communitytokens.org --theme mixed --count 1 --watch --interval 180 --publish
"""

from __future__ import annotations

import argparse
import base64
import datetime
import hashlib
import html
import json
import os
import re
import struct
import sys
import time
import urllib.error
import urllib.request
import zlib
from pathlib import Path
from typing import Any


def http_request(
    url: str,
    payload: dict[str, Any] | None = None,
    headers: dict[str, str] | None = None,
    method: str = "POST",
    timeout: int = 300,
) -> tuple[bytes, str]:
    hdrs = {"Accept": "application/json", "User-Agent": "ct-portfolio-builder/0.1"}
    if headers:
        hdrs.update(headers)
    data = None
    if payload is not None:
        data = json.dumps(payload).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return resp.read(), resp.headers.get("Content-Type", "")
    except urllib.error.HTTPError as exc:
        body = exc.read().decode("utf-8", errors="replace")
        raise RuntimeError(f"HTTP {exc.code} from {url}: {body[:400]}") from exc


def http_json(
    url: str,
    payload: dict[str, Any] | None = None,
    headers: dict[str, str] | None = None,
    method: str = "POST",
    timeout: int = 300,
) -> dict[str, Any]:
    raw, _ = http_request(url, payload=payload, headers=headers, method=method, timeout=timeout)
    return json.loads(raw.decode("utf-8")) if raw.strip() else {}


class GatewayMCP:
    def __init__(self, server: str) -> None:
        self.endpoint = server.rstrip("/") + "/mcp"
        self._seq = 0

    def _call(self, method: str, params: dict[str, Any] | None = None) -> dict[str, Any]:
        self._seq += 1
        body: dict[str, Any] = {"jsonrpc": "2.0", "id": self._seq, "method": method}
        if params is not None:
            body["params"] = params
        resp = http_json(self.endpoint, payload=body, timeout=30)
        if "error" in resp:
            raise RuntimeError(f"MCP {method} failed: {resp['error']}")
        return resp.get("result", {})

    def initialize(self) -> dict[str, Any]:
        return self._call(
            "initialize",
            {
                "protocolVersion": "2025-03-26",
                "capabilities": {},
                "clientInfo": {"name": "ct-portfolio-builder", "version": "0.1.0"},
            },
        )

    def tool(self, name: str, arguments: dict[str, Any] | None = None) -> Any:
        res = self._call("tools/call", {"name": name, "arguments": arguments or {}})
        if res.get("isError"):
            text = "\n".join(c.get("text", "") for c in res.get("content", []))
            raise RuntimeError(f"MCP tool {name} error: {text}")
        if "structuredContent" in res:
            return res["structuredContent"]
        parts = [c.get("text", "") for c in res.get("content", []) if c.get("type") == "text"]
        return json.loads("\n".join(parts)) if parts else {}


def safe_slug(raw: str, fallback: str = "item") -> str:
    s = re.sub(r"[^a-z0-9-]+", "-", raw.lower()).strip("-")
    return s[:40] or fallback


def mock_pixel_png(seed_text: str, size: int = 256) -> bytes:
    """Deterministic retro pixel-art PNG fallback when --mock-images is explicitly requested."""
    digest = hashlib.sha256(seed_text.encode("utf-8")).digest()
    bg = (digest[0] % 48 + 16, digest[1] % 48 + 20, digest[2] % 64 + 64)
    fg = (120 + digest[3] % 135, 120 + digest[4] % 135, 120 + digest[5] % 135)
    accent = (180 + digest[6] % 75, 160 + digest[7] % 95, 60 + digest[8] % 120)

    grid = 16
    scale = max(1, size // grid)
    dim = grid * scale
    rows = bytearray()
    for y in range(dim):
        rows.append(0)
        gy = y // scale
        for x in range(dim):
            gx = x // scale
            mx = min(gx, grid - 1 - gx)
            bit_idx = (gy * 8 + mx) % 256
            byte = digest[bit_idx // 8]
            on = (byte >> (bit_idx % 8)) & 1
            border = gx in (0, grid - 1) or gy in (0, grid - 1)
            if border:
                r, g, b = accent
            elif on and 2 <= gx <= grid - 3 and 2 <= gy <= grid - 3:
                r, g, b = fg
            else:
                r, g, b = bg
            rows.extend((r, g, b))

    def chunk(tag: bytes, payload: bytes) -> bytes:
        crc = zlib.crc32(tag + payload) & 0xFFFFFFFF
        return struct.pack(">I", len(payload)) + tag + payload + struct.pack(">I", crc)

    ihdr = struct.pack(">IIBBBBB", dim, dim, 8, 2, 0, 0, 0)
    idat = zlib.compress(bytes(rows), level=6)
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr) + chunk(b"IDAT", idat) + chunk(b"IEND", b"")


def discover_code_node(
    mcp: GatewayMCP,
    want_box: str,
    want_model: str,
) -> tuple[str, str, str]:
    data = mcp.tool(
        "ct_list_boxes",
        {"status": "online", "capability": "chat", "allow_tools_only": True},
    )
    boxes = data.get("boxes") or []
    if want_box:
        boxes = [b for b in boxes if b.get("name") == want_box]
    for b in boxes:
        models = [m.get("name", "") for m in b.get("models") or [] if m.get("name")]
        if not models:
            continue
        if want_model and want_model in models:
            model = want_model
        else:
            qwen = [m for m in models if "qwen4" in m.lower() or "a3b" in m.lower()]
            model = qwen[0] if qwen else models[0]
        api_base = (b.get("api_base") or "").rstrip("/")
        if api_base:
            return b["name"], api_base, model
    raise RuntimeError(
        "No online chat box with --allow-tools found via Gateway MCP "
        f"(code_box={want_box or 'any'}). Start a producer with `ct-agent run --allow-tools`, "
        "or pass --code-api-base http://127.0.0.1:11434/v1 for direct local Ollama."
    )


def discover_image_node(
    mcp: GatewayMCP,
    want_box: str,
    want_model: str,
    exclude_box: str,
) -> tuple[str, str, str]:
    data = mcp.tool("ct_list_boxes", {"status": "online", "capability": "images"})
    boxes = data.get("boxes") or []
    if want_box:
        boxes = [b for b in boxes if b.get("name") == want_box]
    else:
        # Prefer a different box than the code/reasoning box to showcase multi-node compute.
        different = [b for b in boxes if b.get("name") != exclude_box]
        if different:
            boxes = different
    for b in boxes:
        models = [m.get("name", "") for m in b.get("models") or [] if m.get("name")]
        if not models:
            continue
        model = want_model if want_model and want_model in models else models[0]
        api_base = (b.get("api_base") or "").rstrip("/")
        if api_base:
            return b["name"], api_base, model
    raise RuntimeError(
        "No online image-capable box found via Gateway MCP (ct_list_boxes capability=images). "
        "Pass --image-api-base / --image-model to target one directly, or --mock-images for offline testing."
    )


def call_image_box(
    api_base: str,
    api_key: str,
    model: str,
    prompt: str,
    size: str,
    timeout: int,
) -> tuple[bytes, str]:
    headers: dict[str, str] = {}
    if api_key:
        headers["Authorization"] = f"Bearer {api_key}"
    raw, ctype = http_request(
        api_base.rstrip("/") + "/images/generations",
        payload={
            "model": model,
            "prompt": prompt,
            "n": 1,
            "size": size,
            "response_format": "b64_json",
        },
        headers=headers,
        method="POST",
        timeout=timeout,
    )
    if ctype.startswith("image/"):
        ext = "webp" if "webp" in ctype else ("jpg" if "jpeg" in ctype else "png")
        return raw, ext
    doc = json.loads(raw.decode("utf-8"))
    items = doc.get("data") or []
    if not items:
        raise RuntimeError(f"image box returned no data: {doc}")
    first = items[0]
    if first.get("b64_json"):
        return base64.b64decode(first["b64_json"]), "png"
    raise RuntimeError("image response did not contain b64_json or binary image bytes")


def load_manifest(out_dir: Path) -> dict[str, Any]:
    path = out_dir / "manifest.json"
    if path.exists():
        return json.loads(path.read_text(encoding="utf-8"))
    return {
        "title": "Public AI Community Icon & Art Portfolio",
        "subtitle": "Built locally across distributed CommunityTokens.org compute nodes.",
        "items": [],
    }


def save_manifest(out_dir: Path, manifest: dict[str, Any]) -> None:
    out_dir.mkdir(parents=True, exist_ok=True)
    (out_dir / "manifest.json").write_text(
        json.dumps(manifest, indent=2) + "\n", encoding="utf-8"
    )


def render_portfolio_pages(
    out_dir: Path,
    manifest: dict[str, Any],
    code_box: str,
    code_model: str,
    custom_css: str,
    intro_note: str,
) -> tuple[Path, Path]:
    """Write both ./portfolio/index.html (local files) and ./portfolio/bundle.html (inline PNGs)."""
    title = html.escape(manifest.get("title") or "Community Portfolio")
    subtitle = html.escape(manifest.get("subtitle") or "")
    intro_clean = html.escape(intro_note or "")
    items = manifest.get("items") or []

    # Keep custom CSS safe from closing the <style> tag.
    safe_css = custom_css.replace("</style", "").replace("<script", "")

    base_css = """
    :root {
      --bg: #0f172a;
      --panel: #1e293b;
      --card: #f8fafc;
      --ink: #0f172a;
      --muted: #475569;
      --accent: #2563eb;
      --win-grey: #c0c0c0;
      --win-navy: #000080;
    }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
      background: linear-gradient(180deg, #000028 0%, #0a1940 100%);
      color: #f8fafc;
      padding: 24px 16px 48px;
    }
    .wrap { max-width: 1080px; margin: 0 auto; display: grid; gap: 20px; }
    .win {
      background: var(--win-grey);
      color: #000;
      border: 3px solid;
      border-color: #fff #404040 #404040 #fff;
    }
    .bar {
      background: linear-gradient(90deg, var(--win-navy), #1084d0);
      color: #fff;
      padding: 6px 10px;
      font-weight: 700;
      display: flex;
      justify-content: space-between;
      align-items: center;
      gap: 12px;
    }
    .inner { padding: 16px; display: grid; gap: 14px; }
    h1 { margin: 0; font-size: 1.75rem; }
    .sub { margin: 0; color: #222; line-height: 1.45; }
    .provenance { display: flex; flex-wrap: wrap; gap: 8px; }
    .pill {
      background: #fff;
      color: #000;
      border: 2px solid;
      border-color: #808080 #fff #fff #808080;
      padding: 4px 8px;
      font-size: 0.85rem;
    }
    .grid {
      display: grid;
      grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
      gap: 16px;
    }
    .item {
      background: #fff;
      color: #000;
      border: 2px solid;
      border-color: #808080 #fff #fff #808080;
      padding: 10px;
      display: grid;
      gap: 8px;
      align-content: start;
    }
    .item img {
      width: 100%;
      aspect-ratio: 1 / 1;
      object-fit: cover;
      image-rendering: pixelated;
      border: 1px solid #808080;
      background: #000020;
    }
    .item h2 { margin: 0; font-size: 1rem; }
    .meta { margin: 0; font-size: 0.8rem; color: #333; line-height: 1.35; }
    .tags { display: flex; flex-wrap: wrap; gap: 4px; }
    .tag {
      background: #dfdfdf;
      border: 1px solid #808080;
      padding: 2px 6px;
      font-size: 0.75rem;
    }
    """

    def build_html(inline_images: bool) -> str:
        cards_html: list[str] = []
        for it in reversed(items):
            rel = it["file"]
            img_path = out_dir / rel
            if inline_images and img_path.exists():
                ext = img_path.suffix.lstrip(".").lower()
                mime = "image/webp" if ext == "webp" else ("image/jpeg" if ext in ("jpg", "jpeg") else "image/png")
                b64 = base64.b64encode(img_path.read_bytes()).decode("ascii")
                src = f"data:{mime};base64,{b64}"
            else:
                src = html.escape(rel)
            tags_html = "".join(
                f'<span class="tag">{html.escape(str(t))}</span>' for t in (it.get("tags") or [])[:5]
            )
            cards_html.append(
                f"""
                <article class="item">
                  <img src="{src}" alt="{html.escape(it.get('title', 'Artwork'))}">
                  <h2>{html.escape(it.get('title', 'Untitled'))}</h2>
                  <p class="meta">{html.escape(it.get('category', 'asset'))} · image box: <strong>{html.escape(it.get('image_box', '?'))}</strong> ({html.escape(it.get('image_model', '?'))})</p>
                  <div class="tags">{tags_html}</div>
                </article>
                """
            )
        image_boxes = sorted({it.get("image_box", "") for it in items if it.get("image_box")})
        img_box_label = ", ".join(image_boxes) if image_boxes else "none yet"
        return f"""<!DOCTYPE html>
<html lang="en-CA">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{title}</title>
<style>
{base_css}
{safe_css}
</style>
</head>
<body>
<div class="wrap">
  <header class="win">
    <div class="bar">
      <span>CommunityPortfolio.exe</span>
      <span>{len(items)} items</span>
    </div>
    <div class="inner">
      <h1>{title}</h1>
      <p class="sub">{subtitle}</p>
      {f'<p class="sub">{intro_clean}</p>' if intro_clean else ''}
      <div class="provenance">
        <span class="pill"><strong>Code &amp; Reasoning:</strong> {html.escape(code_box)} ({html.escape(code_model)})</span>
        <span class="pill"><strong>Image Compute:</strong> {html.escape(img_box_label)}</span>
        <span class="pill"><strong>Updated:</strong> {datetime.datetime.now(datetime.timezone.utc).strftime('%Y-%m-%d %H:%M UTC')}</span>
      </div>
    </div>
  </header>

  <section class="win">
    <div class="bar">
      <span>Generated Library</span>
      <span>Multi-Node Public AI</span>
    </div>
    <div class="inner">
      <div class="grid">
        {"".join(cards_html)}
      </div>
    </div>
  </section>
</div>
</body>
</html>
"""

    index_path = out_dir / "index.html"
    bundle_path = out_dir / "bundle.html"
    index_path.write_text(build_html(inline_images=False), encoding="utf-8")
    bundle_path.write_text(build_html(inline_images=True), encoding="utf-8")
    return index_path, bundle_path


BUILDER_TOOLS = [
    {
        "type": "function",
        "function": {
            "name": "list_portfolio_items",
            "description": "List all images/icons/badges already stored in the local portfolio so new items never duplicate existing ones.",
            "parameters": {"type": "object", "properties": {}, "additionalProperties": False},
        },
    },
    {
        "type": "function",
        "function": {
            "name": "generate_image",
            "description": "Call the community image-generation box (/v1/images/generations) to create a new icon, badge, or stock photo and append it to the local portfolio.",
            "parameters": {
                "type": "object",
                "properties": {
                    "title": {"type": "string", "description": "Short display title (2-5 words)."},
                    "category": {
                        "type": "string",
                        "enum": ["icon", "badge", "photo", "illustration"],
                        "description": "Asset category.",
                    },
                    "tags": {
                        "type": "array",
                        "items": {"type": "string"},
                        "description": "2-4 short lowercase tags.",
                    },
                    "prompt": {
                        "type": "string",
                        "description": "Detailed visual prompt for the image model (clear style, framing, colours).",
                    },
                },
                "required": ["title", "category", "prompt"],
                "additionalProperties": False,
            },
        },
    },
    {
        "type": "function",
        "function": {
            "name": "build_portfolio_page",
            "description": "Render and save the updated local portfolio HTML landing page (index.html and self-contained bundle.html) with all accumulated items.",
            "parameters": {
                "type": "object",
                "properties": {
                    "title": {"type": "string", "description": "Portfolio landing page title."},
                    "subtitle": {"type": "string", "description": "Short tagline describing this community library."},
                    "intro_note": {"type": "string", "description": "One-sentence curator note about what was just added."},
                    "accent_css": {
                        "type": "string",
                        "description": "Optional small CSS snippet overriding colours or typography for the landing page.",
                    },
                },
                "required": ["title", "subtitle"],
                "additionalProperties": False,
            },
        },
    },
]


def run_build_cycle(mcp: GatewayMCP, args: argparse.Namespace) -> dict[str, Any]:
    out_dir = Path(args.out_dir)
    manifest = load_manifest(out_dir)

    # Discover code/reasoning box via Gateway MCP (or explicit --code-api-base override).
    if args.code_api_base:
        code_box = args.code_box or "local-ollama"
        code_api_base = args.code_api_base.rstrip("/")
        code_model = args.code_model or "qwen4:35b-a3b"
    else:
        code_box, code_api_base, code_model = discover_code_node(
            mcp, args.code_box, args.code_model
        )
        if not args.api_key:
            raise RuntimeError(
                f"Discovered code box {code_box} ({code_api_base}) — set CT_API_KEY=ctk_... to call it as an API user."
            )

    # Discover a DIFFERENT image box via Gateway MCP (or explicit override / mock mode).
    if args.mock_images:
        img_box, img_api_base, img_model = "mock-image-box", "", "pixel-mock"
    elif args.image_api_base:
        img_box = args.image_box or "custom-image-box"
        img_api_base = args.image_api_base.rstrip("/")
        img_model = args.image_model or "default"
    else:
        img_box, img_api_base, img_model = discover_image_node(
            mcp, args.image_box, args.image_model, exclude_box=code_box
        )
        if not (args.image_api_key or args.api_key):
            raise RuntimeError(
                f"Discovered image box {img_box} ({img_api_base}) — set CT_API_KEY=ctk_... to call it as an API user."
            )

    print(
        f"[nodes] code={code_box} ({code_model} @ {code_api_base}) | images={img_box} ({img_model})",
        file=sys.stderr,
    )

    theme_guidance = {
        "icons": "Create cohesive Windows 98 / retro pixel-art desktop icons (24-32px crisp icon style, clean silhouette, vibrant palette).",
        "badges": "Create retro 88x31 / shield community achievement badges for Public AI, open compute, and neighbourhood makers.",
        "photos": "Create crisp stock photography of cozy home compute rigs, Vancouver mountains, community workshops, and local servers.",
        "mixed": "Mix retro pixel-art icons, community badges, and cozy Public AI studio illustrations.",
    }[args.theme]

    system_prompt = (
        "You are an autonomous local developer & art director orchestrating a growing CommunityTokens.org "
        "portfolio across two different compute nodes. "
        "Always follow these steps:\n"
        "1. Call list_portfolio_items to inspect existing items so you never duplicate a title or concept.\n"
        f"2. Call generate_image exactly {args.count} time(s) to add fresh, creative artwork via the remote image box. "
        f"Style guidance: {theme_guidance}\n"
        "3. Call build_portfolio_page to write the updated local HTML landing page and self-contained bundle.\n"
        "4. Return a short summary of what you built and which compute boxes participated."
    )
    user_prompt = (
        f"Grow the local '{args.slug}' portfolio by {args.count} new {args.theme} item(s). "
        f"Code box: {code_box} ({code_model}). Image box: {img_box} ({img_model})."
    )

    messages: list[dict[str, Any]] = [
        {"role": "system", "content": system_prompt},
        {"role": "user", "content": user_prompt},
    ]

    headers: dict[str, str] = {}
    if args.api_key:
        headers["Authorization"] = f"Bearer {args.api_key}"

    built_bundle: Path | None = None
    last_summary = ""

    for step in range(1, args.max_steps + 1):
        payload: dict[str, Any] = {
            "model": code_model,
            "messages": messages,
            "tools": BUILDER_TOOLS,
            "tool_choice": "auto",
            "max_tokens": args.max_tokens,
            "temperature": 0.6,
        }
        if args.reasoning != "off":
            payload["reasoning_effort"] = args.reasoning
        else:
            payload["think"] = False

        resp = http_json(
            code_api_base + "/chat/completions",
            payload=payload,
            headers=headers,
            timeout=args.timeout,
        )
        msg = (resp.get("choices") or [{}])[0].get("message") or {}
        thinking = msg.get("reasoning_content") or msg.get("reasoning") or ""
        if thinking and args.show_thinking:
            print(f"\n[thinking step {step}]\n{thinking.strip()}\n[/thinking]", file=sys.stderr)

        messages.append(msg)
        tool_calls = msg.get("tool_calls") or []
        if not tool_calls:
            last_summary = (msg.get("content") or "").strip()
            break

        for tc in tool_calls:
            fn = tc.get("function") or {}
            name = fn.get("name", "")
            raw_arg = fn.get("arguments", "{}")
            try:
                parsed = json.loads(raw_arg) if isinstance(raw_arg, str) else (raw_arg or {})
            except json.JSONDecodeError:
                parsed = {}

            print(f"[tool step {step}] {name}({json.dumps(parsed)[:160]})", file=sys.stderr)

            if name == "list_portfolio_items":
                result = {
                    "count": len(manifest.get("items", [])),
                    "items": [
                        {"title": it["title"], "category": it["category"], "tags": it.get("tags", [])}
                        for it in manifest.get("items", [])
                    ],
                }
            elif name == "generate_image":
                item_title = str(parsed.get("title") or "Untitled").strip()
                category = str(parsed.get("category") or "icon").strip()
                prompt = str(parsed.get("prompt") or item_title).strip()
                tags = [str(t).strip().lower() for t in (parsed.get("tags") or []) if str(t).strip()]
                if args.mock_images:
                    img_bytes, ext = mock_pixel_png(f"{item_title}:{prompt}"), "png"
                else:
                    img_bytes, ext = call_image_box(
                        api_base=img_api_base,
                        api_key=args.image_api_key or args.api_key,
                        model=img_model,
                        prompt=prompt,
                        size=args.image_size,
                        timeout=args.timeout,
                    )
                img_dir = out_dir / "images"
                img_dir.mkdir(parents=True, exist_ok=True)
                stamp = int(time.time())
                fname = f"{len(manifest['items']) + 1:03d}-{safe_slug(item_title)}-{stamp % 10000}.{ext}"
                (img_dir / fname).write_bytes(img_bytes)
                record = {
                    "id": safe_slug(f"{item_title}-{stamp}"),
                    "title": item_title,
                    "category": category,
                    "tags": tags,
                    "file": f"images/{fname}",
                    "image_box": img_box,
                    "image_model": img_model,
                    "created_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
                }
                manifest["items"].append(record)
                save_manifest(out_dir, manifest)
                result = {"ok": True, "saved": record["file"], "total_items": len(manifest["items"])}
            elif name == "build_portfolio_page":
                manifest["title"] = str(parsed.get("title") or manifest["title"]).strip()
                manifest["subtitle"] = str(parsed.get("subtitle") or manifest["subtitle"]).strip()
                save_manifest(out_dir, manifest)
                idx_p, bundle_p = render_portfolio_pages(
                    out_dir=out_dir,
                    manifest=manifest,
                    code_box=code_box,
                    code_model=code_model,
                    custom_css=str(parsed.get("accent_css") or ""),
                    intro_note=str(parsed.get("intro_note") or ""),
                )
                built_bundle = bundle_p
                result = {
                    "ok": True,
                    "index_html": str(idx_p),
                    "bundle_html": str(bundle_p),
                    "item_count": len(manifest["items"]),
                }
            else:
                result = {"error": f"unknown tool: {name}"}

            messages.append(
                {
                    "role": "tool",
                    "tool_call_id": tc.get("id", f"call_{step}"),
                    "name": name,
                    "content": json.dumps(result),
                }
            )

    if built_bundle is None and manifest.get("items"):
        _, built_bundle = render_portfolio_pages(
            out_dir=out_dir,
            manifest=manifest,
            code_box=code_box,
            code_model=code_model,
            custom_css="",
            intro_note="",
        )

    published: dict[str, Any] | None = None
    if args.publish and built_bundle and built_bundle.exists():
        pub_key = (args.owner_key or args.api_key).strip()
        if not pub_key:
            raise RuntimeError("--publish requires CT_API_KEY (vouched consumer key or box owner key)")
        published = http_json(
            args.server.rstrip("/") + "/api/showcase",
            payload={
                "slug": args.slug,
                "title": manifest["title"],
                "summary": manifest["subtitle"],
                "code_box": code_box if re.match(r"^[a-z0-9][a-z0-9-]{1,30}[a-z0-9]$", code_box) else "",
                "code_model": code_model,
                "image_box": img_box if re.match(r"^[a-z0-9][a-z0-9-]{1,30}[a-z0-9]$", img_box) else "",
                "image_model": img_model,
                "item_count": len(manifest["items"]),
                "html": built_bundle.read_text(encoding="utf-8"),
            },
            headers={"Authorization": f"Bearer {pub_key}"},
            method="POST",
            timeout=60,
        )
        print(
            f"[published] {args.server.rstrip('/')}/showcase "
            f"(preview: {args.server.rstrip('/')}{published.get('preview_url', '')})",
            file=sys.stderr,
        )

    return {
        "summary": last_summary,
        "item_count": len(manifest["items"]),
        "index_html": str(out_dir / "index.html"),
        "published": published,
    }


def main() -> int:
    parser = argparse.ArgumentParser(
        description="Build and grow a local HTML icon/badge/photo portfolio across multiple Community Tokens boxes."
    )
    parser.add_argument(
        "--server",
        default=os.environ.get("CT_SERVER", "https://communitytokens.org"),
        help="Gateway URL hosting POST /mcp and /showcase.",
    )
    parser.add_argument(
        "--code-api-base",
        default=os.environ.get("CT_API_BASE", ""),
        help="Optional explicit /v1 base URL for the code model (if omitted, auto-discovers an online --allow-tools box via MCP).",
    )
    parser.add_argument("--code-box", default=os.environ.get("CT_CODE_BOX", ""), help="Optional specific code box name.")
    parser.add_argument("--code-model", default=os.environ.get("CT_MODEL", ""), help="Optional code/reasoning model name.")
    parser.add_argument("--api-key", default=os.environ.get("CT_API_KEY", ""), help="Community Tokens API key (ctk_...) used across boxes and --publish.")

    parser.add_argument("--image-box", default=os.environ.get("CT_IMAGE_BOX", ""), help="Optional specific image box name.")
    parser.add_argument("--image-api-base", default=os.environ.get("CT_IMAGE_API_BASE", ""), help="Optional direct /v1 URL for an image server.")
    parser.add_argument("--image-api-key", default=os.environ.get("CT_IMAGE_API_KEY", ""), help="Optional separate API key for the image box.")
    parser.add_argument("--image-model", default=os.environ.get("CT_IMAGE_MODEL", ""), help="Optional image model name.")
    parser.add_argument("--image-size", default="512x512", help="Requested image dimensions (default: 512x512).")
    parser.add_argument("--mock-images", action="store_true", help="Generate deterministic local pixel-art PNGs when no image box is online.")

    parser.add_argument("--theme", choices=["icons", "badges", "photos", "mixed"], default="icons", help="Portfolio art theme.")
    parser.add_argument("--count", type=int, default=2, help="New items to generate per cycle (default: 2).")
    parser.add_argument("--slug", default="icon-library", help="Showcase slug on /showcase (default: icon-library).")
    parser.add_argument("--out-dir", default="portfolio", help="Local portfolio output directory (default: ./portfolio).")
    parser.add_argument("--reasoning", choices=["off", "low", "medium", "high"], default="medium")
    parser.add_argument("--max-tokens", type=int, default=4096)
    parser.add_argument("--max-steps", type=int, default=10)
    parser.add_argument("--timeout", type=int, default=300)
    parser.add_argument("--show-thinking", action="store_true")

    parser.add_argument("--publish", action="store_true", help="Upload the compiled bundle to POST /api/showcase on the gateway.")
    parser.add_argument("--owner-key", default=os.environ.get("CT_OWNER_KEY", ""), help="Optional separate key for --publish (defaults to CT_API_KEY).")
    parser.add_argument("--watch", action="store_true", help="Continuously keep adding new items to the portfolio.")
    parser.add_argument("--interval", type=int, default=180, help="Seconds between --watch builds (default: 180).")

    args = parser.parse_args()
    mcp = GatewayMCP(args.server)
    need_mcp = (not args.code_api_base) or (not args.mock_images and not args.image_api_base)
    if need_mcp:
        mcp.initialize()

    while True:
        try:
            res = run_build_cycle(mcp, args)
            print(f"\nPortfolio ready ({res['item_count']} items): {res['index_html']}")
            if res["summary"]:
                print(res["summary"])
        except Exception as exc:
            print(f"build cycle error: {exc}", file=sys.stderr)
            if not args.watch:
                return 1
        if not args.watch:
            return 0
        time.sleep(max(15, args.interval))


if __name__ == "__main__":
    raise SystemExit(main())
