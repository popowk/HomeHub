#!/bin/sh
# Local fake releases: no requests to GitHub and no real container data.
set -eu
ROOT=$(mktemp -d)
PID=""
cleanup(){ if [ -n "$PID" ];then kill "$PID" 2>/dev/null||true;wait "$PID" 2>/dev/null||true;fi;rm -rf "$ROOT"; }
trap cleanup EXIT
mkdir -p "$ROOT/bin" "$ROOT/data" "$ROOT/release"
export HOMEHUB_DATA="$ROOT/data" HOMEHUB_BUNDLED_BINARY="$ROOT/bundled"
export HOMEHUB_PASSWORD="1" HOMEHUB_AUTO_UPDATE=0 HOMEHUB_LOOPBACK_HTTP=1
export HOMEHUB_UPDATE_PROXY="http://192.168.2.2:7890"
export HOMEHUB_UPDATE_MIRROR="https://mirror.invalid"
export MOCK_ROOT="$ROOT"
export PATH="$ROOT/bin:$PATH"
make_binary(){
 file="$1";ver="$2";good="$3"
 cat > "$file" <<EOF
#!/bin/sh
if [ "\$1" = --version ];then echo "$ver";exit 0;fi
if [ "\$1" = --supports-loopback-http ];then [ "$ver" != v0.1.13 ] && echo 1;exit 0;fi
if [ "\$1" = --update-network ];then printf '{"proxy":"%s","mirror":"%s"}\\n' "\$HOMEHUB_UPDATE_PROXY" "\$HOMEHUB_UPDATE_MIRROR";exit 0;fi
if [ "$good" = no ];then exit 1;fi
echo "$ver" > "\$MOCK_ROOT/running"
trap 'rm -f "\$MOCK_ROOT/running";exit 0' TERM INT
while :;do if [ -f "\$MOCK_ROOT/crash-$ver" ];then rm -f "\$MOCK_ROOT/running";exit 1;fi;sleep 1;done
EOF
 # Avoid set -u inside mock binary; it is invoked with no arguments for startup.
 chmod 700 "$file"
}
cat > "$ROOT/bin/curl" <<'EOF'
#!/bin/sh
set -eu
out="";url="";proxy=""
while [ "$#" -gt 0 ]; do
 case "$1" in
 -o) out="$2";shift 2;;
 --proxy) proxy="$2";shift 2;;
 --range|-D|-w|--noproxy|--proto|--proto-redir|--connect-timeout|--max-time|--max-filesize|--speed-limit|--speed-time|-H) shift 2;;
 http://*|https://*) url="$1";shift;;
 *) shift;;
 esac
done
if [ -n "$proxy" ];then
 touch "$MOCK_ROOT/proxy-attempted"
 # A proxy returning HTTP 200 with a cached HTML error must still fall back.
 case "$url" in https://api.github.com/*) printf '<html>cached error</html>';exit 0;;esac
 exit 1
fi
case "$url" in
 https://mirror.invalid/*) touch "$MOCK_ROOT/mirror-attempted";printf "bad mirror bytes" > "$out";printf 200;;
 http://127.0.0.1:8080/healthz) [ -f "$MOCK_ROOT/running" ];;
 https://api.github.com/repos/popowk/HomeHub/releases/assets/123) printf 'https://release-assets.githubusercontent.com/github-production-release-asset/test';;
 https://release-assets.githubusercontent.com/github-production-release-asset/test) touch "$MOCK_ROOT/cdn";cp "$MOCK_ROOT/release/asset" "$out";printf 200;;
 https://api.github.com/*) [ ! -f "$MOCK_ROOT/offline" ] || exit 1;cat "$MOCK_ROOT/release/meta";;
 */SHA256SUMS) cp "$MOCK_ROOT/release/SHA256SUMS" "$out";;
 */homehub-linux-*) [ ! -f "$MOCK_ROOT/blocked" ] || exit 1;cp "$MOCK_ROOT/release/asset" "$out";printf 200;;
 *) exit 1;;
esac
EOF
chmod 700 "$ROOT/bin/curl"
make_binary "$ROOT/bundled" v0.1.8 yes
asset=homehub-linux-amd64
case "$(uname -m)" in aarch64|arm64) asset=homehub-linux-arm64;;esac
release(){
 tag="$1";good="$2";checksum="$3"
 make_binary "$ROOT/release/asset" "$tag" "$good"
 printf '{"tag_name":"%s","draft":false,"prerelease":false}\n' "$tag" > "$ROOT/release/meta"
 if [ "$checksum" = good ];then
  sum=$(sha256sum "$ROOT/release/asset"|cut -d' ' -f1)
 else sum=$(printf '%064d' 0);fi
 printf '%s  %s\n' "$sum" "$asset" > "$ROOT/release/SHA256SUMS"
}
wait_state(){
 expected="$1";tag="$2"
 i=0
 while [ "$i" -lt 45 ];do
  if [ -f "$ROOT/data/update/status.json" ] &&
    jq -e --arg state "$expected" --arg version "$tag" '.state==$state and .version==$version' "$ROOT/data/update/status.json" >/dev/null 2>&1;then return 0;fi
  kill -0 "$PID" 2>/dev/null || { cat "$ROOT/log";return 1; }
  i=$((i+1));sleep 1
 done
 cat "$ROOT/log";cat "$ROOT/data/update/status.json";return 1
}
if [ "${1:-}" = native ];then
 export HOMEHUB_NATIVE_UPDATE=1
 unset HOMEHUB_PASSWORD HOMEHUB_AUTO_UPDATE
 mkdir -p "$ROOT/data/update"
 mv "$ROOT/bundled" "$ROOT/data/update/homehub"
fi
state="$ROOT/data/update"
mkdir -p "$state/download.A1B2c3" "$state/download.personal" "$ROOT/safe"
touch "$state/download.A1B2c3/b0" "$state/download.A1B2c3/h524288" "$state/previous.new"
touch "$state/download.personal/notes" "$ROOT/safe/SHA256SUMS"
ln -s "$ROOT/safe" "$state/download.Lk9t88"
# Advance only the mock clock, keeping the full watchdog window in production.
cat >"$ROOT/bin/date" <<'EOF'
#!/bin/sh
if [ "$1" = +%s ] && [ -f "$MOCK_ROOT/advance" ]; then
 echo $(( $(/bin/date +%s) + 125 ))
else
 exec /bin/date "$@"
fi
EOF
chmod 700 "$ROOT/bin/date"
sh updater.sh >"$ROOT/log" 2>&1 & PID=$!
i=0;while [ ! -f "$ROOT/running" ];do i=$((i+1));[ "$i" -lt 20 ]||{ cat "$ROOT/log";exit 1; };sleep 1;done
[ "$(cat "$ROOT/running")" = v0.1.8 ]
test ! -e "$state/download.A1B2c3"
test ! -e "$state/previous.new"
test -f "$state/download.personal/notes"
test -f "$ROOT/safe/SHA256SUMS"
release v0.1.9 yes good
touch "$ROOT/offline"
touch "$ROOT/data/update/request"
wait_state metadata_failed ""
[ "$("$ROOT/data/update/homehub" --version)" = v0.1.8 ]
rm -f "$ROOT/offline"
touch "$ROOT/blocked"
printf '{"tag_name":"v0.1.9","draft":false,"prerelease":false,"assets":[{"id":123,"name":"%s","digest":"sha256:%s"}]}\n' "$asset" "$sum" >"$ROOT/release/meta"
rm "$ROOT/release/SHA256SUMS"
touch "$ROOT/data/update/request"
wait_state updated v0.1.9
test "$("$state/previous" --version)" = v0.1.8
touch "$ROOT/advance"
i=0
while [ -e "$state/previous" ];do
 i=$((i+1));[ "$i" -lt 22 ]||{ cat "$ROOT/log";exit 1; };sleep 1
done
test -f "$ROOT/cdn"
rm "$ROOT/blocked"
[ "$("$ROOT/data/update/homehub" --version)" = v0.1.9 ]
[ -f "$ROOT/proxy-attempted" ] && [ -f "$ROOT/mirror-attempted" ]
release v0.1.10 yes bad
touch "$ROOT/data/update/request"
wait_state download_failed v0.1.10
[ "$("$ROOT/data/update/homehub" --version)" = v0.1.9 ]
release v0.1.11 no good
touch "$ROOT/data/update/request"
wait_state rolled_back v0.1.11
i=0;while [ "$(cat "$ROOT/running" 2>/dev/null||true)" != v0.1.9 ];do i=$((i+1));[ "$i" -lt 20 ]||{ cat "$ROOT/log";exit 1; };sleep 1;done
[ "$("$ROOT/data/update/homehub" --version)" = v0.1.9 ]
[ ! -f "$ROOT/data/update/pending" ]
release v0.1.12 yes good
touch "$ROOT/data/update/request"
wait_state updated v0.1.12
test "$("$state/previous" --version)" = v0.1.9
touch "$ROOT/crash-v0.1.12"
wait_state watchdog_rollback v0.1.12
[ "$("$ROOT/data/update/homehub" --version)" = v0.1.9 ]
[ "$(cat "$ROOT/running")" = v0.1.9 ]
release v0.1.13 yes good
touch "$ROOT/data/update/request"
wait_state download_failed v0.1.13
[ "$("$ROOT/data/update/homehub" --version)" = v0.1.9 ]
[ "$(cat "$ROOT/running")" = v0.1.9 ]
echo "update, checksum rejection, startup and post-start rollback, and loopback downgrade protection passed"
