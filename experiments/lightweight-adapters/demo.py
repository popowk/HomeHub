"""Two TLS fixture services and one local-only portal. No real device credentials."""
import argparse, contextlib, hashlib, hmac, json, os, secrets, ssl, subprocess, tempfile, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from gateway import Device, Gateway, ROUTES

@contextlib.contextmanager
def serve(server):
    t=threading.Thread(target=server.serve_forever,kwargs={"poll_interval":0.05},daemon=True)
    t.start()
    try: yield server
    finally: server.shutdown(); server.server_close(); t.join()

def certs(root):
    args=["openssl","req","-x509","-newkey","rsa:2048","-nodes","-sha256","-days","1"]
    def run(args): subprocess.run(args,cwd=root,check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=12)
    run([*args,"-subj","/CN=HomeHub temporary fixture CA","-addext","basicConstraints=critical,CA:TRUE","-addext","keyUsage=critical,keyCertSign,cRLSign","-keyout","ca.key","-out","ca.pem"])
    run(["openssl","req","-new","-newkey","rsa:2048","-nodes","-sha256","-subj","/CN=HomeHub fixture","-keyout","server.key","-out","leaf.csr"])
    (root/"extensions").write_text("basicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\nsubjectAltName=IP:127.0.0.1\n")
    run(["openssl","x509","-req","-in","leaf.csr","-CA","ca.pem","-CAkey","ca.key","-CAcreateserial","-days","1","-sha256","-extfile","extensions","-out","server.pem"])

class FixtureHandler(BaseHTTPRequestHandler):
    def log_message(self,*args): pass
    def do_GET(self):
        svc=self.server
        svc.seen+=1
        if self.path!=ROUTES[svc.kind]: self.send_error(404);return
        auth=self.headers.get("Cookie","")
        # Validate a high-entropy, per-portal-session mock qB SID; no shared password or user cookie.
        if svc.kind=="qbit":
            token=auth.removeprefix("SID="); pieces=token.split(".")
            if len(pieces)!=2 or not hmac.compare_digest(hmac.new(svc.key,pieces[0].encode(),"sha256").hexdigest(),pieces[1]):
                self.send_error(403);return
        elif auth: self.send_error(403);return
        status,mime,payload=svc.response
        buf=payload if isinstance(payload,bytes) else json.dumps(payload,ensure_ascii=False).encode()
        self.send_response(status);self.send_header("Content-Type",mime);self.send_header("Content-Length",str(len(buf)))
        self.send_header("Set-Cookie","UNKNOWN_FIXTURE_COOKIE=not-for-portal")
        if status==302: self.send_header("Location",svc.redirect_to)
        self.end_headers();self.wfile.write(buf)

@contextlib.contextmanager
def lab(port=0):
    with contextlib.ExitStack() as stack:
        root=Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="hh-fixture-")))
        certs(root)
        key=secrets.token_bytes(32); upstream={}; devices={}
        def vault(sid,kind):
            if kind!="qbit": return None
            random=secrets.token_urlsafe(24)
            return random+"."+hmac.new(key,random.encode(),"sha256").hexdigest()
        defaults={"qbit":[{"name":"公开演示资料","progress":0.42,"state":"downloading","hash":"hidden-hash"}],"jellyfin":{"ServerName":"客厅媒体库","Version":"10.11.0","Id":"hidden-device-id"}}
        for kind in ROUTES:
            svc=ThreadingHTTPServer(("127.0.0.1",0),FixtureHandler)
            svc.kind=kind;svc.seen=0;svc.key=key;svc.response=(200,"application/json",defaults[kind]);svc.redirect_to="/never"
            ctx=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER);ctx.load_cert_chain(root/"server.pem",root/"server.key")
            svc.socket=ctx.wrap_socket(svc.socket,server_side=True)
            upstream[kind]=stack.enter_context(serve(svc))
            devices[kind]=Device(kind,"127.0.0.1",svc.server_port,str(root/"ca.pem"))
        login=secrets.token_urlsafe(20)
        portal=stack.enter_context(serve(Gateway(devices,login,vault,port)))
        yield portal, upstream, login

if __name__=="__main__":
    parser=argparse.ArgumentParser(description="本机只读双设备接口演示；不连接任何真实设备")
    parser.add_argument("--port",default=0,type=int,help="仅监听 127.0.0.1，默认使用空闲端口")
    a=parser.parse_args()
    with lab(a.port) as (srv, _, login):
        print("HomeHub 本机演示："+srv.origin+"/\n临时口令："+login+"\n按 Ctrl+C 结束",flush=True)
        try: threading.Event().wait()
        except KeyboardInterrupt: pass
