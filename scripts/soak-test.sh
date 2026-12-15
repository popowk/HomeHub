#!/bin/sh
# Isolated local container only. No real credentials or existing data are mounted.
set -eu
hours="${1:-24}"
image="${2:-ghcr.io/popowk/homehub:latest}"
case "$hours" in 24|72|smoke) ;; *) echo "Usage: $0 24|72|smoke [image]" >&2;exit 2;;esac
duration=86400
case "$hours" in 72) duration=259200;;smoke) duration=60;;esac
tmp=$(mktemp -d)
name="homehub-soak-$(basename "$tmp")"
volume="$name-data"
cleanup(){ docker rm -fv "$name" >/dev/null 2>&1 || true;docker volume rm "$volume" >/dev/null 2>&1 || true;rm -rf "$tmp"; }
trap cleanup EXIT
trap 'exit 130' INT TERM
# Seed an empty, dedicated volume before the monitor can probe any default LAN host.
docker volume create "$volume" >/dev/null
printf 'Isolated soak volume: %s\n' "$volume"
docker run --rm --network none -v "$volume:/data" --entrypoint /bin/sh "$image" -c 'umask 077; printf "[]\n" > /data/services.json'
docker run -d --name "$name" -v "$volume:/data" -p 127.0.0.1::8080 \
 -e HOMEHUB_PASSWORD=soak-test-only -e HOMEHUB_INSECURE_HTTP=1 \
 -e HOMEHUB_AUTO_UPDATE=0 "$image" >/dev/null
port=$(docker port "$name" 8080/tcp | sed -n 's/^127\.0\.0\.1://p')
[ -n "$port" ] || exit 1
url="http://127.0.0.1:$port"
i=0
until curl -fsS --max-time 3 "$url/healthz" >/dev/null;do
 i=$((i+1));[ "$i" -lt 30 ]||exit 1;sleep 2
done
login(){
 test "$(curl -sS --max-time 10 -c "$tmp/cookie" -o /dev/null -w '%{http_code}' \
 -H "Origin: $url" -d 'password=soak-test-only' "$url/login")" = 303
}
# Refresh the session every hour; revoke the previous session first.
login
# Avoid polling actual private hosts: this is an isolated test instance.
curl -fsS --max-time 10 -b "$tmp/cookie" -H "Origin: $url" -H 'Content-Type: application/json' -d '[]' "$url/api/config" >/dev/null
start=$(date +%s);last_login=$start;count=0
while [ "$(($(date +%s)-start))" -lt "$duration" ];do
 now=$(date +%s)
 if [ "$((now-last_login))" -ge 3600 ];then
  test "$(curl -sS --max-time 10 -b "$tmp/cookie" -o /dev/null -w '%{http_code}' -X POST -H "Origin: $url" "$url/logout")" = 303
  login;last_login=$now
 fi
 curl -fsS --max-time 5 "$url/healthz" >/dev/null
 curl -fsS --max-time 5 -b "$tmp/cookie" "$url/api/config" >/dev/null
 resource=$(curl -fsS --max-time 5 -b "$tmp/cookie" "$url/api/resources")
 printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$resource"
 count=$((count+1))
 sleep 10
done
echo "soak completed: $count checks, target $duration seconds"
