#!/usr/bin/env bash
# Run only after CI tests and the matching GHCR image were verified.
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
# Image publication is independent of binary Release write permissions.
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
# Only mirror latest when it is exactly the verified source digest and
# this is still the current main commit. Old workflow reruns cannot move it.
main=$(gh api repos/popowk/HomeHub/commits/main --jq .sha)
skopeo inspect --authfile "$auth" --raw "docker://$src:latest" > "$tmp/latest"
if [[ "$main" == "$GITHUB_SHA" && "$(skopeo manifest-digest "$tmp/latest")" == "$digest" ]]; then
 copy_tag latest
else
 echo "Version $tag copied; latest unchanged (newer main or image)."
fi
