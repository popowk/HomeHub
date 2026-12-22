#!/bin/sh
# Run a standalone download against a local curl double. No network access.
set -eu
updater=$PWD/updater.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cd "$dir"
export PATH="$dir:$PATH"
dd if=/dev/zero of=asset bs=1024 count=1600 2>/dev/null
printf end >>asset
sum=$(sha256sum asset|awk '{print $1}')
case "$(uname -m)" in x86_64) arch=amd64;; *) arch=arm64;; esac
dest=homehub-linux-$arch-v0.1.10
cat >curl <<'CURL'
#!/bin/sh
set -eu
while [ "$#" -gt 0 ];do
 case "$1" in
 --range) range=$2;shift 2;;
 -D) headers=$2;shift 2;;
 -o) out=$2;shift 2;;
 *) shift;;
 esac
done
start=${range%-*};end=${range#*-}
echo "$start" >>calls
case "$MODE" in
 interrupt) if [ "$start" = 524288 ];then echo 'truncated' > "$out";exit 18;fi;;
 ignore) cp asset "$out";printf 200;exit 0;;
esac
size=$(wc -c < asset|tr -d ' ')
if [ "$end" -ge "$size" ];then end=$((size-1));fi
dd if=asset of="$out" bs=524288 skip=$((start/524288)) count=1 2>/dev/null
if [ "$MODE" = invalid ];then start=1;fi
printf 'HTTP/2 206\r\nContent-Range: bytes %s-%s/%s\r\n\r\n' "$start" "$end" "$size" > "$headers"
printf 206
CURL
chmod +x curl
download(){ MODE="$1" sh "$updater" --download-only v0.1.10 "$2" >/dev/null; }
if download interrupt "$sum";then exit 1;fi
test ! -e "$dest"
test -s .homehub-parts/p0
test ! -e .homehub-parts/p524288
: > calls
download resume "$sum"
test "$(cat calls)" = 524288
cmp asset "$dest"
test ! -e .homehub-parts
rm "$dest"
if download invalid "$sum";then exit 1;fi
test ! -e "$dest"
if download ignore "$(printf '%064d' 0)";then exit 1;fi
test ! -e "$dest"
download ignore "$sum"
cmp asset "$dest"
echo 'Resume, invalid ranges, digest mismatch and full-download fallback passed'
