#!/usr/bin/env python3
"""civic-brief.py: a Vancouver City Council brief from the City's open data, on CommunityTokens.org.

Rebuilds the CivicBrief showcase (issue #235) with every vote kept. The ledger comes from the
City of Vancouver's council voting records and is computed in code: rows group into votes by
(meeting_id, vote_number) and votes into agenda items by (meeting_id, agenda_description). An item
with one vote shows that vote's decision and tally. An item with several votes shows every roll
call and the outcome "Several votes: check the minutes", because the data does not mark which
vote is the main motion. Where the City files one motion under two headings of a meeting that
differ only in spelling or capitals, both items read the same way and link each other. Every
outcome and tally comes from the data, counted in code.

The AI stages run through the community pool's OpenAI-compatible gateway:
  A1  a plain-English summary and A4 a category per item, in one call;
  A2  a guard in code that holds a summary giving an item with no single outcome an outcome, a
      paraphrase of one or a tally, or contradicting a one-vote item's decision or tally, and
      holds a year-in-review script whose sentence gives such an item an outcome;
  A3  a check of each summary against the computed facts on a second box where the pool has one,
      else on the same box, which the page says;
  A5  translations (--languages) of the card summaries and the year-in-review script, where a
      held summary stays held in every language;
  A6  transcription of council audio (--audio) in chunks, segment digests, one synthesis, and
      spoken briefs (--speech);
  A7  credits per serving box from X-CT-Box and the response's "communitytokens" object, with
      measured timings per stage and the parallel speedup computed from them.
A work-stealing queue spreads the calls across the boxes. A call that meets a 429, a 5xx, a
network error or an answer cut short is retried; summaries that still fail are asked for once
more after --retry-wait seconds, the gateway's rate window. --no-ai builds the ledger alone.

Outputs in --out: civic-brief.html (self-contained, no script), civic-brief.json (every item with
every vote ID and each member's position, and any spoken brief's file name) and
showcase_payload.json. --publish sends the page to POST /api/showcase, and refuses when more than
one summary in twenty failed unless --publish-partial is given. Python 3.9 or later, standard
library only; ffmpeg, when present, cuts audio into chunks.

Usage:
  python3 examples/civic-brief.py --city-json city.json --out ./civic-brief --no-ai
  CT_KEY="ctk_your_key" python3 examples/civic-brief.py --from 2026-01-01 --to 2026-12-15 \\
    --out ./civic-brief --model qwen3.5:4b --workers 6 --languages es,zh-Hant,pa,tl,fa --publish

Data: Contains information licensed under the Open Government Licence - Vancouver.
macOS python.org tip: set SSL_CERT_FILE=/etc/ssl/cert.pem if the system certificates are unlinked.
"""

from __future__ import annotations

import argparse
import collections
from datetime import datetime, timezone
import html as html_lib
import http.client
import json
import os
from pathlib import Path
import queue
import re
import shutil
import ssl
import subprocess
import sys
import tempfile
import threading
import time
from typing import Any, Callable
import urllib.error
import urllib.parse
import urllib.request
import uuid
import wave

try:
    from zoneinfo import ZoneInfo

    LOCAL_TZ: Any = ZoneInfo("America/Vancouver")
    TZ_LABEL = "Vancouver time"
except Exception:  # an install without time zone data shows UTC and says so
    LOCAL_TZ = timezone.utc
    TZ_LABEL = "UTC"

DEFAULT_BASE_URL = "https://gateway.communitytokens.org/v1"
DEFAULT_SHOWCASE_URL = "https://communitytokens.org/api/showcase"
PORTAL = "https://opendata.vancouver.ca"
DATASET = "council-voting-records"
DATASET_URL = f"{PORTAL}/explore/dataset/{DATASET}/"
EXPORT_URL = f"{PORTAL}/api/explore/v2.1/catalog/datasets/{DATASET}/exports/json"
LICENCE_NAME = "Open Government Licence - Vancouver"
LICENCE_URL = f"{PORTAL}/pages/licence/"
ATTRIBUTION = "Contains information licensed under the Open Government Licence - Vancouver."
# The fields of the query in issue #235, then the two it left out: the member and the meeting type.
FIELDS = ["vote_date", "meeting_id", "vote_number", "agenda_description", "vote_start_date_time", "vote", "decision", "vote_detail_id"]
EXTRA_FIELDS = ["council_member", "meeting_type"]
SEVERAL = "Several votes: check the minutes"
VOTE_ORDER = ["In Favour", "In Opposition", "Absent", "Abstain"]
CATEGORIES = [
    "Housing & Zoning",
    "Budget & Grants",
    "Transit & Streets",
    "Climate & Parks",
    "Governance & Ethics",
    "Community & Culture",
    "Safety & Emergency",
    "Procedural & Admin",
    "Other",
]
LANGUAGE_NAMES = {
    "es": "Español (Spanish)",
    "zh-Hant": "繁體中文 (Traditional Chinese)",
    "zh-Hans": "简体中文 (Simplified Chinese)",
    "pa": "ਪੰਜਾਬੀ (Punjabi)",
    "tl": "Tagalog",
    "fa": "فارسی (Farsi)",
    "fr": "Français (French)",
    "ko": "한국어 (Korean)",
    "vi": "Tiếng Việt (Vietnamese)",
    "hi": "हिन्दी (Hindi)",
    "ar": "العربية (Arabic)",
    "ja": "日本語 (Japanese)",
}
RTL_LANGUAGES = {"fa", "ar", "he", "ur"}
MAX_SHOWCASE_HTML = 3_900_000  # under the showcase's 4 MiB cap
MAX_AUDIO_BYTES = 10 << 20  # the gateway's limit on one transcription upload
MAX_FAILED_SHARE = 0.05  # --publish refuses a build where more summaries than this share failed
STAGES = [
    ("summary", "Item summaries and categories"),
    ("check", "Checks against the computed facts"),
    ("script", "Year-in-review script"),
    ("transcribe", "Audio transcription"),
    ("digest", "Audio segment digests"),
    ("synth", "Audio synthesis"),
    ("translate", "Translations"),
    ("speech", "Spoken briefs"),
]

# Outcome words and their forms, nouns included. A summary of an item with no single outcome may
# use none of them; a one-vote summary may not use the side opposite its decision.
PASS_FORMS = (
    "pass passes passed passing passage approve approves approved approving approval approvals "
    "adopt adopts adopted adopting adoption carry carries carried carrying "
    "endorse endorses endorsed endorsing endorsement"
).split()
FAIL_FORMS = (
    "defeat defeats defeated defeating reject rejects rejected rejecting rejection rejections "
    "lose loses lost losing fail fails failed failing failure"
).split()
# "voted down", "voted it down" and "turned the rezoning down", with up to three words between;
# "voted to tear down" is no outcome.
OUTCOME_RE = re.compile(
    r"\b(?:(?P<word>" + "|".join(PASS_FORMS + FAIL_FORMS) + r")"
    r"|(?P<phrase>(?:vot(?:e|es|ed|ing)|turn(?:s|ed|ing)?)\s+(?!to\b)(?:[\w'-]+\s+){0,3}?down))\b",
    re.I,
)
# Paraphrases that state an outcome or say which vote decided an item. An item with no single
# outcome may use none of them either: a held line is the safe result there.
SEVERAL_EXTRA_RE = re.compile(
    r"\b(?:fell|falls? short|vot(?:e|es|ed|ing) (?:against|for|in favou?r)|succeed(?:s|ed)?|refus(?:e|es|ed|al)"
    r"|refer(?:red|ral)|refers? (?:\w+ )?back|sen(?:d|ds|t) (?:\w+ ){0,2}?back|went ahead|go(?:es)? ahead|agree(?:s|d)?)\b",
    re.I,
)
# Phrases with "carry" that state no outcome: "carry out", "carrying on" a legacy, "carrying
# capacity", and "carried over" or "carried forward" from, to or into another meeting.
CARRY_PHRASE_RE = re.compile(
    r"\bcarr(?:y|ies|ied|ying) out\b|\bcarry(?:ing)? on\b|\bcarrying capacity\b"
    r"|\bcarr(?:y|ies|ied|ying) (?:over|forward)\b(?=\s+(?:from|to|into|until)\b)",
    re.I,
)
# A negation directly before the outcome word, or one word before it ("not been approved").
NEGATION_RE = re.compile(r"(?:\b(?:not|never|no|without|failed to|fails to)|n't)\s+(?:\w+\s+)?$", re.I)
NOT_ONLY_RE = re.compile(r"\bnot only\s+(?:\w+\s+)?$", re.I)
# A tally such as 7-2 or 7 to 2; a date such as 2026-12-02 or a range such as 1-30 is none.
TALLY_RE = re.compile(r"(?<![\w.,:/-])(\d{1,2})\s*(?:-|to)\s*(\d{1,2})(?![\w.,:/-]*\d)")
NUMBER_WORDS = "zero one two three four five six seven eight nine ten eleven twelve".split()
SPELLED_TALLY_RE = re.compile(r"\b(?:" + "|".join(NUMBER_WORDS) + r")\s*(?:-|to)\s*(?:" + "|".join(NUMBER_WORDS) + r")\b", re.I)
# A number pair these words follow is an address or a span of time, and one "aged" comes before is an age.
RANGE_AFTER = set(
    "street st avenue ave road rd drive dr boulevard blvd way place lane crescent court highway hwy mall square "
    "north south east west year years month months week weeks day days hour hours storey storeys percent".split()
)
RANGE_BEFORE = {"aged", "ages", "age"}
# Words that do not name an agenda item in a script sentence: council words and short words.
SCRIPT_STOP = set(
    "motion motions amendment amendments report item items council councillor city vancouver street avenue rezoning "
    "rezonings plan program policy final approved clause clauses with from that this into about their other under "
    "over after before".split()
)


def make_ssl_context() -> ssl.SSLContext:
    """Build an SSL context that also works on macOS python.org installs lacking linked certificates."""
    env_ca = os.environ.get("SSL_CERT_FILE", "").strip()
    if env_ca and os.path.exists(env_ca):
        return ssl.create_default_context(cafile=env_ca)
    ctx = ssl.create_default_context()
    if ctx.cert_store_stats().get("x509_ca", 0) == 0 and os.path.exists("/etc/ssl/cert.pem"):
        ctx.load_verify_locations(cafile="/etc/ssl/cert.pem")
    return ctx


SSL_CTX = make_ssl_context()


def log(msg: str) -> None:
    print(msg, flush=True)


def warn(msg: str) -> None:
    print(msg, file=sys.stderr, flush=True)


# ---------------------------------------------------------------------------------------------
# The ledger: computed from the City's rows, with no model.
# ---------------------------------------------------------------------------------------------


def _cp1252_bytes(chunk: str) -> bytes | None:
    """Map each character back to the one byte it was decoded from as Windows-1252, or None."""
    out = bytearray()
    for ch in chunk:
        o = ord(ch)
        if 0x80 <= o <= 0xFF:
            out.append(o)  # Latin-1 range and the C1 controls Windows-1252 leaves undefined
            continue
        try:
            b = ch.encode("cp1252")
        except UnicodeEncodeError:
            return None
        if len(b) != 1 or b[0] < 0x80:
            return None
        out.extend(b)
    return bytes(out)


def _utf8_length(ch: str) -> int:
    o = ord(ch)
    if 0xC2 <= o <= 0xDF:
        return 2
    if 0xE0 <= o <= 0xEF:
        return 3
    if 0xF0 <= o <= 0xF4:
        return 4
    return 0


def fix_mojibake(s: str) -> str:
    """Undo UTF-8 text decoded as Windows-1252, such as "Fortesâ€™" for "Fortes’"."""
    out: list[str] = []
    i = 0
    while i < len(s):
        n = _utf8_length(s[i])
        if n and i + n <= len(s):
            raw = _cp1252_bytes(s[i : i + n])
            if raw is not None:
                try:
                    out.append(raw.decode("utf-8"))
                    i += n
                    continue
                except UnicodeDecodeError:
                    pass
        out.append(s[i])
        i += 1
    return "".join(out)


def clean_text(s: str) -> str:
    """Text for display: mojibake undone, straight quotes and hyphens, a literal \\t as a space."""
    s = fix_mojibake(str(s or ""))
    s = s.replace("\\t", " ").replace("\t", " ").replace("\u00a0", " ")
    s = s.replace("\u2018", "'").replace("\u2019", "'").replace("\u201c", '"').replace("\u201d", '"')
    s = re.sub("[\u2010-\u2015]", "-", s)
    return re.sub(r"\s+", " ", s).strip()


def tally_of(counts: dict[str, int]) -> str:
    return f"{counts.get('In Favour', 0)}-{counts.get('In Opposition', 0)}"


def ordered_counts(counts: collections.Counter) -> dict[str, int]:
    out = {k: counts.get(k, 0) for k in VOTE_ORDER}
    for k in sorted(counts):
        if k not in out:
            out[k] = counts[k]
    return out


def local_parts(iso: str) -> tuple[str, str]:
    """The date and HH:MM of an ISO time in Vancouver time, or the raw text when it does not parse."""
    if not iso:
        return "", ""
    try:
        when = datetime.fromisoformat(iso.replace("Z", "+00:00"))
    except ValueError:
        return iso, ""
    if when.tzinfo is None:
        when = when.replace(tzinfo=timezone.utc)
    when = when.astimezone(LOCAL_TZ)
    return when.strftime("%Y-%m-%d"), when.strftime("%H:%M")


def records_url(meeting_id: int) -> str:
    """The meeting's rows on the open data portal, as a table."""
    return f"{DATASET_URL}table/?" + urllib.parse.urlencode({"q": f"meeting_id={meeting_id}"})


def build_ledger(rows: list[dict[str, Any]], minutes_map: dict[str, str]) -> dict[str, Any]:
    """Group rows into votes and votes into items, and count the headline figures."""
    votes: dict[tuple[int, int], dict[str, Any]] = {}
    notes: list[str] = []
    members_present = any(r.get("council_member") for r in rows)
    for r in rows:
        try:
            key = (int(r["meeting_id"]), int(r["vote_number"]))
        except (KeyError, TypeError, ValueError):
            notes.append(f"skipped a row without a numeric meeting_id and vote_number: {r.get('vote_detail_id', '?')}")
            continue
        v = votes.get(key)
        if v is None:
            v = {
                "meeting_id": key[0],
                "vote_number": str(r["vote_number"]),
                "vote_date": str(r.get("vote_date") or ""),
                "start": str(r.get("vote_start_date_time") or ""),
                "decision": str(r.get("decision") or ""),
                "agenda_raw": str(r.get("agenda_description") or ""),
                "meeting_type": str(r.get("meeting_type") or ""),
                "counts": collections.Counter(),
                "positions": [],
            }
            votes[key] = v
        else:
            for field, name in (("decision", "decision"), ("agenda_raw", "agenda_description"), ("start", "vote_start_date_time")):
                got = str(r.get(name) or "")
                if got != v[field]:
                    notes.append(f"vote {key[1]} in meeting {key[0]}: rows differ on {name} ({v[field]!r} and {got!r})")
        vote_value = str(r.get("vote") or "")
        v["counts"][vote_value] += 1
        v["positions"].append(
            {
                "member": r.get("council_member") or None,
                "vote": vote_value,
                "vote_detail_id": str(r.get("vote_detail_id") or ""),
            }
        )

    grouped: dict[tuple[int, str], list[dict[str, Any]]] = collections.defaultdict(list)
    for v in votes.values():
        grouped[(v["meeting_id"], v["agenda_raw"])].append(v)

    items: list[dict[str, Any]] = []
    for (meeting_id, agenda_raw), vs in grouped.items():
        vs.sort(key=lambda v: (v["start"], int(v["vote_number"])))
        lowest = min(int(v["vote_number"]) for v in vs)
        several = len(vs) > 1
        out_votes = []
        for v in vs:
            counts = ordered_counts(v["counts"])
            day, hhmm = local_parts(v["start"])
            out_votes.append(
                {
                    "vote_number": v["vote_number"],
                    "vote_date": v["vote_date"],
                    "start": v["start"],
                    "local_date": day,
                    "local_time": hhmm,
                    "decision": v["decision"],
                    "tally": tally_of(counts),
                    "counts": counts,
                    "positions": sorted(v["positions"], key=lambda p: (p["member"] or "", p["vote_detail_id"])),
                }
            )
        first = out_votes[0]
        mapped = minutes_map.get(str(meeting_id), "")
        items.append(
            {
                "id": f"{meeting_id}-{lowest}",
                "meeting_id": meeting_id,
                "meeting_type": clean_text(vs[0]["meeting_type"]),
                "date": first["vote_date"],
                "dates": sorted({v["vote_date"] for v in vs}),
                "heading": clean_text(agenda_raw),
                "heading_raw": agenda_raw,
                "several_votes": several,
                "outcome": SEVERAL if several else f"{first['decision']} ({first['tally']})",
                "minutes_url": mapped,
                "records_url": records_url(meeting_id),
                "max_opposed": max(v["counts"].get("In Opposition", 0) for v in out_votes),
                "same_heading_as": [],
                "votes": out_votes,
                "summary": None,
                "translations": {},
            }
        )
    items.sort(key=lambda it: (it["votes"][0]["start"], int(it["votes"][0]["vote_number"])))
    items.sort(key=lambda it: it["date"], reverse=True)

    # The City's data can file one motion under two headings of a meeting that differ only in
    # mojibake or capitals. Such items keep their own roll calls, name each other, and get no
    # single verdict; the headline counts stay those of the raw headings.
    shared: dict[tuple[int, str], list[dict[str, Any]]] = collections.defaultdict(list)
    for it in items:
        shared[(it["meeting_id"], it["heading"].casefold())].append(it)
    for group in shared.values():
        if len(group) > 1:
            for it in group:
                it["same_heading_as"] = [o["id"] for o in group if o is not it]
                it["outcome"] = SEVERAL

    decisions = collections.Counter(v["decision"] for v in votes.values())
    members: dict[str, collections.Counter] = collections.defaultdict(collections.Counter)
    if members_present:
        for v in votes.values():
            for p in v["positions"]:
                members[p["member"] or "-"][p["vote"]] += 1
    dates = sorted(v["vote_date"] for v in votes.values() if v["vote_date"])
    summary = {
        "meetings": len({v["meeting_id"] for v in votes.values()}),
        "votes": len(votes),
        "individual_votes": sum(sum(v["counts"].values()) for v in votes.values()),
        "items": len(items),
        "items_several_votes": sum(1 for it in items if it["several_votes"]),
        "items_same_heading": sum(1 for it in items if it["same_heading_as"]),
        "first_vote_date": dates[0] if dates else "",
        "last_vote_date": dates[-1] if dates else "",
        "decisions": dict(sorted(decisions.items())),
        "members_in_data": members_present,
    }
    member_rows = [
        {"member": name, "votes": sum(c.values()), **ordered_counts(c)}
        for name, c in sorted(members.items(), key=lambda kv: (-sum(kv[1].values()), kv[0]))
    ]
    return {"summary": summary, "items": items, "members": member_rows, "notes": notes}


def load_rows(path: Path) -> list[dict[str, Any]]:
    data = json.loads(path.read_text(encoding="utf-8"))
    if isinstance(data, dict) and isinstance(data.get("results"), list):
        data = data["results"]
    if not isinstance(data, list):
        raise SystemExit(f"{path}: want a JSON array of council-voting-records rows")
    return [r for r in data if isinstance(r, dict)]


def fetch_rows(date_from: str, date_to: str, timeout: int) -> tuple[list[dict[str, Any]], str]:
    """Fetch the City's export for a date range with a plain GET, as issue #235's query does."""
    for d in (date_from, date_to):
        if not re.fullmatch(r"\d{4}-\d{2}-\d{2}", d):
            raise SystemExit(f"dates are YYYY-MM-DD: {d!r}")
    params = urllib.parse.urlencode(
        {
            "where": f"vote_date>=date'{date_from}' AND vote_date<=date'{date_to}'",
            "select": ",".join(FIELDS + EXTRA_FIELDS),
        }
    )
    url = f"{EXPORT_URL}?{params}"
    req = urllib.request.Request(url, headers={"Accept": "application/json", "User-Agent": "ct-civic-brief/1.0"})
    with urllib.request.urlopen(req, timeout=timeout, context=SSL_CTX) as resp:
        data = json.loads(resp.read().decode("utf-8"))
    if not isinstance(data, list):
        raise SystemExit("the portal answered something other than a JSON array")
    return [r for r in data if isinstance(r, dict)], url


def load_minutes_map(path: str) -> dict[str, str]:
    if not path:
        return {}
    raw = json.loads(Path(path).expanduser().read_text(encoding="utf-8"))
    if not isinstance(raw, dict):
        raise SystemExit("--minutes-map holds a JSON object of meeting_id to URL")
    out = {}
    for k, v in raw.items():
        url = str(v or "").strip()
        if re.match(r"^https?://", url):
            out[str(k).strip()] = url
        else:
            warn(f"[minutes] skipped meeting {k}: {url!r} is no http(s) URL")
    return out


# ---------------------------------------------------------------------------------------------
# The guard (A2): words in code, after the model.
# ---------------------------------------------------------------------------------------------


def no_single_outcome(item: dict[str, Any]) -> bool:
    """An item with several votes, or one whose motion the City also files under a second heading."""
    return bool(item["several_votes"] or item.get("same_heading_as"))


def _words(text: str) -> list[str]:
    return re.findall(r"[a-z0-9]+", text.lower())


def match_label(text: str) -> str:
    """A matched word or phrase as a held reason names it: "voted ... down" for "voted the
    rezoning down", so the reason on the page repeats none of the held draft's own words."""
    parts = text.lower().split()
    return " ".join(parts) if len(parts) <= 2 else f"{parts[0]} ... {parts[-1]}"


def outcome_words(text: str, heading: str) -> list[tuple[str, str]]:
    """Each outcome word or phrase in text with its side, "pass" or "fail", after negation. A word
    in a phrase the text copies from the item's heading (the word before it and the word itself
    appear together in the heading, such as "as Approved") does not count, nor does a phrase such
    as "carry out" or "carrying capacity"."""
    heading_words = f" {' '.join(_words(heading))} "
    scan = CARRY_PHRASE_RE.sub(lambda m: " " * len(m.group(0)), text)
    found = []
    for m in OUTCOME_RE.finditer(scan):
        matched = _words(m.group(0))
        before = _words(scan[: m.start()])[-1:]
        if before and f" {' '.join(before + matched)} " in heading_words:
            continue
        word = match_label(m.group(0))
        side = "pass" if word in PASS_FORMS else "fail"
        window = scan[max(0, m.start() - 40) : m.start()]
        if NEGATION_RE.search(window) and not NOT_ONLY_RE.search(window):
            side = "fail" if side == "pass" else "pass"
        found.append((word, side))
    return found


def tallies_in(text: str, heading: str) -> list[tuple[str, int, int]]:
    """Number pairs in text that read as a tally, such as 7-2 or 7 to 2. A pair the heading holds,
    one a street, compass or time word follows, or one "aged" comes before is an address, a span
    of time or an age."""
    in_heading = set(re.findall(r"(\d+)\s*-\s*(\d+)", heading))
    out = []
    for m in TALLY_RE.finditer(text):
        after = _words(text[m.end() :])[:1]
        before = _words(text[: m.start()])[-1:]
        if (m.group(1), m.group(2)) in in_heading or (after and after[0] in RANGE_AFTER) or (before and before[0] in RANGE_BEFORE):
            continue
        out.append((m.group(0), int(m.group(1)), int(m.group(2))))
    return out


def no_outcome_reason(item: dict[str, Any], text: str) -> str:
    """The reason text gives an item with no single outcome an outcome, or "" when it gives none."""
    what = "an item with several votes" if item["several_votes"] else "a motion the City files under two headings"
    words = outcome_words(text, item["heading"])
    if words:
        return f'outcome word "{words[0][0]}" on {what}'
    scan = CARRY_PHRASE_RE.sub(lambda m: " " * len(m.group(0)), text)
    extra = SEVERAL_EXTRA_RE.search(scan)
    if extra:
        return f'outcome word "{match_label(extra.group(0))}" on {what}'
    tallies = tallies_in(text, item["heading"])
    spelled = SPELLED_TALLY_RE.search(text)
    if tallies or spelled:
        return f'tally "{tallies[0][0] if tallies else spelled.group(0)}" on {what}'
    return ""


def guard_summary(item: dict[str, Any], text: str) -> str:
    """The reason to hold a summary, or "" to let it through."""
    if no_single_outcome(item):
        return no_outcome_reason(item, text)
    vote = item["votes"][0]
    lost = vote["decision"].lower().startswith("lost")
    for word, side in outcome_words(text, item["heading"]):
        if word.endswith("ing"):
            continue  # "failing infrastructure", "carrying capacity": a participle states no decision
        if lost and side == "pass":
            return f'says "{word}" for a vote that Lost {vote["tally"]}'
        if not lost and side == "fail":
            return f'says "{word}" for a vote that {vote["decision"]} {vote["tally"]}'
    want = (vote["counts"].get("In Favour", 0), vote["counts"].get("In Opposition", 0))
    for shown, a, b in tallies_in(text, item["heading"]):
        if (a, b) != want:
            return f'tally "{shown}" where the vote was {vote["tally"]} (in favour-in opposition)'
    return ""


def _item_words(text: str) -> set[str]:
    """Words that can name an agenda item: four letters or more, or a number of three digits or more."""
    return {w for w in _words(text) if w not in SCRIPT_STOP and (len(w) >= 3 if w.isdigit() else len(w) >= 4)}


def guard_script(text: str, cards: list[dict[str, Any]]) -> str:
    """The reason to hold a year-in-review script, or "": a sentence that names an item with no
    single outcome (two of the heading's words, or its only one) may give it none, by the rule for
    that item's summary."""
    named = [(it, _item_words(it["heading"])) for it in cards if no_single_outcome(it)]
    for sentence in re.split(r"(?<=[.!?;])\s+", text):
        words = _item_words(sentence)
        for it, heading_words in named:
            if heading_words and len(words & heading_words) >= min(2, len(heading_words)):
                reason = no_outcome_reason(it, sentence)
                if reason:
                    return f'a sentence on "{it["heading"][:60]}" has {reason}'
    return ""


def held_line(item: dict[str, Any]) -> str:
    if item["several_votes"]:
        return f"Summary held for review. This item had {len(item['votes'])} votes: check the minutes for the decision."
    if item.get("same_heading_as"):
        return "Summary held for review. The City files this motion under two headings: check the minutes for the decision."
    return "Summary held for review. The roll call shown here is the City's record of the vote."


# ---------------------------------------------------------------------------------------------
# The pool: calls through the gateway, timed and credited per box.
# ---------------------------------------------------------------------------------------------


def parse_json_object(text: str) -> dict[str, Any]:
    text = re.sub(r"(?s)<think>.*?</think>", "", text or "").strip()
    if text.startswith("```"):
        text = re.sub(r"^```[a-zA-Z0-9_-]*\s*", "", text)
        text = re.sub(r"\s*```$", "", text)
    for candidate in (text, (re.search(r"(?s)\{.*\}", text) or [None])[0]):
        if not candidate:
            continue
        try:
            obj = json.loads(candidate)
        except (json.JSONDecodeError, TypeError):
            continue
        if isinstance(obj, dict):
            return obj
    return {}


def plain_text(text: str) -> str:
    return re.sub(r"(?s)<think>.*?</think>", "", text or "").strip()


def load_json_reply(raw: bytes) -> dict[str, Any]:
    """The gateway's JSON answer, or {} when the body is empty or no JSON object."""
    try:
        obj = json.loads(raw.decode("utf-8", errors="replace")) if raw.strip() else {}
    except json.JSONDecodeError:
        return {}
    return obj if isinstance(obj, dict) else {}


def reply_field(text: str, field: str) -> str:
    """A field of a JSON reply, also from a reply cut short before its closing brace; a reply
    that is no JSON counts as the field's text."""
    parsed = parse_json_object(text)
    if parsed:
        return str(parsed.get(field) or "")
    body = plain_text(text)
    if body.startswith("{") or body.startswith("```"):
        m = re.search(r'"' + re.escape(field) + r'"\s*:\s*"((?:[^"\\]|\\.)*)', body)
        return m.group(1).replace('\\"', '"') if m else ""
    return body


class Pool:
    """Calls to the gateway. Every call is timed and credited to the box that served it."""

    def __init__(self, base_url: str, key: str, model: str, timeout: int, retries: int, backoff: float = 2.0) -> None:
        self.base_url = base_url.rstrip("/")
        self.key = key
        self.model = model
        self.timeout = timeout
        self.retries = retries
        self.backoff = backoff
        self.calls: list[dict[str, Any]] = []
        self.lock = threading.Lock()
        self.box_models: dict[str, list[str]] = {}
        self._turn = 0

    def _headers(self, extra: dict[str, str] | None = None) -> dict[str, str]:
        h = {"Authorization": f"Bearer {self.key}", "User-Agent": "ct-civic-brief/1.0", "Accept": "application/json"}
        h.update(extra or {})
        return h

    def probe(self) -> None:
        """Read GET /v1/models: which boxes serve a chat model, so a check can go to another box."""
        req = urllib.request.Request(self.base_url + "/models", headers=self._headers())
        try:
            with urllib.request.urlopen(req, timeout=30, context=SSL_CTX) as resp:
                listing = json.loads(resp.read().decode("utf-8"))
        except Exception as err:
            warn(f"[gateway] could not read /v1/models ({err}); checks use the gateway's own routing")
            return
        dedicated = {n.get("name") for n in listing.get("nodes") or [] if isinstance(n, dict) and n.get("node_kind", "dedicated") == "dedicated"}
        for entry in listing.get("data") or []:
            if not isinstance(entry, dict) or entry.get("id") in (None, "auto"):
                continue
            caps = entry.get("capabilities") or ["chat"]
            if "chat" not in caps or (self.model != "auto" and entry.get("id") != self.model):
                continue
            for node in entry.get("nodes") or []:
                if node in dedicated or not dedicated:
                    self.box_models.setdefault(node, []).append(str(entry["id"]))
        for models in self.box_models.values():
            models.sort()
        boxes = ", ".join(sorted(self.box_models)) or "none listed"
        log(f"[gateway] boxes serving {self.model}: {boxes}")

    def other_box(self, not_this: str) -> str | None:
        with self.lock:
            others = sorted(b for b in self.box_models if b != not_this)
            if not others:
                return None
            self._turn += 1
            return others[self._turn % len(others)]

    def box_route(self, box: str) -> tuple[str, dict[str, str]] | None:
        """The base URL and headers that reach one box: <box>.gateway.<domain> on the public gateway,
        X-CT-Box on a gateway reached by address or localhost."""
        u = urllib.parse.urlsplit(self.base_url)
        host = (u.hostname or "").lower()
        if host.startswith("gateway."):
            netloc = f"{box}.{host}" + (f":{u.port}" if u.port else "")
            return urllib.parse.urlunsplit((u.scheme, netloc, u.path, "", "")), {}
        if host == "localhost" or re.fullmatch(r"[\d.]+|\[?[0-9a-f:]+\]?", host):
            return self.base_url, {"X-CT-Box": box}
        return None

    def _record(self, rec: dict[str, Any]) -> None:
        with self.lock:
            self.calls.append(rec)

    def _post(self, url: str, body: bytes, headers: dict[str, str]) -> tuple[bytes, dict[str, str], float]:
        """POST with retries on 429, 5xx, network errors and a body cut short. The gateway closes
        the connection mid-body when a box drops mid-answer, which raises IncompleteRead, an
        HTTPException; a read timeout raises socket.timeout on Python 3.9, an OSError."""
        last = ""
        for attempt in range(self.retries + 1):
            req = urllib.request.Request(url, data=body, headers=headers, method="POST")
            t0 = time.perf_counter()
            try:
                with urllib.request.urlopen(req, timeout=self.timeout, context=SSL_CTX) as resp:
                    data = resp.read()
                    return data, {k.lower(): v for k, v in resp.headers.items()}, time.perf_counter() - t0
            except urllib.error.HTTPError as e:
                try:
                    detail = e.read().decode("utf-8", errors="replace").strip()[:300]
                except (http.client.HTTPException, OSError):
                    detail = ""
                last = f"HTTP {e.code}: {detail}"
                if e.code not in (429, 500, 502, 503, 504) or attempt == self.retries:
                    raise RuntimeError(last) from e
                wait = e.headers.get("Retry-After") if e.headers else None
                time.sleep(float(wait) if wait and wait.isdigit() else self.backoff * (attempt + 1))
            except (http.client.HTTPException, OSError) as e:
                last = f"{type(e).__name__}: {e}"
                if attempt == self.retries:
                    raise RuntimeError(last) from e
                time.sleep(self.backoff * (attempt + 1))
        raise RuntimeError(last)

    def chat(self, stage: str, messages: list[dict[str, str]], max_tokens: int, box: str | None = None) -> dict[str, Any]:
        """One chat call, to box when one is named and reachable, else through the router."""
        url, extra, model = self.base_url, {}, self.model
        if box:
            route = self.box_route(box)
            if route is None:
                box = None
            else:
                url, extra = route
                if self.model == "auto":
                    model = (self.box_models.get(box) or ["auto"])[0]
        payload = json.dumps(
            {"model": model, "messages": messages, "max_tokens": max_tokens, "temperature": 0.2, "stream": False}
        ).encode("utf-8")
        headers = self._headers({"Content-Type": "application/json", **extra})
        try:
            raw, hdrs, elapsed = self._post(url + "/chat/completions", payload, headers)
        except Exception as err:  # any failure becomes a failed call on the record, never a crash
            if box:
                warn(f"[{stage}] box {box} did not answer ({err}); asking the router")
                return self.chat(stage, messages, max_tokens)
            rec = {"stage": stage, "ok": False, "node": "", "model": model, "latency_s": 0.0, "error": str(err)[:300]}
            self._record(rec)
            return {**rec, "text": ""}
        body = load_json_reply(raw)
        attr = body.get("communitytokens") if isinstance(body.get("communitytokens"), dict) else {}
        usage = body.get("usage") if isinstance(body.get("usage"), dict) else {}
        choices = body.get("choices") or []
        msg = choices[0].get("message") if choices and isinstance(choices[0], dict) else {}
        rec = {
            "stage": stage,
            "ok": True,
            "node": str(attr.get("node") or hdrs.get("x-ct-box") or "unknown"),
            "model": str(attr.get("model") or hdrs.get("x-ct-model") or body.get("model") or model),
            "node_kind": str(attr.get("node_kind") or hdrs.get("x-ct-node-kind") or "dedicated"),
            "latency_s": round(elapsed, 3),
            "prompt_tokens": usage.get("prompt_tokens") if isinstance(usage.get("prompt_tokens"), int) else None,
            "completion_tokens": usage.get("completion_tokens") if isinstance(usage.get("completion_tokens"), int) else None,
            "error": "",
        }
        self._record(rec)
        return {**rec, "text": str((msg or {}).get("content") or "")}

    def transcribe(self, path: Path, model: str) -> dict[str, Any]:
        boundary = "ct-civic-brief-" + uuid.uuid4().hex
        parts = []
        for name, value in (("model", model), ("response_format", "json")):
            parts.append(f'--{boundary}\r\nContent-Disposition: form-data; name="{name}"\r\n\r\n{value}\r\n'.encode())
        parts.append(
            f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="{path.name}"\r\n'
            f"Content-Type: application/octet-stream\r\n\r\n".encode()
        )
        body = b"".join(parts) + path.read_bytes() + f"\r\n--{boundary}--\r\n".encode()
        headers = self._headers({"Content-Type": f"multipart/form-data; boundary={boundary}"})
        try:
            raw, hdrs, elapsed = self._post(self.base_url + "/audio/transcriptions", body, headers)
        except Exception as err:  # any failure becomes a failed call on the record, never a crash
            rec = {"stage": "transcribe", "ok": False, "node": "", "model": model, "latency_s": 0.0, "error": str(err)[:300]}
            self._record(rec)
            return {**rec, "text": ""}
        data = load_json_reply(raw)
        attr = data.get("communitytokens") if isinstance(data.get("communitytokens"), dict) else {}
        rec = {
            "stage": "transcribe",
            "ok": True,
            "node": str(attr.get("node") or hdrs.get("x-ct-box") or "unknown"),
            "model": str(attr.get("model") or hdrs.get("x-ct-model") or model),
            "node_kind": str(attr.get("node_kind") or hdrs.get("x-ct-node-kind") or "dedicated"),
            "latency_s": round(elapsed, 3),
            "prompt_tokens": None,
            "completion_tokens": None,
            "error": "",
        }
        self._record(rec)
        return {**rec, "text": str(data.get("text") or "").strip()}

    def speech(self, text: str, model: str, voice: str) -> tuple[dict[str, Any], bytes, str]:
        payload = json.dumps({"model": model, "input": text, "voice": voice}).encode("utf-8")
        headers = self._headers({"Content-Type": "application/json", "Accept": "audio/*"})
        try:
            raw, hdrs, elapsed = self._post(self.base_url + "/audio/speech", payload, headers)
        except Exception as err:  # any failure becomes a failed call on the record, never a crash
            rec = {"stage": "speech", "ok": False, "node": "", "model": model, "latency_s": 0.0, "error": str(err)[:300]}
            self._record(rec)
            return rec, b"", ""
        rec = {
            "stage": "speech",
            "ok": True,
            "node": str(hdrs.get("x-ct-box") or "unknown"),
            "model": str(hdrs.get("x-ct-model") or model),
            "node_kind": str(hdrs.get("x-ct-node-kind") or "dedicated"),
            "latency_s": round(elapsed, 3),
            "prompt_tokens": None,
            "completion_tokens": None,
            "error": "",
        }
        self._record(rec)
        return rec, raw, hdrs.get("content-type", "")


def run_queue(jobs: list[Any], fn: Callable[[Any], Any], workers: int, label: str) -> list[Any]:
    """Run fn on every job with a shared queue: each worker takes the next job when it is free, so a
    fast box serves more of them."""
    work: queue.Queue[tuple[int, Any]] = queue.Queue()
    for i, job in enumerate(jobs):
        work.put((i, job))
    results: list[Any] = [None] * len(jobs)
    done = [0]
    lock = threading.Lock()

    def loop() -> None:
        while True:
            try:
                i, job = work.get_nowait()
            except queue.Empty:
                return
            try:
                results[i] = fn(job)
            except Exception as err:  # one failed job leaves the others running
                results[i] = err
                warn(f"[{label}] job {i + 1} failed: {err}")
            with lock:
                done[0] += 1
                if done[0] % 25 == 0 or done[0] == len(jobs):
                    log(f"[{label}] {done[0]}/{len(jobs)} done")

    threads = [threading.Thread(target=loop, daemon=True) for _ in range(max(1, min(workers, len(jobs))))]
    for th in threads:
        th.start()
    for th in threads:
        th.join()
    return results


# ---------------------------------------------------------------------------------------------
# The AI stages.
# ---------------------------------------------------------------------------------------------


def item_facts(item: dict[str, Any]) -> dict[str, Any]:
    """What the model may use: the heading and the computed facts. An item with several votes
    carries how many votes it had and no decision."""
    facts: dict[str, Any] = {
        "heading": item["heading"],
        "meeting_type": item["meeting_type"] or None,
        "date": item["date"],
    }
    if item["several_votes"]:
        facts["votes_taken"] = len(item["votes"])
        facts["outcome"] = "not stated: the City data does not mark which vote decided the item"
        return facts
    if item.get("same_heading_as"):
        facts["votes_taken"] = len(item["votes"])
        facts["outcome"] = "not stated: the City data files this motion under two headings and does not mark which vote decided it"
        return facts
    v = item["votes"][0]
    facts["decision"] = v["decision"]
    facts["tally_for_against"] = v["tally"]
    facts["counts"] = {k: n for k, n in v["counts"].items() if n}
    opposed = sorted(p["member"] for p in v["positions"] if p["vote"] == "In Opposition" and p["member"])
    if opposed:
        facts["opposed"] = opposed
    return facts


SUMMARY_SYSTEM = (
    "CIVIC-BRIEF SUMMARY. You write plain-English summaries of Vancouver City Council agenda items "
    "for residents. Use only the facts given and add nothing. Reply with JSON only: "
    '{"summary": "one or two sentences", "category": "one of: ' + "; ".join(CATEGORIES) + '"}.'
)
SUMMARY_SEVERAL = (
    " This item had several votes, such as amendments, referrals and the main motion, and the data "
    "does not say which vote decided it. Describe what was on the agenda. Do not say whether anything "
    "passed, carried, failed or lost, and give no tally."
)
SUMMARY_ONE = " State the decision as the facts give it, with the tally in favour and against."
CHECK_SYSTEM = (
    "CIVIC-BRIEF CHECK. You check a summary of a Vancouver City Council item against computed facts. "
    "Fail it when it states an outcome, tally, name or figure the facts do not support, or, for an item "
    'with several votes, says whether anything passed or failed. Reply with JSON only: {"verdict": '
    '"pass" or "fail", "reason": "one sentence"}.'
)


def failed_summary(reason: str, model: str = "") -> dict[str, Any]:
    """A summary that did not come back: the page shows a dash, and the second pass asks again."""
    return {"status": "error", "text": "", "draft": "", "held_reason": reason[:300], "category": "", "node": "", "model": model, "verify": None}


def summarize(pool: Pool, item: dict[str, Any], max_tokens: int) -> dict[str, Any]:
    """A1 and A4 in one call, then the guard (A2), then the check on another box (A3)."""
    facts = item_facts(item)
    system = SUMMARY_SYSTEM + (SUMMARY_SEVERAL if no_single_outcome(item) else SUMMARY_ONE)
    res = pool.chat("summary", [{"role": "system", "content": system}, {"role": "user", "content": json.dumps(facts, ensure_ascii=False)}], max_tokens)
    if not res["ok"]:
        return failed_summary(res["error"], res["model"])
    draft = clean_text(reply_field(res["text"], "summary")[:900])
    category = reply_field(res["text"], "category").strip()
    if category not in CATEGORIES:
        category = "Other"
    out = {"status": "ok", "text": draft, "draft": draft, "held_reason": "", "category": category, "node": res["node"], "model": res["model"], "verify": None}
    if not draft:
        out.update(status="held", text=held_line(item), held_reason="the model gave no summary")
        return out
    reason = guard_summary(item, draft)
    if reason:
        out.update(status="held", text=held_line(item), held_reason=reason)
        return out
    verdict = check(pool, facts, draft, res["node"], max_tokens)
    out["verify"] = verdict
    if verdict["verdict"] == "error":
        # The check did not run: the summary is unchecked, so it stays off the page until a later pass checks it.
        out.update(status="error", text="", held_reason=f"the check did not run: {verdict['reason']}")
    elif verdict["verdict"] != "pass":
        out.update(status="held", text=held_line(item), held_reason=f"the check on box {verdict['node'] or '-'} failed it: {verdict['reason']}")
    return out


def check(pool: Pool, facts: dict[str, Any], text: str, author: str, max_tokens: int) -> dict[str, Any]:
    """A3: a second call, on another box when the pool has one, answers a fixed JSON verdict."""
    box = pool.other_box(author)
    user = json.dumps({"facts": facts, "summary": text}, ensure_ascii=False)
    res = pool.chat("check", [{"role": "system", "content": CHECK_SYSTEM}, {"role": "user", "content": user}], min(max_tokens, 400), box=box)
    if not res["ok"]:
        return {"verdict": "error", "reason": res["error"], "node": "", "cross_box": False}
    parsed = parse_json_object(res["text"])
    verdict = str(parsed.get("verdict") or "").strip().lower()
    if verdict not in ("pass", "fail"):
        verdict, reason = "unreadable", "the check gave no pass or fail verdict"
    else:
        reason = clean_text(str(parsed.get("reason") or ""))[:300]
    node = res["node"]
    return {"verdict": verdict, "reason": reason, "node": node, "cross_box": node not in ("", "unknown") and node != author}


def year_script(pool: Pool, ledger: dict[str, Any], cards: list[dict[str, Any]], max_tokens: int) -> dict[str, Any]:
    s = ledger["summary"]
    cats = collections.Counter((it["summary"] or {}).get("category") for it in ledger["items"] if it["summary"])
    facts = {
        "period": f"{s['first_vote_date']} to {s['last_vote_date']}",
        "meetings": s["meetings"],
        "roll_call_votes": s["votes"],
        "individual_votes": s["individual_votes"],
        "agenda_items": s["items"],
        "items_with_several_votes": s["items_several_votes"],
        "decisions_by_roll_call": s["decisions"],
        "items_by_category": {k: v for k, v in cats.items() if k},
        "items": [
            {
                "heading": it["heading"],
                "date": it["date"],
                "outcome": it["outcome"],
                "summary": (it["summary"] or {}).get("text") if (it["summary"] or {}).get("status") == "ok" else None,
            }
            for it in cards
        ],
    }
    system = (
        "CIVIC-BRIEF SCRIPT. Write a 60-second radio script, about 150 words, that reviews the period at "
        "Vancouver City Council for residents. Use only the facts given. For an item whose outcome is "
        f'"{SEVERAL}", say what was on the agenda and that the minutes hold the decision. Reply with the script only.'
    )
    res = pool.chat("script", [{"role": "system", "content": system}, {"role": "user", "content": json.dumps(facts, ensure_ascii=False)}], max_tokens)
    if not res["ok"]:
        return {"status": "error", "text": "", "draft": "", "node": "", "held_reason": res["error"], "verify": None}
    draft = plain_text(res["text"])[:3000]
    out = {"status": "ok", "text": draft, "draft": draft, "node": res["node"], "held_reason": "", "verify": None}
    reason = guard_script(draft, cards)
    if reason:
        out.update(status="held", text="Script held for review.", held_reason=reason)
        return out
    verdict = check(pool, facts, draft, res["node"], max_tokens)
    out["verify"] = verdict
    if verdict["verdict"] == "error":
        out.update(status="error", text="", held_reason=f"the check did not run: {verdict['reason']}")
    elif verdict["verdict"] != "pass":
        out.update(status="held", text="Script held for review.", held_reason=f"the check on box {verdict['node'] or '-'} failed it: {verdict['reason']}")
    return out


def translate(pool: Pool, text: str, lang: str, max_tokens: int) -> dict[str, Any]:
    name = LANGUAGE_NAMES.get(lang, lang)
    system = (
        f"CIVIC-BRIEF TRANSLATE. Translate the text into {name} (language code {lang}) for Metro Vancouver "
        "residents. Keep names, numbers and vote tallies as they are. Reply with the translation only."
    )
    res = pool.chat("translate", [{"role": "system", "content": system}, {"role": "user", "content": text}], max_tokens)
    if not res["ok"]:
        return {"status": "error", "text": "", "node": "", "error": res["error"]}
    return {"status": "ok", "text": plain_text(res["text"])[:3000], "node": res["node"]}


def audio_chunks(path: Path, seconds: int, workdir: Path) -> list[tuple[Path, float, float | None]]:
    """Cut audio into mono 16 kHz WAV chunks with ffmpeg; without ffmpeg send the file whole."""
    ffmpeg = shutil.which("ffmpeg")
    if not ffmpeg:
        if path.stat().st_size > MAX_AUDIO_BYTES:
            raise RuntimeError(f"{path.name} is over 10 MiB and ffmpeg is not installed to cut it")
        return [(path, 0.0, None)]
    stem = re.sub(r"[^A-Za-z0-9_-]+", "_", path.stem)[:40] or "audio"
    pattern = workdir / f"{stem}-%04d.wav"
    subprocess.run(
        [ffmpeg, "-hide_banner", "-loglevel", "error", "-y", "-i", str(path), "-ac", "1", "-ar", "16000",
         "-c:a", "pcm_s16le", "-f", "segment", "-segment_time", str(seconds), "-reset_timestamps", "1", str(pattern)],
        check=True,
    )
    chunks = []
    start = 0.0
    for f in sorted(workdir.glob(f"{stem}-*.wav")):
        with wave.open(str(f), "rb") as w:
            dur = w.getnframes() / float(w.getframerate() or 1)
        chunks.append((f, start, dur))
        start += dur
    return chunks


def clock(sec: float) -> str:
    sec = int(round(sec))
    h, rest = divmod(sec, 3600)
    m, s = divmod(rest, 60)
    return f"{h}:{m:02d}:{s:02d}" if h else f"{m:02d}:{s:02d}"


def run_audio(pool: Pool, files: list[str], args: argparse.Namespace) -> list[dict[str, Any]]:
    """A6: transcription in chunks, a digest per chunk, one synthesis per file."""
    out = []
    with tempfile.TemporaryDirectory(prefix="ct-civic-audio-") as td:
        for n, name in enumerate(files):
            path = Path(name).expanduser().resolve()
            work = Path(td) / f"f{n}"
            work.mkdir()
            chunks = audio_chunks(path, args.chunk_seconds, work)
            log(f"[audio] {path.name}: {len(chunks)} chunk(s)")
            texts = run_queue(chunks, lambda c: pool.transcribe(c[0], args.whisper_model), args.workers, "transcribe")
            segs = []
            for (cpath, start, dur), res in zip(chunks, texts):
                ok = isinstance(res, dict) and res.get("ok")
                segs.append(
                    {
                        "start_s": round(start, 1),
                        "end_s": round(start + dur, 1) if dur is not None else None,
                        "text": res.get("text", "") if ok else "",
                        "words": len(res.get("text", "").split()) if ok else None,
                        "node": res.get("node", "") if ok else "",
                        "latency_s": res.get("latency_s") if ok else None,
                        "error": "" if ok else (res.get("error") if isinstance(res, dict) else str(res)),
                    }
                )

            def digest(seg: dict[str, Any]) -> dict[str, Any]:
                if not seg["text"]:
                    return {}
                system = (
                    "CIVIC-BRIEF DIGEST. Summarize this part of a Vancouver City Council meeting transcript for "
                    'residents, using only the transcript. Reply with JSON only: {"title": "a few words", '
                    '"summary": "two or three sentences", "takeaway": "one sentence for residents"}.'
                )
                res = pool.chat("digest", [{"role": "system", "content": system}, {"role": "user", "content": seg["text"]}], args.max_tokens)
                p = parse_json_object(res["text"]) if res["ok"] else {}
                return {k: clean_text(str(p.get(k) or "")) for k in ("title", "summary", "takeaway")} | {"node": res.get("node", "")}

            for seg, dg in zip(segs, run_queue(segs, digest, args.workers, "digest")):
                seg["digest"] = dg if isinstance(dg, dict) else {}
            joined = "\n".join(
                f"[{clock(s['start_s'])}] {s['digest'].get('title', '')}: {s['digest'].get('summary', '')}" for s in segs if s.get("digest")
            )
            synth: dict[str, Any] = {}
            if joined:
                system = (
                    "CIVIC-BRIEF SYNTH. Write a brief of this council meeting from the segment digests, using only "
                    'them. Reply with JSON only: {"title": "a short title", "summary": "four or five sentences", '
                    '"points": ["up to six key points"]}.'
                )
                res = pool.chat("synth", [{"role": "system", "content": system}, {"role": "user", "content": joined}], max(args.max_tokens, 800))
                p = parse_json_object(res["text"]) if res["ok"] else {}
                synth = {
                    "title": clean_text(str(p.get("title") or "")),
                    "summary": clean_text(str(p.get("summary") or "")),
                    "points": [clean_text(str(x)) for x in (p.get("points") or []) if str(x).strip()][:6],
                    "node": res.get("node", ""),
                    "translations": {},
                }
            measured = [s["end_s"] - s["start_s"] for s in segs if s["end_s"] is not None]
            out.append(
                {
                    "file": path.name,
                    "seconds": round(sum(measured), 1) if len(measured) == len(segs) else None,
                    "segments": segs,
                    "synthesis": synth,
                }
            )
    return out


def credits_of(calls: list[dict[str, Any]]) -> list[dict[str, Any]]:
    ok = [c for c in calls if c["ok"]]
    by_box: dict[str, dict[str, Any]] = {}
    for c in ok:
        row = by_box.setdefault(
            c["node"],
            {"box": c["node"], "node_kind": c.get("node_kind", ""), "tasks": 0, "models": set(), "stages": set(), "tokens": None, "seconds": 0.0},
        )
        row["tasks"] += 1
        row["models"].add(c["model"])
        row["stages"].add(c["stage"])
        row["seconds"] += float(c["latency_s"])
        for k in ("prompt_tokens", "completion_tokens"):
            if isinstance(c.get(k), int):
                row["tokens"] = (row["tokens"] or 0) + c[k]
    out = []
    for row in by_box.values():
        out.append(
            {
                "box": row["box"],
                "node_kind": row["node_kind"],
                "tasks": row["tasks"],
                "share_pct": round(100.0 * row["tasks"] / max(1, len(ok)), 1),
                "models": sorted(row["models"]),
                "stages": [s for s, _ in STAGES if s in row["stages"]],
                "tokens": row["tokens"],
                "avg_s": round(row["seconds"] / max(1, row["tasks"]), 2),
            }
        )
    out.sort(key=lambda r: (-r["tasks"], r["box"]))
    return out


def stage_rows(calls: list[dict[str, Any]]) -> list[dict[str, Any]]:
    rows = []
    for stage, label in STAGES:
        cs = [c for c in calls if c["stage"] == stage]
        if not cs:
            continue
        ok = [c for c in cs if c["ok"]]
        toks = [c[k] for c in ok for k in ("prompt_tokens", "completion_tokens") if isinstance(c.get(k), int)]
        rows.append(
            {
                "stage": stage,
                "label": label,
                "completed": len(ok),
                "total": len(cs),
                "seconds": round(sum(float(c["latency_s"]) for c in ok), 2),
                "tokens": sum(toks) if toks else None,
                "boxes": sorted({c["node"] for c in ok}),
            }
        )
    return rows


# ---------------------------------------------------------------------------------------------
# The page: self-contained HTML with no script.
# ---------------------------------------------------------------------------------------------

CSS = """
*{box-sizing:border-box}
body{margin:0;padding:14px;background:#008080;color:#111;font:13px/1.45 Tahoma,Verdana,Arial,sans-serif}
.wrap{max-width:1140px;margin:0 auto}
.win{background:#c0c0c0;border:2px solid #fff;border-right-color:#404040;border-bottom-color:#404040;box-shadow:2px 2px 0 #000;margin-bottom:14px}
.titlebar{background:linear-gradient(90deg,#000080,#1084d0);color:#fff;padding:6px 10px;display:flex;justify-content:space-between;gap:10px;flex-wrap:wrap;font-weight:700}
.title-sub{font-weight:400;font-size:12px}
.win-body{padding:12px}
.notice{background:#ffffe1;border:2px solid #808000;padding:10px 12px;margin-bottom:12px;font-size:12.5px}
.notice p{margin:4px 0}
.kpi-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(150px,1fr));gap:8px;margin:10px 0}
.kpi{background:#fff;border:2px solid #808080;border-right-color:#fff;border-bottom-color:#fff;padding:8px 10px}
.kpi-val{font-size:20px;font-weight:700;color:#000080}
.kpi-lbl{font-size:11px;color:#444}
.credit-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(240px,1fr));gap:8px}
.credit-card{background:#f4f4f4;border:2px solid #fff;border-right-color:#808080;border-bottom-color:#808080;padding:8px}
.credit-head{display:flex;justify-content:space-between;font-weight:700}
.credit-head a{color:#000080}
.credit-meta{font-size:11.5px;color:#333}
h3{margin:10px 0 6px;font-size:13.5px;color:#000080}
table{width:100%;border-collapse:collapse;font-size:12px;background:#fff}
th,td{border:1px solid #bdbdbd;padding:4px 6px;text-align:left;vertical-align:top}
th{background:#dfdfdf}
.nowrap{white-space:nowrap}
.panel{background:#fff;border:2px solid #808080;border-right-color:#fff;border-bottom-color:#fff;padding:10px;margin-bottom:10px}
.two-col{display:grid;grid-template-columns:1fr 1fr;gap:12px}
@media(max-width:780px){.two-col{grid-template-columns:1fr}}
.outcome{font-weight:700}
.several{color:#6d4c00}
.rollcalls{margin:4px 0;font-size:11.5px}
.rollcalls td{padding:2px 5px}
.summary{margin:3px 0;color:#333}
.summary[data-status="held"]{color:#8e0000;font-style:italic}
.held{display:inline-block;font-size:11px;background:#ffe0b2;border:1px solid #ef6c00;padding:0 5px;font-weight:700}
.checked{display:inline-block;font-size:11px;background:#e1f5fe;border:1px solid #0277bd;padding:0 5px}
.cat-pill{display:inline-block;font-size:11px;background:#eef2f7;border:1px solid #a0b0c0;padding:1px 5px}
.card{background:#fff;border:2px solid #808080;border-right-color:#fff;border-bottom-color:#fff;margin-bottom:10px;padding:8px 10px}
.card h4{margin:2px 0 4px;font-size:13.5px}
.card-meta{font-size:11.5px;color:#444}
details{margin:4px 0}
details summary{cursor:pointer;font-weight:700;color:#000080}
.lang{background:#f7f9fc;border:1px solid #bbb;padding:5px 7px;margin:4px 0}
.script{white-space:pre-wrap;background:#fff;border:1px solid #bbb;padding:8px}
.footer{color:#fff;font-size:11.5px;text-align:center;padding:6px}
a{color:#000080}
"""


def esc(s: Any) -> str:
    return html_lib.escape("" if s is None else str(s), quote=True)


def num(n: Any) -> str:
    return "-" if n is None else f"{n:,}" if isinstance(n, int) else esc(n)


def kpi(figure: str, value: Any, label: str) -> str:
    return f'<div class="kpi" data-figure="{esc(figure)}"><div class="kpi-val">{num(value)}</div><div class="kpi-lbl">{esc(label)}</div></div>'


def rollcall_table(item: dict[str, Any]) -> str:
    rows = []
    for v in item["votes"]:
        others = ", ".join(f"{k} {n}" for k, n in v["counts"].items() if n and k not in ("In Favour", "In Opposition")) or "-"
        when = v["local_time"] or "-"
        if v["local_date"] and v["local_date"] != item["date"]:
            when = f"{v['local_date']} {when}"
        positions = "; ".join(f"{esc(p['member'])}: {esc(p['vote'])}" for p in v["positions"] if p["member"]) or "-"
        rows.append(
            f'<tr class="rollcall" data-vote="{esc(v["vote_number"])}"><td class="nowrap">Vote {esc(v["vote_number"])}</td>'
            f'<td class="nowrap">{esc(when)}</td><td class="decision">{esc(v["decision"])}</td><td class="tally">{esc(v["tally"])}</td>'
            f"<td>{esc(others)}</td><td><details><summary>Members</summary>{positions}</details></td></tr>"
        )
    return (
        f'<table class="rollcalls"><tr><th>Roll call</th><th>Time ({esc(TZ_LABEL)})</th><th>Decision</th>'
        f"<th>For-against</th><th>Other</th><th>How each member voted</th></tr>{''.join(rows)}</table>"
    )


def outcome_cell(item: dict[str, Any]) -> str:
    cls = "outcome several" if no_single_outcome(item) else "outcome"
    span = f'<span class="outcome" data-item="{esc(item["id"])}">{esc(item["outcome"])}</span>'
    if item["minutes_url"]:
        link = f'<a class="minutes" href="{esc(item["minutes_url"])}">Minutes</a>'
    else:
        link = f'<a class="minutes" href="{esc(item["records_url"])}">Meeting records on the open data portal</a>'
    sibling = ""
    if item.get("same_heading_as"):
        refs = ", ".join(f'<a href="#item-{esc(i)}">item {esc(i)}</a>' for i in item["same_heading_as"])
        sibling = f'<div class="card-meta">The City also files this motion as {refs}.</div>'
    return f'<div class="{cls}">{span}</div><div>{link}</div>{sibling}'


def check_mark(verify: dict[str, Any]) -> str:
    """The mark of a passed check: the box that ran it, or a note that it ran on the box that wrote the text."""
    if verify.get("cross_box"):
        return f' <span class="checked">Checked on {esc(verify["node"])}</span>'
    return f' <span class="checked">Checked on the same box ({esc(verify.get("node") or "-")})</span>'


def summary_block(item: dict[str, Any]) -> str:
    s = item["summary"]
    if not s:
        return f'<div class="summary" data-item="{esc(item["id"])}" data-status="none">-</div>'
    status = "held" if s["status"] == "held" else ("ok" if s["status"] == "ok" else "none")
    text = s["text"] if s["status"] in ("ok", "held") else "-"
    mark = ""
    if s["status"] == "held":
        mark = f' <span class="held">Held for review: {esc(s["held_reason"])}</span>'
    elif s["status"] == "ok" and s.get("verify") and s["verify"]["verdict"] == "pass":
        mark = check_mark(s["verify"])
    who = f" <span class=\"card-meta\">Summary by {esc(s['node'])}</span>" if s.get("node") else ""
    return f'<div class="summary" data-item="{esc(item["id"])}" data-status="{status}">{esc(text)}</div>{mark}{who}'


def translations_block(trs: dict[str, dict[str, Any]]) -> str:
    if not trs:
        return ""
    parts = []
    for lang, tr in trs.items():
        name = LANGUAGE_NAMES.get(lang, lang)
        direction = ' dir="rtl"' if lang in RTL_LANGUAGES else ""
        if tr["status"] == "held":
            body = '<span class="held">Held for review in every language</span>'
        elif tr["status"] == "ok":
            body = f'<div lang="{esc(lang)}"{direction}>{esc(tr["text"])}</div><div class="card-meta">Box: {esc(tr.get("node"))}</div>'
        else:
            body = "-"
        parts.append(f'<div class="lang"><strong>{esc(name)}</strong>{body}</div>')
    return f"<details><summary>Translations ({len(trs)})</summary>{''.join(parts)}</details>"


def render_page(report: dict[str, Any], cards: list[dict[str, Any]], site: str, with_positions: bool = True) -> str:
    s = report["summary"]
    items = report["items"]
    ai = report.get("ai")
    period = f"{s['first_vote_date'] or '-'} to {s['last_vote_date'] or '-'}"
    out: list[str] = []
    w = out.append
    w('<!doctype html>\n<html lang="en-CA">\n<head>\n<meta charset="utf-8">\n<meta name="viewport" content="width=device-width,initial-scale=1">\n')
    w(f"<title>CivicBrief: Vancouver City Council votes, {esc(period)}</title>\n<style>{CSS}</style>\n</head>\n<body>\n<div class=\"wrap\">\n")

    w('<section class="win"><div class="titlebar"><span>CivicBrief: Vancouver City Council votes</span>')
    w(f'<span class="title-sub">{esc(period)} &middot; from the City of Vancouver Open Data Portal</span></div><div class="win-body">')
    w('<div class="notice">')
    w(
        f"<p><strong>How to read this page.</strong> Every vote, tally, date and member position comes from the City of Vancouver's "
        f'<a href="{esc(DATASET_URL)}">council voting records</a> ({num(s["individual_votes"])} records), counted in code. '
        "A value the data lacks shows a dash."
        + (" Member names and titles are as the City's data gives them, which can list two members titled Mayor in one roll call." if s.get("members_in_data") else "")
        + "</p>"
    )
    w(
        "<p>An item with one vote shows that vote's decision and tally, in favour and against. An item with several votes shows "
        f"every roll call under it, with its number, time, decision and tally, and its outcome reads &quot;{esc(SEVERAL)}&quot;. "
        "The City's data does not mark which vote is the main motion, so such an item gets its decision from the minutes. "
        "Each item links the meeting's minutes where a curator gave them, and the meeting's records on the open data portal otherwise.</p>"
    )
    if s.get("items_same_heading"):
        w(
            f"<p>{num(s['items_same_heading'])} items share a heading with another item of the same meeting, apart from spelling or capitals. "
            f"Each of them reads &quot;{esc(SEVERAL)}&quot; and links the other, since the data does not say which roll call decided the motion.</p>"
        )
    if ai:
        n_cross, n_same = ai.get("summaries_checked", 0), ai.get("summaries_checked_same_box", 0)
        if n_same:
            checked = (
                "A second call checks each remaining summary against the computed facts, and a failed check holds it too. "
                f"Of the {num(n_cross + n_same)} summaries that passed, {num(n_cross)} were checked on a box other than the one that "
                f"wrote them and {num(n_same)} on the same box."
            )
        else:
            checked = "A second box checks each remaining summary against the computed facts, and a failed check holds it too."
        w(
            "<p>Summaries, categories and translations were written by language models on volunteer community boxes. "
            "A summary that gives an item with several votes an outcome, or contradicts a one-vote item's decision, is held for review "
            f"and a neutral line stands in its place. {checked} A held summary stays held in every language.</p>"
        )
    else:
        w("<p>AI stages were off for this build: the page holds the ledger alone.</p>")
    w("<p>The meeting minutes are the official record of council votes. ")
    w(f'{esc(ATTRIBUTION)} (<a href="{esc(LICENCE_URL)}">licence</a>)</p></div>')

    w('<div class="kpi-grid">')
    w(kpi("meetings", s["meetings"], "Meetings"))
    w(kpi("votes", s["votes"], "Roll-call votes"))
    w(kpi("individual_votes", s["individual_votes"], "Individual votes"))
    w(kpi("items", s["items"], "Agenda items"))
    w(kpi("items_several_votes", s["items_several_votes"], "Items with several votes"))
    if ai:
        w(kpi("ai_tasks", ai["tasks_completed"], "AI tasks completed"))
        w(kpi("boxes", len(ai["credits"]), "Community boxes"))
        w(kpi("checked", ai["summaries_checked"], "Summaries passed a second-box check"))
        if ai.get("summaries_checked_same_box"):
            w(kpi("checked_same_box", ai["summaries_checked_same_box"], "Summaries passed a check on the same box"))
        w(kpi("held", ai["summaries_held"], "Summaries held for review"))
        w(kpi("tokens", ai["tokens"], "Tokens the engines reported"))
        speed = f"{ai['speedup']:.2f}x" if ai["speedup"] is not None else None
        w(kpi("speedup", speed, f"Parallel speedup ({ai['compute_s']:.1f} s compute / {ai['wall_s']:.1f} s wall)"))
    w("</div></div></section>")

    if ai:
        w('<section class="win"><div class="titlebar"><span>Community Compute Credits</span>')
        w(f'<span class="title-sub">{len(ai["credits"])} boxes, credited from X-CT-Box and the response attribution</span></div><div class="win-body"><div class="credit-grid">')
        for c in ai["credits"]:
            w(
                f'<div class="credit-card" data-box="{esc(c["box"])}"><div class="credit-head"><a href="{esc(site)}/hero/{esc(c["box"])}">{esc(c["box"])}</a>'
                f'<span>{c["tasks"]} tasks ({c["share_pct"]:.1f}%)</span></div><div class="credit-meta">{esc(", ".join(c["models"]))} &middot; '
                f'{esc("+".join(c["stages"]))} &middot; {num(c["tokens"])} tokens &middot; avg {c["avg_s"]:.2f} s</div></div>'
            )
        w("</div><h3>Stages, as measured</h3><table><tr><th>Stage</th><th>Completed</th><th>Compute (s)</th><th>Tokens</th><th>Boxes</th></tr>")
        for r in ai["stages"]:
            w(
                f"<tr><td>{esc(r['label'])}</td><td>{r['completed']} / {r['total']}</td><td>{r['seconds']:.1f}</td>"
                f"<td>{num(r['tokens'])}</td><td>{esc(', '.join(r['boxes']) or '-')}</td></tr>"
            )
        w("</table></div></section>")

    for a in report.get("audio") or []:
        syn = a.get("synthesis") or {}
        w(f'<section class="win"><div class="titlebar"><span>Meeting audio: {esc(a["file"])}</span>')
        length = clock(a["seconds"]) if a.get("seconds") is not None else "-"
        w(f'<span class="title-sub">{esc(length)} &middot; {len(a["segments"])} chunks transcribed</span></div><div class="win-body">')
        if syn:
            w(f'<div class="panel"><h3>{esc(syn.get("title") or "-")}</h3><p>{esc(syn.get("summary") or "-")}</p>')
            if syn.get("points"):
                w("<ul>" + "".join(f"<li>{esc(p)}</li>" for p in syn["points"]) + "</ul>")
            w(f'<div class="card-meta">Synthesis by {esc(syn.get("node") or "-")}</div>{translations_block(syn.get("translations") or {})}</div>')
        for seg in a["segments"]:
            dg = seg.get("digest") or {}
            end = clock(seg["end_s"]) if seg.get("end_s") is not None else "-"
            w(
                f'<div class="panel"><strong>{esc(clock(seg["start_s"]))} to {esc(end)}</strong> {esc(dg.get("title") or "")}'
                f'<div class="card-meta">Transcript: {esc(seg.get("node") or "-")} &middot; Digest: {esc(dg.get("node") or "-")}</div>'
                f'<p>{esc(dg.get("summary") or "-")}</p><p><em>{esc(dg.get("takeaway") or "")}</em></p>'
                f'<details><summary>Transcript ({num(seg.get("words"))} words)</summary>{esc(seg.get("text") or "-")}</details></div>'
            )
        w("</div></section>")

    script = report.get("script")
    if script:
        w('<section class="win"><div class="titlebar"><span>Year-in-review script</span>')
        w(f'<span class="title-sub">Script box: {esc(script.get("node") or "-")}</span></div><div class="win-body">')
        if script["status"] == "held":
            w(f'<div class="summary" data-status="held">{esc(script["text"])}</div> <span class="held">Held for review: {esc(script["held_reason"])}</span>')
        else:
            verify = script.get("verify") or {}
            mark = check_mark(verify) if script["status"] == "ok" and verify.get("verdict") == "pass" else ""
            w(f'<div class="script">{esc(script["text"] or "-")}</div>{mark}')
        w(translations_block(script.get("translations") or {}))
        w("</div></section>")

    w('<section class="win"><div class="titlebar"><span>At a glance</span>')
    w(f'<span class="title-sub">{num(s["meetings"])} meetings &middot; {num(s["votes"])} roll calls &middot; {num(s["individual_votes"])} individual votes</span></div><div class="win-body"><div class="two-col">')
    w('<div class="panel"><h3>Roll calls by decision</h3><table><tr><th>Decision</th><th>Roll calls</th></tr>')
    for d, n in s["decisions"].items():
        w(f"<tr><td>{esc(d or '-')}</td><td>{n:,}</td></tr>")
    w("</table>")
    if ai:
        cats = collections.Counter((it["summary"] or {}).get("category") or "-" for it in items)
        w('<h3>Items by category (model-assigned)</h3><table><tr><th>Category</th><th>Items</th></tr>')
        for name, n in cats.most_common():
            w(f"<tr><td>{esc(name)}</td><td>{n:,}</td></tr>")
        w("</table>")
    w('</div><div class="panel"><h3>How each member voted, by roll call</h3>')
    if report["members"]:
        w("<table><tr><th>Member</th><th>Roll calls</th><th>In Favour</th><th>In Opposition</th><th>Absent</th><th>Abstain</th></tr>")
        for m in report["members"]:
            w(
                f"<tr><td>{esc(m['member'])}</td><td>{m['votes']:,}</td><td>{m['In Favour']:,}</td><td>{m['In Opposition']:,}</td>"
                f"<td>{m['Absent']:,}</td><td>{m['Abstain']:,}</td></tr>"
            )
        w("</table>")
    else:
        w("<p>-</p><p class=\"card-meta\">The export holds no council_member field.</p>")
    w("</div></div></div></section>")

    if cards:
        w('<section class="win"><div class="titlebar"><span>Most contested items</span>')
        w(
            f'<span class="title-sub">The {len(cards)} items with the most votes in opposition on any one roll call, newest first among ties</span>'
            '</div><div class="win-body">'
        )
        for n, it in enumerate(cards, 1):
            cat = (it["summary"] or {}).get("category") or "-"
            w(
                f'<article class="card" id="card-{esc(it["id"])}"><div class="card-meta">#{n:02d} &middot; {esc(it["date"])} &middot; '
                f'{esc(it["meeting_type"] or "-")} &middot; <span class="cat-pill">{esc(cat)}</span></div><h4>{esc(it["heading"])}</h4>'
            )
            w(outcome_cell(it))
            w(summary_block(it))
            w(rollcall_table(it))
            for v in it["votes"]:
                opposed = [p["member"] or "-" for p in v["positions"] if p["vote"] == "In Opposition"]
                if opposed:
                    w(f'<div class="card-meta">Vote {esc(v["vote_number"])}, in opposition ({len(opposed)}): {esc(", ".join(opposed))}</div>')
            w(translations_block(it.get("translations") or {}))
            w("</article>")
        w("</div></section>")

    w('<section class="win"><div class="titlebar"><span>Every item, every roll call</span>')
    w(f'<span class="title-sub">{num(s["items"])} items from {num(s["meetings"])} meetings, newest first</span></div><div class="win-body">')
    by_month: dict[str, list[dict[str, Any]]] = collections.OrderedDict()
    for it in items:
        by_month.setdefault(it["date"][:7] or "-", []).append(it)
    for month, its in by_month.items():
        several = sum(1 for it in its if it["several_votes"])
        noun = "item" if len(its) == 1 else "items"
        w(f"<details><summary>{esc(month)} &middot; {len(its)} {noun} ({several} with several votes)</summary>")
        w('<table class="ledger"><thead><tr><th>Date</th><th>Item and summary</th><th>Category</th><th>Outcome</th></tr></thead>')
        for it in its:
            cat = (it["summary"] or {}).get("category") or "-"
            votes_html = rollcall_table(it) if with_positions else re.sub(r"<td><details>.*?</details></td>", "<td>-</td>", rollcall_table(it))
            w(
                f'<tbody class="item" id="item-{esc(it["id"])}"><tr><td class="nowrap">{esc(it["date"])}</td>'
                f'<td><strong>{esc(it["heading"])}</strong>{summary_block(it)}</td><td><span class="cat-pill">{esc(cat)}</span></td>'
                f'<td>{outcome_cell(it)}</td></tr><tr><td></td><td colspan="3">{votes_html}</td></tr></tbody>'
            )
        w("</table></details>")
    w("</div></section>")

    w(
        f'<div class="footer">CivicBrief &middot; generated {esc(report["generated_utc"])} with examples/civic-brief.py on CommunityTokens.org &middot; '
        f"{esc(ATTRIBUTION)}</div>\n</div>\n</body>\n</html>"
    )
    return "".join(out)


# ---------------------------------------------------------------------------------------------
# Main.
# ---------------------------------------------------------------------------------------------


def pick_cards(items: list[dict[str, Any]], top: int) -> list[dict[str, Any]]:
    ranked = sorted(items, key=lambda it: it["date"], reverse=True)
    ranked.sort(key=lambda it: -it["max_opposed"])
    return ranked[: max(0, top)]


def card_summary(s: dict[str, Any], items: list[dict[str, Any]]) -> str:
    """The line the showcase list prints under the card. It says "link the minutes" only for the
    items a curator gave minutes; the others link the meeting's records."""
    several = [it for it in items if it["several_votes"]]
    mapped = sum(1 for it in several if it["minutes_url"])
    head = f"{s['votes']} roll calls under {s['items']} agenda items from the City's open data; "
    n = len(several)
    if n == 0:
        return head + "each item had one roll call."
    if mapped == n:
        return head + f"{n} items with several votes show every roll call and link the minutes."
    if mapped == 0:
        return head + f"{n} items with several votes show every roll call and link the meeting's records."
    return head + f"{n} items with several votes show every roll call; {mapped} link the minutes and {n - mapped} the meeting's records."


def publish(url: str, key: str, payload: dict[str, Any]) -> dict[str, Any]:
    req = urllib.request.Request(
        url,
        data=json.dumps(payload).encode("utf-8"),
        headers={"Authorization": f"Bearer {key}", "Content-Type": "application/json", "User-Agent": "ct-civic-brief/1.0"},
        method="POST",
    )
    try:
        with urllib.request.urlopen(req, timeout=120, context=SSL_CTX) as resp:
            return json.loads(resp.read().decode("utf-8") or "{}")
    except urllib.error.HTTPError as e:
        raise SystemExit(f"publish failed: HTTP {e.code}: {e.read().decode('utf-8', errors='replace')[:300]}") from e


def main() -> int:
    ap = argparse.ArgumentParser(description="Vancouver City Council brief from the City's open data, with AI stages on CommunityTokens.org.")
    src = ap.add_argument_group("data")
    src.add_argument("--city-json", default="", help="Saved export of the council-voting-records dataset (a JSON array of rows)")
    src.add_argument("--from", dest="date_from", default="", help="First vote date, YYYY-MM-DD, to fetch the export from opendata.vancouver.ca")
    src.add_argument("--to", dest="date_to", default="", help="Last vote date, YYYY-MM-DD")
    src.add_argument("--minutes-map", default="", help="JSON object of meeting_id to a minutes URL, filled by a curator")
    ap.add_argument("--out", required=True, help="Output folder for civic-brief.html, civic-brief.json and showcase_payload.json")
    ap.add_argument("--no-ai", action="store_true", help="Build the ledger alone, with no call to the pool")
    pool_args = ap.add_argument_group("pool")
    pool_args.add_argument("--base-url", default=DEFAULT_BASE_URL, help=f"OpenAI-compatible base URL (default {DEFAULT_BASE_URL})")
    pool_args.add_argument("--model", default="auto", help="Chat model for every text stage (default auto: the gateway picks)")
    pool_args.add_argument("--workers", type=int, default=6, help="Parallel workers on the shared queue (default 6)")
    pool_args.add_argument("--max-tokens", type=int, default=600, help="Completion cap per text call (default 600)")
    pool_args.add_argument("--timeout", type=int, default=180, help="HTTP timeout per call in seconds (default 180)")
    pool_args.add_argument("--retries", type=int, default=3, help="Retries on 429, 5xx, network errors and answers cut short (default 3)")
    pool_args.add_argument("--backoff", type=float, default=2.0, help="Seconds before the first retry, growing by as much each time (default 2)")
    pool_args.add_argument(
        "--retry-wait", type=float, default=60.0, help="Seconds to wait before asking once more for each failed summary (default 60, the gateway's rate window)"
    )
    pool_args.add_argument("--limit", type=int, default=0, help="Summarize only the first N items, newest first (0 = all)")
    pool_args.add_argument("--top", type=int, default=30, help="Cards for the most contested items, translated with --languages (default 30)")
    pool_args.add_argument("--languages", default="", help="Comma-separated language codes for translations, such as es,zh-Hant,pa,tl,fa")
    pool_args.add_argument("--no-script", action="store_true", help="Skip the year-in-review script")
    pool_args.add_argument("--audio", nargs="*", default=[], help="Council meeting audio files to transcribe and digest")
    pool_args.add_argument("--chunk-seconds", type=int, default=180, help="Audio chunk length in seconds (default 180)")
    pool_args.add_argument("--whisper-model", default="auto", help="Transcription model (default auto)")
    pool_args.add_argument("--speech", action="store_true", help="Spoken briefs of the script and audio synthesis through /v1/audio/speech")
    pool_args.add_argument("--speech-model", default="auto", help="Speech model (default auto)")
    pool_args.add_argument("--voice", default="af_heart", help="Voice for --speech (default af_heart)")
    pub = ap.add_argument_group("publish")
    pub.add_argument("--publish", action="store_true", help="Send the page to the showcase with the key")
    pub.add_argument("--showcase-url", default=DEFAULT_SHOWCASE_URL, help=f"Showcase endpoint (default {DEFAULT_SHOWCASE_URL})")
    pub.add_argument("--slug", default="civic-brief", help="Showcase id (default civic-brief)")
    pub.add_argument("--publish-partial", action="store_true", help="Publish even when more than one summary in twenty failed")
    args = ap.parse_args()

    if bool(args.city_json) == bool(args.date_from or args.date_to):
        ap.error("give --city-json, or --from and --to")
    if not args.city_json and not (args.date_from and args.date_to):
        ap.error("--from and --to go together")
    key = (os.environ.get("CT_KEY") or os.environ.get("CT_API_KEY") or "").strip()
    if (not args.no_ai or args.publish) and not key:
        warn("Set CT_KEY to a Community Tokens key (CT_API_KEY works too) for the AI stages and --publish.")
        return 2

    if args.city_json:
        rows = load_rows(Path(args.city_json).expanduser())
        source = {"file": Path(args.city_json).name}
    else:
        rows, url = fetch_rows(args.date_from, args.date_to, args.timeout)
        source = {"query": url}
    source.update({"dataset": DATASET_URL, "licence": LICENCE_NAME, "licence_url": LICENCE_URL, "attribution": ATTRIBUTION})
    ledger = build_ledger(rows, load_minutes_map(args.minutes_map))
    s = ledger["summary"]
    log(
        f"[ledger] {s['individual_votes']} individual votes, {s['votes']} roll calls, {s['items']} items "
        f"({s['items_several_votes']} with several votes) in {s['meetings']} meetings"
    )
    for note in ledger["notes"][:20]:
        warn(f"[ledger] {note}")
    items = ledger["items"]
    cards = pick_cards(items, args.top)
    langs = [x.strip() for x in args.languages.split(",") if x.strip()]

    report: dict[str, Any] = {
        "generated_utc": datetime.now(tz=timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "source": source,
        "rule": "Votes group by (meeting_id, vote_number) and items by (meeting_id, agenda_description). "
        f'One vote: its decision and tally (in favour-in opposition). Several votes: every roll call and "{SEVERAL}". '
        "Items of one meeting whose cleaned headings match apart from capitals: the same, and same_heading_as names the other.",
        "summary": s,
        "members": ledger["members"],
        "notes": ledger["notes"],
        "items": items,
        "script": None,
        "audio": [],
        "ai": None,
    }

    if not args.no_ai:
        pool = Pool(args.base_url, key, args.model, args.timeout, args.retries, args.backoff)
        pool.probe()
        wall0 = time.perf_counter()
        todo = items[: args.limit] if args.limit > 0 else items
        log(f"[summary] {len(todo)} items on {args.workers} workers via {args.base_url}")

        def one(item: dict[str, Any]) -> None:
            try:
                item["summary"] = summarize(pool, item, args.max_tokens)
            except Exception as err:  # one item's failure leaves its summary empty, and the run goes on
                item["summary"] = failed_summary(f"{type(err).__name__}: {err}")
            sm = item["summary"]
            tag = f"held: {sm['held_reason']}" if sm["status"] == "held" else sm["status"]
            log(f"[summary] {item['id']} -> {sm['node'] or '-'} | {tag}")

        run_queue(todo, one, args.workers, "summary")
        failed = [it for it in todo if (it["summary"] or {}).get("status") == "error"]
        if failed:
            # The gateway's per-key limit is a rolling minute with no Retry-After, so a burst of 429s
            # outlasts the backoff. One more pass after the wait asks for each failed summary again.
            log(f"[summary] {len(failed)} failed; asking for them once more in {args.retry_wait:g} s")
            time.sleep(max(0.0, args.retry_wait))
            run_queue(failed, one, args.workers, "summary")
        if not args.no_script:
            try:
                report["script"] = year_script(pool, ledger, cards, max(args.max_tokens, 500))
            except Exception as err:  # the page and the JSON still get written
                warn(f"[script] failed: {type(err).__name__}: {err}")
                report["script"] = {"status": "error", "text": "", "draft": "", "node": "", "held_reason": str(err)[:300], "verify": None}
        if args.audio:
            try:
                report["audio"] = run_audio(pool, args.audio, args)
            except Exception as err:  # the page and the JSON still get written
                warn(f"[audio] failed: {type(err).__name__}: {err}")
                report["audio"] = []

        jobs: list[tuple[dict[str, Any], str, str]] = []
        for it in cards:
            sm = it["summary"]
            for lang in langs:
                if sm and sm["status"] == "held":
                    it["translations"][lang] = {"status": "held", "text": "", "node": ""}
                elif sm and sm["status"] == "ok":
                    jobs.append((it["translations"], lang, sm["text"]))
        if report["script"]:
            report["script"]["translations"] = {}
            for lang in langs:
                if report["script"]["status"] == "ok":
                    jobs.append((report["script"]["translations"], lang, report["script"]["text"]))
                elif report["script"]["status"] == "held":
                    report["script"]["translations"][lang] = {"status": "held", "text": "", "node": ""}
        for a in report["audio"]:
            syn = a.get("synthesis") or {}
            if syn.get("summary"):
                for lang in langs:
                    jobs.append((syn["translations"], lang, syn["summary"]))
        if jobs:
            results = run_queue(jobs, lambda j: translate(pool, j[2], j[1], max(args.max_tokens, 800)), args.workers, "translate")
            for (target, lang, _), res in zip(jobs, results):
                target[lang] = res if isinstance(res, dict) else {"status": "error", "text": "", "node": ""}

        if args.speech:
            out_dir = Path(args.out).expanduser().resolve()
            out_dir.mkdir(parents=True, exist_ok=True)
            texts = []
            if report["script"] and report["script"]["status"] == "ok":
                texts.append(("script", report["script"]))
            for n, a in enumerate(report["audio"]):
                if (a.get("synthesis") or {}).get("summary"):
                    texts.append((f"meeting-{n + 1}", a["synthesis"]))
            for name, holder in texts:
                rec, data, ctype = pool.speech(holder.get("text") or holder.get("summary"), args.speech_model, args.voice)
                if rec["ok"] and data:
                    ext = {"audio/mpeg": "mp3", "audio/wav": "wav", "audio/x-wav": "wav", "audio/ogg": "ogg", "audio/flac": "flac", "audio/opus": "opus"}.get(
                        ctype.split(";")[0].strip().lower(), "bin"
                    )
                    fname = f"speech-{name}.{ext}"
                    try:
                        (out_dir / fname).write_bytes(data)
                    except OSError as err:  # the page and the JSON still get written
                        warn(f"[speech] could not save {fname}: {err}")
                        continue
                    holder.setdefault("speech", []).append({"file": fname, "node": rec["node"], "latency_s": rec["latency_s"]})

        wall = time.perf_counter() - wall0
        calls = pool.calls
        ok = [c for c in calls if c["ok"]]
        compute = sum(float(c["latency_s"]) for c in ok)
        toks = [c[k] for c in ok for k in ("prompt_tokens", "completion_tokens") if isinstance(c.get(k), int)]
        summaries = [it["summary"] for it in items if it["summary"]]
        passed = [x for x in summaries if x["status"] == "ok" and (x.get("verify") or {}).get("verdict") == "pass"]
        report["ai"] = {
            "base_url": args.base_url,
            "model": args.model,
            "workers": args.workers,
            "languages": langs,
            "tasks_completed": len(ok),
            "tasks_failed": len(calls) - len(ok),
            "wall_s": round(wall, 2),
            "compute_s": round(compute, 2),
            "speedup": round(compute / wall, 2) if wall > 0 and ok else None,
            "tokens": sum(toks) if toks else None,
            "summaries_asked": len(todo),
            "summaries_checked": sum(1 for x in passed if x["verify"].get("cross_box")),
            "summaries_checked_same_box": sum(1 for x in passed if not x["verify"].get("cross_box")),
            "summaries_held": sum(1 for x in summaries if x["status"] == "held"),
            "summaries_failed": sum(1 for x in summaries if x["status"] == "error"),
            "credits": credits_of(calls),
            "stages": stage_rows(calls),
            "calls": calls,
        }
        report["credits"] = report["ai"]["credits"]

    site = "{0.scheme}://{0.netloc}".format(urllib.parse.urlsplit(args.showcase_url))
    page = render_page(report, cards, site)
    if len(page.encode("utf-8")) > MAX_SHOWCASE_HTML:
        log("[page] over the showcase limit: the full ledger drops member positions (the cards and the JSON keep them)")
        page = render_page(report, cards, site, with_positions=False)
    out_dir = Path(args.out).expanduser().resolve()
    out_dir.mkdir(parents=True, exist_ok=True)
    (out_dir / "civic-brief.json").write_text(json.dumps(report, indent=1, ensure_ascii=False) + "\n", encoding="utf-8")
    (out_dir / "civic-brief.html").write_text(page, encoding="utf-8")

    credits = (report.get("ai") or {}).get("credits") or []
    payload = {
        "slug": args.slug,
        "title": f"CivicBrief: Vancouver council votes {s['first_vote_date']} to {s['last_vote_date']}"[:80],
        "summary": card_summary(s, items)[:200],
        "nodes": [{"box": c["box"], "model": ", ".join(c["models"])[:64], "role": f"{c['tasks']} tasks"[:24]} for c in credits if c["box"] != "unknown"][:24],
        "item_count": s["items"],
        "html": page,
    }
    (out_dir / "showcase_payload.json").write_text(json.dumps(payload, ensure_ascii=False), encoding="utf-8")
    size = len(page.encode("utf-8"))
    log(f"[done] {out_dir / 'civic-brief.html'} ({size / 1024:.0f} KiB), {out_dir / 'civic-brief.json'}")
    if report.get("ai"):
        a = report["ai"]
        speed = f"{a['speedup']:.2f}x" if a["speedup"] is not None else "-"
        log(f"[pool] {a['tasks_completed']} tasks in {a['wall_s']:.1f} s wall, {a['compute_s']:.1f} s compute ({speed}); {a['summaries_held']} summaries held")
        for c in credits:
            log(f"  - {c['box']}: {c['tasks']} tasks ({c['share_pct']}%), {num(c['tokens'])} tokens, avg {c['avg_s']:.2f} s")
    if args.publish:
        if size > MAX_SHOWCASE_HTML:
            warn("the page is over the showcase's 4 MiB limit; it was not published")
            return 1
        ai = report.get("ai") or {}
        lost, asked = ai.get("summaries_failed", 0), ai.get("summaries_asked", 0)
        if asked and lost / asked > MAX_FAILED_SHARE and not args.publish_partial:
            warn(
                f"{lost} of {asked} summaries failed, over one in {round(1 / MAX_FAILED_SHARE)}; the page was not published. "
                "Rerun later, or pass --publish-partial to publish it with those summaries missing."
            )
            return 1
        res = publish(args.showcase_url, key, payload)
        log(f"[publish] {res.get('id', args.slug)}: {res.get('preview_url', '')}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
