import contextlib, copy, io, json, os, subprocess, sys, tempfile, unittest
from pathlib import Path
from unittest.mock import patch

from homehub_accept import Invalid, GLOBAL, DEVICES, evidence, gate, inspect_report, main, template
SHA="a"*40
BASE="https://portal.example.org"
HIDDEN="SYNTHETIC-SECRET-NEVER-EXPORT"
RID="1"*32

def row(path="/",status=200,ty="document",trace=None):
    return {"_resourceType":ty,"request":{"method":"GET","url": (BASE+path if path.startswith("/") else path),
      "headers":[{"name":"Cookie","value":HIDDEN}],"postData":{"text":HIDDEN}},
      "response":{"status":status,"headers":[{"name":"X-Request-Id","value":trace}] if trace else [],
       "content":{"text":HIDDEN},"cookies":[{"name":"dummy","value":HIDDEN}]}}

def meta(s="lan",d="ikuai"):
    m=template(s,d);m["build_sha"]=SHA
    m["checks"]=dict.fromkeys(m["checks"],"pass");m["triage"]="clear";return m

def rep(s="lan",d="ikuai",entries=None,r=None,i=None):
    return evidence(r or meta(s,d), BASE, {"log":{"entries":[row()] if entries is None else entries}},i or [])

def frame(st,up,dev=None):
    return {"id":RID,"status":st,"upstream_status":up,"device_status":dev}

class AcceptanceTests(unittest.TestCase):
    def test_redaction_including_path_fragment_query_headers_body(self):
        u="/api/"+HIDDEN+"?api_key="+HIDDEN+"&sid="+HIDDEN+"#"+HIDDEN
        r=rep(entries=[row("/?token="+HIDDEN),row(u,404,"xhr",RID),
                       row("https://"+HIDDEN.lower()+".example.net/#"+HIDDEN,403,"script"),
                       row("data:text/plain,"+HIDDEN)])
        out=json.dumps(r).lower()
        for sensitive in (HIDDEN,RID,BASE,"?","api_key","sessionid","/api/","cookie\"","headers","postdata","response\""):
            self.assertNotIn(sensitive.lower(),out)
        self.assertIn("portal:api:404:unknown",r["fault_bins"])
        self.assertIn("other_origin:other_origin:403:unknown",r["fault_bins"])
        self.assertIn("network_faults_not_cleared",inspect_report(r)[3])

    def test_correlated_faults(self):
        for code,up,dev,where in [(404,404,None,"edge_and_upstream_agree"),(444,None,None,"edge_no_upstream_recorded"),
          (444,302,None,"edge_and_upstream_differ"),(404,404,404,"device_and_edge_agree"),
          (0,None,None,"transport_unobserved")]:
            with self.subTest(code=code,where=where):
                r=rep(entries=[row("/",code,trace=RID)],i=[frame(code,up,dev)])
                self.assertIn("portal:root:%d:%s"%(code,where),r["fault_bins"])
    def test_unmatched_fault_unattributed(self):
        r=rep(entries=[row("/",444,trace=RID)],i=[frame(302,302)])
        self.assertIn("portal:root:444:unknown",r["fault_bins"])
        e=row("/",444,trace=RID);e["response"]["headers"]*=2
        self.assertIn("portal:root:444:unknown",rep(entries=[e],i=[frame(444,None)])["fault_bins"])
    def test_external_trace_not_trusted(self):
        r=rep(entries=[row("https://offsite.example.net/",444,trace=RID)],i=[frame(444,None)])
        self.assertIn("other_origin:other_origin:444:unknown",r["fault_bins"])
    def test_no_unknown_ingress_fields_or_duplicate_ids(self):
        for rows in ([dict(frame(404,404),path=HIDDEN)],[frame(404,404),frame(404,404)]):
            with self.assertRaises(Invalid): rep(i=rows)
    def test_root_portal_and_real_device_checks(self):
        m=meta();m["checks"]["left_menu"]="fail"
        self.assertIn("check:left_menu",inspect_report(rep(r=m))[3])
        self.assertIn("no_successful_portal_document",inspect_report(rep(entries=[row("/icon.svg",200,"image")]))[3])
    def test_private_wan_and_mount_blocks_but_native_paths_do_not(self):
        e=[row(),row("/p/nas/folder"),row("http://192.0.2.23/icon.png",200,"image")]
        b=inspect_report(rep("wan","nas",e))[3]
        self.assertIn("legacy_device_mount_observed",b);self.assertIn("wan_saw_direct_lan_request",b)
        self.assertEqual(inspect_report(rep(entries=[row(),row("/login"),row("/api/a",200,"xhr"),row("/dashboard")]))[3],[])
    def test_foreign_document_requires_review(self):
        self.assertIn("other_origin_document_requires_separate_review",
                      inspect_report(rep(entries=[row(),row("https://outside.example.com/page")]))[3])
    def test_reject_wan_http_private_or_url_credentials(self):
        for origin in ("http://portal.example.org","https://127.0.0.1","https://foo.local","https://x:y@example.org",
                       "https://portal.example.org/path","https://portal.example.org/?key=x"):
            with self.subTest(origin=origin),self.assertRaises(Invalid):
                evidence(meta("wan"),origin,{"log":{"entries":[]}},[])
    def test_no_automatic_fault_disposition(self):
        m=meta();m["triage"]="nonblocking_only"
        self.assertFalse(inspect_report(rep(r=m,entries=[row(),row("/icon.png",404,"image")]))[3])
        m["triage"]="not_reviewed"
        self.assertIn("console_network_not_cleared",inspect_report(rep(r=m))[3])
    def test_require_all_14_sessions_and_same_build(self):
        glob={"build_sha":SHA,"checks":dict.fromkeys(GLOBAL,"pass")}
        self.assertEqual(len(gate([],glob)["missing"]),14)
        rs=[rep(s,d) for s in ("lan","wan") for d in DEVICES]
        self.assertEqual(gate(rs,glob)["status"],"ready_for_human_review")
        self.assertEqual(gate(rs[:-1],glob)["status"],"not_ready")
        rs[-1]["meta"]["build_sha"]="b"*40
        with self.assertRaises(Invalid):gate(rs,glob)
        with self.assertRaises(Invalid):gate(rs[:1]*2,glob)
    def test_synthetic_global_unknown_and_nonpass_never_release(self):
        glob={"build_sha":SHA,"checks":dict.fromkeys(GLOBAL,"pass")}
        self.assertIn("synthetic_only",inspect_report(rep("fixture"))[3])
        self.assertEqual(gate([rep("fixture")],glob)["status"],"not_ready")
        rs=[rep(s,d) for s in ("lan","wan") for d in DEVICES]
        glob["checks"]["production_port_8098"]="not_run"
        self.assertEqual(gate(rs,glob)["status"],"not_ready")
    def test_template_defaults_untested(self):
        m=template("lan","openwrt")
        self.assertTrue(all(x=="not_run" for x in m["checks"].values()));self.assertIn("passwall_ends",m["checks"])
    def test_reject_forged_report_nonfinite_extra_or_private_labels(self):
        for change in ("counts","label","meta","bad_keys"):
            r=rep()
            if change=="counts": r["counts"]["ok_portal_document"]=99
            elif change=="label":r["routes"][HIDDEN]=1
            elif change=="meta":r["meta"]["checks"]["left_menu"]=HIDDEN
            else:r["fault_bins"][HIDDEN]=1
            with self.assertRaises(Invalid):inspect_report(r)
    def test_cli_never_echoes_bad_input_and_does_not_rewrite_evidence(self):
        with tempfile.TemporaryDirectory() as tmp:
            h,m=Path(tmp)/"sample.har",Path(tmp)/"ops.json"
            h.write_text(json.dumps({"log":{"entries":[row("/?token="+HIDDEN)]}}));m.write_text(json.dumps(meta()))
            original=h.read_bytes()
            with contextlib.redirect_stdout(io.StringIO()) as out:
                self.assertEqual(main(["summarize","--har",str(h),"--origin",BASE,"--observations",str(m)]),0)
            self.assertNotIn(HIDDEN,out.getvalue());self.assertEqual(h.read_bytes(),original)
            h.write_text('{"foo":1,"foo":2}')
            with contextlib.redirect_stderr(io.StringIO()) as err:
                self.assertEqual(main(["summarize","--har",str(h),"--origin",BASE,"--observations",str(m)]),2)
            self.assertNotIn(str(h),err.getvalue())
if __name__=="__main__":unittest.main(verbosity=2)
