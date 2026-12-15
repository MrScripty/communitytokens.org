#!/usr/bin/env python3
"""
photo-catalog.py: Data-parallel photo metadata extraction & repo builder on CommunityTokens.org.

Reference Phase 1 runner for Issue #169 (parallel multi-item workloads across community nodes).
Point it at a folder of photos and the unified gateway (https://gateway.communitytokens.org/v1):
it resizes photos to stay within the gateway's 1 MiB JSON cap, fans them out concurrently via a
work-stealing queue across replicated (or heterogeneous) vision nodes, credits every serving node
from the response's `communitytokens` attribution object (and `X-CT-Box` header), and builds a
ready-to-push Git repository with `catalog.json`, `README.md` gallery, and a Community Compute
Credits leaderboard.

Zero required third-party dependencies (Python 3 stdlib only; uses Pillow or macOS `sips` when
available for resizing).
macOS Python.org tip: prefix with SSL_CERT_FILE=/etc/ssl/cert.pem if system certs are unlinked.
"""

from __future__ import annotations

import argparse
import base64
from collections import defaultdict
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timezone
import json
import mimetypes
import os
from pathlib import Path
import queue
import shutil
import ssl
import struct
import subprocess
import sys
import tempfile
import threading
import time
from typing import Any
import urllib.error
import urllib.request


DEFAULT_BASE_URL = "https://gateway.communitytokens.org/v1"
IMAGE_EXTS = {".jpg", ".jpeg", ".png", ".webp", ".heic"}
MAX_IMAGE_BYTES_DEFAULT = 220_000  # ~293 KB base64, comfortably below gateway 1 MiB MaxBody


def default_ssl_context() -> ssl.SSLContext:
    """Build an SSLContext that works on macOS python.org installs lacking linked certs."""
    ctx = ssl.create_default_context()
    if ctx.cert_store_stats().get("x509_ca", 0) == 0:
        for candidate in ("/etc/ssl/cert.pem",):
            if os.path.isfile(candidate):
                ctx.load_verify_locations(cafile=candidate)
                return ctx
        try:
            import certifi  # type: ignore[import-not-found]

            ctx.load_verify_locations(cafile=certifi.where())
        except Exception:
            pass
    return ctx


_SSL_CTX = default_ssl_context()


def http_json(
    url: str,
    api_key: str,
    payload: dict[str, Any] | None = None,
    timeout: int = 120,
) -> tuple[Any, dict[str, str]]:
    hdrs = {
        "Accept": "application/json",
        "Authorization": f"Bearer {api_key}",
        "User-Agent": "ct-photo-catalog/0.1",
    }
    data = None
    if payload is not None:
        data = json.dumps(payload).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=hdrs, method="POST" if data is not None else "GET")
    try:
        with urllib.request.urlopen(req, timeout=timeout, context=_SSL_CTX) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            resp_headers = {k.lower(): v for k, v in resp.headers.items()}
            return (json.loads(raw) if raw.strip() else {}), resp_headers
    except urllib.error.HTTPError as e:
        detail = e.read().decode("utf-8", errors="replace").strip()
        raise RuntimeError(f"HTTP {e.code}: {detail[:300]}") from e


def probe_image_dimensions(path: Path) -> tuple[int, int]:
    """Read pixel dimensions from PNG or JPEG headers without external dependencies."""
    try:
        with path.open("rb") as f:
            head = f.read(32)
            if len(head) >= 24 and head[:8] == b"\x89PNG\r\n\x1a\n":
                w, h = struct.unpack(">II", head[16:24])
                return int(w), int(h)
            if len(head) >= 2 and head[:2] == b"\xff\xd8":
                f.seek(2)
                while True:
                    marker = f.read(2)
                    if len(marker) < 2:
                        break
                    while marker[0] != 0xFF:
                        marker = marker[1:] + f.read(1)
                        if len(marker) < 2:
                            return 0, 0
                    code = marker[1]
                    if code in (0xD8, 0xD9, 0x01) or (0xD0 <= code <= 0xD7):
                        continue
                    seg_len_raw = f.read(2)
                    if len(seg_len_raw) < 2:
                        break
                    seg_len = struct.unpack(">H", seg_len_raw)[0]
                    if code in (0xC0, 0xC1, 0xC2, 0xC3, 0xC5, 0xC6, 0xC7, 0xC9, 0xCA, 0xCB, 0xCD, 0xCE, 0xCF):
                        sof = f.read(5)
                        if len(sof) == 5:
                            h, w = struct.unpack(">HH", sof[1:5])
                            return int(w), int(h)
                        break
                    f.seek(max(0, seg_len - 2), os.SEEK_CUR)
    except OSError:
        pass
    return 0, 0


def extract_local_metadata(path: Path) -> dict[str, Any]:
    st = path.stat()
    w, h = probe_image_dimensions(path)
    meta: dict[str, Any] = {
        "filename": path.name,
        "size_bytes": st.st_size,
        "modified_utc": datetime.fromtimestamp(st.st_mtime, tz=timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
    }
    if w > 0 and h > 0:
        meta["width"] = w
        meta["height"] = h
    try:
        from PIL import Image, ExifTags  # type: ignore

        with Image.open(path) as img:
            meta["width"], meta["height"] = img.size
            exif = img.getexif()
            if exif:
                by_name = {ExifTags.TAGS.get(k, str(k)): v for k, v in exif.items()}
                for src, dst in (
                    ("DateTimeOriginal", "captured_at"),
                    ("DateTime", "captured_at"),
                    ("Make", "camera_make"),
                    ("Model", "camera_model"),
                ):
                    val = by_name.get(src)
                    if val and dst not in meta:
                        meta[dst] = str(val).strip()
    except Exception:
        pass
    return meta


def encode_photo_for_gateway(path: Path, max_dim: int, max_bytes: int) -> tuple[str, str]:
    """Return (mime_type, base64_string) resized cleanly below max_bytes."""
    raw = path.read_bytes()
    ext = path.suffix.lower()
    mime = mimetypes.guess_type(path.name)[0] or "image/jpeg"

    # Small JPEG/PNG/WebP images can be sent directly without re-encoding.
    if ext in {".jpg", ".jpeg", ".png", ".webp"} and len(raw) <= max_bytes:
        w, h = probe_image_dimensions(path)
        if (w == 0 and h == 0) or max(w, h) <= max_dim:
            return mime, base64.b64encode(raw).decode("ascii")

    # 1) Try Pillow if available.
    try:
        import io
        from PIL import Image, ImageOps  # type: ignore

        with Image.open(path) as img:
            img = ImageOps.exif_transpose(img).convert("RGB")
            img.thumbnail((max_dim, max_dim))
            for quality in (82, 70, 58, 45):
                buf = io.BytesIO()
                img.save(buf, format="JPEG", quality=quality, optimize=True)
                data = buf.getvalue()
                if len(data) <= max_bytes or quality == 45:
                    return "image/jpeg", base64.b64encode(data).decode("ascii")
    except Exception:
        pass

    # 2) Fallback on macOS: built-in `sips` resizes JPEG/PNG/HEIC with zero pip dependencies.
    sips = shutil.which("sips")
    if sips:
        with tempfile.TemporaryDirectory(prefix="ct-photo-") as td:
            out_jpg = Path(td) / "resized.jpg"
            for dim, quality in ((max_dim, "78"), (min(max_dim, 640), "62"), (480, "50")):
                proc = subprocess.run(
                    [
                        sips,
                        "-s",
                        "format",
                        "jpeg",
                        "-s",
                        "formatOptions",
                        quality,
                        "-Z",
                        str(dim),
                        str(path),
                        "--out",
                        str(out_jpg),
                    ],
                    capture_output=True,
                    check=False,
                )
                if proc.returncode == 0 and out_jpg.exists():
                    data = out_jpg.read_bytes()
                    if len(data) <= max_bytes or dim == 480:
                        return "image/jpeg", base64.b64encode(data).decode("ascii")

    if len(raw) > 700_000:
        raise RuntimeError(
            f"{path.name} is {len(raw)} bytes and neither Pillow nor macOS sips is available to resize it under the 1 MiB gateway limit."
        )
    return mime, base64.b64encode(raw).decode("ascii")


def parse_vision_json(raw: str, filename: str) -> dict[str, Any]:
    text = raw.strip()
    if "```" in text:
        for chunk in text.split("```"):
            c = chunk.strip()
            if c.startswith("json"):
                c = c[4:].strip()
            if c.startswith("{"):
                text = c
                break
    start = text.find("{")
    end = text.rfind("}")
    if start >= 0 and end > start:
        try:
            obj = json.loads(text[start : end + 1])
            if isinstance(obj, dict):
                return {
                    "title": str(obj.get("title") or Path(filename).stem).strip(),
                    "caption": str(obj.get("caption") or "").strip(),
                    "tags": [str(x).strip().lower() for x in (obj.get("tags") or []) if str(x).strip()][:10],
                    "objects": [str(x).strip().lower() for x in (obj.get("objects") or []) if str(x).strip()][:10],
                    "scene": str(obj.get("scene") or "").strip(),
                    "colors": [str(x).strip().lower() for x in (obj.get("colors") or []) if str(x).strip()][:6],
                    "alt_text": str(obj.get("alt_text") or obj.get("caption") or "").strip(),
                }
        except json.JSONDecodeError:
            pass
    # Graceful fallback when a small model returns prose instead of strict JSON.
    clean = " ".join(text.split())
    return {
        "title": Path(filename).stem.replace("-", " ").replace("_", " ").title(),
        "caption": clean[:400],
        "tags": [],
        "objects": [],
        "scene": "",
        "colors": [],
        "alt_text": clean[:200],
    }


def collect_photos(input_dir: Path, limit: int) -> list[Path]:
    photos = sorted(
        p for p in input_dir.rglob("*") if p.is_file() and not p.name.startswith(".") and p.suffix.lower() in IMAGE_EXTS
    )
    return photos[:limit] if limit > 0 else photos


def describe_one_photo(
    base_url: str,
    api_key: str,
    model: str,
    path: Path,
    max_dim: int,
    max_bytes: int,
    max_tokens: int,
    timeout: int,
) -> dict[str, Any]:
    local_meta = extract_local_metadata(path)
    mime, b64 = encode_photo_for_gateway(path, max_dim=max_dim, max_bytes=max_bytes)

    prompt = (
        "Inspect this photo and return ONLY a compact JSON object with these keys: "
        '"title" (3-6 words), "caption" (1-2 clear sentences), "tags" (4-8 lowercase keywords), '
        '"objects" (main visible subjects), "scene" (setting/location type), '
        '"colors" (2-4 dominant colors), and "alt_text" (1 concise accessibility sentence). '
        "Output raw JSON only."
    )
    payload = {
        "model": model,
        "temperature": 0.2,
        "max_tokens": max_tokens,
        "stream": False,
        "messages": [
            {
                "role": "user",
                "content": [
                    {"type": "text", "text": prompt},
                    {"type": "image_url", "image_url": {"url": f"data:{mime};base64,{b64}"}},
                ],
            }
        ],
    }

    t0 = time.monotonic()
    resp, hdrs = http_json(base_url.rstrip("/") + "/chat/completions", api_key=api_key, payload=payload, timeout=timeout)
    elapsed = round(time.monotonic() - t0, 2)

    ct_attr = resp.get("communitytokens") if isinstance(resp, dict) else None
    if not isinstance(ct_attr, dict):
        ct_attr = {}
    node = str(ct_attr.get("node") or hdrs.get("x-ct-box") or "unknown")
    served_model = str(ct_attr.get("model") or hdrs.get("x-ct-model") or resp.get("model") or model)
    node_kind = str(ct_attr.get("node_kind") or hdrs.get("x-ct-node-kind") or "dedicated")

    choices = resp.get("choices") if isinstance(resp, dict) else None
    content = ""
    if isinstance(choices, list) and choices and isinstance(choices[0], dict):
        msg = choices[0].get("message") or {}
        content = str(msg.get("content") or "").strip()

    usage = resp.get("usage") if isinstance(resp, dict) and isinstance(resp.get("usage"), dict) else {}
    prompt_tokens = int(usage.get("prompt_tokens") or 0)
    completion_tokens = int(usage.get("completion_tokens") or 0)

    vision = parse_vision_json(content, path.name)
    return {
        "file": local_meta,
        "metadata": vision,
        "attribution": {
            "node": node,
            "model": served_model,
            "node_kind": node_kind,
            "hero_url": f"https://communitytokens.org/hero/{node}" if node != "unknown" and node_kind == "dedicated" else "",
            "elapsed_sec": elapsed,
            "prompt_tokens": prompt_tokens,
            "completion_tokens": completion_tokens,
        },
    }


def build_credits(items: list[dict[str, Any]]) -> list[dict[str, Any]]:
    by_node: dict[str, dict[str, Any]] = {}
    total = max(1, len(items))
    for item in items:
        attr = item["attribution"]
        node = attr["node"]
        row = by_node.setdefault(
            node,
            {
                "node": node,
                "node_kind": attr["node_kind"],
                "hero_url": attr["hero_url"],
                "models": set(),
                "photos": 0,
                "prompt_tokens": 0,
                "completion_tokens": 0,
                "total_elapsed_sec": 0.0,
            },
        )
        row["models"].add(attr["model"])
        row["photos"] += 1
        row["prompt_tokens"] += int(attr.get("prompt_tokens") or 0)
        row["completion_tokens"] += int(attr.get("completion_tokens") or 0)
        row["total_elapsed_sec"] += float(attr.get("elapsed_sec") or 0.0)

    credits = []
    for row in by_node.values():
        photos = row["photos"]
        credits.append(
            {
                "node": row["node"],
                "node_kind": row["node_kind"],
                "hero_url": row["hero_url"],
                "models": sorted(row["models"]),
                "photos": photos,
                "share_pct": round((photos * 100.0) / total, 1),
                "total_tokens": row["prompt_tokens"] + row["completion_tokens"],
                "avg_sec": round(row["total_elapsed_sec"] / max(1, photos), 2),
            }
        )
    credits.sort(key=lambda c: (-c["photos"], c["node"]))
    return credits


def render_readme(
    title: str,
    catalog: dict[str, Any],
    copied_photos: bool,
) -> str:
    stats = catalog["summary"]
    credits = catalog["credits"]
    lines = [
        f"# {title}",
        "",
        "Photo metadata catalog extracted in parallel across community GPUs on [CommunityTokens.org](https://communitytokens.org).",
        "",
        "## Parallelization Benchmark",
        "",
        f"- **Photos cataloged:** {stats['photos_completed']} / {stats['photos_total']}",
        f"- **Participating community nodes:** {stats['unique_nodes']}",
        f"- **Wall-clock time:** {stats['wall_sec']:.2f} s",
        f"- **Cumulative node compute time:** {stats['sum_node_sec']:.2f} s",
        f"- **Effective parallel speedup:** {stats['speedup']:.2f}x",
        f"- **Gateway endpoint:** `{stats['base_url']}`",
        "",
        "## Community Compute Credits",
        "",
        "Every photo below was analyzed by a volunteer node on the CommunityTokens.org network:",
        "",
        "| Community Node | Model(s) | Photos | Share | Tokens | Avg Time |",
        "|---|---|---:|---:|---:|---:|",
    ]
    for c in credits:
        node_cell = f"[`{c['node']}`]({c['hero_url']})" if c["hero_url"] else f"`{c['node']}`"
        models_cell = ", ".join(f"`{m}`" for m in c["models"])
        lines.append(
            f"| {node_cell} | {models_cell} | {c['photos']} | {c['share_pct']}% | {c['total_tokens']} | {c['avg_sec']:.2f} s |"
        )

    lines.extend(["", "## Photo Catalog", ""])
    for idx, item in enumerate(catalog["items"], start=1):
        meta = item["metadata"]
        finfo = item["file"]
        attr = item["attribution"]
        node_label = f"[`{attr['node']}`]({attr['hero_url']})" if attr["hero_url"] else f"`{attr['node']}`"
        lines.append(f"### {idx}. {meta['title']}")
        lines.append("")
        if copied_photos:
            alt = (meta.get("alt_text") or meta["title"]).replace("]", "")
            lines.append(f"![{alt}](photos/{finfo['filename']})")
            lines.append("")
        if meta.get("caption"):
            lines.append(meta["caption"])
            lines.append("")
        details = [f"**File:** `{finfo['filename']}`"]
        if finfo.get("width") and finfo.get("height"):
            details.append(f"**Size:** {finfo['width']}x{finfo['height']}")
        if finfo.get("captured_at"):
            details.append(f"**Captured:** {finfo['captured_at']}")
        if meta.get("scene"):
            details.append(f"**Scene:** {meta['scene']}")
        lines.append(" · ".join(details))
        if meta.get("tags"):
            lines.append("")
            lines.append("**Tags:** " + ", ".join(f"`{t}`" for t in meta["tags"]))
        if meta.get("objects"):
            lines.append("")
            lines.append("**Objects:** " + ", ".join(meta["objects"]))
        lines.append("")
        lines.append(
            f"_Powered by Community Compute: {node_label} (`{attr['model']}`, {attr['elapsed_sec']:.2f} s)_"
        )
        lines.append("")

    if catalog.get("errors"):
        lines.extend(["## Skipped Photos", ""])
        for err in catalog["errors"]:
            lines.append(f"- `{err['file']}`: {err['error']}")
        lines.append("")

    lines.extend(
        [
            "---",
            "",
            "Generated with `examples/photo-catalog.py` using [CommunityTokens.org](https://communitytokens.org). "
            "See `catalog.json` for full structured metadata.",
            "",
        ]
    )
    return "\n".join(lines)


def init_git_repo(out_dir: Path) -> None:
    env = {
        k: v
        for k, v in os.environ.items()
        if not k.startswith("GIT_")
        or k in {"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"}
    }
    env.setdefault("GIT_AUTHOR_NAME", "CommunityTokens Catalog")
    env.setdefault("GIT_AUTHOR_EMAIL", "catalog@communitytokens.org")
    env.setdefault("GIT_COMMITTER_NAME", env["GIT_AUTHOR_NAME"])
    env.setdefault("GIT_COMMITTER_EMAIL", env["GIT_AUTHOR_EMAIL"])
    subprocess.run(["git", "-C", str(out_dir), "init"], check=True, capture_output=True, env=env)
    subprocess.run(["git", "-C", str(out_dir), "add", "."], check=True, capture_output=True, env=env)
    subprocess.run(
        ["git", "-C", str(out_dir), "commit", "-m", "Add community-cataloged photo archive"],
        check=True,
        capture_output=True,
        env=env,
    )


def main() -> int:
    ap = argparse.ArgumentParser(
        description="Parallel photo metadata extraction and Git repo builder via CommunityTokens.org unified gateway."
    )
    ap.add_argument("--input", required=True, help="Directory of photos (.jpg, .png, .webp, .heic)")
    ap.add_argument("--out", required=True, help="Output directory for catalog.json and README.md")
    ap.add_argument("--base-url", default=DEFAULT_BASE_URL, help=f"Unified gateway base URL (default: {DEFAULT_BASE_URL})")
    ap.add_argument(
        "--model",
        default="qwen3.5:4b",
        help="Target vision model name (or comma-separated list for heterogeneous pools, default: qwen3.5:4b)",
    )
    ap.add_argument("--workers", type=int, default=0, help="Concurrent workers (default: auto based on replicas, min 2)")
    ap.add_argument("--limit", type=int, default=0, help="Optional max number of photos to process (0 = all)")
    ap.add_argument("--max-dim", type=int, default=768, help="Max image width/height in pixels before upload (default: 768)")
    ap.add_argument("--max-bytes", type=int, default=MAX_IMAGE_BYTES_DEFAULT, help="Target max encoded bytes per photo")
    ap.add_argument("--max-tokens", type=int, default=1200, help="Max completion tokens per photo (default: 1200)")
    ap.add_argument("--retries", type=int, default=2, help="Retries per photo on transient errors (default: 2)")
    ap.add_argument("--timeout", type=int, default=120, help="Per-photo HTTP timeout in seconds (default: 120)")
    ap.add_argument("--title", default="Community Photo Archive", help="Title for the generated README.md")
    ap.add_argument("--copy-photos", action="store_true", help="Copy photos into <out>/photos/ for inline README previews")
    ap.add_argument("--git-init", action="store_true", help="Initialize a Git repository and commit the generated catalog")
    args = ap.parse_args()

    api_key = os.environ.get("CT_API_KEY", "").strip()
    if not api_key:
        print("CT_API_KEY environment variable is required (get a free key at https://communitytokens.org).", file=sys.stderr)
        return 2

    input_dir = Path(args.input).expanduser().resolve()
    if not input_dir.is_dir():
        print(f"Input directory not found: {input_dir}", file=sys.stderr)
        return 2

    photos = collect_photos(input_dir, args.limit)
    if not photos:
        print(f"No supported photos found in {input_dir} (supported: {', '.join(sorted(IMAGE_EXTS))})", file=sys.stderr)
        return 1

    models = [m.strip() for m in args.model.split(",") if m.strip()]
    if not models:
        print("--model must name at least one model", file=sys.stderr)
        return 2

    # Inspect GET /v1/models so the caller sees live replicas and nodes before the batch starts.
    replicas_found = 0
    try:
        listing, _ = http_json(args.base_url.rstrip("/") + "/models", api_key=api_key, timeout=20)
        by_id = {m.get("id"): m for m in (listing.get("data") or []) if isinstance(m, dict)}
        for m in models:
            info = by_id.get(m)
            if info:
                nodes = info.get("nodes") or []
                rep = int(info.get("replicas") or len(nodes) or 1)
                replicas_found += rep
                print(f"[gateway] model `{m}` -> {rep} replica(s): {', '.join(nodes) if nodes else 'listed'}")
            else:
                print(f"[gateway] warning: `{m}` not currently listed in /v1/models (will still attempt)", file=sys.stderr)
    except Exception as err:
        print(f"[gateway] could not inspect /v1/models ({err}); continuing", file=sys.stderr)

    workers = args.workers if args.workers > 0 else max(2, min(len(photos), max(replicas_found, len(models)) * 2))
    print(f"[batch] processing {len(photos)} photo(s) with {workers} parallel worker(s) via {args.base_url}")

    work_q: queue.Queue[tuple[int, Path]] = queue.Queue()
    for idx, p in enumerate(photos):
        work_q.put((idx, p))

    results: dict[int, dict[str, Any]] = {}
    errors: list[dict[str, str]] = []
    lock = threading.Lock()
    done_count = 0
    wall_start = time.monotonic()

    def worker_loop(worker_id: int) -> None:
        nonlocal done_count
        while True:
            try:
                idx, path = work_q.get_nowait()
            except queue.Empty:
                return
            last_err = ""
            item: dict[str, Any] | None = None
            for attempt in range(args.retries + 1):
                chosen_model = models[(worker_id + attempt) % len(models)]
                try:
                    item = describe_one_photo(
                        base_url=args.base_url,
                        api_key=api_key,
                        model=chosen_model,
                        path=path,
                        max_dim=args.max_dim,
                        max_bytes=args.max_bytes,
                        max_tokens=args.max_tokens,
                        timeout=args.timeout,
                    )
                    break
                except Exception as err:
                    last_err = str(err)
                    if attempt < args.retries:
                        time.sleep(0.5 * (attempt + 1))
            with lock:
                done_count += 1
                if item is not None:
                    results[idx] = item
                    attr = item["attribution"]
                    warn = "" if item["metadata"].get("caption") else " [warn: empty caption]"
                    print(
                        f"[{done_count:>2}/{len(photos)}] {path.name} -> {attr['node']} "
                        f"({attr['model']}, {attr['elapsed_sec']:.2f}s) | {item['metadata']['title']}{warn}"
                    )
                else:
                    errors.append({"file": path.name, "error": last_err})
                    print(f"[{done_count:>2}/{len(photos)}] {path.name} FAILED: {last_err}", file=sys.stderr)
            work_q.task_done()

    with ThreadPoolExecutor(max_workers=workers) as pool:
        futs = [pool.submit(worker_loop, wid) for wid in range(workers)]
        for fut in futs:
            fut.result()

    wall_sec = round(time.monotonic() - wall_start, 2)
    ordered_items = [results[i] for i in sorted(results)]
    if not ordered_items:
        print("No photos succeeded.", file=sys.stderr)
        return 1

    sum_node_sec = round(sum(float(x["attribution"]["elapsed_sec"]) for x in ordered_items), 2)
    credits = build_credits(ordered_items)
    catalog = {
        "generated_utc": datetime.now(tz=timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "summary": {
            "base_url": args.base_url,
            "requested_models": models,
            "workers": workers,
            "photos_total": len(photos),
            "photos_completed": len(ordered_items),
            "photos_failed": len(errors),
            "unique_nodes": len(credits),
            "wall_sec": wall_sec,
            "sum_node_sec": sum_node_sec,
            "speedup": round(sum_node_sec / max(0.01, wall_sec), 2),
        },
        "credits": credits,
        "items": ordered_items,
        "errors": errors,
    }

    out_dir = Path(args.out).expanduser().resolve()
    out_dir.mkdir(parents=True, exist_ok=True)
    if args.copy_photos:
        photos_out = out_dir / "photos"
        photos_out.mkdir(parents=True, exist_ok=True)
        for p in photos:
            shutil.copy2(p, photos_out / p.name)

    (out_dir / "catalog.json").write_text(json.dumps(catalog, indent=2) + "\n", encoding="utf-8")
    (out_dir / "README.md").write_text(render_readme(args.title, catalog, args.copy_photos), encoding="utf-8")

    if args.git_init:
        init_git_repo(out_dir)

    print("\n=== Community Compute Credits ===")
    for c in credits:
        print(
            f"  - {c['node']} ({', '.join(c['models'])}): {c['photos']} photo(s) "
            f"({c['share_pct']}%), {c['total_tokens']} tokens, avg {c['avg_sec']:.2f}s"
        )
    print(
        f"\n[done] {len(ordered_items)}/{len(photos)} photos in {wall_sec:.2f}s "
        f"(cumulative {sum_node_sec:.2f}s, {catalog['summary']['speedup']:.2f}x speedup) -> {out_dir}"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
