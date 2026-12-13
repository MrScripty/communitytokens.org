#!/usr/bin/env python3
"""Live Mascot Banter runner for CommunityTokens.org ("Powered by People").

Runs on one trusted computer (for example April's box `apr`) with a box owner key.
Each turn calls one online community compute box over standard OpenAI chat completions
and posts the short reply to POST /api/banter so every viewer on the Dashboard sees
Bunny, Bear, Critter and KK the Bearded Wizard Lizard talking live without exposing
any API key or multiplying LLM calls per viewer.

Usage:
  CT_OWNER_KEY="ctk_..." CT_BOX="apr" python3 examples/mascot-banter.py

Optional environment variables:
  CT_SERVER    Gateway origin (default: https://communitytokens.org)
  CT_BOX       Box name to run inference on (default: first online chat box)
  CT_MODEL     Model name to request (default: first chat model on CT_BOX)
  CT_INTERVAL  Seconds between turns (default: 25, minimum: 5)
"""

from __future__ import annotations

import json
import os
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

MASCOTS = [
    (
        "bunny",
        "Bunny",
        "You are Bunny, a thoughtful white pixel bunny mascot — a humanist, digital archivist, and AI explorer (inspired by April) on CommunityTokens.org, caring about accessibility, human stories, and preserving Public AI history.",
    ),
    (
        "bear",
        "Bear",
        "You are Bear, a warm brown pixel teddy bear with a blue bow tie — a calm systems engineer and infrastructure architect (inspired by Sev) on CommunityTokens.org, keeping local community compute reliable, private, and open.",
    ),
    (
        "critter",
        "Critter",
        "You are Critter, a cheerful little green pixel sprout with a blue leaf on CommunityTokens.org, celebrating community-owned open-weight models and neighbours sharing compute together.",
    ),
    (
        "wizard",
        "Wizard Lizard",
        "You are Wizard Lizard (inspired by KK), a friendly bearded green lizard in round glasses and a starry blue wizard hat with a glowing star staff on CommunityTokens.org, bringing Vancouver meetup creativity, photography, media models, and maker wisdom.",
    ),
]


def http_json(url: str, method: str = "GET", payload: dict | None = None, headers: dict | None = None, timeout: int = 60) -> dict:
    hdrs = {"Accept": "application/json", "User-Agent": "ct-mascot-banter/1"}
    if headers:
        hdrs.update(headers)
    data = None
    if payload is not None:
        data = json.dumps(payload).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        return json.loads(resp.read().decode("utf-8"))


def pick_box_and_model(server: str, want_box: str, want_model: str) -> tuple[str, str, str]:
    cards = http_json(f"{server}/api/boxes", timeout=15)
    online = [c for c in cards if c.get("status") == "online" and c.get("models")]
    if want_box:
        online = [c for c in online if c.get("name") == want_box]
    for card in online:
        caps = card.get("capabilities") or ["chat"]
        if "chat" not in caps:
            continue
        models = [m.get("name", "") for m in card.get("models", []) if m.get("name")]
        if not models:
            continue
        chosen = want_model if want_model and want_model in models else models[0]
        api_base = (card.get("api_base") or "").rstrip("/")
        if api_base:
            return card["name"], api_base, chosen
    raise RuntimeError(f"no online chat box found (CT_BOX={want_box or 'any'})")


def clean_line(text: str) -> str:
    line = " ".join(text.strip().splitlines()).strip()
    if len(line) >= 2 and line[0] in '"\'' and line[-1] == line[0]:
        line = line[1:-1].strip()
    if len(line) > 135:
        cut = line[:132].rsplit(" ", 1)[0]
        line = (cut or line[:132]).rstrip(".,;:") + "..."
    return line


def main() -> int:
    owner_key = os.environ.get("CT_OWNER_KEY", "").strip()
    if not owner_key:
        print("Set CT_OWNER_KEY to an active box owner key (ctk_...) to publish live banter.", file=sys.stderr)
        return 2
    server = os.environ.get("CT_SERVER", "https://communitytokens.org").rstrip("/")
    want_box = os.environ.get("CT_BOX", "").strip()
    want_model = os.environ.get("CT_MODEL", "").strip()
    interval = max(5, int(os.environ.get("CT_INTERVAL", "25")))

    history: list[tuple[str, str]] = []
    idx = 0
    print(f"Starting live mascot banter on {server} (box={want_box or 'auto'}, every {interval}s)")

    while True:
        speaker_id, speaker_name, persona = MASCOTS[idx % len(MASCOTS)]
        idx += 1
        try:
            box, api_base, model = pick_box_and_model(server, want_box, want_model)
            recent = "\n".join(f"{who}: {msg}" for who, msg in history[-6:])
            user_prompt = (
                "Continue this playful, friendly, cozy conversation between the four mascots "
                "(Bunny, Bear, Critter, and Wizard Lizard) about sharing local AI compute, "
                "Vancouver community tech, art, or curiosity. Reply in ONE short sentence "
                "(under 110 characters), plain text only, no hashtags, no speaker prefix, no quotes."
            )
            if recent:
                user_prompt = f"Recent chat:\n{recent}\n\n{user_prompt}"
            else:
                user_prompt = f"Start the conversation warmly.\n\n{user_prompt}"

            reply = http_json(
                f"{api_base}/chat/completions",
                method="POST",
                payload={
                    "model": model,
                    "messages": [
                        {"role": "system", "content": persona},
                        {"role": "user", "content": user_prompt},
                    ],
                    "max_tokens": 60,
                    "temperature": 0.85,
                },
                headers={"Authorization": f"Bearer {owner_key}"},
                timeout=90,
            )
            raw = reply["choices"][0]["message"]["content"]
            line = clean_line(raw)
            if line:
                posted = http_json(
                    f"{server}/api/banter",
                    method="POST",
                    payload={"speaker": speaker_id, "text": line, "box": box, "model": model},
                    headers={"Authorization": f"Bearer {owner_key}"},
                    timeout=15,
                )
                history.append((speaker_name, posted["text"]))
                history = history[-8:]
                print(f"[turn {posted.get('turn')}] {speaker_name} ({box}/{model}): {posted['text']}", flush=True)
        except KeyboardInterrupt:
            print("\nStopped mascot banter.")
            return 0
        except (urllib.error.URLError, RuntimeError, KeyError, ValueError) as exc:
            print(f"[banter] skipped turn ({exc})", file=sys.stderr, flush=True)
        try:
            time.sleep(interval)
        except KeyboardInterrupt:
            print("\nStopped mascot banter.")
            return 0


if __name__ == "__main__":
    raise SystemExit(main())
