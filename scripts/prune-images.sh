#!/bin/sh
set -eu
mode="${1:-dry-run}"
case "$mode" in dry-run|apply) ;; *) exit 2;; esac
[ "${GITHUB_REPOSITORY:-popowk/HomeHub}" = popowk/HomeHub ] || exit 1
# This repository is owned by a user, not an organization.
endpoint=users/popowk/packages/container/homehub/versions
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
# Refuse to plan deletions if published release enumeration fails.
gh api --paginate "repos/popowk/HomeHub/releases?per_page=100" > "$tmp/releases"
jq -es 'flatten | map(select(.draft==false and .prerelease==false)|.tag_name) | select(length>0)' "$tmp/releases" > "$tmp/protected"
gh api --paginate "$endpoint?per_page=100" > "$tmp/versions"
jq -es 'flatten' "$tmp/versions" > "$tmp/all"
cutoff=$(($(date +%s)-30*86400))
jq -e --argjson cutoff "$cutoff" --argjson protected "$(cat "$tmp/protected")" -f scripts/prune-images.jq "$tmp/all" > "$tmp/plan"
cat "$tmp/plan"
[ "$mode" = apply ] || exit 0
jq -r '.[].id' "$tmp/plan" > "$tmp/ids"
while IFS= read -r id;do
 [ -n "$id" ] || continue
 # Re-fetch and compare tags/timestamps immediately before deletion.
 gh api "$endpoint/$id" > "$tmp/current"
 jq -es '.[0] as $cur | .[1][] | select(.id==$cur.id) | select(.metadata.container.tags==$cur.metadata.container.tags and .updated_at==$cur.updated_at)' "$tmp/current" "$tmp/all" >/dev/null || { echo "Version $id changed; skipping";continue; }
 gh api --method DELETE "$endpoint/$id"
done < "$tmp/ids"
