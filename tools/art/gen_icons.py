#!/usr/bin/env python3
"""Draw the icon library's sources with the image model named in prompts.json.

Usage: gen_icons.py OUT_DIR [ID ...]

Each icon in prompts.json that has a subject is drawn once, textless, on white, at the size and
quality the file names, into OUT_DIR/<id>.png; an existing file is kept, so delete it to draw the
icon again. The prompt sent is the icon's subject, a space, then the shared style, and its SHA-256
is what icons.json records. OUT_DIR gets a SHA256SUMS of what it holds.

The OpenAI key is read inside this process from the Economy of Wisdom repo's .env. It is never
printed, written or passed on a command line, and error bodies are scrubbed of anything shaped
like a key before they are shown.
"""
import base64
import concurrent.futures as cf
import hashlib
import json
import pathlib
import re
import ssl
import sys
import urllib.request

HERE = pathlib.Path(__file__).resolve().parent
ENV = pathlib.Path("/Users/elevelate/development/EconomyOfWisdom.org/.env")
CTX = ssl.create_default_context(cafile="/etc/ssl/cert.pem")
KEYLIKE = re.compile(r"sk-[A-Za-z0-9_*.-]+")


def prompt(spec, icon):
    """The prompt sent for an icon: its subject, a space, then the shared style."""
    return icon["subject"] + " " + spec["style"]


def prompt_sha256(spec, icon):
    return hashlib.sha256(prompt(spec, icon).encode("utf-8")).hexdigest()


def load_spec():
    return json.loads((HERE / "prompts.json").read_text(encoding="utf-8"))


def read_key():
    m = re.search(r"^OPENAI_API_KEY=(\S+)", ENV.read_text(), re.M)
    if not m:
        sys.exit(f"no OPENAI_API_KEY line in {ENV}")
    return m.group(1).strip().strip('"').strip("'")


def main():
    if len(sys.argv) < 2:
        sys.exit(__doc__)
    out = pathlib.Path(sys.argv[1])
    out.mkdir(parents=True, exist_ok=True)
    spec = load_spec()
    wanted = set(sys.argv[2:])
    jobs = [ic for ic in spec["icons"] if ic.get("subject") and (not wanted or ic["id"] in wanted)]
    unknown = wanted - {ic["id"] for ic in jobs}
    if unknown:
        sys.exit(f"no drawn icon named {sorted(unknown)} in prompts.json")
    key = read_key()

    def draw(icon):
        dst = out / (icon["id"] + ".png")
        if dst.exists():
            return f"SKIP {dst.name} (exists)"
        payload = {"model": spec["model"], "prompt": prompt(spec, icon), "size": spec["size"],
                   "quality": spec["quality"], "n": 1}
        req = urllib.request.Request("https://api.openai.com/v1/images/generations",
                                     data=json.dumps(payload).encode(),
                                     headers={"Authorization": "Bearer " + key, "Content-Type": "application/json"})
        try:
            with urllib.request.urlopen(req, timeout=600, context=CTX) as r:
                body = json.load(r)
        except Exception as e:  # report the failure without the key
            detail = getattr(e, "read", lambda: b"")().decode(errors="replace")[:300]
            return "FAIL " + KEYLIKE.sub("[key]", f"{dst.name}: {e} {detail}").replace(key, "[key]")
        dst.write_bytes(base64.b64decode(body["data"][0]["b64_json"]))
        return f"OK {dst.name} prompt_sha256={prompt_sha256(spec, icon)}"

    with cf.ThreadPoolExecutor(max_workers=6) as ex:
        for line in ex.map(draw, jobs):
            print(line, flush=True)
    sums = [f"{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.name}" for p in sorted(out.glob("*.png"))]
    (out / "SHA256SUMS").write_text("\n".join(sums) + "\n")


if __name__ == "__main__":
    main()
