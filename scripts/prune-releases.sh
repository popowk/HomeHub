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

# One-time retirement for PR #58 only. The pinned tips are ancestors of main
# or of the retained five-device preview. Never prune a new or updated tip.
[ "$mode" = apply ] && [ "${GITHUB_ACTIONS:-}" = true ] &&
[ "${GITHUB_EVENT_NAME:-}" = push ] && [ "${GITHUB_REF:-}" = refs/heads/main ] || exit 0
[ "$(git show -s --format=%s HEAD)" = 'Merge pull request #58 from popowk/navigation-alerts' ] || exit 0
[ "$(git rev-parse HEAD)" = "$GITHUB_SHA" ] || exit 0
[ "$(gh api "repos/$repo/branches/main" --jq .commit.sha)" = "$GITHUB_SHA" ] || exit 0
gh api --paginate "repos/$repo/branches?per_page=100" > "$tmp/branches"
jq -s -r 'flatten[] | select(.protected==false) | .name+" "+.commit.sha' "$tmp/branches" > "$tmp/live"
cat > "$tmp/retired" <<'BRANCHES'
admin-layout d0c07d71446c403c2fbb8ce8d2b4c86aceec463e
chore/verified-cleanup-f151ce5 4f16f7a5a63c6fdc0db7d00c2620235710f44255
compact-device-editor b4fb0022dae4d784a502f44b94add8ccf6301058
compact-hub-layout a99cafb980b779e50c98ebd058a0f008a1848e7d
ddns-admin-layout 6dd9ddc397fd90d35afdaad64b041a4998cbe238
ddns-and-device-fixes 6a383e36043c78020ae182782477c768f1376318
device-session-assets 16ef9d69f81828763c709438b6d30d70038d16a5
device-static-and-socket 94f20f67adb130fed4ae3dce9a3b3968e1fa95b7
feat/bookmark-navigation 43817b8c3e72e9ee9bac7c1e59cfb5b9af11c456
feature/navigation-admin-146 24ef11f2c50037bef801bcd46c594f7169bf235b
hub-brand-icons-fill 2de0b5d189ea74f06c0fa35a01809697720b3c9f
lan-icon-discovery b9711d83cd29fdfd6b7c00de0fe742b495425086
panel-probe 8147b56902b45c17aac0e069933df9d629aa135e
preview/isolated-root-d3f8570 5cac215847c57485b45f6e51bbd0a43d10d532dc
preview/native-workspace-9af23b1 c35da2e72b98c267c51bb4fa7850746ba8dc76a6
root-device-tabs e59e7eb4a3970eb389c2fb07729a65a856ee1c55
tidy-admin-retention a3f63a521dfceee4403dabf122897dd2210210cf
unified-device-ddns e7bd9ff878ecd1da0abb52a6b8870c5bc0fc9d67
BRANCHES
# The checkout is shallow. Read the actual second parent of the merge object.
git cat-file -p HEAD | awk '/^$/{exit} /^parent / && ++n==2 {print "navigation-alerts",$2}' >> "$tmp/retired"
while read -r branch tip; do
 grep -Fxq "$branch $tip" "$tmp/live" || continue
 case "$branch" in
  preview/*) keepRef=preview/native-status-five-eb21ef7;;
  *) keepRef=main;;
 esac
 kept=$(gh api "repos/$repo/compare/$tip...$keepRef" --jq .status)
 case "$kept" in ahead|identical) ;; *) continue;; esac
 ref="refs/heads/$branch"
 git push --force-with-lease="$ref:$tip" origin ":$ref" || echo "Skipped $branch"
done < "$tmp/retired"
