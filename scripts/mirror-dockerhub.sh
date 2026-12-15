#!/usr/bin/env bash
# Run only after the matching GitHub Release and GHCR image were verified.
set -euo pipefail
tag="${1:?Version tag required}"
[[ "$tag" =~ ^v0\.1\.[0-9]+$ ]] || { echo "Invalid version" >&2;exit 2; }
[[ "${GITHUB_REPOSITORY:-}" == popowk/HomeHub ]] || { echo "Unexpected repository" >&2;exit 2; }
: "${DOCKERHUB_USERNAME:?Set Docker Hub username}"
: "${DOCKERHUB_TOKEN:?Set Docker Hub access token}"
: "${GHCR_TOKEN:?Set GHCR read token}"
namespace="${DOCKERHUB_NAMESPACE:-$DOCKERHUB_USERNAME}"
[[ "$namespace" =~ ^[a-z0-9][a-z0-9_-]*$ ]] || { echo "Invalid Docker Hub namespace" >&2;exit 2; }
src="ghcr.io/popowk/homehub"
dest="docker.io/$namespace/homehub"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
auth="$tmp/auth.json"
printf '%s' "$GHCR_TOKEN" | skopeo login --authfile "$auth" --username "$GITHUB_ACTOR" --password-stdin ghcr.io >/dev/null
printf '%s' "$DOCKERHUB_TOKEN" | skopeo login --authfile "$auth" --username "$DOCKERHUB_USERNAME" --password-stdin docker.io >/dev/null
# Do not publish a version which is not a complete stable GitHub Release.
gh release view "$tag" --repo popowk/HomeHub --json isDraft,isPrerelease,assets --jq '(.isDraft==false and .isPrerelease==false) and ([.assets[].name] | contains(["homehub-linux-amd64","homehub-linux-arm64","SHA256SUMS"]))' | grep -qx true
skopeo inspect --authfile "$auth" --raw "docker://$src:$tag" > "$tmp/source"
jq -e '([.manifests[] | select(.platform.os=="linux") | .platform.architecture] | contains(["amd64","arm64"]))' "$tmp/source" >/dev/null
digest=$(skopeo manifest-digest "$tmp/source")
copy_tag(){
 local target="$1"
 # Copy ALL platforms without rewriting the index or its constituent digests.
 skopeo copy --all --preserve-digests --retry-times 3 --authfile "$auth" "docker://$src@$digest" "docker://$dest:$target"
 skopeo inspect --authfile "$auth" --raw "docker://$dest:$target" > "$tmp/dest"
 test "$(skopeo manifest-digest "$tmp/dest")" = "$digest"
 printf 'Docker Hub verified: %s:%s (%s)\n' "$dest" "$target" "$digest"
 if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]];then printf 'Docker Hub verified: `%s:%s` — `%s`\n\n' "$dest" "$target" "$digest" >> "$GITHUB_STEP_SUMMARY";fi
}
copy_tag "$tag"
# A rerun of an older job must not overwrite the current Docker Hub latest.
current=$(gh api repos/popowk/HomeHub/releases/latest --jq .tag_name)
if [[ "$current" == "$tag" ]]; then
 copy_tag latest
else
 echo "Version $tag copied; latest unchanged because current Release is $current."
fi
