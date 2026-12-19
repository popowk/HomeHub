"""Optional: Node runs UI wiring only; portal never spawns it. Linux RSS is the entire Python demo process."""
import json, platform, shutil, subprocess, sys, time
from pathlib import Path
from demo import lab

def rss():
    if not Path("/proc/self/status").is_file(): return "not measured"
    for line in Path("/proc/self/status").read_text().splitlines():
        if line.startswith("VmRSS:"):return line.split(":")[1].strip()
    return "not measured"

if __name__=="__main__":
    with lab() as (g,upstream,key):
        time.sleep(.2)
        print("Linux /proc/self/status VmRSS, Python %s, %s %s, idle portal + TWO in-process mock upstreams: %s" % (platform.python_version(),platform.system(),platform.machine(),rss()),flush=True)
        if shutil.which("node"):
            subprocess.run(["node",str(Path(__file__).with_name("test_ui.mjs"))],input=json.dumps({"origin":g.origin,"key":key}),text=True,check=True,timeout=15)
            print("After one synthetic UI session, combined Python process VmRSS:",rss(),flush=True)
        else:
            print("Optional Node UI smoke NOT RUN: node not found.")
