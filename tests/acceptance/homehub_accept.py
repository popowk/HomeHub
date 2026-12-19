#!/usr/bin/env python3
"""HomeHub acceptance evidence, v1: offline, read-only, no third-party packages."""
import argparse
import collections
import ipaddress
import json
import re
import sys
from pathlib import Path
from urllib.parse import urlsplit

SCHEMA = "homehub-acceptance/v1"
DEVICES = {
    "ikuai": ("login", "left_menu", "navigate", "reload"),
    "openwrt": ("luci_login", "services_rpc", "passwall_ends"),
    "nas": ("desktop_top", "file_station_icons", "package_center_icons"),
    "jellyfin": ("login", "library", "playback"),
    "qbit": ("transfers_load", "transfers_refresh", "no_blocking_js"),
    "dpanel": ("login", "overview_data"),
    "peerbanhelper": ("login", "dashboard_data", "no_blocking_errors"),
}
COMMON = ("edge_on_win11", "candidate_build_confirmed", "real_target_confirmed",
          "same_homehub_tab", "device_session_independent", "login_logout_checked",
          "rapid_switch_and_parallel_tabs", "no_request_crossing", "network_console_reviewed")
GLOBAL = {
  "device_pick_only_trusted_target", "admin_cookie_not_shared", "device_sessions_separate",
  "native_auth_or_scoped_prefill", "mfa_preserved", "tls_trust_and_expiry_errors",
  "no_frame_or_origin_protection_removed", "inflight_and_socket_isolation",
  "redacted_diagnostics", "update_integrity_config_retention_and_rollback",
  "production_port_8098", "wan_single_host_port_no_vpn_no_direct_lan",
}
VERDICTS = ("pass", "fail", "blocked", "not_run")
SCOPES = ("fixture", "lan", "wan")
PROVENANCE = ("unknown", "edge_no_upstream_recorded", "edge_and_upstream_agree",
              "edge_and_upstream_differ", "device_and_edge_agree", "transport_unobserved")

class Invalid(ValueError):
    pass

def must(cond):
    if not cond:
        raise Invalid

def kind(x):
    return isinstance(x, str) and x in VERDICTS

def safe_status(x):
    return type(x) is int and (x == 0 or 100 <= x <= 599)

def origin(url):
    must(isinstance(url, str) and 0 < len(url) <= 32768)
    x = urlsplit(url)
    s = x.scheme.lower()
    must(s in ("http", "https", "ws", "wss") and bool(x.hostname))
    scheme = {"ws": "http", "wss": "https"}.get(s, s)
    host = x.hostname.rstrip(".").lower()
    return scheme, host, x.port or (443 if scheme == "https" else 80)

def entrypoint(url):
    x = urlsplit(url)
    must(x.scheme in ("http","https") and x.username is None and x.password is None
         and x.path in ("","/") and not x.query and not x.fragment)
    return origin(url)

def local_host(h):
    try:
        return not ipaddress.ip_address(h).is_global
    except ValueError:
        return h in ("localhost",) or "." not in h or h.endswith((".local", ".lan", ".localhost",".home.arpa"))

def family(url):
    # Never return any original component (including unknown route segments).
    p = urlsplit(url).path.lower()
    if p == "/" or not p:
        return "root"
    if re.match(r"^/(?:s|p)(?:/|$)", p):
        return "legacy_mount"
    if p.startswith(("/api/", "/webapi/", "/cgi-bin/", "/ubus", "/rpc/")):
        return "api"
    if p.endswith((".js", ".mjs", ".css", ".wasm", ".png", ".svg", ".ico", ".woff2")):
        return "asset"
    return "other"

def identifier(v):
    return isinstance(v, str) and bool(re.fullmatch(r"[a-f0-9]{32}", v))

def correlate(headers, ingress, status):
    # No trace id, duplicate trace headers or nonmatching statuses => no attribution.
    if status == 0:
        return "transport_unobserved"
    ids = [h.get("value") for h in headers if isinstance(h, dict)
           and str(h.get("name","")).lower() == "x-request-id"]
    if len(ids) != 1 or not identifier(ids[0]):
        return "unknown"
    row = ingress.get(ids[0])
    if not row or row["status"] != status:
        return "unknown"
    upstream, device = row["upstream_status"], row["device_status"]
    if device == status and upstream == status:
        return "device_and_edge_agree"
    if upstream is None:
        return "edge_no_upstream_recorded"
    return "edge_and_upstream_agree" if upstream == status else "edge_and_upstream_differ"

def parse_ingress(rows):
    # Optional normalized access counters emitted by a trusted operator; not raw Nginx logs.
    must(isinstance(rows, list) and len(rows) <= 20000)
    out = {}
    for r in rows:
        must(isinstance(r, dict) and set(r) == {"id","status","upstream_status","device_status"})
        must(identifier(r["id"]) and r["id"] not in out and safe_status(r["status"])
             and all(x is None or safe_status(x) for x in (r["upstream_status"],r["device_status"])))
        out[r["id"]] = r
    return out

def template(scope, device):
    keys = list(COMMON) + list(DEVICES[device])
    return {"scope":scope, "device":device, "build_sha":"", "checks":dict.fromkeys(keys,"not_run"),
            "triage":"not_reviewed"}

def check_meta(meta):
    must(isinstance(meta, dict) and set(meta) == {"scope","device","build_sha","checks","triage"})
    scope,device,sha = (meta[k] for k in ("scope","device","build_sha"))
    must(isinstance(scope,str) and scope in SCOPES and isinstance(device,str) and device in DEVICES)
    must(isinstance(sha,str) and bool(re.fullmatch(r"[a-f0-9]{40}", sha)))
    checks = meta["checks"]
    must(isinstance(checks,dict) and set(checks) == set(COMMON).union(DEVICES[device])
         and all(kind(x) for x in checks.values()))
    must(meta["triage"] in ("not_reviewed","blocker","nonblocking_only","clear"))
    return scope,device,sha

def evidence(meta, portal, har, ingressrows):
    scope,_,_ = check_meta(meta)
    base = entrypoint(portal)
    if scope == "wan":
        # HTTPS only; a private IP or reserved example is not an external proof.
        must(base[0] == "https" and not local_host(base[1]) and not base[1].endswith((".test",".invalid",".example")))
    ingress = parse_ingress(ingressrows)
    entries = har["log"]["entries"]
    must(isinstance(entries,list) and len(entries)<=100000)
    counts=collections.Counter()
    errors=collections.Counter()
    origins=collections.Counter()
    routes=collections.Counter()
    for e in entries:
        req,resp=e["request"],e["response"]
        u=req.get("url","")
        must(isinstance(u,str))
        counts["entries"] += 1
        # Browser extensions, data URLs, and blob URLs are never copied into the result.
        if u.split(":",1)[0].lower() not in ("http","https","ws","wss"):
            counts["other_scheme"] += 1
            continue
        o=origin(u)
        st=resp["status"]
        must(safe_status(st))
        ctx = "portal" if o==base else "other_origin"
        fam=family(u)
        origins[ctx] += 1
        routes[fam if ctx=="portal" else "other_origin"] += 1
        doc = str(e.get("_resourceType","")).lower() == "document"
        if doc and o==base and 200 <= st <= 299:
            counts["ok_portal_document"] += 1
        if o!=base and local_host(o[1]):
            counts["foreign_local_requests"] += 1
        if doc and o!=base:
            counts["foreign_documents"] += 1
        if st==0 or st>=400:
            counts["faults"] += 1
            headers = resp.get("headers",[])
            must(isinstance(headers,list))
            where = correlate(headers,ingress,st)
            # Correlation does not establish root cause. Off-origin traffic is always untrusted.
            if ctx!="portal" and where!="transport_unobserved":
                where="unknown"
            errors["%s:%s:%s:%s" % (ctx,fam if ctx=="portal" else "other_origin",st,where)] += 1
    return {"schema":SCHEMA, "meta":meta, "counts":dict(counts),"origins":dict(origins),
            "routes":dict(routes),"fault_bins":dict(errors)}

def nonnegative(x):
    return type(x) is int and 0<=x<=100000

def inspect_report(r):
    must(isinstance(r,dict) and set(r)=={"schema","meta","counts","origins","routes","fault_bins"} and r["schema"]==SCHEMA)
    scope,device,sha=check_meta(r["meta"])
    c,o,rt,fb=(r[k] for k in ("counts","origins","routes","fault_bins"))
    for obj,allowed in [(c,{"entries","other_scheme","ok_portal_document","foreign_local_requests","foreign_documents","faults"}),(o,{"portal","other_origin"}),(rt,{"root","legacy_mount","api","asset","other","other_origin"})]:
        must(isinstance(obj,dict) and set(obj)<=allowed and all(nonnegative(v) for v in obj.values()))
    must(isinstance(fb,dict) and all(nonnegative(v) and isinstance(k,str) and
        bool(re.fullmatch(r"(?:portal|other_origin):(?:root|legacy_mount|api|asset|other|other_origin):(?:0|[45][0-9]{2}):(?:"+"|".join(PROVENANCE)+r")",k)) for k,v in fb.items()))
    total=c.get("entries",0)
    must(sum(o.values())+c.get("other_scheme",0)==total and sum(rt.values())==sum(o.values())
         and sum(fb.values())==c.get("faults",0) and c.get("faults",0)<=sum(o.values())
         and rt.get("other_origin",0)==o.get("other_origin",0)
         and c.get("ok_portal_document",0)<=o.get("portal",0)
         and c.get("foreign_local_requests",0)<=o.get("other_origin",0)
         and c.get("foreign_documents",0)<=o.get("other_origin",0))
    blockers=[]
    if scope=="fixture": blockers.append("synthetic_only")
    if not c.get("ok_portal_document",0): blockers.append("no_successful_portal_document")
    if rt.get("legacy_mount",0): blockers.append("legacy_device_mount_observed")
    if c.get("foreign_documents",0): blockers.append("other_origin_document_requires_separate_review")
    if scope=="wan" and c.get("foreign_local_requests",0): blockers.append("wan_saw_direct_lan_request")
    if c.get("faults",0) and r["meta"]["triage"]!="nonblocking_only": blockers.append("network_faults_not_cleared")
    if r["meta"]["triage"] in ("blocker","not_reviewed"): blockers.append("console_network_not_cleared")
    blockers.extend("check:"+k for k,v in r["meta"]["checks"].items() if v!="pass")
    return scope,device,sha,blockers

def gate(reports,global_checks):
    must(isinstance(global_checks,dict) and set(global_checks)=={"build_sha","checks"} and
         isinstance(global_checks["checks"],dict) and set(global_checks["checks"])==GLOBAL and
         isinstance(global_checks["build_sha"],str) and re.fullmatch(r"[a-f0-9]{40}",global_checks["build_sha"])
         and all(kind(x) for x in global_checks["checks"].values()))
    seen={}
    expected=global_checks["build_sha"]
    for r in reports:
        scope,device,sha,block=inspect_report(r)
        must((scope,device) not in seen and sha==expected)
        seen[(scope,device)]=block
    missing=[s+":"+d for s in ("lan","wan") for d in DEVICES if (s,d) not in seen]
    blocked={s+":"+d:b for (s,d),b in seen.items() if b}
    global_blocked=[k for k,v in global_checks["checks"].items() if v!="pass"]
    ready=not missing and not blocked and not global_blocked
    return {"schema":SCHEMA,"build_sha":expected,"status":"ready_for_human_review" if ready else "not_ready",
            "missing":missing,"blocked":blocked,"global_checks_not_passed":sorted(global_blocked)}

def load_file(path,cap):
    # Read input locally and reject extremely large evidence. Never echo file names or input snippets.
    p=Path(path)
    must(p.is_file() and p.stat().st_size<=cap)
    with p.open("rb") as f:
        data=f.read(cap+1)
    must(len(data)<=cap)
    def unique(pairs):
        d={}
        for k,v in pairs:
            must(k not in d)
            d[k]=v
        return d
    return json.loads(data.decode("utf-8-sig"),object_pairs_hook=unique)

def main(argv=None):
    pa=argparse.ArgumentParser(description=__doc__)
    sub=pa.add_subparsers(dest="action",required=True)
    t=sub.add_parser("template");t.add_argument("scope",choices=SCOPES);t.add_argument("device",choices=DEVICES)
    sub.add_parser("gate-template")
    s=sub.add_parser("summarize");s.add_argument("--observations",required=True);s.add_argument("--origin",required=True)
    s.add_argument("--har",required=True);s.add_argument("--correlated-ingress")
    g=sub.add_parser("gate");g.add_argument("--global-checks",required=True);g.add_argument("report",nargs="*")
    args=pa.parse_args(argv)
    try:
        if args.action=="template":
            data=template(args.scope,args.device)
        elif args.action=="gate-template":
            data={"build_sha":"","checks":dict.fromkeys(sorted(GLOBAL),"not_run")}
        elif args.action=="summarize":
            data=evidence(load_file(args.observations,32768),args.origin,load_file(args.har,128*1024*1024),
                       load_file(args.correlated_ingress,4*1024*1024) if args.correlated_ingress else [])
            inspect_report(data)
        else:
            data=gate([load_file(p,1024*1024) for p in args.report],load_file(args.global_checks,32768))
        print(json.dumps(data,ensure_ascii=True,indent=2,sort_keys=True))
        return int(args.action=="gate" and data["status"]!="ready_for_human_review")
    except (OSError,ValueError,KeyError,TypeError,OverflowError,RecursionError):
        print("Invalid or unreadable input; no raw input was printed.",file=sys.stderr)
        return 2

if __name__=="__main__":
    raise SystemExit(main())
