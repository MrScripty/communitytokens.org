"""Calls a box through the OpenAI Python SDK, non-streamed, and checks the usage report.

Usage: CT_KEY=<consumer key> python3 openai_check.py BASE_URL MODEL

The key comes from the environment, so it is in no process's arguments. Prints one JSON line:
the answer, the model the box named, the token counts and the time the call took. Exits 1 when
the answer is empty or the usage report lacks a count.
"""

import json
import os
import sys
import time

from openai import OpenAI


def main() -> int:
    if len(sys.argv) != 3 or not os.environ.get("CT_KEY"):
        print("usage: CT_KEY=<key> python3 openai_check.py BASE_URL MODEL", file=sys.stderr)
        return 2
    base_url, model = sys.argv[1], sys.argv[2]
    client = OpenAI(base_url=base_url, api_key=os.environ["CT_KEY"], timeout=120, max_retries=0)
    start = time.monotonic()
    resp = client.chat.completions.create(
        model=model,
        messages=[{"role": "user", "content": "In one short sentence, what is a community centre?"}],
        max_tokens=64,
    )
    took_ms = int((time.monotonic() - start) * 1000)
    content = (resp.choices[0].message.content or "").strip() if resp.choices else ""
    usage = resp.usage
    out = {
        "model": resp.model,
        "content": content,
        "prompt_tokens": usage.prompt_tokens if usage else None,
        "completion_tokens": usage.completion_tokens if usage else None,
        "total_tokens": usage.total_tokens if usage else None,
        "took_ms": took_ms,
    }
    print(json.dumps(out))
    if not content:
        print("openai_check: the answer is empty", file=sys.stderr)
        return 1
    if not usage or not usage.prompt_tokens or not usage.completion_tokens:
        print("openai_check: the usage report lacks prompt or completion tokens", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
