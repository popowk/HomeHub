"""Opt-in end-to-end real sandboxed Chromium within a networkless Linux fixture."""
import os,pathlib,socket,ssl,subprocess,sys,tempfile,threading
from boundary import Broker,FixtureEndpoint,control_pair,unix_stream,copy_pair
from test_boundary import certs,private_ns,SyntheticTLS

HERE=pathlib.Path(__file__).resolve()
def child(fd,host_ns,ca,port,chrome):
    private_ns(host_ns)
    if os.geteuid()==0: raise RuntimeError("Chromium requires non-root fixture user")
    from playwright.sync_api import sync_playwright,Error
    # A disposable HOME is the certificate trust store, never user's existing one.
    with tempfile.TemporaryDirectory(prefix="hh-fixture-home-") as home:
        db=pathlib.Path(home)/".local/share/pki/nssdb";db.mkdir(parents=True)
        env=dict(os.environ,HOME=home,XDG_DATA_HOME=home+"/.local/share",XDG_CONFIG_HOME=home+"/.config",XDG_CACHE_HOME=home+"/.cache",NO_PROXY="*",no_proxy="*")
        for k in ("HTTP_PROXY","http_proxy","HTTPS_PROXY","https_proxy","ALL_PROXY","all_proxy"): env.pop(k,None)
        subprocess.run(["certutil","-d","sql:"+str(db),"-N","--empty-password"],check=True,env=env)
        subprocess.run(["certutil","-d","sql:"+str(db),"-A","-t","C,,","-n","HomeHub ephemeral test CA","-i",ca],check=True,env=env)
        ctrl=socket.socket(fileno=fd);stop=threading.Event()
        with socket.socket() as ls:
            ls.bind(("127.0.0.1",port));ls.listen();ls.settimeout(.15)
            def gateway():
                while not stop.is_set():
                    try: client,_=ls.accept()
                    except TimeoutError: continue
                    except OSError: return
                    try: stream=unix_stream(ctrl)
                    except OSError: client.close();continue
                    threading.Thread(target=copy_pair,args=(client,stream,stop),daemon=True).start()
            t=threading.Thread(target=gateway,daemon=True);t.start()
            try:
                with sync_playwright() as pw:
                    b=pw.chromium.launch(executable_path=chrome,headless=True,chromium_sandbox=True,env=env,
                        args=["--host-resolver-rules=MAP alpha.fixture.test 127.0.0.1, MAP wrong.fixture.test 127.0.0.1"])
                    try:
                        p=b.new_page();p.goto(f"https://alpha.fixture.test:{port}/dashboard",timeout=10000)
                        assert p.get_by_role("heading",name="alpha dashboard").is_visible()
                        p.get_by_role("link",name="Status").click();assert p.get_by_role("heading",name="alpha status").is_visible()
                        try: p.goto(f"https://wrong.fixture.test:{port}/dashboard",timeout=8000)
                        except Error as e:
                            if "ERR_CERT_COMMON_NAME_INVALID" not in str(e): raise
                        else: raise AssertionError("wrong name should be rejected")
                    finally: b.close()
            finally:
                stop.set();t.join(2);ctrl.close()

def parent(chrome):
    if not pathlib.Path(chrome).is_file(): raise SystemExit("provide absolute sandbox-capable Chromium executable")
    with tempfile.TemporaryDirectory() as td:
        ca,leaf=certs(pathlib.Path(td))
        site=SyntheticTLS(leaf("alpha.fixture.test"),"alpha")
        host,worker=control_pair();br=Broker(host,FixtureEndpoint("127.0.0.1",site.port)).start()
        try:
            args=["unshare","--user","--map-current-user","--keep-caps","--net","--",sys.executable,"-B",str(HERE),"__worker__",str(worker.fileno()),os.readlink("/proc/self/ns/net"),str(ca),str(site.port),chrome]
            subprocess.run(args,pass_fds=(worker.fileno(),),check=True,timeout=35)
        finally: br.close();worker.close();site.close()
    print("PASS sandboxed Chromium in isolated non-root netns: verified TLS /dashboard, native /status link, wrong name rejected")
if __name__=="__main__":
    if sys.flags.optimize:raise SystemExit("tests require assertions enabled")
    if len(sys.argv)==7 and sys.argv[1]=="__worker__":
        child(int(sys.argv[2]),sys.argv[3],sys.argv[4],int(sys.argv[5]),sys.argv[6])
    elif len(sys.argv)==2: parent(sys.argv[1])
    else: raise SystemExit("usage: python -B test_chromium_ns.py /absolute/path/to/Chromium")
