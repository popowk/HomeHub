#!/bin/sh
set -eu
DATA="${HOMEHUB_DATA:-/data}"
# Root bootstrap is opt-in through Compose's user: 0:0. Normal image runs
# remain non-root, including existing deployments with all capabilities dropped.
if [ "$(id -u)" = 0 ];then
 [ "$DATA" = /data ] || { echo "权限初始化仅支持 /data 专用挂载目录" >&2;exit 1; }
 [ ! -L "$DATA" ] || { echo "数据目录不能是符号链接" >&2;exit 1; }
 mkdir -p "$DATA"
 echo "HomeHub 正在初始化专用数据目录权限"
 # Only this dedicated volume, no symlink following or traversal across mounts.
 # Keep executable bits on update binaries; protect credential files.
 find "$DATA" -xdev -type d -exec chown -h 10001:10001 {} + -exec chmod u+rwx,go-rwx {} +
 find "$DATA" -xdev -type f -exec chown -h 10001:10001 {} + -exec chmod u+rw,go-rwx {} +
 echo "HomeHub 数据目录初始化完成，切换为非 root 用户"
 exec su-exec 10001:10001 /usr/local/bin/homehub-supervisor
fi
if [ ! -d "$DATA" ] || [ ! -w "$DATA" ];then
 echo "数据目录不可写。请使用新版 Compose 权限初始化配置，或将专用挂载目录授权给 UID/GID 10001。" >&2;exit 1
fi
exec /usr/local/bin/homehub-supervisor
