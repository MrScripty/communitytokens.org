"""A loopback stand-in for the EC2 metadata address and SNS, for scripts/test/test_alert.sh.

It answers the two metadata reads as IMDSv2 does, and takes a Publish as SNS does: it works out the AWS
Signature Version 4 of the request for itself, and refuses a request that lacks a parameter or names another
topic. The made-up credentials are drawn at the start and written to DIR/creds, where the test reads them to
look for leaks.

DIR/mode chooses the answer: ok, norole, refuse (403 with a body that repeats the session token, as AWS's
signature errors can), busy (503), slow (429), lost (the connection drops with no answer). DIR/posts gets one
line for each Publish, and DIR/mails one file for each that was taken: the subject, an empty line, the message.

Usage: python3 fake_sns.py DIR TOPIC     (it listens on a free port and writes it to DIR/port)
"""

import base64
import hashlib
import hmac
import http.server
import json
import pathlib
import re
import secrets
import sys
import urllib.parse

HOME = pathlib.Path(sys.argv[1])
TOPIC = sys.argv[2]
REGION = TOPIC.split(":")[3]
ROLE = "test-role"
METADATA_TOKEN = secrets.token_urlsafe(24)
CREDS = {
    "Code": "Success",
    "AccessKeyId": "TEST" + secrets.token_hex(8).upper(),
    "SecretAccessKey": base64.b64encode(secrets.token_bytes(30)).decode(),
    "Token": base64.b64encode(secrets.token_bytes(300)).decode(),
    "Expiration": "2099-01-01T00:00:00Z",
}
MUST_SIGN = {"host", "x-amz-date", "x-amz-security-token"}


def mac(key, text):
    return hmac.new(key, text.encode(), hashlib.sha256).digest()


def signature_error(handler, body):
    """Returns why SNS would refuse the request, or None."""
    h = handler.headers
    m = re.fullmatch(
        r"AWS4-HMAC-SHA256 Credential=([^/]+)/(\d{8})/([^/]+)/sns/aws4_request, ?SignedHeaders=([^,]+), ?Signature=([0-9a-f]{64})",
        h.get("Authorization", ""),
    )
    if not m:
        return "IncompleteSignature"
    key_id, day, region, signed, got = m.groups()
    names = signed.split(";")
    if key_id != CREDS["AccessKeyId"] or h.get("x-amz-security-token") != CREDS["Token"]:
        return "InvalidClientTokenId"
    if region != REGION or not MUST_SIGN <= set(names) or names != sorted(names):
        return "IncompleteSignature"
    lines = "".join(f"{n}:{' '.join(h[n].split())}\n" for n in names)
    request = f"{handler.command}\n{handler.path}\n\n{lines}\n{signed}\n{hashlib.sha256(body).hexdigest()}"
    scope = f"{day}/{region}/sns/aws4_request"
    text = f"AWS4-HMAC-SHA256\n{h['x-amz-date']}\n{scope}\n{hashlib.sha256(request.encode()).hexdigest()}"
    k = mac(mac(mac(mac(("AWS4" + CREDS["SecretAccessKey"]).encode(), day), region), "sns"), "aws4_request")
    if not hmac.compare_digest(mac(k, text).hex(), got):
        return "SignatureDoesNotMatch"
    return None


REFUSALS = {
    "refuse": (400, "InvalidParameter"),
    "denied": (403, "AuthorizationError"),
    "gone": (404, "NotFound"),
    "throttled": (400, "Throttling"),
    "expired": (400, "ExpiredToken"),
    "busy": (503, "ServiceUnavailable"),
    "slow": (429, "TooManyRequests"),
}


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, format, *args):  # noqa: A002 - the base class names it
        pass

    def answer(self, status, body=""):
        data = body.encode()
        self.send_response(status)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def refuse(self, status, code):
        self.answer(status, f"<ErrorResponse><Error><Type>Sender</Type><Code>{code}</Code><Message>{CREDS['Token']}</Message></Error></ErrorResponse>")

    def do_GET(self):
        mode = (HOME / "mode").read_text().strip()
        base = "/latest/meta-data/iam/security-credentials/"
        if self.headers.get("X-aws-ec2-metadata-token") != METADATA_TOKEN:
            self.answer(401)
        elif mode == "norole":
            self.answer(404)
        elif self.path == base:
            self.answer(200, ROLE)
        elif self.path == base + ROLE:
            self.answer(200, json.dumps(CREDS, indent=2))
        else:
            self.answer(404)

    def do_PUT(self):
        self.rfile.read(int(self.headers.get("Content-Length") or 0))
        if self.path == "/latest/api/token" and self.headers.get("X-aws-ec2-metadata-token-ttl-seconds"):
            self.answer(200, METADATA_TOKEN)
        else:
            self.answer(400)

    def do_POST(self):
        mode = (HOME / "mode").read_text().strip()
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        why = signature_error(self, body)
        asked = urllib.parse.parse_qs(body.decode(), strict_parsing=True)
        with (HOME / "posts").open("a") as f:
            f.write(f"{why or 'signed'}\n")
        if why:
            self.refuse(403, why)
        elif mode in REFUSALS:
            self.refuse(*REFUSALS[mode])
        elif mode == "lost":
            self.close_connection = True
            self.connection.close()
        elif asked.get("Action") != ["Publish"] or asked.get("Version") != ["2010-03-31"] or asked.get("TopicArn") != [TOPIC]:
            self.refuse(400, "InvalidParameter")
        else:
            n = len(list(HOME.glob("mails/*")))
            (HOME / "mails").mkdir(exist_ok=True)
            (HOME / "mails" / f"{n:03}").write_text(asked["Subject"][0] + "\n\n" + asked["Message"][0])
            self.answer(200, "<PublishResponse/>")


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
(HOME / "creds").write_text("\n".join([METADATA_TOKEN, CREDS["AccessKeyId"], CREDS["SecretAccessKey"], CREDS["Token"]]) + "\n")
(HOME / "port.new").write_text(str(server.server_port))
(HOME / "port.new").rename(HOME / "port")
server.serve_forever()
