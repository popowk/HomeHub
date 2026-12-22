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

# Retire completed PR heads only on the current published main. Check trees
# rather than ancestry alone: squash merges have new commit IDs.
[ "$mode" = apply ] && [ "${GITHUB_ACTIONS:-}" = true ] &&
[ "${GITHUB_EVENT_NAME:-}" = push ] && [ "${GITHUB_REF:-}" = refs/heads/main ] || exit 0
[ "$(git rev-parse HEAD)" = "$GITHUB_SHA" ] || exit 0
[ "$(gh api "repos/$repo/branches/main" --jq .commit.sha)" = "$GITHUB_SHA" ] || exit 0
gh api --paginate "repos/$repo/branches?per_page=100" > "$tmp/branches"
gh api --paginate "repos/$repo/pulls?state=all&per_page=100" > "$tmp/pulls"
jq -s -r --arg repo "$repo" --slurpfile branches "$tmp/branches" \
  -f scripts/merged-heads.jq "$tmp/pulls" > "$tmp/plan"
while read -r branch tip merge; do
 git check-ref-format "refs/heads/$branch" || continue
 # Require the merged change to remain on main, and skip conflict resolutions
 # or partial merges whose file trees differ from the branch.
 status=$(gh api "repos/$repo/compare/$merge...$GITHUB_SHA" --jq .status)
 case "$status" in ahead|identical) ;; *) continue;; esac
 source_tree=$(gh api "repos/$repo/git/commits/$tip" --jq .tree.sha)
 merged_tree=$(gh api "repos/$repo/git/commits/$merge" --jq .tree.sha)
 [ -n "$source_tree" ] && [ "$source_tree" = "$merged_tree" ] || continue
 ref="refs/heads/$branch"
 git push --force-with-lease="$ref:$tip" origin ":$ref" || echo "Skipped $branch"
done < "$tmp/plan"
