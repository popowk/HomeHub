import http.client, json, ssl, unittest
from pathlib import Path
from unittest.mock import patch
from demo import lab
from gateway import Device, Error, Sessions, MAX_UPSTREAM

class EndToEnd(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.scope=lab();cls.portal,cls.upstream,cls.key=cls.scope.__enter__()
    @classmethod
    def tearDownClass(cls):cls.scope.__exit__(None,None,None)
    def call(self,op=None,sid=None,*,method="POST",path="/",header=None):
        c=http.client.HTTPConnection("127.0.0.1",self.portal.server_port,timeout=5)
        h={"Origin":self.portal.origin,"Content-Type":"application/json"}
        if sid:h["Cookie"]=sid
        h.update(header or {})
        try:
            c.request(method,path,None if method=="GET" else json.dumps(op,ensure_ascii=False).encode(),h)
            r=c.getresponse();buf=r.read();val=json.loads(buf) if r.headers.get_content_type()=="application/json" else buf.decode()
            return r.status,val,dict(r.getheaders())
        finally:c.close()
    def signed(self):
        code,data,h=self.call({"op":"login","key":self.key})
        self.assertEqual(code,200);self.assertIn("HttpOnly",h["Set-Cookie"]);self.assertIn("SameSite=Strict",h["Set-Cookie"])
        self.addCleanup(lambda:self.call({"op":"logout"},h["Set-Cookie"].split(";")[0]))
        return h["Set-Cookie"].split(";")[0]
    def opened(self,sid,kind):
        code,val,_=self.call({"op":"open","device":kind},sid)
        self.assertEqual(code,200);return val["view"]
    def test_root_and_only_root(self):
        r,page,h=self.call(method="GET");self.assertEqual(r,200);self.assertIn("qBittorrent",page);self.assertIn("Jellyfin",page)
        self.assertNotIn("<iframe",page);self.assertNotIn(".innerHTML",page);self.assertIn("script-src 'nonce-",h["Content-Security-Policy"])
        self.assertEqual(self.call(method="GET",path="/qbit/")[0],404)
        self.assertEqual(self.call(method="GET",path="/?device=qbit")[0],404)
    def test_login_origin_type_host(self):
        good={"op":"login","key":self.key}
        self.assertEqual(self.call(good,header={"Host":"wrong.local"})[0],421)
        self.assertEqual(self.call(good,header={"Origin":"http://wrong.local"})[0],403)
        self.assertEqual(self.call(good,header={"Content-Type":"text/plain"})[0],415)
        self.assertEqual(self.call({"op":"login","key":"bad"})[0],401)
        self.assertEqual(self.call({"op":"read","view":"bad"})[0],401)
    def test_typed_read_qbit_and_jelly(self):
        sid=self.signed();q=self.opened(sid,"qbit");r,data,h=self.call({"op":"read","view":q},sid)
        self.assertEqual((r,data["data"]),(200,{"transfers":[{"name":"公开演示资料","progress":42,"state":"downloading"}]}));self.assertNotIn("Set-Cookie",h)
        j=self.opened(sid,"jellyfin");r,data,h=self.call({"op":"read","view":j},sid)
        self.assertEqual((r,data["data"]),(200,{"name":"客厅媒体库","version":"10.11.0"}));self.assertNotIn("Set-Cookie",h)
    def test_no_generic_request_or_unlisted_destinations(self):
        sid=self.signed();hits={k:v.seen for k,v in self.upstream.items()}
        for bad in [{"op":"open","device":"http://127.0.0.1"}, {"op":"open","device":"qbit","path":"/anything"}, {"op":"fetch","url":"https://example.invalid"}, {"op":"read","view":123,"method":"DELETE"}]:
            self.assertEqual(self.call(bad,sid)[0],400)
        self.assertEqual(hits,{k:v.seen for k,v in self.upstream.items()})
        with self.assertRaises(ValueError):Device("qbit","192.0.2.1",443,"demo-ca.pem")
    def test_session_switch_logout_and_scope(self):
        a,b=self.signed(),self.signed();qa=self.opened(a,"qbit");qb=self.opened(b,"qbit")
        self.assertNotEqual(qa,qb)
        self.assertEqual(self.call({"op":"read","view":qa},b)[0],403)
        with self.portal.state.lock:
            self.assertNotEqual(self.portal.state.sessions[a[3:]]["cred"],self.portal.state.sessions[b[3:]]["cred"])
        self.opened(a,"jellyfin")
        self.assertEqual(self.call({"op":"read","view":qa},a)[0],403)
        self.assertEqual(self.call({"op":"read","view":qb},b)[0],200)
        self.assertEqual(self.call({"op":"logout"},b)[0],200)
        self.assertEqual(self.call({"op":"read","view":qb},b)[0],401)
    def test_untrusted_issuer(self):
        svc=self.upstream["jellyfin"]
        d=Device("jellyfin","127.0.0.1",svc.server_port,ssl.get_default_verify_paths().cafile)
        with self.assertRaises(Error) as err:d.read()
        self.assertEqual(err.exception.code,"device_tls")
    def test_upstream_identity_mismatch(self):
        # A wrong expected DNS identity fails even with the legitimate fixture CA.
        import socket
        d=self.portal.devices["jellyfin"]
        ctx=ssl.create_default_context(cafile=d.ca)
        with socket.create_connection((d.host,d.port),3) as sock, self.assertRaises(ssl.SSLCertVerificationError):
            ctx.wrap_socket(sock,server_hostname="not-the-device.invalid")
    def test_normal_upstream_auth_is_required(self):
        with self.assertRaises(Error) as err:self.portal.devices["qbit"].read("not-a-fixture-session")
        self.assertEqual(err.exception.code,"device_auth")
    def test_redirect_is_not_followed(self):
        svc=self.upstream["qbit"];other=self.upstream["jellyfin"];hits=other.seen
        sid=self.signed();q=self.opened(sid,"qbit")
        with patch.object(svc,"response",(302,"text/plain",b"redirect")),patch.object(svc,"redirect_to","https://127.0.0.1:%d/System/Info/Public"%other.server_port):
            self.assertEqual(self.call({"op":"read","view":q},sid)[0:2],(502,{"error":"device_response"}))
        self.assertEqual(hits,other.seen)
    def test_invalid_format_size_and_data_projection(self):
        svc=self.upstream["jellyfin"];sid=self.signed();view=self.opened(sid,"jellyfin")
        for response,why in [((200,"text/html",b"<b>no</b>"),"device_response"),((200,"application/json",b"{"*100),"device_format"),((200,"application/json",b"x"*(MAX_UPSTREAM+1)),"device_size"),((200,"application/json",{"ServerName":123,"Version":"1"}),"device_format")]:
            with self.subTest(why=why),patch.object(svc,"response",response):
                self.assertEqual(self.call({"op":"read","view":view},sid)[0:2],(502,{"error":why}))
        with patch.object(svc,"response",(200,"application/json",{"ServerName":"A & B","Version":"10","Private":"DO_NOT_FORWARD"})):
            _,v,h=self.call({"op":"read","view":view},sid);self.assertNotIn("Private",str(v));self.assertNotIn("Set-Cookie",h)
    def test_portal_deadlines(self):
        clock=[0];st=Sessions("local",lambda s,t:None,lambda:clock[0]);sid=st.login("local");token=st.open(sid,"qbit")
        clock[0]=901
        with self.assertRaises(Error) as err:st.resolve(sid,token)
        self.assertEqual(err.exception.status,401)
    def test_switch_while_read_in_progress(self):
        sid=self.signed();q=self.opened(sid,"qbit");st=self.portal.state
        def switch_device(*args):
            st.open(sid[3:],"jellyfin");return {"name":"previous"}
        with patch.object(Device,"read",side_effect=switch_device):
            self.assertEqual(self.call({"op":"read","view":q},sid)[0:2],(403,{"error":"invalid_view"}))

if __name__=="__main__":unittest.main()
