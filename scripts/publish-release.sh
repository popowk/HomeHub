#!/usr/bin/env bash
set -euo pipefail
tag="v0.1.${GITHUB_RUN_NUMBER:?}"
[[ "$tag" =~ ^v0\.1\.[0-9]+$ ]]
[[ "${GITHUB_REPOSITORY:-}" == popowk/HomeHub ]]
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
retry(){
 for delay in 0 5 15 30;do
  sleep "$delay"
  if "$@";then return 0;fi
 done
 return 1
}
# Refuse to replace already-published assets; only a matching draft can resume.
ensure_draft(){
 if gh release view "$tag" --json isDraft,targetCommitish > "$tmp/release.json";then
  jq -e --arg sha "$GITHUB_SHA" '.isDraft==true and .targetCommitish==$sha' "$tmp/release.json" >/dev/null
 else
  gh release create "$tag" --draft --target "$GITHUB_SHA" --title "$tag" --generate-notes
 fi
}
(cd dist && sha256sum -c SHA256SUMS)
if ! retry ensure_draft;then
 echo "::error::Unable to create or resume the matching release draft. Check Actions contents:write and HOMEHUB_RELEASE_TOKEN permissions; version image and compiled artifact remain available."
 exit 1
fi
retry gh release upload "$tag" dist/homehub-linux-amd64 dist/homehub-linux-arm64 dist/SHA256SUMS --clobber
# Query GitHub's asset metadata before making a draft visible to auto-updaters.
gh release view "$tag" --json isDraft,assets > "$tmp/assets.json"
for name in homehub-linux-amd64 homehub-linux-arm64 SHA256SUMS;do
 size=$(wc -c < "dist/$name" | tr -d '[:space:]')
 jq -e --arg name "$name" --argjson size "$size" '.isDraft==true and ([.assets[]|select(.name==$name and .size==$size)]|length)==1' "$tmp/assets.json" >/dev/null
done
# Download through the authenticated release API and verify actual uploaded bytes.
mkdir "$tmp/download"
retry gh release download "$tag" --dir "$tmp/download" --pattern homehub-linux-amd64 --pattern homehub-linux-arm64 --pattern SHA256SUMS --clobber
for name in homehub-linux-amd64 homehub-linux-arm64 SHA256SUMS;do
 cmp "dist/$name" "$tmp/download/$name"
done
(cd "$tmp/download" && sha256sum -c SHA256SUMS)
current=$(gh api repos/popowk/HomeHub/releases/latest --jq .tag_name)
[[ "$current" =~ ^v0\.1\.([0-9]+)$ ]]
(( BASH_REMATCH[1] < GITHUB_RUN_NUMBER ))
retry gh release edit "$tag" --draft=false --latest
gh release view "$tag" --json isDraft,assets --jq '(.isDraft == false) and ([.assets[].name] | contains(["homehub-linux-amd64","homehub-linux-arm64","SHA256SUMS"]))' | grep -qx true
