"""Prune generated HomeHub versions only after a verified main publication."""
import argparse
import json
import os
import re
import subprocess
import time
import urllib.error
import urllib.request

REPO = "popowk/HomeHub"
API = "repos/" + REPO
PKG = "users/popowk/packages/container/homehub/versions"
ASSETS = {"homehub-linux-amd64", "homehub-linux-arm64", "SHA256SUMS"}
ENV = os.environ


def version(tag):
    match = re.fullmatch(r"v0\.1\.([1-9][0-9]*)", tag)
    return int(match[1]) if match else 0


def git(*args):
    return subprocess.check_output(["git", *args], text=True).strip()


def api(path, *args):
    env = ENV
    if path.startswith(PKG) and ENV.get("PACKAGE_TOKEN"):
        env = dict(ENV, GH_TOKEN=ENV["PACKAGE_TOKEN"])
    raw = subprocess.check_output(["gh", "api", path, *args], env=env)
    return json.loads(raw) if raw.strip() else None


def pages(path, key=None):
    sep = "&" if "?" in path else "?"
    data = api(path + sep + "per_page=100", "--paginate", "--slurp")
    return [item for page in data for item in (page[key] if key else page)]


def complete(release):
    assets = release["assets"]
    return (not release["draft"] and not release["prerelease"] and
            len(assets) == len(ASSETS) and {a["name"] for a in assets} == ASSETS and
            all(a["state"] == "uploaded" and a["size"] > 0 for a in assets))


def check(tag):
    sha = ENV["GITHUB_SHA"]
    if (ENV.get("GITHUB_REPOSITORY") != REPO or ENV.get("GITHUB_REF") != "refs/heads/main"
            or ENV.get("GITHUB_EVENT_NAME") not in ("push", "workflow_dispatch")
            or not version(tag) or git("rev-parse", "HEAD") != sha):
        raise SystemExit("Unexpected checkout or event")
    latest = api(API + "/releases/latest")
    if (latest["tag_name"] != tag or not complete(latest) or
            api(API + "/git/ref/tags/" + tag)["object"]["sha"] != sha or
            api(API + "/branches/main")["commit"]["sha"] != sha):
        raise SystemExit("Refusing cleanup: latest, tag or main no longer matches")


def old_tags(tag, refs, releases):
    # Only lightweight release tags on the checked-out history. A retained
    # draft, manual release or unexpected attachment also protects its tag.
    candidates = {name: sha for name, kind, sha in refs
                  if kind == "commit" and 0 < version(name) < version(tag)}
    for r in releases:
        name = r["tag_name"]
        if (not complete(r) or r.get("immutable") or
                r["target_commitish"] != candidates.get(name)):
            candidates.pop(name, None)
    return candidates


def old_artifact(item, run, tag):
    source = item.get("workflow_run") or {}
    if (source.get("head_branch") != "main" or not source.get("repository_id")
            or source.get("head_repository_id") != source["repository_id"]
            or not 0 < source.get("id", 0) < run):
        return False
    name = item["name"]
    match = re.fullmatch(r"homehub-(v0\.1\.[0-9]+)-binaries", name)
    if match:
        return 0 < version(match[1]) < version(tag)
    return bool(re.fullmatch(r"popowk~HomeHub~[A-Za-z0-9]+\.dockerbuild", name))


def delete(path):
    api(path, "--method", "DELETE")
    time.sleep(1)  # Serialize writes during the initial backlog.


def merged_heads(branches, pulls):
    busy = {"main"}
    merged = {}
    for pr in pulls:
        head, base = pr["head"], pr["base"]["ref"]
        own = (head.get("repo") or {}).get("full_name") == REPO
        if pr["state"] == "open":
            busy.add(base)
            if own:
                busy.add(head["ref"])
        elif own and base == "main" and pr.get("merged_at"):
            merged[head["ref"], head["sha"]] = pr["merge_commit_sha"]
    for b in branches:
        name, tip = b["name"], b["commit"]["sha"]
        merge = merged.get((name, tip))
        if not b["protected"] and name not in busy and merge:
            yield name, tip, merge


def prune_branches(apply):
    branches = pages(API + "/branches")
    if not any(b["name"] != "main" and not b["protected"] for b in branches):
        return
    for name, tip, merge in merged_heads(branches, pages(API + "/pulls?state=all")):
        if not all(re.fullmatch("[a-f0-9]{40}", sha) for sha in [tip, merge]):
            continue
        if subprocess.call(["git", "merge-base", "--is-ancestor", merge, "HEAD"]):
            continue
        if git("rev-parse", tip + "^{tree}") != git("rev-parse", merge + "^{tree}"):
            continue
        ref = "refs/heads/" + name
        git("check-ref-format", ref)
        print("Merged branch:", name)
        if apply:
            git("push", "--force-with-lease=" + ref + ":" + tip, "origin", ":" + ref)


def releases_for(tag):
    rows = pages(API + "/releases")
    if not any(r["tag_name"] == tag for r in rows):
        raise SystemExit("Incomplete release list")
    return rows


def delete_release(tag, old):
    path = API + "/releases/" + str(old["id"])

    def remove(current):
        keys = ("id", "tag_name", "target_commitish", "updated_at")
        if (any(current[k] != old[k] for k in keys) or current.get("immutable")
                or not complete(current)):
            raise SystemExit("Release changed; retry on next publication")
        delete(path)

    try:
        remove(api(path))
    except (subprocess.CalledProcessError, json.JSONDecodeError):
        # A lost reply can mean the delete already succeeded. Reconcile by ID
        # and tag before allowing a single retry on the same verified main.
        print("Rechecking release after GitHub API failure:", old["tag_name"], flush=True)
        time.sleep(5)
        check(tag)
        rows = releases_for(tag)
        matches = [r for r in rows if r["id"] == old["id"] or r["tag_name"] == old["tag_name"]]
        if len(matches) > 1:
            raise SystemExit("Ambiguous release; cleanup stopped")
        if matches:
            remove(matches[0])


def github(tag, releases, apply):
    refs = git("for-each-ref", "--merged=HEAD", "--format=%(refname:strip=2) %(objecttype) %(objectname)", "refs/tags")
    tags = old_tags(tag, [row.split() for row in refs.splitlines()], releases)
    stale = [r for r in releases if r["tag_name"] in tags]
    run = int(ENV["GITHUB_RUN_ID"])
    # Snapshot every page before deleting. Otherwise page boundaries shift.
    items = pages(API + "/actions/artifacts", "artifacts")
    artifacts = [a["id"] for a in items if old_artifact(a, run, tag)]
    print(f"Keep {tag}. Old releases: {len(stale)}, tags: {len(tags)}, artifacts: {len(artifacts)}", flush=True)
    if apply:
        for r in stale:
            delete_release(tag, r)
        if tags:
            check(tag)
            lease = ["--force-with-lease=refs/tags/" + k + ":" + v for k, v in tags.items()]
            git("push", "--atomic", *lease, "origin", *[":refs/tags/" + k for k in tags])
        check(tag)
        for ident in artifacts:
            delete(API + "/actions/artifacts/" + str(ident))
    prune_branches(apply)


def obsolete(name, tag, keep):
    return 0 < version(name) < version(tag) and name not in keep


def ghcr(tag, keep, apply):
    versions = pages(PKG)
    def tags(v):
        return v["metadata"]["container"]["tags"]
    # Each package version may have many tags. Untagged manifests may be
    # platform images or attestations referenced by a live multi-arch index.
    live = [v for v in versions if {tag, "latest"} <= set(tags(v))]
    if len(live) != 1:
        raise SystemExit("GHCR latest and version must share a manifest")
    stale = [v for v in versions if tags(v) and v["name"] != live[0]["name"]
             and all(obsolete(t, tag, keep) for t in tags(v))]
    print(f"GHCR: {len(stale)} obsolete tagged versions; keeping {tag} and latest", flush=True)
    if apply:
        for v in stale:
            path = PKG + "/" + str(v["id"])
            cur = api(path)
            if (cur["id"] == v["id"] and cur["name"] == v["name"] and
                    tags(cur) == tags(v) and cur["updated_at"] == v["updated_at"]):
                delete(path)
            else:
                print("Skipped a changed package version:", v["id"])


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def dockerhub(tag, keep, apply):
    user, token = ENV.get("DOCKERHUB_USERNAME"), ENV.get("DOCKERHUB_TOKEN")
    if not user or not token:
        print("Docker Hub mirror not configured")
        return
    namespace = ENV.get("DOCKERHUB_NAMESPACE") or user
    if not re.fullmatch("[a-z0-9][a-z0-9_-]*", namespace):
        raise SystemExit("Invalid Docker Hub namespace")
    path = "/namespaces/" + namespace + "/repositories/homehub/tags"
    client = urllib.request.build_opener(NoRedirect)
    headers = {"Content-Type": "application/json"}

    def hub(endpoint, method="GET", body=None):
        req = urllib.request.Request("https://hub.docker.com/v2" + endpoint, body, headers, method=method)
        with client.open(req, timeout=25) as res:
            if method != "DELETE":
                return json.load(res)

    auth = json.dumps({"identifier": user, "secret": token}).encode()
    headers["Authorization"] = "Bearer " + hub("/auth/token", "POST", auth)["access_token"]
    inventory = {}
    page = 1
    while True:
        data = hub(path + "?page_size=100&page=" + str(page))
        inventory.update((t["name"], t.get("digest")) for t in data["results"])
        if not data.get("next"):
            break
        page += 1
    if not inventory.get(tag) or inventory.get("latest") != inventory[tag]:
        raise SystemExit("Docker Hub latest and version must share a manifest")
    stale = [name for name in inventory if obsolete(name, tag, keep)]
    print(f"Docker Hub: {len(stale)} obsolete version tags; keeping {tag} and latest", flush=True)
    if apply:
        for name in stale:
            current = hub(path + "/" + name)
            if current["name"] == name and current.get("digest") == inventory[name]:
                # Delete an individual tag only, never a manifest by digest.
                hub("/repositories/" + namespace + "/homehub/tags/" + name + "/", "DELETE")
                time.sleep(1)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", choices=["github", "ghcr", "dockerhub"])
    parser.add_argument("--apply", action="store_true")
    args = parser.parse_args()
    tag = "v0.1." + ENV["GITHUB_RUN_NUMBER"]
    check(tag)
    releases = releases_for(tag)
    if args.target == "github":
        github(tag, releases, args.apply)
    else:
        keep = {r["tag_name"] for r in releases}
        (ghcr if args.target == "ghcr" else dockerhub)(tag, keep, args.apply)


if __name__ == "__main__":
    main()
