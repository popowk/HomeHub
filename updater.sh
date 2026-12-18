#!/bin/sh
set -eu
DATA=${HOMEHUB_DATA:-/data}
STATE="$DATA/update"
mkdir -p "$STATE"
current="$STATE/homehub"
previous="$STATE/previous"
bad="$STATE/rejected"
child=""
sleep_pid=""
probation_until=0
probation_tag=""
health_failures=0
status(){
 # All arguments are fixed state labels or validated version tags.
 printf '{"state":"%s","version":"%s","time":"%s"}\n' "$1" "${2:-}" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$STATE/status.tmp" && mv "$STATE/status.tmp" "$STATE/status.json" || true
}
stop_child() {
 if [ -n "$child" ]; then kill "$child" 2>/dev/null || true; wait "$child" 2>/dev/null || true; child=""; fi
}
shutdown(){ [ -z "$sleep_pid" ] || kill "$sleep_pid" 2>/dev/null || true; stop_child; exit 0; }
trap shutdown TERM INT
start(){
 # Older binaries do not persist revocations. Invalidate disk sessions before
 # crossing this boundary so a later upgrade cannot resurrect old sessions.
 if [ -f "$DATA/session-state.json" ] && [ "$("$1" --supports-persistent-sessions 2>/dev/null || true)" != 1 ];then
  rm -f "$DATA/session-state.json" || exit 1
 fi
 "$1" & child=$!
}
startup_health(){
 printf '{"state":"%s","attempts":%s,"time":"%s"}\n' "$1" "$2" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$STATE/startup-health.tmp" &&
 mv "$STATE/startup-health.tmp" "$STATE/startup-health.json" || true
}
healthy(){
 i=0
 startup_health waiting 0
 while [ "$i" -lt 20 ]; do
  i=$((i+1))
  if ! kill -0 "$child" 2>/dev/null;then startup_health process_exited "$i";echo "HomeHub 启动失败：应用进程提前退出" >&2;return 1;fi
  if curl --proxy "" --noproxy "*" -fsS --max-time 2 http://127.0.0.1:8080/healthz >/dev/null 2>&1;then
   startup_health healthy "$i";echo "HomeHub 健康检查通过（第 $i 次）";return 0
  fi
  if [ "$i" = 1 ] || [ "$i" = 10 ];then echo "HomeHub 正在等待服务启动（第 $i 次健康检查）";fi
  sleep 1
 done
 startup_health timeout "$i";echo "HomeHub 启动健康检查超时，请检查容器日志" >&2;return 1
}
version_number(){ printf '%s\n' "$1" | sed -n 's/^v0\.1\.\([0-9][0-9]*\)$/\1/p'; }
loopback_compatible(){
 [ "${HOMEHUB_LOOPBACK_HTTP:-0}" != 1 ] || [ "$("$1" --supports-loopback-http 2>/dev/null || true)" = 1 ]
}
bundled=${HOMEHUB_BUNDLED_BINARY:-/usr/local/bin/homehub}
if ! loopback_compatible "$bundled";then echo "HomeHub: bundled release does not support loopback-only HTTP" >&2;exit 1;fi
if [ ! -x "$current" ]; then cp "$bundled" "$current";chmod 700 "$current"; fi
# A manually refreshed container image may contain a newer bundled release.
bv=$(version_number "$("$bundled" --version)");cv=$(version_number "$("$current" --version 2>/dev/null || true)")
if [ ! -f "$STATE/pending" ] && [ -n "$bv" ] && [ "$bv" -gt "${cv:-0}" ] && [ "$(cat "$bad" 2>/dev/null || true)" != "v0.1.$bv" ]; then
 cp "$current" "$previous.new";mv "$previous.new" "$previous"
 printf '%s\n' "v0.1.$bv" > "$STATE/pending.tmp";mv "$STATE/pending.tmp" "$STATE/pending"
 cp "$bundled" "$current.new";chmod 700 "$current.new";mv "$current.new" "$current"
 # A fresh image candidate is checked below, not recovered as a prior interruption.
 fresh_bundle=1
fi
printf '1\n' > "$STATE/manual-capable"
printf '1\n' > "$STATE/network-capable"
printf '1\n' > "$STATE/password-capable"
printf '1\n' > "$STATE/session-capable"
# Discard interrupted temporary downloads; retain current and rollback binaries.
for p in "$STATE"/download.*; do [ ! -d "$p" ] || rm -rf "$p"; done
compatible(){
 [ -x "$1" ] && loopback_compatible "$1" || return 1
 if [ -f "$DATA/password.json" ];then [ "$("$1" --supports-web-password 2>/dev/null || true)" = 1 ] || return 1;fi
 if [ -n "${HOMEHUB_TOTP_SECRET:-}" ] || [ "${#HOMEHUB_PASSWORD}" -lt 16 ]; then
  v=$(version_number "$("$1" --version 2>/dev/null || true)")
  # v0.1.8 is the first verified public release with both optional TOTP and short passwords.
  # Development builds are only permitted as the bundled/current executable.
  [ -n "$v" ] && [ "$v" -ge 8 ] || return 1
 fi
}
restore_previous(){
 current_tag=$("$current" --version 2>/dev/null || true)
 if compatible "$previous" && [ "$("$previous" --version 2>/dev/null || true)" != "$current_tag" ]; then cp "$previous" "$current.restore" && mv "$current.restore" "$current"
 elif compatible "$bundled" && [ "$("$bundled" --version 2>/dev/null || true)" != "$current_tag" ]; then cp "$bundled" "$current.restore" && mv "$current.restore" "$current"
 else return 1
 fi
}
# Recover a replacement interrupted before its initial health check completed.
if [ -f "$STATE/pending" ] && [ "${fresh_bundle:-0}" != 1 ]; then
 tag=$(cat "$STATE/pending")
 running_tag=$("$current" --version 2>/dev/null || true)
 if [ "$running_tag" = "$tag" ] || ! compatible "$current";then
  restore_previous || { echo "No compatible rollback executable" >&2;exit 1; }
 fi
 if [ -n "$(version_number "$tag")" ]; then printf '%s\n' "$tag" > "$bad";status rolled_back "$tag";fi
 rm -f "$STATE/pending"
else status starting;fi
if ! loopback_compatible "$current" || { [ -f "$DATA/password.json" ] && [ "$("$current" --supports-web-password 2>/dev/null || true)" != 1 ]; };then
 restore_previous || { echo "No compatible executable; refusing to start" >&2;exit 1; }
fi
start "$current"
if ! healthy; then
 stop_child;restore_previous || { echo "No compatible rollback executable" >&2;exit 1; }
 if [ -f "$STATE/pending" ];then tag=$(cat "$STATE/pending");if [ -n "$(version_number "$tag")" ];then printf '%s\n' "$tag" > "$bad";status rolled_back "$tag";fi;fi
 start "$current";healthy || { stop_child;exit 1; }
fi
if [ "${fresh_bundle:-0}" = 1 ] && [ -f "$STATE/pending" ];then
 probation_tag=$(cat "$STATE/pending")
 if [ "$("$current" --version 2>/dev/null || true)" = "$probation_tag" ];then probation_until=$(($(date +%s)+120));fi
fi
rm -f "$STATE/pending"
network_status(){
 printf '{"route":"%s","state":"%s","time":"%s"}\n' "$1" "$2" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$STATE/network-status.tmp" &&
 mv "$STATE/network-status.tmp" "$STATE/network-status.json" || true
}
load_network(){
 proxy="";mirror=""
 if cfg=$("$bundled" --update-network 2>/dev/null);then
  proxy=$(printf '%s' "$cfg" | jq -r '.proxy // ""')
  mirror=$(printf '%s' "$cfg" | jq -r '.mirror // ""')
 else
  network_status official invalid_config
 fi
}
direct_fetch(){
 curl --proxy "" --noproxy "*" --proto '=https' --proto-redir '=https' -fsSL --connect-timeout 5 --speed-limit 1024 --speed-time 20 "$@" 2>/dev/null
}
proxy_fetch(){
 curl --proxy "$proxy" --noproxy "" --proto '=https' --proto-redir '=https' -fsSL --connect-timeout 5 --speed-limit 1024 --speed-time 20 "$@" 2>/dev/null
}
metadata_route(){
 route="$1"
 fetch="$2"
 meta=$("$fetch" --max-time 15 --max-filesize 1048576 -H 'Cache-Control: no-cache, no-store' -H 'Pragma: no-cache' -H 'Accept: application/vnd.github+json' https://api.github.com/repos/popowk/HomeHub/releases/latest) || { network_status "$route" failed;return 1; }
 tag=$(printf '%s' "$meta" | jq -er 'select(.draft == false and .prerelease == false) | .tag_name | select(type=="string" and test("^v0\\.1\\.[0-9]+$"))') || { network_status "$route" invalid_response;return 1; }
 network_status "$route" ok
 return 0
}
release_metadata(){
 # A 200 HTML error page or malformed JSON must not block fallback.
 if [ -n "$proxy" ] && metadata_route proxy proxy_fetch;then return 0;fi
 metadata_route official direct_fetch
}
checksum_route(){
 route="$1";fetch="$2"
 rm -f "$tmp/SHA256SUMS"
 if "$fetch" --max-time 20 --max-filesize 65536 -H 'Cache-Control: no-cache' "$root/SHA256SUMS" -o "$tmp/SHA256SUMS";then
  # Exactly one checksum for the requested architecture, with 64 hex digits.
  expected=$(awk -v asset="$asset" '$2==asset && NF==2 && length($1)==64 && $1 !~ /[^0-9a-fA-F]/ {print tolower($1)}' "$tmp/SHA256SUMS")
  if [ "${#expected}" -eq 64 ];then network_status "$route" ok;return 0;fi
  network_status "$route" invalid_response
 else network_status "$route" failed;fi
 return 1
}
release_checksum(){
 if [ -n "$proxy" ] && checksum_route proxy proxy_fetch;then return 0;fi
 checksum_route official direct_fetch
}
verified_asset(){
 actual=$(sha256sum "$tmp/$asset" | awk '{print $1}') || return 1
 [ "$actual" = "$expected" ]
}
# This relay sends GitHub's CDN Location back to the client. Keep both hops
# on the opted-in relay, and never send redirects to arbitrary destinations.
wksite_asset() (
 dest="$1"
 response=$(curl --proxy "" --noproxy "*" --proto '=https' -fsS --connect-timeout 5 --max-time 15 --max-filesize 52428800 -o "$dest" -w '%{http_code}\n%{redirect_url}' "$mirror/popowk/HomeHub/releases/download/$tag/$asset" 2>/dev/null) || return 1
 [ "$response" != 200 ] || return 0
 code=$(printf '%s\n' "$response" | sed -n '1p')
 [ "$code" = 302 ] || return 1
 next=$(printf '%s\n' "$response" | sed -n '2p')
 case "$next" in
  https://release-assets.githubusercontent.com/github-production-release-asset/*) ;;
  *) return 1 ;;
 esac
 code=$(curl --proxy "" --noproxy "*" --proto '=https' -fsS --connect-timeout 5 --max-time 120 --max-filesize 52428800 --speed-limit 1024 --speed-time 20 -o "$dest" -w '%{http_code}' "$mirror/$next" 2>/dev/null) || return 1
 [ "$code" = 200 ]
)
mirror_asset(){
 if [ "$mirror" = "https://git.wksite.cn" ];then
  wksite_asset "$tmp/$asset"
 else
  direct_fetch --max-time 120 --max-filesize 52428800 "$mirror/$root/$asset" -o "$tmp/$asset"
 fi
}
download_asset(){
 if [ -n "$mirror" ];then
  status downloading "$tag";network_status mirror downloading
  if mirror_asset;then
   if verified_asset;then network_status mirror ok;return 0;fi
   network_status mirror checksum_failed
  else network_status mirror failed;fi
  rm -f "$tmp/$asset"
 fi
 if [ -n "$proxy" ];then
  status downloading "$tag";network_status proxy downloading
  if proxy_fetch --max-time 150 --max-filesize 52428800 "$root/$asset" -o "$tmp/$asset";then
   if verified_asset;then network_status proxy ok;return 0;fi
   network_status proxy checksum_failed
  else network_status proxy failed;fi
  rm -f "$tmp/$asset"
 fi
 status downloading "$tag";network_status official downloading
 if direct_fetch --max-time 150 --max-filesize 52428800 "$root/$asset" -o "$tmp/$asset";then
  if verified_asset;then network_status official ok;return 0;fi
  network_status official checksum_failed
 else network_status official failed;fi
 return 1
}
check_update(){
 arch=$(uname -m)
 case "$arch" in x86_64) arch=amd64;; aarch64|arm64) arch=arm64;; *) return 0;; esac
 status checking
 load_network
 release_metadata || { status metadata_failed; return 0; }
 n=$(version_number "$tag"); old=$(version_number "$("$current" --version)")
 [ -n "$n" ] || { status metadata_failed; return 0; }
 [ "$n" -gt "${old:-0}" ] || { status no_update "$tag"; return 0; }
 [ "$(cat "$bad" 2>/dev/null || true)" != "$tag" ] || { status rejected "$tag"; return 0; }
 tmp=$(mktemp -d "$STATE/download.XXXXXX") || return 0
 asset="homehub-linux-$arch"
 root="https://github.com/popowk/HomeHub/releases/download/$tag"
 status verifying "$tag"
 if release_checksum &&
    download_asset &&
    chmod 700 "$tmp/$asset" &&
    [ "$("$tmp/$asset" --version)" = "$tag" ] &&
    loopback_compatible "$tmp/$asset" &&
    { [ ! -f "$DATA/password.json" ] || [ "$("$tmp/$asset" --supports-web-password 2>/dev/null || true)" = 1 ]; }; then
  cp "$current" "$previous.new" && mv "$previous.new" "$previous" || { rm -rf "$tmp";return 0; }
  printf '%s\n' "$tag" > "$STATE/pending.tmp" && mv "$STATE/pending.tmp" "$STATE/pending" || { rm -rf "$tmp";return 0; }
  status installing "$tag"
  stop_child
  if ! mv "$tmp/$asset" "$current"; then
   status download_failed "$tag"
   rm -f "$STATE/pending"
   start "$current";healthy || { stop_child;exit 1; }
   rm -rf "$tmp";return 0
  fi
  start "$current"
  if healthy; then
   rm -f "$STATE/pending"
   probation_tag="$tag";probation_until=$(($(date +%s)+120));health_failures=0
   status updated "$tag"
   echo "HomeHub updated to $tag"
  else
   echo "HomeHub update $tag failed; restoring previous binary" >&2
   probation_until=0;probation_tag="";health_failures=0
   status rolled_back "$tag"
   printf '%s\n' "$tag" > "$bad"
   stop_child
   restore_previous || { echo "No compatible rollback executable" >&2;exit 1; }
   rm -f "$STATE/pending"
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
next_interval="$interval"
retry_interval=60
while :; do
 sleep 10 & sleep_pid=$!;wait "$sleep_pid" || true;sleep_pid=""
 # During the first two minutes after a successful health check, a crash or
 # three consecutive failed health checks triggers rollback, rather than a loop.
 now=$(date +%s)
 if [ "$now" -ge "$probation_until" ];then probation_until=0;probation_tag="";fi
 if ! kill -0 "$child" 2>/dev/null;then health_failures=3
 elif curl --proxy "" --noproxy "*" -fsS --max-time 2 http://127.0.0.1:8080/healthz >/dev/null 2>&1;then health_failures=0
 else health_failures=$((health_failures+1));fi
 if [ "$health_failures" -ge 3 ];then
  if [ "$probation_until" -gt 0 ] && [ -n "$probation_tag" ];then
   failed_tag="$probation_tag"
   stop_child
   restore_previous || { status watchdog_failed "$failed_tag";exit 1; }
   printf '%s\n' "$failed_tag" > "$bad"
   start "$current";healthy || { stop_child;status watchdog_failed "$failed_tag";exit 1; }
   status watchdog_rollback "$failed_tag"
   probation_until=0;probation_tag="";health_failures=0
  else
   status watchdog_failed
   echo "HomeHub failed runtime health checks; restarting container" >&2;exit 1
  fi
 fi
 elapsed=$((elapsed+10))
 run_check=0
 if [ -f "$STATE/request" ]; then
  rm -f "$STATE/request";run_check=1
 elif [ "${HOMEHUB_AUTO_UPDATE:-1}" = 1 ] && [ "$elapsed" -ge "$next_interval" ]; then run_check=1;fi
 if [ "$run_check" = 1 ];then
  elapsed=0
  check_update
  state=$(jq -r '.state // ""' "$STATE/status.json" 2>/dev/null || true)
  case "$state" in
   metadata_failed|download_failed)
    next_interval="$retry_interval"
    [ "$next_interval" -le "$interval" ] || next_interval="$interval"
    retry_interval=$((retry_interval*2))
    [ "$retry_interval" -le "$interval" ] || retry_interval="$interval"
    ;;
   *) next_interval="$interval";retry_interval=60;;
  esac
  printf '%s\n' "$next_interval" > "$STATE/retry-interval.tmp" && mv "$STATE/retry-interval.tmp" "$STATE/retry-interval" || true
 fi
done
