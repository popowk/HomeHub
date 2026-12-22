#!/bin/sh
set -eu
repo=popowk/HomeHub
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
jq -n -e --arg repo "$repo" '
 def pr($name): {state:"closed",merged_at:"2026",base:{ref:"main"},
   head:{repo:{full_name:$repo},ref:$name,sha:("a"*40)},merge_commit_sha:("b"*40)};
 [pr("done"), pr("protected"), pr("main"), pr("new-tip"), pr("busy"), pr("base"),
  (pr("fork")|.head.repo.full_name="other/HomeHub"),
  (pr("unmerged")|.merged_at=null), (pr("preview")|.base.ref="other"),
  (pr("busy")|.state="open"|.merged_at=null|.base.ref="base")]
' > "$tmp/pulls"
jq 'map({name:.head.ref,protected:(.head.ref=="protected"),
  commit:{sha:(if .head.ref=="new-tip" then "c"*40 else .head.sha end)}}) | unique_by(.name)' \
  "$tmp/pulls" > "$tmp/branches"
names=$(jq -sr --arg repo "$repo" --slurpfile branches "$tmp/branches" \
  -f scripts/merged-heads.jq "$tmp/pulls" | cut -f1)
test "$names" = done
echo "Merged branch policy fixture passed"
