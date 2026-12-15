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
