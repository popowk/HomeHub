"""Linux local fixture. No deploy CLI; no arbitrary URL, DNS lookup or public listener."""
import array
import contextlib
import ipaddress
import selectors
import socket
import threading
import time
from dataclasses import dataclass

MAX_STREAMS = 8
CHUNK = 16384
IDLE_SECS = 15
LIFE_SECS = 120
OPEN = b"open-v1"

@dataclass(frozen=True)
class FixtureEndpoint:
    host: str
    port: int

    def __post_init__(self):
        # Cannot be used with a production target, hostname, IPv6, cloud metadata or public IP.
        if self.host != "127.0.0.1" or type(self.port) is not int or not 1024 <= self.port <= 65535:
            raise ValueError("fixture endpoint must be literal loopback and an unprivileged port")

def stop_socket(s):
    with contextlib.suppress(OSError):
        s.shutdown(socket.SHUT_RDWR)

def copy_pair(a,b,stop):
    """Bounded, raw bidirectional stream. TLS remains between client and device."""
    try:
        for s in (a,b):
            s.settimeout(1)
        deadline = time.monotonic()+LIFE_SECS
        last = time.monotonic()
        with selectors.DefaultSelector() as sel:
            sel.register(a,selectors.EVENT_READ,b)
            sel.register(b,selectors.EVENT_READ,a)
            while sel.get_map() and not stop.is_set():
                now=time.monotonic()
                if now>deadline or now-last>IDLE_SECS: break
                for k,_ in sel.select(.25):
                    buf=k.fileobj.recv(CHUNK)
                    if not buf:
                        sel.unregister(k.fileobj)
                        with contextlib.suppress(OSError): k.data.shutdown(socket.SHUT_WR)
                    else:
                        k.data.sendall(buf)
                        last=time.monotonic()
    except OSError:
        pass
    finally:
        for s in (a,b):
            stop_socket(s)
            s.close()

def control_pair():
    return socket.socketpair(socket.AF_UNIX,socket.SOCK_SEQPACKET)

def unix_stream(ctrl):
    """Local worker asks only for a stream. No destination in the protocol."""
    ctrl.send(OPEN)
    item=array.array("i")
    flags=getattr(socket,"MSG_CMSG_CLOEXEC",0)
    msg,anc,recv_flags,_=ctrl.recvmsg(32,socket.CMSG_SPACE(item.itemsize),flags)
    for level,kind,data in anc:
        if level==socket.SOL_SOCKET and kind==socket.SCM_RIGHTS:
            item.frombytes(data[:len(data)-len(data)%item.itemsize])
    if msg!=b"ok" or recv_flags & socket.MSG_CTRUNC or len(item)!=1:
        import os
        for fd in item: os.close(fd)
        raise ConnectionError("fixture stream unavailable")
    stream=socket.socket(fileno=item[0])
    if stream.family!=socket.AF_UNIX or stream.getsockopt(socket.SOL_SOCKET,socket.SO_TYPE)!=socket.SOCK_STREAM:
        stream.close(); raise ConnectionError("unexpected channel")
    stream.set_inheritable(False)
    return stream

class Broker:
    """One scoped control FD, one immutable synthetic destination, bounded live streams."""
    def __init__(self,control,endpoint):
        if type(endpoint) is not FixtureEndpoint: raise TypeError("fixture required")
        self.control=control
        # Snapshot only this tuple for the worker's lifetime.
        self._target=(str(ipaddress.IPv4Address(endpoint.host)),endpoint.port)
        self.stop=threading.Event()
        self.slots=threading.BoundedSemaphore(MAX_STREAMS)
        self.active_lock=threading.Lock()
        self.active=set()
        self.job=threading.Thread(target=self._serve,daemon=True)
    def start(self):
        self.job.start(); return self
    def close(self):
        self.stop.set()
        stop_socket(self.control)
        with self.active_lock:
            for a,b in self.active:
                stop_socket(a); stop_socket(b)
        self.job.join(timeout=3)
    def _relay(self,a,b):
        try: copy_pair(a,b,self.stop)
        finally:
            with self.active_lock: self.active.discard((a,b))
            self.slots.release()
    def _serve(self):
        try:
            while not self.stop.is_set():
                # Fixed packet, structured destinations are not accepted.
                msg,_,flags,_=self.control.recvmsg(64,0)
                if not msg: break
                if msg!=OPEN or flags & (socket.MSG_TRUNC|socket.MSG_CTRUNC):
                    self.control.send(b"reject")
                    continue
                if not self.slots.acquire(blocking=False):
                    self.control.send(b"busy"); continue
                upstream=local=worker=None
                handed=False
                try:
                    upstream=socket.socket(socket.AF_INET,socket.SOCK_STREAM)
                    upstream.settimeout(2)
                    upstream.connect(self._target)
                    local,worker=socket.socketpair(socket.AF_UNIX,socket.SOCK_STREAM)
                    with self.active_lock:
                        if self.stop.is_set(): raise ConnectionAbortedError
                        self.active.add((local,upstream))
                    self.control.sendmsg([b"ok"],[(socket.SOL_SOCKET,socket.SCM_RIGHTS,array.array("i",[worker.fileno()]))])
                    threading.Thread(target=self._relay,args=(local,upstream),daemon=True).start()
                    handed=True
                except OSError:
                    self.control.send(b"unavailable")
                finally:
                    if worker: worker.close()
                    if not handed:
                        with self.active_lock: self.active.discard((local,upstream))
                        if local: local.close()
                        if upstream: upstream.close()
                        self.slots.release()
        except OSError:
            pass
        finally:
            self.stop.set()
            self.control.close()
