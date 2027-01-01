import json
import unittest
from unittest.mock import patch, Mock

from scripts import prune as p

TAG = "v0.1.268"
SHA = "a" * 40


def release(tag=TAG, **extra):
    assets = [dict(name=name, state="uploaded", size=8) for name in p.ASSETS]
    return dict(dict(tag_name=tag, target_commitish=SHA, draft=False, prerelease=False,
                     assets=assets, id=5, updated_at="today"), **extra)


class Retention(unittest.TestCase):
    def test_current_verified_main_only(self):
        env = dict(GITHUB_REPOSITORY=p.REPO, GITHUB_REF="refs/heads/main",
                   GITHUB_EVENT_NAME="push", GITHUB_SHA=SHA)
        with patch.dict(p.ENV, env), patch.object(p, "git", return_value=SHA), patch.object(p, "api") as api:
            for r, tag, head in [(release(assets=[]), SHA, SHA), (release("v0.1.269"), SHA, SHA),
                                 (release(), "moved", SHA), (release(), SHA, "moved")]:
                api.side_effect = [r, {"object": {"sha": tag}}, {"commit": {"sha": head}}]
                with self.assertRaises(SystemExit):
                    p.check(TAG)
            api.side_effect = [release(), {"object": {"sha": SHA}}, {"commit": {"sha": SHA}}]
            p.check(TAG)

    def test_orphan_old_tags_and_preserved_releases(self):
        refs = [("v0.1." + str(i), "commit", SHA) for i in range(1, 270)]
        refs += [("manual", "commit", SHA), ("v0.1.270-rc", "commit", SHA), ("v0.1.310", "tag", SHA),
                 ("v0.1.333\n", "commit", SHA), ("v0.1.1-beta", "commit", SHA)]
        refs[0] = ("v0.1.1", "tag", SHA)
        records = [release(), release("v0.1.2", draft=True), release("v0.1.3", prerelease=True),
                   release("v0.1.4", assets=[]), release("v0.1.5", target_commitish="main"),
                   release("v0.1.6", immutable=True), release("v0.1.100")]
        self.assertEqual(set(p.old_tags(TAG, refs, records)), {"v0.1." + str(n) for n in range(7, 268)})

    def test_artifact_scope_and_pagination(self):
        def old(name, **values):
            run = dict(dict(id=1, repository_id=9, head_repository_id=9, head_branch="main"), **values)
            return p.old_artifact(dict(name=name, workflow_run=run), 3, TAG)
        for name in ("homehub-v0.1.267-binaries", "popowk~HomeHub~X10A7F.dockerbuild"):
            self.assertTrue(old(name))
            for change in (dict(id=3), dict(id=4), dict(head_branch="other"), dict(head_repository_id=17)):
                self.assertFalse(old(name, **change))
        for name in ("homehub-v0.1.268-binaries", "backup.zip", "other.dockerbuild", "homehub-v0.1.269-binaries"):
            self.assertFalse(old(name))
        with patch.object(p, "api", return_value=[{"artifacts": list(range(100))}, {"artifacts": [100]}]):
            self.assertEqual(p.pages("artifacts", "artifacts"), list(range(101)))

    def test_partial_recovery_and_dry_run(self):
        refs = "v0.1.5 commit " + SHA
        artifact = dict(id=7, name="homehub-v0.1.5-binaries",
                        workflow_run=dict(id=9, repository_id=1, head_repository_id=1, head_branch="main"))
        with patch.dict(p.ENV, GITHUB_RUN_ID="10"), patch.object(p, "git", return_value=refs) as git, \
                patch.object(p, "pages", return_value=[artifact]), patch.object(p, "prune_branches"), \
                patch.object(p, "delete") as delete, patch.object(p, "api", return_value=release("v0.1.5")), \
                patch.object(p, "check"):
            records = [release(), release("v0.1.5")]
            p.github(TAG, records, False)
            delete.assert_not_called()
            self.assertEqual(git.call_count, 1)
            p.github(TAG, records, True)
            self.assertEqual([c.args[0] for c in delete.call_args_list],
                             [p.API + "/releases/5", p.API + "/actions/artifacts/7"])
            git.assert_called_with("push", "--atomic", "--force-with-lease=refs/tags/v0.1.5:" + SHA,
                                   "origin", ":refs/tags/v0.1.5")

    def test_lost_release_response(self):
        old = release("v0.1.267", id=4)
        failure = p.subprocess.CalledProcessError(1, ["gh", "api"])
        for present in (False, True):
            rows = [release()] + ([old] if present else [])
            with self.subTest(present=present), patch.object(p.time, "sleep"), \
                    patch.object(p, "api", return_value=old), patch.object(p, "pages", return_value=rows), \
                    patch.object(p, "check") as check, patch.object(p, "delete", side_effect=[failure, None]) as delete:
                p.delete_release(TAG, old)
                check.assert_called_once_with(TAG)
                self.assertEqual([c.args[0] for c in delete.call_args_list],
                                 [p.API + "/releases/4"] * (2 if present else 1))

    def test_release_retry_stops_on_change_or_second_failure(self):
        old = release("v0.1.267", id=4)
        failure = p.subprocess.CalledProcessError(1, ["gh", "api"])
        with patch.object(p.time, "sleep"), patch.object(p, "check") as check, \
                patch.object(p, "api", return_value=old), patch.object(p, "pages") as pages, \
                patch.object(p, "delete", side_effect=failure) as delete:
            for change in (dict(id=6), dict(immutable=True), dict(updated_at="later"),
                           dict(tag_name="manual"), dict(target_commitish="moved"), dict(assets=[])):
                pages.return_value = [release(), dict(old, **change)]
                delete.reset_mock()
                with self.assertRaises(SystemExit):
                    p.delete_release(TAG, old)
                self.assertEqual(delete.call_count, 1)
            for incomplete in ([old], [release(), old, dict(old, id=6)]):
                pages.return_value = incomplete
                delete.reset_mock()
                with self.assertRaises(SystemExit):
                    p.delete_release(TAG, old)
                self.assertEqual(delete.call_count, 1)
            pages.return_value = [release(), old]
            delete.reset_mock()
            with self.assertRaises(p.subprocess.CalledProcessError):
                p.delete_release(TAG, old)
            self.assertEqual(delete.call_count, 2)
            check.side_effect = SystemExit("main moved")
            delete.reset_mock()
            with self.assertRaises(SystemExit):
                p.delete_release(TAG, old)
            self.assertEqual(delete.call_count, 1)

    def test_merged_heads(self):
        pulls, branches = [], []
        for name in ("done", "protected", "main", "new-tip", "busy", "base", "fork", "unmerged", "preview"):
            branches.append(dict(name=name, protected=name == "protected",
                                 commit={"sha": "new" if name == "new-tip" else SHA}))
            repo = "other/HomeHub" if name == "fork" else p.REPO
            pulls.append(dict(state="closed", merged_at=name != "unmerged", merge_commit_sha="b"*40,
                              head=dict(ref=name, sha=SHA, repo={"full_name": repo}),
                              base={"ref": "other" if name == "preview" else "main"}))
        pulls.append(dict(state="open", base={"ref": "base"}, head=pulls[4]["head"]))
        self.assertEqual(list(p.merged_heads(branches, pulls)), [("done", SHA, "b"*40)])

    def test_ghcr_shared_tags_and_untagged_platforms(self):
        def image(i, *tags):
            return dict(id=i, name=str(i), updated_at="today", metadata={"container": {"tags": tags}})
        versions = [image(1, TAG, "latest"), image(2), image(3, "manual", "v0.1.1"), image(4, "v0.1.2"),
                    image(5, "v0.1.3"), image(6, "v0.1.300"), image(7, "v0.1.4")]
        with patch.object(p, "pages", return_value=versions), patch.object(p, "delete") as delete, \
                patch.object(p, "api", side_effect=[versions[4], image(7, "manual")]):
            p.ghcr(TAG, {"v0.1.2"}, True)
            delete.assert_called_once_with(p.PKG + "/5")
            versions.pop(0)
            with self.assertRaises(SystemExit):
                p.ghcr(TAG, set(), True)

    def test_dockerhub_tag_only(self):
        items = [dict(name=k, digest=v) for k, v in
                 [(TAG, "ok"), ("latest", "ok"), ("v0.1.10", "old"), ("v0.1.20", "keep"), ("custom", "other")]]
        client = Mock()
        def response(value):
            return unittest.mock.MagicMock(__enter__=lambda s: Mock(read=lambda: json.dumps(value)))
        client.open.side_effect = [response({"access_token": "fixture"}), response({"results": items[:2], "next": "more"}),
                                   response({"results": items[2:]}), response(items[2]), response(None)]
        with patch.dict(p.ENV, DOCKERHUB_USERNAME="fixture", DOCKERHUB_NAMESPACE="", DOCKERHUB_TOKEN="stub"), \
                patch.object(p.urllib.request, "build_opener", return_value=client), patch.object(p.time, "sleep"):
            p.dockerhub(TAG, {"v0.1.20"}, True)
        deleted = [c.args[0].full_url for c in client.open.call_args_list if c.args[0].method == "DELETE"]
        self.assertEqual(deleted, ["https://hub.docker.com/v2/repositories/fixture/homehub/tags/v0.1.10/"])
