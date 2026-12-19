#!/usr/bin/env python3
"""Standalone, loopback-only Nginx access-log redaction check. No production settings."""
import argparse
import http.client
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import re
import socket
import subprocess
import tempfile
import threading
import time

MAP = r"""
    map "$request_method:$request_uri" $hh_family {
        default "";
        "~^GET:/p/ikuai/(?:[?]|$)" ikuai_entry;
        "~^POST:/p/openwrt/cgi-bin/luci/(?:[?]|$)" openwrt_login;
    }
    map $hh_family $hh_diag_enabled {
        "" 0;
        default 1;
    }
    log_format hh_redacted escape=json
        '{"family":"$hh_family","status":"$status","upstream_status":"$upstream_status",'
        '"request_id":"$request_id","msec":"$msec",'
        '"request_time":"$request_time","upstream_response_time":"$upstream_response_time"}';
"""

class Stub(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        # Consume only our synthetic body; do not use or log it.
        self.rfile.read(int(self.headers.get("Content-Length", "0")))
        self.send_response(302)
        self.send_header("Location", "/invented-login-done")
        self.send_header("Content-Length", "0")
        self.end_headers()


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def request(port, method, path, *, body=None):
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=2)
    try:
        conn.request(method, path, body=body, headers={
            "Cookie": "fixture=COOKIE_SENTINEL",
            "Authorization": "Bearer AUTH_SENTINEL",
            "User-Agent": "AGENT_SENTINEL",
            "Referer": "http://example.invalid/REF_SENTINEL",
        })
        r = conn.getresponse()
        response = r.status
        r.read()
        return response
    except http.client.RemoteDisconnected:
        return None
    finally:
        conn.close()


def run(nginx):
    with tempfile.TemporaryDirectory(prefix="hh444-") as d:
        tmp = Path(d)
        (tmp / "logs").mkdir()
        out = tmp / "redacted.log"
        upstream = ThreadingHTTPServer(("127.0.0.1", 0), Stub)
        worker = threading.Thread(target=upstream.serve_forever, daemon=True)
        worker.start()
        port = free_port()
        conf = tmp / "nginx.conf"
        conf.write_text("error_log stderr;\npid " + str(tmp / "pid") + ";\n"
           "worker_processes 1;\nevents { worker_connections 32; }\nhttp {\n"
           + MAP +
           f"""
           client_body_temp_path {tmp}/body;
           proxy_temp_path {tmp}/proxy;
           fastcgi_temp_path {tmp}/fastcgi;
           uwsgi_temp_path {tmp}/uwsgi;
           scgi_temp_path {tmp}/scgi;
           server {{
               listen 127.0.0.1:{port};
               access_log {out} hh_redacted if=$hh_diag_enabled;
               location = /ready {{ return 204; }}
               location = /p/ikuai/ {{ return 444; }}
               location = /p/openwrt/cgi-bin/luci/ {{
                   proxy_pass http://127.0.0.1:{upstream.server_port};
               }}
               location / {{ return 404; }}
           }}
           }}
           """, encoding="utf-8")
        cmd = [nginx, "-p", str(tmp) + "/", "-c", str(conf)]
        proc = None
        try:
            subprocess.run(cmd + ["-t"], check=True, capture_output=True, text=True)
            proc = subprocess.Popen(cmd + ["-g", "daemon off;"], stderr=subprocess.PIPE, text=True)
            for _ in range(50):
                if proc.poll() is not None:
                    raise RuntimeError(proc.stderr.read())
                try:
                    if request(port, "GET", "/ready") == 204:
                        break
                except OSError:
                    pass
                time.sleep(0.1)
            else:
                raise RuntimeError("local fixture not ready")
            assert request(port, "GET", "/p/ikuai/?q=QUERY_SENTINEL") is None
            assert request(port, "POST", "/p/openwrt/cgi-bin/luci/?q=QUERY_SENTINEL",
                           body=b"BODY_SENTINEL") == 302
            # The server may normalize an escape for routing, but it is not
            # our allowlisted wire spelling and must not generate a record.
            assert request(port, "GET", "/p/%69kuai/?q=ESCAPED_SENTINEL") is None
            assert request(port, "POST", "/p/openwrt/cgi-bin/%6cuci/?q=ESCAPED_SENTINEL",
                           body=b"BODY_SENTINEL") == 302
            assert request(port, "GET", "/p/openwrt/cgi-bin/luci/") == 501
            assert request(port, "GET", "/p/ikuai/extra") == 404
            raw = out.read_text(encoding="utf-8")
            for key in ("COOKIE_SENTINEL", "AUTH_SENTINEL", "AGENT_SENTINEL",
                        "REF_SENTINEL", "QUERY_SENTINEL", "ESCAPED_SENTINEL",
                        "BODY_SENTINEL", "/p/", "invented-login-done"):
                assert key not in raw, f"logged disallowed field: {key}"
            rows = [json.loads(line) for line in raw.splitlines()]
            expected = [
                ("ikuai_entry", "444", "-"),
                ("openwrt_login", "302", "302")
            ]
            assert [(r["family"], r["status"], r["upstream_status"] or "-") for r in rows] == expected, rows
            for row in rows:
                assert sorted(row) == sorted(("family", "status", "upstream_status", "request_id",
                                             "msec", "request_time", "upstream_response_time"))
                assert re.fullmatch(r"[0-9a-f]{32}", row["request_id"])
            assert rows[0]["request_id"] != rows[1]["request_id"]
            print("PASS: front close logged 444/-; upstream redirect logged 302/302")
            print("PASS: query, body, credentials, referrer and user-agent not stored")
            print("PASS: escaped alternate paths/wrong method/wildcard routes excluded")
        finally:
            if proc and proc.poll() is None:
                proc.terminate()
                proc.wait(timeout=5)
            upstream.shutdown()
            upstream.server_close()


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--nginx", default=os.environ.get("NGINX", "nginx"))
    run(p.parse_args().nginx)
