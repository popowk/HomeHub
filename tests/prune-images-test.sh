#!/bin/sh
set -eu
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
# Includes latest, protected release, untagged child manifest, unknown tag, recent tag,
# five newest generated versions and an old eligible image.
jq -n '
 def v($id;$tags;$time):{id:$id,created_at:$time,updated_at:$time,metadata:{container:{tags:$tags}}};
 "2025-01-01T00:00:00Z" as $old |
 [v(1;["v0.1.1"];$old),v(2;["v0.1.2"];$old),v(3;["latest","v0.1.3"];$old),v(4;[];$old),v(5;["manual","v0.1.4"];$old),v(6;["v0.1.5"];"2026-01-01T00:00:00Z")] +
 [range(10;15) as $n | v($n;["v0.1."+($n|tostring)];$old)]
' > "$tmp"
jq -e --argjson protected '["v0.1.2"]' --argjson cutoff 1750000000 -f scripts/prune-images.jq "$tmp" | jq -e 'map(.id)==[1]' >/dev/null
echo "GHCR retention policy fixture passed"
