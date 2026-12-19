"""Synthetic Linux network-boundary tests. Never touches host net config or real devices."""
import ctypes, errno, fcntl, json, os, pathlib, socket, ssl, struct, subprocess, sys, tempfile, threading, unittest
from datetime import datetime,timedelta,timezone
from boundary import Broker, FixtureEndpoint, control_pair, unix_stream, copy_pair, MAX_STREAMS

HERE=pathlib.Path(__file__).resolve()
def certs(base):
    from cryptography import x509
    from cryptography.hazmat.primitives import hashes,serialization
    from cryptography.hazmat.primitives.asymmetric import ec
    from cryptography.x509.oid import NameOID,ExtendedKeyUsageOID
    now=datetime.now(timezone.utc)
    def name(label): return x509.Name([x509.NameAttribute(NameOID.COMMON_NAME,label)])
    cak=ec.generate_private_key(ec.SECP256R1())
    ca=x509.CertificateBuilder().subject_name(name("HomeHub fit-only CA")).issuer_name(name("HomeHub fit-only CA")).public_key(cak.public_key()).serial_number(x509.random_serial_number()).not_valid_before(now-timedelta(days=2)).not_valid_after(now+timedelta(days=1)).add_extension(x509.BasicConstraints(ca=True,path_length=0),True).add_extension(x509.KeyUsage(False,False,False,False,False,True,True,False,False),True).add_extension(x509.SubjectKeyIdentifier.from_public_key(cak.public_key()),False).sign(cak,hashes.SHA256())
    capath=base/'fixture-ca.pem'; capath.write_bytes(ca.public_bytes(serialization.Encoding.PEM))
    def leaf(host,expired=False):
        key=ec.generate_private_key(ec.SECP256R1())
        c=x509.CertificateBuilder().subject_name(name(host)).issuer_name(ca.subject).public_key(key.public_key()).serial_number(x509.random_serial_number()).not_valid_before(now-timedelta(days=1)).not_valid_after(now+timedelta(hours=-1 if expired else 3)).add_extension(x509.BasicConstraints(ca=False,path_length=None),True).add_extension(x509.SubjectAlternativeName([x509.DNSName(host)]),False).add_extension(x509.ExtendedKeyUsage([ExtendedKeyUsageOID.SERVER_AUTH]),False).add_extension(x509.AuthorityKeyIdentifier.from_issuer_public_key(cak.public_key()),False).add_extension(x509.KeyUsage(True,False,False,False,False,False,False,False,False),True).sign(cak,hashes.SHA256())
        with tempfile.NamedTemporaryFile(dir=base) as cf,tempfile.NamedTemporaryFile(dir=base) as kf:
            cf.write(c.public_bytes(serialization.Encoding.PEM));cf.flush()
            kf.write(key.private_bytes(serialization.Encoding.PEM,serialization.PrivateFormat.PKCS8,serialization.NoEncryption()));kf.flush()
            ctx=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER);ctx.load_cert_chain(cf.name,kf.name)
        return ctx
    return capath,leaf

class SyntheticTLS:
    def __init__(self,ctx,label):
        self.s=socket.socket();self.s.bind(("127.0.0.1",0));self.s.listen();self.s.settimeout(.1)
        self.ctx=ctx;self.label=label;self.port=self.s.getsockname()[1];self.quit=threading.Event()
        self.t=threading.Thread(target=self.serve,daemon=True);self.t.start()
    def serve(self):
        while not self.quit.is_set():
            try: c,_=self.s.accept()
            except TimeoutError: continue
            except OSError: return
            with c:
                c.settimeout(2)
                try:
                    with self.ctx.wrap_socket(c,server_side=True) as tls:
                        req=tls.recv(1024)
                        if req==b"fixture-check": tls.sendall(self.label.encode("ascii"))
                        elif req.split(b"\r\n",1)[0] in (b"GET /dashboard HTTP/1.1",b"GET /status HTTP/1.1"):
                            txt=self.label+(" status" if req.startswith(b"GET /status ") else " dashboard")
                            body=("<!doctype html><html><body><h1>"+txt+"</h1><a href='/status'>Status</a></body></html>").encode()
                            tls.sendall(b"HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nConnection: close\r\nX-Frame-Options: DENY\r\nContent-Security-Policy: default-src 'none'; frame-ancestors 'none'\r\nContent-Length: "+str(len(body)).encode()+b"\r\n\r\n"+body)
                except OSError: pass
    def close(self):
        self.quit.set();self.s.close();self.t.join(timeout=2)

def request(sock,name,capath=None):
    ctx=ssl.create_default_context(cafile=str(capath) if capath else None)
    assert ctx.check_hostname and ctx.verify_mode==ssl.CERT_REQUIRED
    with ctx.wrap_socket(sock,server_hostname=name) as tls:
        tls.settimeout(3); tls.sendall(b"fixture-check"); return tls.recv(100).decode("ascii")

def private_ns(host_ns):
    # Fail before changing anything unless this is a NEW, initially empty namespace.
    net=os.readlink('/proc/self/ns/net')
    if net==host_ns: raise RuntimeError("refuse original namespace")
    interfaces=[s.split(':')[0].strip() for s in pathlib.Path('/proc/self/net/dev').read_text().splitlines()[2:]]
    routes=[line for line in pathlib.Path('/proc/self/net/route').read_text().splitlines() if line.strip() and line.split()[0]!='Iface']
    if interfaces!=['lo'] or routes:
        raise RuntimeError("refuse existing links or routes")
    s=socket.socket()
    with s:
        x=bytearray(40);x[:2]=b'lo'
        fcntl.ioctl(s.fileno(),0x8913,x,True)
        struct.pack_into('H',x,16,struct.unpack_from('H',x,16)[0]|1)
        fcntl.ioctl(s.fileno(),0x8914,x,True) # enable loopback ONLY in new empty ns
    libc=ctypes.CDLL(None,use_errno=True)
    if libc.prctl(38,1,0,0,0)!=0: raise OSError(ctypes.get_errno(),"NO_NEW_PRIVS failed")
    class Header(ctypes.Structure): _fields_=[('version',ctypes.c_uint32),('pid',ctypes.c_int)]
    class Cap(ctypes.Structure): _fields_=[(k,ctypes.c_uint32) for k in ('effective','permitted','inheritable')]
    zeros=(Cap*2)()
    if libc.capset(ctypes.byref(Header(0x20080522,0)),ctypes.byref(zeros))!=0:
        raise OSError(ctypes.get_errno(),"could not drop namespace capabilities")
    st=pathlib.Path('/proc/self/status').read_text().splitlines()
    if any(int(line.split()[1],16)!=0 for line in st if line.startswith(('CapEff:','CapPrm:','CapAmb:'))):
        raise RuntimeError("worker capabilities are nonzero")

def worker(fd,host_ns,ca,peer_id,port,other_port):
    private_ns(host_ns)
    ctrl=socket.socket(fileno=fd)
    # Prove the other synthetic listener exists only in host netns, not this one.
    with socket.socket() as s:
        s.settimeout(.25)
        assert s.connect_ex(("127.0.0.1",other_port))==errno.ECONNREFUSED
    blocked=(errno.ENETUNREACH,errno.EHOSTUNREACH,errno.ENETDOWN,errno.EAFNOSUPPORT)
    for fam,typ,addr in [(socket.AF_INET,socket.SOCK_STREAM,('192.0.2.1',443)),
                         (socket.AF_INET,socket.SOCK_DGRAM,('192.0.2.1',53)),
                         (socket.AF_INET6,socket.SOCK_STREAM,('2001:db8::1',443))]:
        try: s=socket.socket(fam,typ)
        except OSError as e:
            assert e.errno in blocked;continue
        with s: s.settimeout(.25); assert s.connect_ex(addr) in blocked
    # There is no SELECT/CONNECT-to/DEST operation. An extra destination is rejected.
    ctrl.send(b"open-v1:other"); assert ctrl.recv(16)==b"reject"
    stop=threading.Event()
    with socket.socket() as ls:
        ls.bind(("127.0.0.1",port));ls.listen();ls.settimeout(2)
        def local_gateway():
            client,_=ls.accept()
            with client:
                peer=unix_stream(ctrl)
                copy_pair(client,peer,stop)
        job=threading.Thread(target=local_gateway,daemon=True);job.start()
        with socket.create_connection(("127.0.0.1",port),timeout=2) as client:
            got=request(client,peer_id+".fixture.test",ca)
            assert got==peer_id
        job.join(3)
        assert not job.is_alive()
    ctrl.close()
    print(json.dumps({"sandbox":"netns-no-veth","direct_other":"blocked","direct_v4tcp_udp_v6":"blocked","new_destination":"denied","verified_tls_device":peer_id}))

class BoundaryTest(unittest.TestCase):
    def setUp(self):
        td=tempfile.TemporaryDirectory();self.addCleanup(td.cleanup)
        self.ca,leaf=certs(pathlib.Path(td.name))
        self.a=SyntheticTLS(leaf("alpha.fixture.test"),"alpha")
        self.b=SyntheticTLS(leaf("beta.fixture.test"),"beta")
        self.exp=SyntheticTLS(leaf("alpha.fixture.test",True),"expired")
        for s in (self.a,self.b,self.exp): self.addCleanup(s.close)
    def cap(self,port):
        a,b=control_pair();br=Broker(a,FixtureEndpoint("127.0.0.1",port)).start()
        self.addCleanup(br.close);self.addCleanup(b.close);return b,br
    def test_registry_is_fixture_only(self):
        for invalid in ["192.0.2.1","::1","localhost","0.0.0.0"]:
            with self.assertRaises(ValueError):FixtureEndpoint(invalid,12345)
        for invalid in (True,80,65536):
            with self.assertRaises(ValueError):FixtureEndpoint("127.0.0.1",invalid)
    def test_scoped_handle_and_protocol(self):
        c,_=self.cap(self.a.port);d,_=self.cap(self.b.port)
        c.send(b"other:dest");self.assertEqual(c.recv(16),b"reject")
        c.send(b"x"*1024);self.assertEqual(c.recv(16),b"reject")
        for ctrl,name in ((c,"alpha"),(d,"beta"),(c,"alpha")):
            with unix_stream(ctrl) as stream:self.assertEqual(request(stream,name+".fixture.test",self.ca),name)
    def test_valid_name_chain_required(self):
        c,_=self.cap(self.a.port)
        for name,ca in (("beta.fixture.test",self.ca),("alpha.fixture.test",None)):
            with unix_stream(c) as stream,self.assertRaises(ssl.SSLCertVerificationError):
                request(stream,name,ca)
    def test_expired_leaf_refused(self):
        c,_=self.cap(self.exp.port)
        with unix_stream(c) as stream,self.assertRaises(ssl.SSLCertVerificationError) as e:
            request(stream,"alpha.fixture.test",self.ca)
        self.assertIn("expired",e.exception.verify_message.lower())
    def test_scope_shutdown_never_assigns_another_endpoint(self):
        c,br=self.cap(self.a.port);br.close()
        with self.assertRaises(OSError):unix_stream(c)
    def test_live_stream_revoked(self):
        c,br=self.cap(self.a.port)
        with unix_stream(c) as stream:
            br.close(); stream.settimeout(1); self.assertEqual(stream.recv(1),b"")
    def test_stream_quota(self):
        c,_=self.cap(self.a.port)
        streams=[]
        try:
            streams=[unix_stream(c) for _ in range(MAX_STREAMS)]
            with self.assertRaises(ConnectionError): unix_stream(c)
        finally:
            for s in streams: s.close()
    def test_real_kernel_netns_fixed_channel_only(self):
        # unshare has no effect on parent's or host's network. Not skipped if unsupported:
        # the kernel test must fail rather than silently asserting OS isolation.
        if sys.platform!="linux": self.fail("Linux network namespace required")
        a,_=self.cap(self.a.port);b,_=self.cap(self.b.port)
        proc=[]
        for fd,dev,port,other in [(a,"alpha",self.a.port,self.b.port),(b,"beta",self.b.port,self.a.port)]:
            cmd=["unshare","--user","--map-root-user","--net","--",sys.executable,"-B",str(HERE),"__fixture_worker__",str(fd.fileno()),os.readlink("/proc/self/ns/net"),str(self.ca),dev,str(port),str(other)]
            proc.append(subprocess.Popen(cmd,pass_fds=(fd.fileno(),),stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True))
        for p,dev in zip(proc,("alpha","beta")):
            out,err=p.communicate(timeout=12)
            self.assertEqual(p.returncode,0,err);self.assertEqual(json.loads(out)["verified_tls_device"],dev)

if __name__=="__main__":
    if sys.flags.optimize: raise SystemExit("tests require assertions enabled")
    if len(sys.argv)==8 and sys.argv[1]=="__fixture_worker__":
        _,_,fd,ns,ca,dev,port,other=sys.argv
        worker(int(fd),ns,ca,dev,int(port),int(other))
    else: unittest.main(verbosity=2)
