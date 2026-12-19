"""Synthetic native-upstream pages. No socket, network URL, cookie or file input."""
from html import escape

ORIGIN = "http://viewport-fixture.invalid"
DEVICES = {"router": "演示路由", "storage": "演示存储"}
SIZE = {"width": 960, "height": 540}
CSP = ("default-src 'none'; script-src 'self'; style-src 'self'; "
       "connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")

CSS = """*{box-sizing:border-box}body{background:#eef3f8;color:#183047;font:24px sans-serif;padding:28px}
h1{margin:0 0 18px}a,button{font:inherit;display:inline-block;padding:10px 16px;border-radius:8px;background:#225a91;color:white;border:0;text-decoration:none;margin:0 6px 8px 0}p{margin:12px 0}"""

SCRIPT = """const q = id => document.getElementById(id);
const marker = document.body.dataset.device;
q("owner").textContent = localStorage.getItem("device") || "未设置";
q("save").onclick = async () => {
 const v = await fetch("/api/status"); const js = await v.json();
 localStorage.setItem("device", js.label); q("owner").textContent=js.label;
 q("rpc").textContent = js.label + " RPC 正常";
};
q("signin").onclick=async()=>{
 const r=await fetch("/login",{method:"POST"});
 q("login").textContent = r.ok ? "模拟会话已建立" : "失败";
};
const ws = new WebSocket(location.origin.replace("http:", "ws:")+"/events");
ws.onmessage=e=>q("signal").textContent=e.data;
window.demoReady=true;"""

def doc(device, path):
    label = escape(DEVICES[device])
    title = ("仪表板" if path == "/dashboard" else "首页")
    return f'''<!doctype html><html lang="zh"><meta charset="utf-8"><title>{label} · {title}</title>
<link rel="stylesheet" href="/style.css"><body data-device="{label}"><h1>{label} · {title}</h1>
<a href="/dashboard">打开仪表板</a><button id="signin">模拟登录</button><button id="save">读取状态</button>
<p>设备存储：<b id="owner">未设置</b></p><p id="rpc">等待 RPC</p><p id="login">尚未登录</p><p id="signal">等待消息</p>
<script src="/app.js"></script></body></html>'''

async def render_route(route, device):
    # Exact URL + method switch. Never route.continue_() or route.fetch().
    from urllib.parse import urlsplit
    import json
    u=urlsplit(route.request.url)
    if u.scheme!="http" or u.netloc!="viewport-fixture.invalid" or u.query or u.fragment:
        await route.abort()
        return
    verb, p=route.request.method, u.path
    hdr={"cache-control":"no-store","content-security-policy":CSP,"x-frame-options":"DENY","x-content-type-options":"nosniff"}
    if verb=="GET" and p in ("/", "/dashboard"):
        typ, body="text/html; charset=utf-8",doc(device,p)
    elif verb=="GET" and p=="/style.css":
        typ, body="text/css",CSS
    elif verb=="GET" and p=="/app.js":
        typ, body="application/javascript; charset=utf-8",SCRIPT
    elif verb=="GET" and p=="/api/status":
        typ, body="application/json",json.dumps({"label":DEVICES[device]},ensure_ascii=False)
    elif verb=="POST" and p=="/login":
        hdr["set-cookie"]=f"fixture_session={device}; Path=/; HttpOnly; SameSite=Strict"
        typ, body="text/plain","ok"
    else:
        await route.fulfill(status=404,body="",headers=hdr)
        return
    await route.fulfill(status=200,content_type=typ,body=body,headers=hdr)

async def ws_route(ws, device):
    if ws.url=="ws://viewport-fixture.invalid/events":
        ws.send(DEVICES[device]+" WS 正常") # virtual socket, never connects upstream
    else:
        await ws.close(code=1008,reason="fixture scope")
