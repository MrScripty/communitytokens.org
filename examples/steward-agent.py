#!/usr/bin/env python3
"""Local Steward Assistant & Continuous Network Watchdog for CommunityTokens.org.

Connects a local reasoning + tool-calling model (default: qwen4:35b-a3b on Ollama or
a --allow-tools Community Tokens box) to the Gateway MCP endpoint (POST /mcp), which it calls without a key.

Modes:
  1. Invite assistant with explicit human approval:
     python3 examples/steward-agent.py --invite "Danny — bringing a 48GB Mac Studio for chat"

  2. Continuous read-only network watchdog:
     python3 examples/steward-agent.py --watch --interval 300 --notify

  3. One-shot network question via Gateway MCP:
     python3 examples/steward-agent.py --ask "Which boxes are online and which models are missing?"

Security boundary:
  - Without a key, the Gateway MCP endpoint (/mcp) lists the seven read-only directory tools alone.
    This script sends no key, so every tool it can call is read-only.
  - Admin actions (issuing invite codes) run ONLY locally on the operator's laptop and require
    explicit interactive terminal approval before executing deploy/admin.sh (or --local-db).
  - Watch mode registers zero write tools.
"""

from __future__ import annotations

import argparse
import datetime
import json
import os
import re
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any


def http_json(
    url: str,
    payload: dict[str, Any],
    headers: dict[str, str] | None = None,
    timeout: int = 300,
) -> dict[str, Any]:
    hdrs = {
        "Content-Type": "application/json",
        "Accept": "application/json",
        "User-Agent": "ct-steward-agent/0.1",
    }
    if headers:
        hdrs.update(headers)
    req = urllib.request.Request(
        url,
        data=json.dumps(payload).encode("utf-8"),
        headers=hdrs,
        method="POST",
    )
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8")
            return json.loads(raw) if raw.strip() else {}
    except urllib.error.HTTPError as exc:
        body = exc.read().decode("utf-8", errors="replace")
        raise RuntimeError(f"HTTP {exc.code} from {url}: {body[:400]}") from exc


class GatewayMCPClient:
    """Minimal Streamable HTTP MCP client (JSON-RPC 2.0) for POST /mcp."""

    def __init__(self, server_url: str, timeout: int = 30) -> None:
        self.endpoint = server_url.rstrip("/") + "/mcp"
        self.timeout = timeout
        self._seq = 0
        self.tools: list[dict[str, Any]] = []

    def _next_id(self) -> int:
        self._seq += 1
        return self._seq

    def initialize(self) -> dict[str, Any]:
        resp = http_json(
            self.endpoint,
            {
                "jsonrpc": "2.0",
                "id": self._next_id(),
                "method": "initialize",
                "params": {
                    "protocolVersion": "2025-03-26",
                    "capabilities": {},
                    "clientInfo": {"name": "ct-steward-agent", "version": "0.1.0"},
                },
            },
            timeout=self.timeout,
        )
        if "error" in resp:
            raise RuntimeError(f"MCP initialize failed: {resp['error']}")
        # Best-effort initialized notification (returns 202 empty body).
        try:
            http_json(
                self.endpoint,
                {"jsonrpc": "2.0", "method": "notifications/initialized"},
                timeout=self.timeout,
            )
        except Exception:
            pass
        return resp.get("result", {})

    def list_tools(self) -> list[dict[str, Any]]:
        resp = http_json(
            self.endpoint,
            {"jsonrpc": "2.0", "id": self._next_id(), "method": "tools/list"},
            timeout=self.timeout,
        )
        if "error" in resp:
            raise RuntimeError(f"MCP tools/list failed: {resp['error']}")
        self.tools = resp.get("result", {}).get("tools", [])
        return self.tools

    def call_tool(self, name: str, arguments: dict[str, Any]) -> str:
        resp = http_json(
            self.endpoint,
            {
                "jsonrpc": "2.0",
                "id": self._next_id(),
                "method": "tools/call",
                "params": {"name": name, "arguments": arguments or {}},
            },
            timeout=self.timeout,
        )
        if "error" in resp:
            return json.dumps({"error": resp["error"]})
        result = resp.get("result", {})
        parts = [c.get("text", "") for c in result.get("content", []) if c.get("type") == "text"]
        text = "\n".join(parts).strip()
        if result.get("isError"):
            return json.dumps({"error": text or "tool returned error"})
        return text or json.dumps(result)

    def openai_tools(self) -> list[dict[str, Any]]:
        out: list[dict[str, Any]] = []
        for tool in self.tools:
            out.append(
                {
                    "type": "function",
                    "function": {
                        "name": tool["name"],
                        "description": tool.get("description", ""),
                        "parameters": tool.get(
                            "inputSchema", {"type": "object", "properties": {}}
                        ),
                    },
                }
            )
        return out


LOCAL_STEWARD_TOOLS = [
    {
        "type": "function",
        "function": {
            "name": "issue_invite_code",
            "description": (
                "Request a one-time producer enrollment invite code (cti_...) for a trusted community "
                "member. Runs locally only after the human operator explicitly approves in the terminal."
            ),
            "parameters": {
                "type": "object",
                "properties": {
                    "note": {
                        "type": "string",
                        "description": "Short human-readable note for who this invite is for (e.g. 'Danny Mac Studio').",
                    }
                },
                "required": ["note"],
                "additionalProperties": False,
            },
        },
    },
    {
        "type": "function",
        "function": {
            "name": "save_email_draft",
            "description": "Save a finished invite or outreach email draft to a local text file for the operator to review and send.",
            "parameters": {
                "type": "object",
                "properties": {
                    "filename": {
                        "type": "string",
                        "description": "Short safe filename stem without directories (e.g. 'danny-invite').",
                    },
                    "subject": {"type": "string", "description": "Email subject line."},
                    "recipient": {
                        "type": "string",
                        "description": "Recipient name or email hint.",
                    },
                    "body": {"type": "string", "description": "Plain-text email body."},
                },
                "required": ["filename", "subject", "body"],
                "additionalProperties": False,
            },
        },
    },
]


def safe_slug(raw: str, fallback: str = "draft") -> str:
    slug = re.sub(r"[^a-z0-9-]+", "-", raw.lower()).strip("-")
    return slug[:48] or fallback


def ask_approval(prompt: str) -> bool:
    print("\n" + "=" * 72)
    print("APPROVAL REQUIRED:")
    print(prompt)
    print("=" * 72)
    try:
        answer = input("Approve? [y/N]: ").strip().lower()
    except EOFError:
        return False
    return answer in ("y", "yes")


def run_issue_invite(
    note: str,
    repo_root: Path,
    local_db: str,
    dry_run: bool,
) -> dict[str, Any]:
    clean_note = " ".join(note.strip().split())[:64]
    if not clean_note:
        return {"ok": False, "error": "note is required"}

    if dry_run:
        cmd_desc = f"[dry-run] ./deploy/admin.sh invite {clean_note!r}"
    elif local_db:
        cmd_desc = f"go run ./cmd/ct-gateway admin --db {local_db} invite {clean_note!r}"
    else:
        cmd_desc = f"./deploy/admin.sh invite {clean_note!r}"

    if not ask_approval(f"Issue one-time Community Tokens producer invite code?\n  Command: {cmd_desc}"):
        return {
            "ok": False,
            "approved": False,
            "message": "Operator declined issuing an invite code. Draft the email without a live code.",
        }

    if dry_run:
        return {
            "ok": True,
            "approved": True,
            "dry_run": True,
            "invite_code": "cti_dryrun_example_code_not_live",
            "note": clean_note,
        }

    if local_db:
        cmd = ["go", "run", "./cmd/ct-gateway", "admin", "--db", local_db, "invite", clean_note]
    else:
        cmd = [str(repo_root / "deploy" / "admin.sh"), "invite", clean_note]

    proc = subprocess.run(cmd, cwd=str(repo_root), capture_output=True, text=True, check=False)
    if proc.returncode != 0:
        return {
            "ok": False,
            "approved": True,
            "error": (proc.stderr or proc.stdout).strip()[:400],
        }
    out = proc.stdout.strip()
    match = re.search(r"(cti_[A-Za-z0-9_-]+)", out)
    code = match.group(1) if match else out.splitlines()[-1].strip()
    return {
        "ok": True,
        "approved": True,
        "invite_code": code,
        "note": clean_note,
    }


def run_save_email_draft(args: dict[str, Any], drafts_dir: Path) -> dict[str, Any]:
    stem = safe_slug(str(args.get("filename", "invite")), "invite")
    subject = str(args.get("subject", "")).strip()
    recipient = str(args.get("recipient", "")).strip()
    body = str(args.get("body", "")).strip()
    if not subject or not body:
        return {"ok": False, "error": "subject and body are required"}

    preview = f"To: {recipient or '(unspecified)'}\nSubject: {subject}\n\n{body[:600]}"
    if len(body) > 600:
        preview += "\n... (truncated preview)"
    out_path = drafts_dir / f"{stem}.txt"
    if not ask_approval(f"Save email draft to {out_path}?\n\n{preview}"):
        return {"ok": False, "approved": False, "message": "Operator declined saving draft file."}

    drafts_dir.mkdir(parents=True, exist_ok=True)
    content = f"To: {recipient}\nSubject: {subject}\n\n{body}\n"
    out_path.write_text(content, encoding="utf-8")
    return {"ok": True, "approved": True, "path": str(out_path)}


def chat_completion(
    api_base: str,
    api_key: str,
    model: str,
    messages: list[dict[str, Any]],
    tools: list[dict[str, Any]],
    reasoning: str,
    max_tokens: int,
    timeout: int,
) -> dict[str, Any]:
    payload: dict[str, Any] = {
        "model": model,
        "messages": messages,
        "max_tokens": max_tokens,
        "temperature": 0.4,
    }
    if tools:
        payload["tools"] = tools
        payload["tool_choice"] = "auto"
    if reasoning and reasoning != "off":
        payload["reasoning_effort"] = reasoning
    elif reasoning == "off":
        payload["think"] = False

    headers: dict[str, str] = {}
    if api_key:
        headers["Authorization"] = f"Bearer {api_key}"
    return http_json(api_base.rstrip("/") + "/chat/completions", payload, headers=headers, timeout=timeout)


def run_agent_turn(
    mcp: GatewayMCPClient,
    args: argparse.Namespace,
    system_prompt: str,
    user_prompt: str,
    allow_local_tools: bool,
    repo_root: Path,
) -> str:
    tools = mcp.openai_tools()
    if allow_local_tools:
        tools = tools + LOCAL_STEWARD_TOOLS
    mcp_names = {t["name"] for t in mcp.tools}

    messages: list[dict[str, Any]] = [
        {"role": "system", "content": system_prompt},
        {"role": "user", "content": user_prompt},
    ]

    for step in range(1, args.max_steps + 1):
        resp = chat_completion(
            api_base=args.api_base,
            api_key=args.api_key,
            model=args.model,
            messages=messages,
            tools=tools,
            reasoning=args.reasoning,
            max_tokens=args.max_tokens,
            timeout=args.timeout,
        )
        choices = resp.get("choices") or []
        if not choices:
            raise RuntimeError(f"model returned no choices: {resp}")
        msg = choices[0].get("message") or {}

        thinking = msg.get("reasoning_content") or msg.get("reasoning") or ""
        if thinking and args.show_thinking:
            print(f"\n[thinking step {step}]\n{thinking.strip()}\n[/thinking]", file=sys.stderr)

        tool_calls = msg.get("tool_calls") or []
        messages.append(msg)
        if not tool_calls:
            return (msg.get("content") or "").strip()

        for tc in tool_calls:
            fn = tc.get("function") or {}
            name = fn.get("name", "")
            raw_arg = fn.get("arguments", "{}")
            try:
                parsed_arg = json.loads(raw_arg) if isinstance(raw_arg, str) else (raw_arg or {})
            except json.JSONDecodeError:
                parsed_arg = {}

            print(f"[tool step {step}] {name}({json.dumps(parsed_arg)})", file=sys.stderr)

            if name in mcp_names:
                result_text = mcp.call_tool(name, parsed_arg)
            elif allow_local_tools and name == "issue_invite_code":
                result_text = json.dumps(
                    run_issue_invite(
                        note=str(parsed_arg.get("note", "")),
                        repo_root=repo_root,
                        local_db=args.local_db,
                        dry_run=args.dry_run,
                    ),
                    indent=2,
                )
            elif allow_local_tools and name == "save_email_draft":
                result_text = json.dumps(
                    run_save_email_draft(parsed_arg, Path(args.drafts_dir)),
                    indent=2,
                )
            else:
                result_text = json.dumps({"error": f"unknown or disallowed tool: {name}"})

            messages.append(
                {
                    "role": "tool",
                    "tool_call_id": tc.get("id", f"call_{step}"),
                    "name": name,
                    "content": result_text,
                }
            )

    return "Reached max tool steps without a final reply."


def maybe_notify_macos(title: str, body: str) -> None:
    if sys.platform != "darwin":
        return
    clean_title = title.replace('"', "'")[:64]
    clean_body = " ".join(body.split()).replace('"', "'")[:180]
    subprocess.run(
        [
            "osascript",
            "-e",
            f'display notification "{clean_body}" with title "{clean_title}"',
        ],
        check=False,
        capture_output=True,
    )


def watch_loop(mcp: GatewayMCPClient, args: argparse.Namespace, repo_root: Path) -> int:
    system_prompt = (
        "You are the CommunityTokens.org local network steward running continuously on Sev's MacBook. "
        "Use the read-only Gateway MCP tools (ct_network_stats, ct_list_boxes, ct_recent_ledger) to inspect "
        "the live community compute network. Compare with the previous summary if provided. "
        "Start your reply with either 'STATUS: OK' (if nothing needs attention) or 'STATUS: ALERT' "
        "(if a box went offline, there are repeated 5xx errors in the ledger, or a major milestone happened). "
        "Keep the report concise, factual, and grounded strictly in tool output."
    )
    previous_report = ""
    log_path = Path(args.log_file) if args.log_file else None
    print(
        f"Starting continuous steward watch against {args.server}/mcp "
        f"using {args.model} at {args.api_base} (every {args.interval}s)",
        file=sys.stderr,
    )
    while True:
        stamp = datetime.datetime.now().strftime("%Y-%m-%d %H:%M:%S")
        prompt = (
            f"Current local time: {stamp}.\n"
            "Check live network stats, online/offline boxes, and recent ledger errors via MCP tools. "
            "Summarize network health in 3-5 short bullet points."
        )
        if previous_report:
            prompt += f"\n\nPrevious cycle report (highlight what changed):\n{previous_report}"
        try:
            report = run_agent_turn(
                mcp=mcp,
                args=args,
                system_prompt=system_prompt,
                user_prompt=prompt,
                allow_local_tools=False,
                repo_root=repo_root,
            )
            previous_report = report
            line = f"\n--- [{stamp}] ---\n{report}\n"
            print(line, flush=True)
            if log_path:
                log_path.parent.mkdir(parents=True, exist_ok=True)
                with log_path.open("a", encoding="utf-8") as f:
                    f.write(line)
            if args.notify and report.upper().startswith("STATUS: ALERT"):
                maybe_notify_macos("CommunityTokens Watchdog", report)
        except Exception as exc:
            print(f"[{stamp}] watch error: {exc}", file=sys.stderr, flush=True)

        if args.once:
            return 0
        time.sleep(max(15, args.interval))


def discover_chat_box(
    mcp: GatewayMCPClient,
    want_box: str,
    want_model: str,
) -> tuple[str, str, str]:
    raw = mcp.call_tool(
        "ct_list_boxes",
        {"status": "online", "capability": "chat", "allow_tools_only": True},
    )
    data = json.loads(raw)
    boxes = data.get("boxes") or []
    if want_box:
        boxes = [b for b in boxes if b.get("name") == want_box]
    for box in boxes:
        models = [m.get("name", "") for m in box.get("models") or [] if m.get("name")]
        if not models:
            continue
        if want_model and want_model in models:
            chosen = want_model
        else:
            qwen = [m for m in models if "qwen4" in m.lower() or "a3b" in m.lower()]
            chosen = qwen[0] if qwen else models[0]
        api_base = (box.get("api_base") or "").rstrip("/")
        if api_base:
            return box["name"], api_base, chosen
    raise RuntimeError(
        "No online chat box with --allow-tools found via Gateway MCP "
        f"(box={want_box or 'any'}). Start a producer with `ct-agent run --allow-tools`, "
        "or pass --api-base http://127.0.0.1:11434/v1 to call local Ollama directly."
    )


def main() -> int:
    parser = argparse.ArgumentParser(
        description="API-user reasoning + Gateway MCP steward assistant for CommunityTokens.org."
    )
    parser.add_argument(
        "--server",
        default=os.environ.get("CT_SERVER", "https://communitytokens.org"),
        help="Gateway base URL hosting POST /mcp (default: https://communitytokens.org).",
    )
    parser.add_argument(
        "--box",
        default=os.environ.get("CT_BOX", ""),
        help="Optional specific --allow-tools chat box name discovered via Gateway MCP.",
    )
    parser.add_argument(
        "--api-base",
        default=os.environ.get("CT_API_BASE", ""),
        help="Optional explicit /v1 endpoint (if omitted, auto-discovers an online --allow-tools box via MCP).",
    )
    parser.add_argument(
        "--api-key",
        default=os.environ.get("CT_API_KEY", ""),
        help="Community Tokens API key (ctk_...) for calling <box>.communitytokens.org/v1.",
    )
    parser.add_argument(
        "--model",
        default=os.environ.get("CT_MODEL", ""),
        help="Optional model name (default: qwen4/a3b model advertised by the chosen box).",
    )
    parser.add_argument(
        "--reasoning",
        choices=["off", "low", "medium", "high"],
        default="medium",
        help="Reasoning effort sent to the model (default: medium).",
    )
    parser.add_argument(
        "--max-tokens",
        type=int,
        default=4096,
        help="max_tokens per completion turn (default: 4096).",
    )
    parser.add_argument("--max-steps", type=int, default=8, help="Max tool-call rounds per turn.")
    parser.add_argument("--timeout", type=int, default=300, help="HTTP timeout in seconds.")
    parser.add_argument("--show-thinking", action="store_true", help="Print model reasoning traces to stderr.")

    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument(
        "--invite",
        help="Draft a personalized producer invite email and optionally issue an invite code with your approval.",
    )
    mode.add_argument("--ask", help="Ask one question answered using live Gateway MCP tools.")
    mode.add_argument("--watch", action="store_true", help="Run continuously as a read-only network watchdog.")

    parser.add_argument("--interval", type=int, default=300, help="Seconds between --watch cycles (default: 300).")
    parser.add_argument("--once", action="store_true", help="Run only one --watch cycle and exit.")
    parser.add_argument("--notify", action="store_true", help="Send macOS desktop notifications on --watch alerts.")
    parser.add_argument("--log-file", default="", help="Optional file to append --watch reports to.")
    parser.add_argument("--drafts-dir", default="drafts", help="Directory for saved email drafts (default: ./drafts).")
    parser.add_argument(
        "--local-db",
        default="",
        help="Optional local ct-gateway SQLite path to test invite generation locally instead of deploy/admin.sh.",
    )
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="Simulate issue_invite_code with an example code after approval without running admin.sh.",
    )

    args = parser.parse_args()
    repo_root = Path(__file__).resolve().parent.parent

    mcp = GatewayMCPClient(args.server)
    info = mcp.initialize()
    tools = mcp.list_tools()
    srv = info.get("serverInfo", {})
    print(
        f"Connected to MCP {srv.get('name', 'gateway')} v{srv.get('version', '?')} "
        f"at {mcp.endpoint} ({len(tools)} tools)",
        file=sys.stderr,
    )

    if not args.api_base:
        box_name, api_base, model_name = discover_chat_box(mcp, args.box, args.model)
        args.api_base = api_base
        args.model = args.model or model_name
        if not args.api_key:
            print(
                f"Selected community box {box_name} ({api_base}) — set CT_API_KEY=ctk_... to authenticate as an API user.",
                file=sys.stderr,
            )
            return 2
        print(f"Using Community Tokens API box: {box_name} ({args.model}) at {args.api_base}", file=sys.stderr)
    elif not args.model:
        args.model = "qwen4:35b-a3b"

    if args.watch:
        return watch_loop(mcp, args, repo_root)

    if args.ask:
        answer = run_agent_turn(
            mcp=mcp,
            args=args,
            system_prompt=(
                "You are a helpful CommunityTokens.org assistant with live read-only Gateway MCP tools. "
                "Always call the relevant MCP tools before answering and cite exact numbers from tool output."
            ),
            user_prompt=args.ask,
            allow_local_tools=False,
            repo_root=repo_root,
        )
        print("\n" + answer)
        return 0

    invite_system = (
        "You are Sev's local steward assistant for CommunityTokens.org (Economy of Wisdom Foundation). "
        "Workflow:\n"
        "1. First call ct_network_stats and ct_list_boxes via MCP to see what boxes, models, and capabilities "
        "(chat, images, speech, transcriptions) are currently online.\n"
        "2. Call issue_invite_code with a short descriptive note for the invitee (the operator will be prompted "
        "to approve or decline in their terminal).\n"
        "3. Draft a warm, concise, plain-English onboarding email tailored to the invitee and current network "
        "needs. Include the real invite code if approved (or a clear placeholder if declined) and explain that "
        "they enroll at https://communitytokens.org/#share-your-computer with zero inbound ports.\n"
        "4. Call save_email_draft so the operator can review and send the email, then present the final draft."
    )
    invite_prompt = f"Prepare an onboarding invite email for:\n{args.invite}"
    answer = run_agent_turn(
        mcp=mcp,
        args=args,
        system_prompt=invite_system,
        user_prompt=invite_prompt,
        allow_local_tools=True,
        repo_root=repo_root,
    )
    print("\n" + answer)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
