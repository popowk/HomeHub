#!/bin/sh
set -eu
DATA=/data
STATE="$DATA/update"
mkdir -p "$STATE"
current="$STATE/homehub"
previous="$STATE/previous"
bad="$STATE/rejected"
child=""
sleep_pid=""
status(){
 # All arguments are fixed state labels or validated version tags.
 printf '{"state":"%s","version":"%s","time":"%s"}\n' "$1" "${2:-}" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$STATE/status.tmp" && mv "$STATE/status.tmp" "$STATE/status.json" || true
}
stop_child() {
 if [ -n "$child" ]; then kill "$child" 2>/dev/null || true; wait "$child" 2>/dev/null || true; child=""; fi
}
shutdown(){ [ -z "$sleep_pid" ] || kill "$sleep_pid" 2>/dev/null || true; stop_child; exit 0; }
trap shutdown TERM INT
start(){ "$1" & child=$!; }
healthy(){
 i=0
 while [ "$i" -lt 20 ]; do
  kill -0 "$child" 2>/dev/null || return 1
  if curl -fsS --max-time 2 http://127.0.0.1:8080/healthz >/dev/null; then return 0; fi
  i=$((i+1));sleep 1
 done
 return 1
}
version_number(){ printf '%s\n' "$1" | sed -n 's/^v0\.1\.\([0-9][0-9]*\)$/\1/p'; }
bundled=/usr/local/bin/homehub
if [ ! -x "$current" ]; then cp "$bundled" "$current";chmod 700 "$current"; fi
# A manually refreshed container image may contain a newer bundled release.
bv=$(version_number "$("$bundled" --version)");cv=$(version_number "$("$current" --version 2>/dev/null || true)")
if [ -n "$bv" ] && [ "$bv" -gt "${cv:-0}" ]; then cp "$current" "$previous";cp "$bundled" "$current.new";chmod 700 "$current.new";mv "$current.new" "$current";fi
printf '1\n' > "$STATE/manual-capable"
# Discard interrupted temporary downloads; retain current and rollback binaries.
for p in "$STATE"/download.*; do [ ! -d "$p" ] || rm -rf "$p"; done
status starting
start "$current"
if ! healthy; then stop_child; if [ -x "$previous" ]; then cp "$previous" "$current";else cp "$bundled" "$current";fi;start "$current";healthy || { stop_child;exit 1; };fi
check_update(){
 arch=$(uname -m)
 case "$arch" in x86_64) arch=amd64;; aarch64) arch=arm64;; *) return 0;; esac
 status checking
 meta=$(curl -fsS --connect-timeout 10 --max-time 30 https://api.github.com/repos/popowk/HomeHub/releases/latest) || { status metadata_failed; return 0; }
 tag=$(printf '%s' "$meta" | jq -er 'select(.draft == false and .prerelease == false) | .tag_name') || { status metadata_failed; return 0; }
 n=$(version_number "$tag"); old=$(version_number "$("$current" --version)")
 [ -n "$n" ] || { status metadata_failed; return 0; }
 [ "$n" -gt "${old:-0}" ] || { status no_update "$tag"; return 0; }
 [ "$(cat "$bad" 2>/dev/null || true)" != "$tag" ] || { status rejected "$tag"; return 0; }
 tmp=$(mktemp -d "$STATE/download.XXXXXX") || return 0
 asset="homehub-linux-$arch"
 root="https://github.com/popowk/HomeHub/releases/download/$tag"
 if curl -fsSL --connect-timeout 10 --max-time 180 "$root/$asset" -o "$tmp/$asset" &&
    curl -fsSL --connect-timeout 10 --max-time 30 "$root/SHA256SUMS" -o "$tmp/SHA256SUMS" &&
    (cd "$tmp" && grep "  $asset\$" SHA256SUMS | sha256sum -c -) &&
    chmod 700 "$tmp/$asset" &&
    [ "$("$tmp/$asset" --version)" = "$tag" ]; then
  cp "$current" "$previous" || { rm -rf "$tmp";return 0; }
  stop_child
  if ! mv "$tmp/$asset" "$current"; then
   status download_failed "$tag"
   start "$current";healthy || { stop_child;exit 1; }
   rm -rf "$tmp";return 0
  fi
  start "$current"
  if healthy; then
   status updated "$tag"
   echo "HomeHub updated to $tag"
  else
   echo "HomeHub update $tag failed; restoring previous binary" >&2
   status rolled_back "$tag"
   printf '%s\n' "$tag" > "$bad"
   stop_child
   cp "$previous" "$current"
   start "$current"
   healthy || { stop_child;exit 1; }
  fi
 else
  status download_failed "$tag"
 fi
 rm -rf "$tmp"
}
interval=${HOMEHUB_UPDATE_INTERVAL:-1800}
case "$interval" in ''|*[!0-9]*) interval=1800;; esac
[ "$interval" -ge 300 ] || interval=300
elapsed=0
while :; do
 sleep 10 & sleep_pid=$!;wait "$sleep_pid" || true;sleep_pid=""
 if ! kill -0 "$child" 2>/dev/null; then
  echo "HomeHub process exited; restarting container" >&2;exit 1
 fi
 elapsed=$((elapsed+10))
 if [ -f "$STATE/request" ]; then
  rm -f "$STATE/request"
  elapsed=0
  check_update
 elif [ "${HOMEHUB_AUTO_UPDATE:-1}" = 1 ] && [ "$elapsed" -ge "$interval" ]; then elapsed=0;check_update;fi
done
