#!/bin/sh
# Only this project's generated stable releases. Retain five newest plus current latest.
set -eu
keep=5
mode="${1:-dry-run}"
case "$mode" in dry-run|apply) ;; *) exit 2;; esac
repo="${GITHUB_REPOSITORY:-popowk/HomeHub}"
[ "$repo" = popowk/HomeHub ] || { echo "Unexpected repository";exit 1; }
latest=$(gh api "repos/$repo/releases/latest" --jq .tag_name)
case "$latest" in v0.1.*) ;; *) echo "Unexpected latest tag";exit 1;;esac
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
gh api --paginate "repos/$repo/releases?per_page=100" > "$tmp/releases"
jq -s --arg latest "$latest" --argjson keep "$keep" '
 flatten | map(select(.draft==false and .prerelease==false and (.tag_name|test("^v0\\.1\\.[0-9]+$")))) |
 sort_by(.tag_name|split(".")[-1]|tonumber) | reverse |
 .[$keep:] | map(select(.tag_name!=$latest)) | .[:10] | .[].tag_name' -r "$tmp/releases" > "$tmp/plan"
while IFS= read -r tag;do
 [ -n "$tag" ] || continue
 printf '%s %s\n' "$mode" "$tag"
 # Keep Git tags and source history. Only remove old binary Release entries.
 if [ "$mode" = apply ];then gh release delete "$tag" --repo "$repo" --yes;fi
done < "$tmp/plan"

# Retire the merged feature branch only after a successful release.
# Never remove a branch after it has changed or become protected.
[ "$mode" = apply ] && [ "${GITHUB_ACTIONS:-}" = true ] &&
[ "${GITHUB_EVENT_NAME:-}" = push ] && [ "${GITHUB_REF:-}" = refs/heads/main ] || exit 0
[ "$(git show -s --format=%s HEAD)" = 'Merge pull request #61 from popowk/inline-backup-page' ] || exit 0
[ "$(git rev-parse HEAD)" = "$GITHUB_SHA" ] || exit 0
[ "$(gh api "repos/$repo/branches/main" --jq .commit.sha)" = "$GITHUB_SHA" ] || exit 0
gh api --paginate "repos/$repo/branches?per_page=100" > "$tmp/branches"
jq -s -r 'flatten[] | select(.protected==false) | .name+" "+.commit.sha' "$tmp/branches" > "$tmp/live"
git cat-file -p HEAD | awk '/^$/{exit} /^parent / && ++n==2 {print "inline-backup-page",$2}' > "$tmp/retired"
while read -r branch tip; do
 grep -Fxq "$branch $tip" "$tmp/live" || continue
 kept=$(gh api "repos/$repo/compare/$tip...main" --jq .status)
 case "$kept" in ahead|identical) ;; *) continue;; esac
 ref="refs/heads/$branch"
 git push --force-with-lease="$ref:$tip" origin ":$ref" || echo "Skipped $branch"
done < "$tmp/retired"
