#!/usr/bin/env python3
"""Offline acceptance for the opt-in --isolated-portal binary, on Linux or macOS.

Usage: python3 isolated_portal_smoke.py /absolute/path/to/homehub
Needs Python >=3.9, openssl, ps, pgrep (Linux: pidfd_open/pidfd_send_signal). Uses only ephemeral loopback services,
temporary synthetic keys/accounts, and children this script starts. No LAN
target, privilege, browser, real credential, running service or OS trust change.
"""
import argparse
import contextlib
import http.client
import http.cookies
import http.server
from html.parser import HTMLParser
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import socket
import ssl
import stat
import subprocess
import tempfile
import threading
import time
from urllib.parse import parse_qs, urlencode, urlsplit

HOST = "127.0.0.1"
HUB_NAME = "portal.test"
LIB = "0123456789abcdef0123456789abcdef"
JID = "1234567890abcdef1234567890abcdef"
CODE = "723451"
QB_TEXT = "hh-fixture-q <sample>"
JF_TEXT = "hh-fixture-library"
TITLE = "hh-fixture-movie"


def need(test, message):
    if not test:
        raise RuntimeError(message)


def wait_until(fn, timeout=8):
    end = time.monotonic() + timeout
    while True:
        result = fn()
        if result:
            return result
        if time.monotonic() > end:
            raise RuntimeError("timed out waiting for " + getattr(fn, "__name__", "fixture condition"))
        time.sleep(0.08)


def secure_write(path, data):
    path.write_bytes(data if isinstance(data, bytes) else data.encode())
    path.chmod(0o600)


def make_cert(dir_, name):
    # Each device has its own fixture CA. Verify the complete presentable chain
    # and name; neither the upstream clients nor the runner disable verification.
    p = dir_ / name
    p.mkdir(mode=0o700)
    ext = p / "req.cnf"
    secure_write(ext, """[req]
prompt=no
distinguished_name=dn
[dn]
CN=""" + name + """
[root]
basicConstraints=critical,CA:TRUE
keyUsage=critical,keyCertSign,cRLSign
subjectKeyIdentifier=hash
authorityKeyIdentifier=keyid:always
[leaf]
basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature
extendedKeyUsage=serverAuth
subjectKeyIdentifier=hash
authorityKeyIdentifier=keyid,issuer
subjectAltName=DNS:""" + name + "\n")
    def ossl(*args):
        subprocess.run(["openssl", *args], cwd=p, stdin=subprocess.DEVNULL,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                       timeout=12, check=True)
    for key in ("ca.key", "leaf.key"):
        ossl("ecparam", "-name", "prime256v1", "-genkey", "-noout", "-out", key)
    ossl("req", "-new", "-x509", "-sha256", "-days", "2", "-key", "ca.key",
         "-subj", "/CN=Fixture-" + name, "-config", "req.cnf", "-extensions", "root", "-out", "ca.pem")
    ossl("req", "-new", "-sha256", "-key", "leaf.key", "-config", "req.cnf", "-out", "leaf.csr")
    ossl("x509", "-req", "-sha256", "-days", "1", "-in", "leaf.csr", "-CA", "ca.pem",
         "-CAkey", "ca.key", "-CAcreateserial", "-extfile", "req.cnf", "-extensions", "leaf", "-out", "leaf.pem")
    return p


class FormView(HTMLParser):
    def __init__(self, body):
        super().__init__()
        self.forms, self.actions, self.tags, self.text = {}, [], [], []
        self.nav_ops, self.nav_depth, self.current = set(), 0, None
        self.inline = []
        self.feed(body)
        self.close()

    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        self.tags.append(tag)
        if tag == "script":
            self.inline.append((a.get("src", ""), a.get("nonce", "")))
        if tag == "nav":
            self.nav_depth += 1
        if tag == "form":
            self.current = {"meta": (a.get("method", "get").lower(), a.get("action", "/")), "fields": {}, "ops": []}
            self.actions.append(self.current["meta"])
        if self.current is None:
            return
        if tag in ("input", "button") and a.get("name") == "op" and a.get("value"):
            self.current["ops"].append(a["value"])
            if self.nav_depth:
                self.nav_ops.add(a["value"])
        elif tag == "input" and a.get("type", "").lower() == "hidden" and a.get("name"):
            self.current["fields"][a["name"]] = a.get("value", "")

    def handle_endtag(self, tag):
        if tag == "nav":
            self.nav_depth = max(0, self.nav_depth - 1)
        if tag == "form" and self.current is not None:
            for op in self.current["ops"]:
                self.forms.setdefault(op, dict(self.current["fields"], op=op))
            self.current = None

    def handle_data(self, data):
        self.text.append(data)

    def has_text(self, value):
        return any(value in x for x in self.text)

    def root(self):
        need("nav" in self.tags and "main" in self.tags, "no persistent navigation/main landmarks")
        need({"q.open", "j.open"}.issubset(self.nav_ops), "both device selectors not in nav")
        need("iframe" not in self.tags and "base" not in self.tags, "unexpected embedded document or base rewrite")
        need(self.actions and all(a == ("post", "/") for a in self.actions), "non-root or non-POST device action")


class Fixture:
    def __init__(self, kind, cert, values):
        self.kind, self.v = kind, values
        self.hits, self.bad, self.auth = [], [], ""
        fixture = self
        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, fmt, *args):
                pass

            def do_GET(self):
                self.respond()

            def do_POST(self):
                self.respond()

            def respond(self):
                if self.client_address[0] != HOST:
                    self.send_error(403)
                    return
                try:
                    size = int(self.headers.get("Content-Length", 0))
                    need(0 <= size <= 16384, "unexpected request length")
                    body = self.rfile.read(size) if size else b""
                    result = fixture.handle(self.command, self.path, self.headers, body)
                except Exception as exc:
                    # Only our own check descriptions, never protocol contents.
                    fixture.bad.append(type(exc).__name__ if not isinstance(exc, RuntimeError) else str(exc)[:120])
                    result = (403, b"", {})
                status, payload, headers = result
                if not isinstance(payload, bytes):
                    payload = json.dumps(payload).encode()
                    headers = dict({"Content-Type": "application/json"}, **headers)
                self.send_response(status)
                self.send_header("Content-Length", str(len(payload)))
                for k, v in headers.items():
                    self.send_header(k, v)
                self.end_headers()
                if payload:
                    self.wfile.write(payload)
        self.server = http.server.ThreadingHTTPServer((HOST, 0), Handler)
        self.addr = "%s:%d" % (HOST, self.server.server_port)
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        ctx.minimum_version = ssl.TLSVersion.TLSv1_2
        ctx.load_cert_chain(str(cert / "leaf.pem"), str(cert / "leaf.key"))
        self.server.socket = ctx.wrap_socket(self.server.socket, server_side=True)
        self.thread = threading.Thread(target=self.server.serve_forever, kwargs={"poll_interval": .05}, daemon=True)
        self.thread.start()

    def close(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(2)

    def handle(self, verb, url, h, body):
        parsed = urlsplit(url)
        path, query = parsed.path, parse_qs(parsed.query)
        self.hits.append((verb, path))
        need(not h.get("X-Fixture-Not-For-Device"), "browser header reached device")
        if self.kind == "q":
            need(not h.get("Authorization"), "unexpected qBit Authorization")
            # Existing adapters set Origin to the strictly registered origin.
            need(h.get("Origin") == "https://" + h.get("Host", ""), "qBit origin mismatch")
            if (verb, path) == ("POST", "/api/v2/auth/login"):
                v = parse_qs(body.decode())
                need(v == {"username": ["fixture-q"], "password": [self.v["qpass"]]}, "unexpected qBit login payload")
                need(not h.get("Cookie"), "cookie present on fresh qBit login")
                return (200, b"Ok.", {"Set-Cookie": "SID=%s; Path=/; Secure; HttpOnly" % self.v["sid"]})
            need(h.get("Cookie", "") == "SID=" + self.v["sid"], "wrong qBit cookie")
            if (verb, path) == ("GET", "/api/v2/torrents/info") and query == {"limit": ["50"]}:
                return (200, [{"name": QB_TEXT, "progress": .25, "state": "downloading",
                        "upspeed": 3, "dlspeed": 12, "save_path": self.v["raw"]}], {})
            if (verb, path) == ("GET", "/api/v2/transfer/info") and not query:
                return (200, {"dl_info_speed": 42, "up_info_speed": 7}, {})
            if (verb, path) == ("POST", "/api/v2/auth/logout") and not query:
                return (204, b"", {})
        else:
            auth = h.get("Authorization", "")
            need(not h.get("Cookie") and auth.startswith("MediaBrowser ") and 'DeviceId="' in auth, "unexpected Jellyfin metadata")
            if path in ("/UserViews", "/Items", "/Sessions/Logout"):
                need(self.v["jtoken"] in auth, "Jellyfin token missing")
            else:
                need(self.v["jtoken"] not in auth, "Jellyfin token on unauthenticated operation")
            if (verb, path) == ("POST", "/QuickConnect/Initiate"):
                self.auth = auth
                return (200, {"Secret": self.v["jsecret"], "Code": CODE}, {})
            if (verb, path) == ("GET", "/QuickConnect/Connect"):
                need(query == {"secret": [self.v["jsecret"]]}, "bad Jellyfin poll")
                return (200, {"Authenticated": True}, {})
            if (verb, path) == ("POST", "/Users/AuthenticateWithQuickConnect"):
                need(auth == self.auth and json.loads(body)["Secret"] == self.v["jsecret"], "bad Jellyfin exchange")
                return (200, {"AccessToken": self.v["jtoken"], "User": {"Id": JID}}, {})
            if (verb, path) == ("GET", "/UserViews"):
                return (200, {"Items": [{"Id": LIB, "Name": JF_TEXT, "Type": "CollectionFolder", "Path": self.v["raw"]}], "TotalRecordCount": 1}, {})
            if (verb, path) == ("GET", "/Items") and query.get("parentId") == [LIB]:
                return (200, {"Items": [{"Name": TITLE, "Type": "Movie", "Path": self.v["raw"]}], "TotalRecordCount": 1}, {})
            if (verb, path) == ("POST", "/Sessions/Logout"):
                return (204, b"", {})
        raise RuntimeError("unexpected operation at fixture " + self.kind)

class Gateway:
    def __init__(self, exe, tmp, port, hf, fixtures, v, label):
        self.v, self.port, self.cookies = v, port, []
        self.exe = str(exe.resolve())
        self.addr = "%s:%d" % (HOST, port)
        self.origin = "https://%s:%d" % (HUB_NAME, port)
        self.ctx = ssl.create_default_context(cafile=str(hf / "ca.pem"))
        self.ctx.minimum_version = ssl.TLSVersion.TLSv1_2
        self.bad_markers = list(v.values()) + [f.addr for f in fixtures.values()]
        self.log = tmp / ("gateway-" + label + ".log")
        with self.log.open("wb") as output:
            self.process = subprocess.Popen([str(exe), "--isolated-portal", str(tmp / "conf")],
                cwd=tmp, stdin=subprocess.DEVNULL, stdout=output, stderr=output, start_new_session=True,
                env={"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "HOME": str(tmp), "TMPDIR": str(tmp),
                     "GOMAXPROCS": "2", "LANG": "C"})

    def request(self, method, path="/", form=None, cookie=None, origin=None, accept=None):
        headers = {"Host": self.origin[8:], "X-Fixture-Not-For-Device": "1", "Connection": "close",
                   "Accept": accept or "text/html"}
        if cookie:
            headers["Cookie"] = cookie
        if method == "POST":
            headers.update({"Origin": self.origin if origin is None else origin, "Content-Type": "application/x-www-form-urlencoded"})
        raw = socket.create_connection((HOST, self.port), timeout=8)
        with raw:
            tls = self.ctx.wrap_socket(raw, server_hostname=HUB_NAME)
            with tls:
                conn = http.client.HTTPSConnection(HUB_NAME, self.port, context=self.ctx, timeout=8)
                conn.sock = tls
                conn.request(method, path, urlencode(form).encode() if form is not None else None, headers)
                response = conn.getresponse()
                data = response.read(256 * 1024 + 1)
                need(len(data) <= 256 * 1024, "gateway returned unbounded body")
                body = data.decode()
                all_headers = response.headers
                status = response.status
                conn.close()
        need(not any(s in body for s in self.bad_markers), "fixture private data/upstream address leaked to HTML")
        return status, all_headers, body

    def await_start(self):
        def gateway_ready():
            need(self.process.poll() is None, "isolated gateway exited during startup")
            try:
                return self.request("GET", "/login")[0] == 200
            except (ConnectionRefusedError, ConnectionResetError):
                return False
        wait_until(gateway_ready, 14)

    def login(self):
        code, headers, _ = self.request("POST", "/login", {"password": self.v["hubpass"]})
        need(code == 303 and headers.get("Location") == "/", "login didn't return to exact root")
        jar = http.cookies.SimpleCookie()
        for value in headers.get_all("Set-Cookie") or []:
            jar.load(value)
        items = list(jar.values())
        need(len(items) == 1 and items[0]["secure"] and items[0]["httponly"] and
             str(items[0]["samesite"]).lower() == "strict" and items[0]["path"] == "/", "unexpected session cookie scope")
        cookie = items[0].key + "=" + items[0].value
        self.bad_markers.append(items[0].value)
        self.cookies.append(cookie)
        return cookie

    def home(self, cookie):
        code, header, body = self.request("GET", cookie=cookie)
        need(code == 200, "authenticated root missing")
        page = FormView(body)
        page.root()
        rules = header.get_all("Content-Security-Policy") or []
        need(len(rules) == 1 and "connect-src 'self'" in rules[0] and "frame-ancestors 'none'" in rules[0],
             "unexpected document security policy")
        need(len(page.inline) == 1 and not page.inline[0][0] and len(page.inline[0][1]) > 15
             and ("script-src 'nonce-" + page.inline[0][1] + "'") in rules[0],
             "inline navigation script not authorized by actual response policy")
        return page

    def op(self, c, page, op, edits=None, status=200, render=True):
        need(op in page.forms, "missing operation " + op)
        form = dict(page.forms[op], **(edits or {}))
        code, h, body = self.request("POST", "/", form, c)
        need(code == status, "%s returned %d, expected %d" % (op, code, status))
        need(not h.get("Location") and not h.get("Set-Cookie"), "operation redirected or leaked upstream cookie")
        if render:
            page = FormView(body)
            page.root()
            return page
        return body

    def stop(self):
        if self.process.poll() is None:
            self.process.terminate()
            try:
                self.process.wait(timeout=13)
            except subprocess.TimeoutExpired:
                self.process.kill()
                self.process.wait(timeout=4)
                raise RuntimeError("fixture gateway required forced stop")
        log = self.log.read_bytes()
        need(not any(v.encode() in log for v in self.v.values()), "secret in gateway or child log")

    def children(self):
        raw = subprocess.run(["pgrep", "-P", str(self.process.pid)], stdout=subprocess.PIPE,
                             stderr=subprocess.DEVNULL, text=True, check=False)
        need(raw.returncode in (0, 1), "process discovery unavailable")
        found = {}
        for s in raw.stdout.split():
            if not s.isdigit(): continue
            pid = int(s)
            rsp = subprocess.run(["ps", "-ww", "-o", "ppid=,command=", "-p", s],
                                 stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
            m = re.search(r"^\s*(\d+)\s+.*?\s--isolated-worker\s+([qj])\s*$", rsp.stdout)
            if m and int(m.group(1)) == self.process.pid:
                kind = m.group(2)
                cmd = rsp.stdout.strip().split(None, 1)[1]
                if cmd != self.exe + " --isolated-worker " + kind:
                    continue
                need(os.getpgid(pid) == self.process.pid, "unexpected child process group")
                need(kind not in found, "two workers registered for one device")
                found[kind] = pid
        return found

    def crash_own_worker(self, kind, pid):
        need(self.process.poll() is None and kind == "q", "refusing to signal: fixture gateway stopped or wrong role")
        need(os.getpgid(self.process.pid) == self.process.pid, "fixture gateway not session leader")
        if Path("/proc/self/fd").is_dir():
            # A stable kernel handle closes the check-to-signal PID-reuse race.
            need(hasattr(os, "pidfd_open") and hasattr(signal, "pidfd_send_signal"),
                 "Linux crash check requires Python 3.9+ with pidfd support; nothing was signaled")
            fd = os.pidfd_open(pid)
            try:
                proc = Path("/proc/%d" % pid)
                argv = [os.fsdecode(x) for x in (proc / "cmdline").read_bytes().split(b"\0") if x]
                need(self.children().get(kind) == pid and os.path.samefile(proc / "exe", self.exe)
                     and argv == [self.exe, "--isolated-worker", kind]
                     and os.getpgid(pid) == self.process.pid, "refusing to signal unverified child identity")
                signal.pidfd_send_signal(fd, signal.SIGKILL)
            finally:
                os.close(fd)
        else:
            # macOS has no pidfd. The verified worker cannot change parent for
            # the lifetime of this run; re-check role, full command and group.
            need(self.children().get(kind) == pid and os.getpgid(pid) == self.process.pid,
                 "refusing to signal unverified Mac fixture child")
            os.kill(pid, signal.SIGKILL)


def loop_port():
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind((HOST, 0))
        return s.getsockname()[1]


def pid_alive(pid):
    try:
        os.kill(pid, 0)
        return True
    except ProcessLookupError:
        return False


def linux_ipc(gateway_pid, workers, port):
    """Only read proc entries for newly spawned processes, without opening their IPC."""
    if not Path("/proc/self/fd").is_dir():
        return False
    def fds(pid):
        ids = set()
        for fd in Path("/proc/%d/fd" % pid).iterdir():
            try:
                raw = os.readlink(fd)
            except FileNotFoundError:
                continue
            if raw.startswith("socket:["):
                ids.add(raw[8:-1])
        return ids
    def listens(pid):
        ids, rows = fds(pid), []
        for kind in ("tcp", "tcp6"):
            f = Path("/proc/%d/net/%s" % (pid, kind))
            if f.exists():
                for line in f.read_text().splitlines()[1:]:
                    cols = line.split()
                    if len(cols) >= 10 and cols[3] == "0A" and cols[9] in ids:
                        rows.append(cols[1].upper())
        return rows
    need(listens(gateway_pid) == ["0100007F:%04X" % port], "gateway does not own exactly one loopback TCP listener")
    for kind, pid in workers.items():
        ids = fds(pid)
        paths = []
        for line in Path("/proc/%d/net/unix" % pid).read_text().splitlines()[1:]:
            fields = line.split(maxsplit=7)
            if len(fields) == 8 and fields[6] in ids:
                path = Path(fields[7])
                if path.is_absolute() and path.name == kind + ".sock":
                    paths.append(path)
        distinct = set(paths)
        need(len(distinct) == 1 and not listens(pid), "device worker has TCP listener or private IPC missing")
        path = next(iter(distinct))
        st, parent = path.lstat(), path.parent.lstat()
        need(stat.S_ISSOCK(st.st_mode) and stat.S_IMODE(st.st_mode) == 0o600 and st.st_uid == os.getuid()
             and stat.S_ISDIR(parent.st_mode) and stat.S_IMODE(parent.st_mode) == 0o700 and parent.st_uid == os.getuid(),
             "worker IPC permissions unexpectedly broad")
    return True


def prepare(tmp, port, certs, q, j, v):
    d = tmp / "conf"
    d.mkdir(mode=0o700)
    listen = "%s:%d" % (HOST, port)
    secure_write(d / "native-https.json", json.dumps({"listen": listen, "origin": "https://%s:%d" % (HUB_NAME, port)}))
    secure_write(d / "native-https.crt", (certs["hub"] / "leaf.pem").read_bytes())
    secure_write(d / "native-https.key", (certs["hub"] / "leaf.key").read_bytes())
    secure_write(d / "qbittorrent-ca.pem", (certs["q"] / "ca.pem").read_bytes())
    secure_write(d / "jellyfin-ca.pem", (certs["j"] / "ca.pem").read_bytes())
    secure_write(d / "native-lane.password", v["hubpass"] + "\n")
    target = {"listen": listen, "qbittorrent": {"address": q.addr, "tls_name": "q.test"},
              "jellyfin": {"address": j.addr, "tls_name": "j.test"}}
    secure_write(d / "isolated-devices.json", json.dumps(target))
    return d


def acceptance(binary):
    os.umask(0o077)
    for tool in ("openssl", "pgrep", "ps"):
        need(shutil.which(tool), "missing fixture dependency: " + tool)
    with tempfile.TemporaryDirectory(prefix="hh-smoke-") as td, contextlib.ExitStack() as stack:
        tmp = Path(td).resolve()
        certs = {n: make_cert(tmp, name) for n, name in (("hub", HUB_NAME), ("q", "q.test"), ("j", "j.test"))}
        v = {key: "fx-" + secrets.token_hex(16) for key in ("hubpass", "qpass", "sid", "jsecret", "jtoken", "raw")}
        fixtures = {}
        for n in ("q", "j"):
            fixtures[n] = Fixture(n, certs[n], v)
            stack.callback(fixtures[n].close)
        q, j = fixtures["q"], fixtures["j"]
        port = loop_port()
        d = prepare(tmp, port, certs, q, j, v)
        def launch(label):
            hub = Gateway(binary, tmp, port, certs["hub"], fixtures, v, label)
            stack.callback(hub.stop)
            hub.await_start()
            return hub
        h = launch("trusted")
        code, hdr, _ = h.request("GET")
        need(code == 303 and hdr.get("Location") == "/login", "anonymous root not protected")
        need(h.request("POST", "/login", {"password": "deliberately-incorrect"})[0] == 401, "bad password accepted")
        a, b = h.login(), h.login()
        ap, bp = h.home(a), h.home(b)
        n = len(q.hits) + len(j.hits)
        for status, code in ((h.request("POST", "/", ap.forms["q.open"])[0], 401),
                             (h.request("POST", "/", ap.forms["q.open"], b)[0], 403),
                             (h.request("POST", "/", ap.forms["q.open"], a, origin="https://unrelated.invalid")[0], 403),
                             (h.request("POST", "/", dict(ap.forms["q.open"], url="unused"), a)[0], 400),
                             (h.request("GET", "/p/fixture/", cookie=a)[0], 404)):
            need(status == code, "malformed/unauthenticated action was not rejected")
        need(n == len(q.hits) + len(j.hits), "denied request contacted a device")
        print("PASS authentication, sessions, origin, fixed operations and root-only routing", flush=True)
        aq = h.op(a, ap, "q.open")
        aq = h.op(a, aq, "q.login", {"user": "fixture-q", "password": v["qpass"]})
        aq = h.op(a, aq, "q.read")
        need(aq.has_text(QB_TEXT) and aq.has_text("42 B/s") and not aq.has_text(JF_TEXT) and "sample" not in aq.tags, "wrong or unescaped qBit display")
        code, headers, payload = h.request("POST", "/", aq.forms["q.read"], a, accept="application/json")
        need(code == 200 and headers.get_content_type() == "application/json" and not headers.get("Location"), "typed root action not JSON")
        view = json.loads(payload)
        need(view.get("Tab") == "q" and view["Snapshot"]["tasks"][0]["name"] == QB_TEXT
             and view["Snapshot"]["rates"]["download_bytes_per_second"] == 42, "typed root action did not return qBit snapshot")
        bq = h.op(b, bp, "q.open")
        h.op(b, bq, "q.read", status=409, render=False)
        aj = h.op(a, aq, "j.open")
        aj = h.op(a, aj, "j.pair")
        need(aj.has_text(CODE), "Jellyfin pairing code not rendered")
        time.sleep(5.1)
        aj = h.op(a, aj, "j.poll")
        aj = h.op(a, aj, "j.libraries")
        need(aj.has_text(JF_TEXT) and not aj.has_text(QB_TEXT), "Jellyfin library or isolation missing")
        at = h.op(a, aj, "j.titles")
        need(at.has_text(TITLE), "Jellyfin title not rendered")
        code, headers, payload = h.request("POST", "/", aj.forms["j.titles"], a, accept="application/json")
        need(code == 200 and headers.get_content_type() == "application/json"
             and json.loads(payload).get("Tab") == "j" and TITLE in payload, "typed root action did not return Jellyfin titles")
        bj = h.op(b, bp, "j.open")
        h.op(b, bj, "j.libraries", status=409, render=False)
        need(not q.bad and not j.bad, "fixture HTTP boundary mismatch: " + ",".join(q.bad + j.bad))
        # Never use a PID learned from a server response or file; enumerate,
        # check direct parent and program mode immediately before signaling.
        workers = h.children()
        need(set(workers) == {"q", "j"} and len(set(workers.values()) | {h.process.pid}) == 3, "expected 2 distinct child processes")
        if linux_ipc(h.process.pid, workers, port):
            print("PASS Linux socket ownership: gateway has exactly one loopback TCP listener, two workers have only their private 0600 IPC sockets", flush=True)
        print("PASS fixed-device native operations (qBit task/rate, Jellyfin pairing/library/title), persistent root/nav markup, session and data separation", flush=True)
        need(h.children() == workers, "worker identities changed before fault test")
        h.crash_own_worker("q", workers["q"])
        wait_until(lambda: not pid_alive(workers["q"]))
        h.op(a, at, "q.open", status=502, render=False)
        aj = h.op(a, at, "j.open")
        got = h.op(a, aj, "j.libraries")
        need(got.has_text(JF_TEXT) and h.children() == {"j": workers["j"]}, "peer did not survive with its original session and PID")
        h.stop()
        wait_until(lambda: not pid_alive(workers["j"]))
        print("PASS gateway PID %d, qBit PID %d, Jellyfin PID %d; qBit failure isolated, same Jellyfin PID/session survives, children reaped"
              % (h.process.pid, workers["q"], workers["j"]), flush=True)
        # An operator trust registration for the other, perfectly valid CA
        # never authorizes the qBit endpoint. No fixture receives credentials.
        secure_write(d / "qbittorrent-ca.pem", (certs["j"] / "ca.pem").read_bytes())
        h2 = launch("unknown-ca")
        a2 = h2.login()
        aq = h2.op(a2, h2.home(a2), "q.open")
        before = len(q.hits)
        f = dict(aq.forms["q.login"], user="fixture-q", password=v["qpass"])
        err = h2.request("POST", "/", f, a2)[0]
        need(400 <= err < 600 and len(q.hits) == before, "untrusted upstream CA accepted or reached login")
        aj = h2.op(a2, aq, "j.open")
        aj = h2.op(a2, aj, "j.pair")
        need(aj.has_text(CODE), "unrelated CA change broke correctly registered peer")
        h2.stop()
        need(not q.bad and not j.bad, "invalid upstream operation")
        print("PASS per-device TLS trust: untrusted cert rejected before login; other peer still works", flush=True)
        print("Scope: synthetic loopback upstreams and actual opt-in binary. No live devices, vendor webpages, or browser rendering tested.", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="isolated prototype HomeHub executable")
    args = parser.parse_args()
    binary = args.binary.resolve()
    need(binary.is_file() and os.access(binary, os.X_OK), "executable is missing")
    acceptance(binary)

