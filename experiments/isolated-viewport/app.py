"""Loopback-only interactive isolation pilot, strictly synthetic targets."""
import argparse, asyncio, json, secrets, time
from pathlib import Path
from dataclasses import dataclass, field
from aiohttp import web
from playwright.async_api import async_playwright, Error as BrowserError
from fixtures import DEVICES, SIZE, ORIGIN, render_route, ws_route

PORTAL = Path(__file__).with_name("portal.html").read_text()
KEYS={"Tab","Enter","Escape","ArrowDown","ArrowUp","ArrowLeft","ArrowRight","Space"}
MAX_OWNERS=8
MAX_VIEWS=8
MAX_OWNER_VIEWS=4
TTL=600
COOKIE="hh_fixture"
STATE=web.AppKey("state", object)

@dataclass
class View:
    ctx: object
    page: object
    device: str
    revoked: bool=False
    lock: asyncio.Lock=field(default_factory=asyncio.Lock)
@dataclass
class Owner:
    views: dict=field(default_factory=dict)
    valid: bool=True
    seen: float=field(default_factory=time.monotonic)

class Pool:
    def __init__(self,browser):
        self.browser=browser
        self.owners={}
        self.lock=asyncio.Lock()
    def owner(self, cookie):
        o=self.owners.get(cookie)
        if o and o.valid and time.monotonic()-o.seen<TTL:
            o.seen=time.monotonic()
            return o
        return None
    def fresh(self):
        if len(self.owners)>=MAX_OWNERS:
            raise web.HTTPTooManyRequests()
        t=secrets.token_urlsafe(32)
        self.owners[t]=Owner()
        return t
    async def open(self,o,device):
        async with self.lock:
            if not o.valid: raise web.HTTPForbidden()
            if len(o.views)>=MAX_OWNER_VIEWS or sum(len(x.views) for x in self.owners.values())>=MAX_VIEWS:
                raise web.HTTPTooManyRequests()
            ctx=await self.browser.new_context(viewport=SIZE,accept_downloads=False,service_workers="block",
                                               permissions=[],java_script_enabled=True)
            try:
                await ctx.route("**/*",lambda route: render_route(route,device))
                await ctx.route_web_socket("**/*",lambda ws: ws_route(ws,device))
                page=await ctx.new_page()
                ctx.on("page",lambda p: asyncio.ensure_future(p.close()) if p!=page else None)
                page.on("dialog",lambda d: asyncio.ensure_future(d.dismiss()))
                await page.goto(ORIGIN+"/",wait_until="load",timeout=6000)
                token=secrets.token_urlsafe(24)
                o.views[token]=View(ctx,page,device)
                return token
            except BaseException:
                await ctx.close()
                raise
    async def closev(self,o,token):
        async with self.lock:
            v=o.views.pop(token,None)
            if v is None: raise web.HTTPNotFound()
            v.revoked=True
        async with v.lock: await v.ctx.close()
    async def logout(self,cookie):
        async with self.lock:
            o=self.owners.pop(cookie,None)
            if not o: return
            o.valid=False
            closed=list(o.views.values())
            o.views.clear()
            for v in closed: v.revoked=True
        for v in closed:
            async with v.lock: await v.ctx.close()
    async def prune(self):
        t=time.monotonic()
        for k in [k for k,o in self.owners.items() if t-o.seen>=TTL]:
            await self.logout(k)

def is_num(n,hi): return type(n) is int and 0<=n<hi

@web.middleware
async def protected(req,handler):
    tr=req.transport
    peer=tr.get_extra_info("peername") if tr else None
    here=tr.get_extra_info("sockname") if tr else None
    if not here or not peer or peer[0]!="127.0.0.1" or here[0]!="127.0.0.1":
        raise web.HTTPForbidden()
    host=f"127.0.0.1:{here[1]}"
    if req.headers.get("Host")!=host or req.raw_path!="/":
        raise web.HTTPNotFound()
    if req.method=="POST":
        if req.headers.get("Origin")!="http://"+host or req.headers.get("X-HH-Viewport")!="1":
            raise web.HTTPForbidden()
        if req.content_type!="application/json": raise web.HTTPUnsupportedMediaType()
    try:
        result=await handler(req)
    except BrowserError:
        raise web.HTTPBadGateway(text="模拟渲染未完成，请重新打开。") from None
    result.headers.update({"Cache-Control":"no-store","Referrer-Policy":"no-referrer",
                           "X-Content-Type-Options":"nosniff","X-Frame-Options":"DENY",
                           "Permissions-Policy":"camera=(), microphone=(), geolocation=(), clipboard-read=(), clipboard-write=()"})
    return result

async def portal(req):
    pool=req.app[STATE]
    await pool.prune()
    nonce=secrets.token_urlsafe(18)
    r=web.Response(text=PORTAL.replace("{{NONCE}}",nonce),content_type="text/html")
    r.headers["Content-Security-Policy"]=(f"default-src 'none'; script-src 'nonce-{nonce}'; "
        f"style-src 'nonce-{nonce}'; img-src blob:; connect-src 'self'; "
        "frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
    if not pool.owner(req.cookies.get(COOKIE)):
        # Not a production login; synthetic fixture only, fixed loopback listener.
        r.set_cookie(COOKIE,pool.fresh(),httponly=True,samesite="Strict",path="/")
    return r

async def action(req):
    pool=req.app[STATE]
    c=req.cookies.get(COOKIE); o=pool.owner(c)
    if not o: raise web.HTTPUnauthorized()
    try: data=await req.json()
    except (ValueError,UnicodeDecodeError): raise web.HTTPBadRequest()
    if not isinstance(data,dict): raise web.HTTPBadRequest()
    op=data.get("op")
    if op=="open" and set(data)=={"op","device"} and isinstance(data["device"],str) and data["device"] in DEVICES:
        return web.json_response({"view":await pool.open(o,data["device"])})
    if op=="logout" and set(data)=={"op"}:
        await pool.logout(c); r=web.Response(status=204); r.del_cookie(COOKIE,path="/"); return r
    if op not in ("frame","event","close"): raise web.HTTPBadRequest()
    token=data.get("view")
    if type(token)!=str or len(token)>64: raise web.HTTPBadRequest()
    v=o.views.get(token)
    if not v: raise web.HTTPNotFound()
    if op=="close" and set(data)=={"op","view"}:
        await pool.closev(o,token); return web.Response(status=204)
    async with v.lock:
        if v.revoked or not o.valid: raise web.HTTPGone()
        if op=="event":
            e=data.get("event")
            if set(data)!={"op","view","event"} or not isinstance(e,dict): raise web.HTTPBadRequest()
            if set(e)=={"kind","x","y"} and e["kind"]=="click" and is_num(e["x"],SIZE["width"]) and is_num(e["y"],SIZE["height"]):
                await v.page.mouse.click(e["x"],e["y"])
            elif set(e)=={"kind","key"} and e["kind"]=="key" and isinstance(e["key"],str) and e["key"] in KEYS:
                await v.page.keyboard.press(e["key"])
            elif set(e)=={"kind","dy"} and e["kind"]=="wheel" and type(e["dy"]) is int and -500<=e["dy"]<=500:
                await v.page.mouse.wheel(0,e["dy"])
            else: raise web.HTTPBadRequest()
        elif op!="frame" or set(data)!={"op","view"}: raise web.HTTPBadRequest()
        # Never exports document HTML, JS, network logs, typed values or cookies.
        shot=await v.page.screenshot(type="png",timeout=5000)
        if v.revoked or not o.valid: raise web.HTTPGone()
        return web.Response(body=shot,content_type="image/png")

def make_app(browser):
    app=web.Application(client_max_size=2048,middlewares=[protected])
    app[STATE]=Pool(browser)
    app.router.add_get("/",portal,allow_head=False)
    app.router.add_post("/",action)
    async def housekeeping(a):
        p=a[STATE]
        async def loop():
            while True:
                await asyncio.sleep(45)
                await p.prune()
        task=asyncio.create_task(loop())
        yield
        task.cancel()
        await asyncio.gather(task,return_exceptions=True)
        for k in list(p.owners): await p.logout(k)
    app.cleanup_ctx.append(housekeeping)
    return app

async def start_browser(pw,chrome=None):
    opts=dict(headless=True,chromium_sandbox=True)
    if chrome: opts["executable_path"]=chrome
    # Uses Playwright's private driver pipe. No debug listener or persistent profile.
    return await pw.chromium.launch(**opts)

async def main(port,chrome):
    async with async_playwright() as pw:
        browser=await start_browser(pw,chrome)
        try:
            r=web.AppRunner(make_app(browser),access_log=None)
            await r.setup()
            try:
                s=web.TCPSite(r,"127.0.0.1",port); await s.start()
                print(f"Open http://127.0.0.1:{r.addresses[0][1]}/ (synthetic fixtures only)",flush=True)
                await asyncio.Event().wait()
            finally: await r.cleanup()
        finally: await browser.close()

if __name__=="__main__":
    ap=argparse.ArgumentParser()
    ap.add_argument("--port",type=int,default=0)
    ap.add_argument("--chrome",help="Path to a trusted, installed Chromium executable")
    args=ap.parse_args()
    try: asyncio.run(main(args.port,args.chrome))
    except KeyboardInterrupt: pass
