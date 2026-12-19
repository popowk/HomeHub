"""Run locally: PYTHONDONTWRITEBYTECODE=1 python test_viewport.py --chrome /path/to/chromium"""
import argparse, asyncio, hashlib
from urllib.parse import urlsplit
from aiohttp import web, ClientSession, CookieJar
from yarl import URL
from playwright.async_api import async_playwright
from app import make_app, STATE, COOKIE, start_browser
from fixtures import DEVICES, ORIGIN

async def run(path):
    checked=[]
    def done(s): checked.append(s); print("PASS",s,flush=True)
    async with async_playwright() as pw:
        browser=await start_browser(pw,path)
        try:
            app=make_app(browser); runner=web.AppRunner(app,access_log=None)
            await runner.setup(); site=web.TCPSite(runner,"127.0.0.1",0); await site.start()
            base=f"http://127.0.0.1:{runner.addresses[0][1]}"; url=base+"/"
            async with ClientSession(cookie_jar=CookieJar(unsafe=True),trust_env=False) as a, ClientSession(cookie_jar=CookieJar(unsafe=True),trust_env=False) as b:
                async def post(w,obj,headers=None):
                    return await w.post(url,json=obj,headers={"Origin":base,"X-HH-Viewport":"1"} if headers is None else headers)
                async def op(w,obj,code):
                    r=await post(w,obj); assert r.status==code,(obj.get("op"),r.status); return await r.read()
                assert (await a.get(base+"/s/router/")).status==404
                assert (await a.get(base+"/?device=router")).status==404
                assert (await a.get(url,headers={"Host":"other.invalid"})).status==404
                assert (await post(a,{"op":"open","device":"router"})).status==401
                for c in (a,b):
                    r=await c.get(url); h=await r.text()
                    assert r.status==200 and "合成设备演示" in h
                    assert "HttpOnly" in r.headers["Set-Cookie"] and "SameSite=Strict" in r.headers["Set-Cookie"]
                    assert "no-store" in r.headers["Cache-Control"] and "frame-ancestors 'none'" in r.headers["Content-Security-Policy"]
                assert (await post(a,{"op":"open","device":"router"},{"Origin":"http://other.invalid","X-HH-Viewport":"1"})).status==403
                await op(a,{"op":"open","device":"https://other.invalid/"},400)
                await op(a,{"op":"open","device":"router","url":ORIGIN},400)
                done("single /, fixed targets, host, origin and owner gates")
                async def openv(c,d):
                    r=await post(c,{"op":"open","device":d}); assert r.status==200,r.status; return (await r.json())["view"]
                X=await openv(a,"router"); Y=await openv(a,"storage")
                ac=a.cookie_jar.filter_cookies(URL(url))[COOKIE].value
                owner=app[STATE].owners[ac]; px=owner.views[X].page; py=owner.views[Y].page
                await op(b,{"op":"frame","view":X},404)
                await op(b,{"op":"close","view":X},404)
                done("handles bound to owner; other session cannot view/close")
                async def click(c,ref,p,selector):
                    box=await p.locator(selector).bounding_box(); assert box
                    e={"kind":"click","x":int(box["x"]+box["width"]/2),"y":int(box["y"]+box["height"]/2)}
                    shot=await op(c,{"op":"event","view":ref,"event":e},200)
                    assert shot.startswith(b"\x89PNG\r\n\x1a\n"); return shot
                before=await op(a,{"op":"frame","view":X},200)
                files=await px.locator("script[src]").get_attribute("src"); assert files=="/app.js"
                assert await px.locator("h1").inner_text()==DEVICES["router"]+" · 首页"
                assert "WS 正常" in await px.locator("#signal").inner_text()
                await click(a,X,px,"#signin"); await click(a,X,px,"#save")
                assert await px.locator("#owner").inner_text()==DEVICES["router"]
                assert await py.locator("#owner").inner_text()=="未设置"
                cx,cy=owner.views[X].ctx,owner.views[Y].ctx
                cookies=await cx.cookies(); assert {k["name"]:k["value"] for k in cookies}=={"fixture_session":"router"}
                assert await cy.cookies()==[]
                done("native root CSS/JS/RPC/WebSocket and per-view cookie/localStorage isolation")
                await click(a,X,px,'a[href="/dashboard"]')
                await px.wait_for_url(ORIGIN+"/dashboard")
                assert await py.title()==DEVICES["storage"]+" · 首页"
                after=await op(a,{"op":"frame","view":X},200)
                assert before!=after
                await asyncio.gather(click(a,X,px,"#save"),click(a,Y,py,"#save"))
                assert await px.locator("#rpc").inner_text()==DEVICES["router"]+" RPC 正常"
                assert await py.locator("#rpc").inner_text()==DEVICES["storage"]+" RPC 正常"
                await op(a,{"op":"event","view":X,"event":{"kind":"key","key":"F12"}},400)
                await op(a,{"op":"event","view":X,"event":{"kind":"click","x":-1,"y":9999}},400)
                done("native /dashboard, concurrent device RPC stays in its own context, typed controls")
                await op(a,{"op":"close","view":X},204)
                await op(a,{"op":"frame","view":X},404)
                await op(a,{"op":"frame","view":Y},200)
                r=await post(a,{"op":"logout"}); assert r.status==204
                await op(a,{"op":"frame","view":Y},401)
                done("close/revoke and explicit logout remove contexts")
            # A real user browser opens the sole portal URL; no device origin is loaded into it.
            front=await browser.new_context(viewport={"width":1000,"height":760},service_workers="block")
            try:
                tab=await front.new_page()
                seen=[]; tab.on("request",lambda req: seen.append(req.url))
                await tab.goto(url)
                await tab.get_by_role("button",name="演示路由").click()
                await tab.locator("#frame[src^='blob:']").wait_for(state="visible")
                cp=await front.cookies(); owner=app[STATE].owners[next(x["value"] for x in cp if x["name"]==COOKIE)]
                vx=next(v for v in owner.views.values() if v.device=="router")
                box=await vx.page.locator('a[href="/dashboard"]').bounding_box()
                image=await tab.locator("#frame").bounding_box(); assert box and image
                await tab.mouse.click(image["x"]+(box["x"]+box["width"]/2)*image["width"]/960,
                                      image["y"]+(box["y"]+box["height"]/2)*image["height"]/540)
                await vx.page.wait_for_url(ORIGIN+"/dashboard")
                await tab.get_by_role("button",name="演示存储").click(); await tab.get_by_text("当前：演示存储",exact=True).wait_for()
                await tab.get_by_role("button",name="演示路由").click(); await tab.get_by_text("当前：演示路由",exact=True).wait_for()
                assert vx.page.url==ORIGIN+"/dashboard" and tab.url==url
                assert all(s.startswith("blob:") or s==url for s in seen),set(seen)
                await tab.get_by_role("button",name="结束演示会话").click(); await tab.get_by_text("会话已结束。刷新页面可开始新的合成演示。",exact=True).wait_for()
                done("real Chromium portal: select, click, switch, return, logout; only public address is /")
            finally: await front.close()
            await runner.cleanup()
        finally: await browser.close()
    print(f"{len(checked)}/{len(checked)} fixture groups passed; real LAN devices not tested.")
if __name__=="__main__":
    cli=argparse.ArgumentParser();cli.add_argument("--chrome");args=cli.parse_args()
    asyncio.run(run(args.chrome))
