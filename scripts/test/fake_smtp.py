"""A loopback stand-in for an SMTP server, for scripts/test/test_alert.sh.

It speaks plain SMTP with AUTH PLAIN or AUTH LOGIN on 127.0.0.1, checks the username and password
drawn at start (and written to DIR/creds alongside the recipient address so the test checks for
leaks), and writes each accepted message to DIR/mails/NNN.

DIR/mode chooses the answer: ok, busy (421 Service not available on MAIL FROM), lost (drops the
connection after EHLO), auth (535 Authentication credentials invalid), refuse (550 Message rejected
after DATA).

Usage: python3 fake_smtp.py DIR     (it listens on a free port and writes it to DIR/port)
"""

import base64
import pathlib
import secrets
import socketserver
import sys

HOME = pathlib.Path(sys.argv[1])
USER = "alert-" + secrets.token_hex(6)
PASS = secrets.token_urlsafe(24)
TO = "steward-" + secrets.token_hex(4) + "@example.invalid"


def unstuff(lines):
    out = []
    for line in lines:
        if line.startswith(".."):
            line = line[1:]
        out.append(line)
    return "\n".join(out)


class Handler(socketserver.StreamRequestHandler):
    def send(self, line):
        self.wfile.write((line + "\r\n").encode())
        self.wfile.flush()

    def handle(self):
        mode = (HOME / "mode").read_text().strip()
        self.send("220 fake-smtp.local ESMTP ready")
        authed = False
        mail_from = ""
        rcpt_to = ""
        while True:
            raw = self.rfile.readline()
            if not raw:
                return
            line = raw.decode(errors="replace").rstrip("\r\n")
            upper = line.upper()
            if upper.startswith("EHLO ") or upper.startswith("HELO "):
                if mode == "lost":
                    return
                self.send("250-fake-smtp.local")
                self.send("250 AUTH PLAIN LOGIN")
            elif upper.startswith("AUTH PLAIN"):
                parts = line.split(" ", 2)
                if len(parts) == 3 and parts[2]:
                    token = parts[2]
                else:
                    self.send("334 ")
                    token = self.rfile.readline().decode(errors="replace").strip()
                try:
                    decoded = base64.b64decode(token).decode()
                    _, u, p = decoded.split("\x00", 2)
                except Exception:
                    u, p = "", ""
                if mode == "auth" or u != USER or p != PASS:
                    self.send("535 5.7.8 Authentication credentials invalid")
                    return
                authed = True
                self.send("235 2.7.0 Authentication succeeded")
            elif upper == "AUTH LOGIN":
                self.send("334 VXNlcm5hbWU6")
                u = base64.b64decode(self.rfile.readline().strip()).decode(errors="replace")
                self.send("334 UGFzc3dvcmQ6")
                p = base64.b64decode(self.rfile.readline().strip()).decode(errors="replace")
                if mode == "auth" or u != USER or p != PASS:
                    self.send("535 5.7.8 Authentication credentials invalid")
                    return
                authed = True
                self.send("235 2.7.0 Authentication succeeded")
            elif upper.startswith("MAIL FROM:"):
                if not authed:
                    self.send("530 5.7.0 Authentication required")
                    return
                if mode == "busy":
                    self.send("421 4.3.2 Service not available")
                    return
                mail_from = line[10:].strip()
                self.send("250 2.1.0 OK")
            elif upper.startswith("RCPT TO:"):
                rcpt_to = line[8:].strip()
                self.send("250 2.1.5 OK")
            elif upper == "DATA":
                self.send("354 Start mail input")
                body_lines = []
                while True:
                    dline = self.rfile.readline()
                    if not dline:
                        return
                    text = dline.decode(errors="replace").rstrip("\r\n")
                    if text == ".":
                        break
                    body_lines.append(text)
                with (HOME / "posts").open("a") as f:
                    f.write(f"{mail_from} -> {rcpt_to} {mode}\n")
                if mode == "refuse":
                    self.send("550 5.7.1 Message rejected")
                else:
                    mails = HOME / "mails"
                    mails.mkdir(exist_ok=True)
                    n = len(list(mails.glob("*")))
                    (mails / f"{n:03}").write_text(unstuff(body_lines))
                    self.send("250 2.0.0 OK queued")
            elif upper == "QUIT":
                self.send("221 Bye")
                return
            elif upper == "RSET":
                mail_from = ""
                rcpt_to = ""
                self.send("250 OK")
            else:
                self.send("502 Command not implemented")


class Server(socketserver.ThreadingMixIn, socketserver.TCPServer):
    allow_reuse_address = True
    daemon_threads = True


server = Server(("127.0.0.1", 0), Handler)
(HOME / "creds").write_text("\n".join([USER, PASS, TO]) + "\n")
(HOME / "smtp.credentials").write_text(
    f"SMTP_USER={USER}\nSMTP_PASS={PASS}\nSMTP_TO={TO}\nSMTP_FROM=alerts@communitytokens.org\n"
)
(HOME / "smtp.credentials").chmod(0o600)
(HOME / "port.new").write_text(str(server.server_address[1]))
(HOME / "port.new").rename(HOME / "port")
server.serve_forever()

