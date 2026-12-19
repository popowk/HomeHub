"""HomeHub protocol adapter kernel. No request supplies a target URL or a remote path."""
from __future__ import annotations

import hashlib
import hmac
import http.client
import ipaddress
import json
import math
import secrets
import ssl
import threading
import time
from dataclasses import dataclass
from http import HTTPStatus
from http.cookies import SimpleCookie
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

MAX_UPSTREAM = 128 * 1024
ROUTES = {"qbit": "/api/v2/torrents/info?limit=50", "jellyfin": "/System/Info/Public"}
class Error(Exception):
    def __init__(self, status, code):
        super().__init__(code)
        self.status, self.code = status, code

def clean_text(v, cap):
    if not isinstance(v, str) or len(v) > cap or any(ord(c)<32 for c in v):
        raise ValueError("unexpected text")
    return v

@dataclass(frozen=True)
class Device:
    kind: str
    host: str
    port: int
    ca: str
    def __post_init__(self):
        if self.kind not in ROUTES or not ipaddress.ip_address(self.host).is_loopback or not 1 <= self.port <= 65535:
            raise ValueError("only named local fixtures are allowed in this build")
    def read(self, sid=None):
        ctx = ssl.create_default_context(cafile=self.ca)
        conn = http.client.HTTPSConnection(self.host, self.port, timeout=3, context=ctx)
        try:
            headers = {"Accept": "application/json", "Accept-Encoding": "identity"}
            if self.kind == "qbit" and sid is not None:
                # sid is generated and supplied exclusively by the server's fixture vault.
                headers["Cookie"] = "SID=" + sid
            conn.request("GET", ROUTES[self.kind], headers=headers)
            res = conn.getresponse()
            if res.status in (401,403):
                raise Error(502,"device_auth")
            if res.status != 200 or res.headers.get_content_type() != "application/json" or res.getheader("Content-Encoding","identity").lower() != "identity":
                raise Error(502,"device_response")
            raw = res.read(MAX_UPSTREAM + 1)
            if len(raw) > MAX_UPSTREAM:
                raise Error(502,"device_size")
            value = json.loads(raw)
            if self.kind == "jellyfin":
                return {"name":clean_text(value["ServerName"],160),"version":clean_text(value["Version"],60)}
            if not isinstance(value,list) or len(value)>50:
                raise ValueError("unexpected list")
            rows = []
            for row in value:
                p=row["progress"]
                if type(p) not in (int,float) or not math.isfinite(p) or not 0<=p<=1:
                    raise ValueError("invalid progress")
                rows.append({"name":clean_text(row["name"],512),"progress":round(100*p),"state":clean_text(row["state"],64)})
            return {"transfers":rows}
        except ssl.SSLCertVerificationError:
            raise Error(502,"device_tls") from None
        except (OSError,http.client.HTTPException):
            raise Error(502,"device_unreachable") from None
        except (ValueError,KeyError,TypeError,ArithmeticError,RecursionError):
            raise Error(502,"device_format") from None
        finally:
            conn.close()

class Sessions:
    """Tokens are random, server issued, not self-asserted browser device names."""
    def __init__(self, secret, vault, clock=time.monotonic):
        self.secret=hashlib.sha256(secret.encode()).digest()
        self.vault=vault
        self.lock=threading.Lock()
        self.clock=clock
        self.sessions={}
    def _active(self,sid):
        rec=self.sessions.get(sid)
        if rec and rec["expires"]>self.clock(): return rec
        self.sessions.pop(sid,None)
        raise Error(401,"session_expired")
    def login(self, supplied):
        if not isinstance(supplied,str) or not hmac.compare_digest(hashlib.sha256(supplied.encode()).digest(),self.secret):
            raise Error(401,"invalid_login")
        with self.lock:
            n=self.clock()
            self.sessions={k:v for k,v in self.sessions.items() if v["expires"]>n}
            if len(self.sessions)>=128: raise Error(429,"sessions_full")
            sid=secrets.token_urlsafe(32)
            self.sessions[sid]={"expires":n+900,"token":None,"device":None,"cred":None}
            return sid
    def open(self,sid,dev):
        if type(dev) is not str or dev not in ROUTES: raise Error(400,"unknown_device")
        with self.lock:
            rec=self._active(sid)
            key=secrets.token_urlsafe(32)
            rec.update(token=key,device=dev,cred=self.vault(sid,dev))
            return key
    def resolve(self,sid,key):
        with self.lock:
            rec=self._active(sid)
            if not isinstance(key,str) or not isinstance(rec["token"],str) or not hmac.compare_digest(rec["token"].encode(),key.encode()):
                raise Error(403,"invalid_view")
            return rec["device"],rec["cred"]
    def close(self,sid):
        with self.lock:
            self._active(sid); del self.sessions[sid]

class Gateway(ThreadingHTTPServer):
    daemon_threads=True
    def __init__(self,devs, login_key,vault,port=0):
        if set(devs)!=set(ROUTES) or any(k!=v.kind for k,v in devs.items()):
            raise ValueError("requires fixed registry")
        super().__init__(("127.0.0.1",port), Handler)
        self.devices=dict(devs)
        self.state=Sessions(login_key,vault)
        self.hostport="127.0.0.1:%d" % self.server_port
        self.origin="http://"+self.hostport
        self.page=Path(__file__).with_name("index.html").read_text(encoding="utf-8")

class Handler(BaseHTTPRequestHandler):
    protocol_version="HTTP/1.0"
    def setup(self):
        super().setup(); self.connection.settimeout(6)
    def log_message(self, *args): pass
    def _out(self,status,body,ctype="application/json; charset=utf-8",cookie=None,nonce=None):
        if not isinstance(body,bytes):
            body=json.dumps(body,ensure_ascii=False,allow_nan=False).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type",ctype)
        self.send_header("Content-Length",str(len(body)))
        self.send_header("Cache-Control","no-store")
        self.send_header("Referrer-Policy","no-referrer")
        self.send_header("X-Content-Type-Options","nosniff")
        policy="default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; connect-src 'self'"
        if nonce: policy+=f"; script-src 'nonce-{nonce}'; style-src 'nonce-{nonce}'"
        self.send_header("Content-Security-Policy",policy)
        if cookie: self.send_header("Set-Cookie",cookie)
        self.end_headers(); self.wfile.write(body)
    def _base(self):
        if self.headers.get_all("Host") != [self.server.hostport]: raise Error(421,"wrong_host")
        if self.path!="/": raise Error(404,"not_found")
    def do_GET(self):
        try:
            self._base()
            nonce=secrets.token_urlsafe(20)
            self._out(200,self.server.page.replace("__NONCE__",nonce).encode(),"text/html; charset=utf-8",nonce=nonce)
        except Error as err: self._out(err.status,{"error":err.code})
    def do_POST(self):
        try:
            self._base()
            if self.headers.get_all("Origin")!=[self.server.origin]: raise Error(403,"wrong_origin")
            if self.headers.get_content_type()!="application/json": raise Error(415,"json_required")
            lengths=self.headers.get_all("Content-Length")
            if self.headers.get("Transfer-Encoding") or not lengths or len(lengths)!=1 or not lengths[0].isascii() or not lengths[0].isdecimal():
                raise Error(400,"length_required")
            n=int(lengths[0])
            if not 0<n<=2048: raise Error(413,"body_size")
            body=json.loads(self.rfile.read(n))
            fields={"login":{"op","key"},"open":{"op","device"},"read":{"op","view"},"logout":{"op"}}
            if not isinstance(body,dict) or type(body.get("op"))!=str or fields.get(body["op"])!=set(body):
                raise Error(400,"invalid_command")
            op=body["op"]; st=self.server.state
            if op=="login":
                sid=st.login(body["key"])
                self._out(200,{"ok":True},cookie="HH="+sid+"; HttpOnly; SameSite=Strict; Path=/"); return
            c=SimpleCookie(); c.load(self.headers.get("Cookie",""))
            sid=c["HH"].value if "HH" in c else None
            if op=="open":
                self._out(200,{"view":st.open(sid,body["device"])}); return
            if op=="logout":
                st.close(sid)
                self._out(200,{"ok":True},cookie="HH=; Max-Age=0; Path=/; HttpOnly; SameSite=Strict"); return
            dev,cred=st.resolve(sid,body["view"])
            view=self.server.devices[dev].read(cred)
            # Do not release an earlier response after the session switched devices.
            st.resolve(sid,body["view"])
            self._out(200,{"device":dev,"data":view})
        except Error as err: self._out(err.status,{"error":err.code})
        except (ValueError,TypeError,UnicodeError,RecursionError): self._out(400,{"error":"invalid_json"})
