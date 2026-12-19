# HomeHub 原生轻量入口

一个独立启动的 Go 进程，在同一个网页根路径展示 qBittorrent 任务/速率、Jellyfin 配对/媒体库/片名。只有 HomeHub 登录页用 `/login`。不加载或代理设备网页，不安装 Chromium，不转发媒体流，也不接管现有 HomeHub 的路由、更新服务或数据目录。

## 启动前

- 首轮验收只允许本机 HTTPS。绑定一个未占用的回环端口（例如 `127.0.0.1:18443`），不能绑定 8080、8098、LAN IP 或通配地址。不加公网/局域网反代或端口映射。
- 以普通服务账号运行，单独准备绝对路径的配置目录，权限 `0700`，不使用符号链接。设备不必都配置，但必须至少配置一个。
- 每个设备需要已经可用的**真实 HTTPS 入口**。如果设备现在只提供 HTTP，需先单独配置可信 HTTPS，不应把 HTTP 端口改写成 `https` 或关闭校验。Jellyfin 需要在服务器上启用 Quick Connect。
- 前端证书必须包含回环 IP 的 SAN，并由访问电脑信任；这里不需要域名，也不安装未知信任根。设备证书的 SAN 应匹配 `tls_name`，不填写时则必须匹配 `address` 的 IP。

目录中的文件：

| 文件 | 用途 |
| --- | --- |
| `native-lane.json` | 固定登记的监听地址及设备 |
| `native-lane.crt` / `native-lane.key` | 入口的证书链 / 私钥，私钥权限 `0600` |
| `native-lane.password` | 新建且只在此入口使用的 16–256 字节管理密码，`0600` |
| `native-lane.totp`（可选） | 独立的 Base32 动态验证码密钥，`0600`；存在即启用验证 |
| `qbittorrent-ca.pem` / `jellyfin-ca.pem` | 对应已登记设备的可信证书链，各自加载，不共用信任文件 |

```json
{
  "listen": "127.0.0.1:18443",
  "qbittorrent": {"address": "192.168.20.14:9443", "tls_name": "qbit.example.test"},
  "jellyfin": {"address": "192.168.20.15:8920"}
}
```

以上是示例地址，不是可直接用的设备配置。设备地址只接受固定的私网或本机 IP 与端口；如填写 `tls_name`，请填小写完整 DNS 名（如 `qbit.example.test`）。该字段只用于证书校验和虚拟主机，不改变拨号地址，也不从请求接收目标 URL。

```sh
CGO_ENABLED=0 go build -trimpath -o ./homehub-native-lane ./cmd/homehub
./homehub-native-lane --native-lane /absolute/path/to/private-native-lane
```

没有 `--native-lane` 时不会启用这个入口。启动成功后，从同一台电脑打开日志提示的 HTTPS 地址。不同服务进程勿共用浏览器里的敏感会话；用单独的浏览器配置做第一次验收。

- 登录使用新建的入口密码。qBittorrent 的设备密码只提交给登记的设备，不保存；Jellyfin 在原设备上确认配对码。仅展示只读数据。
- 退出 HomeHub 会撤销该登录的设备会话。收到 SIGTERM 或 Ctrl+C 会停止入口、取消请求并尽力注销上游。会话只保存在内存，重启后需重新登录。
- 证书到期时更新对应证书；如果更换签发链，也一并更新对应的信任文件。配置和证书在启动时加载，更新文件后重启这个独立进程。不要跳过验证。
- 这不是宝塔安装说明、不确认真实设备兼容，也不替换 8098。只有独立入口端到端通过、真实设备有合规 HTTPS 后再考虑整合。

## 回归

```sh
go test -race -count=1 ./...
go test -race -count=1 -tags homehub_native_canary ./...
go vet ./...
go vet -tags homehub_native_canary ./...
```

启动回归使用真实命令分支、临时密码和独立的回环 HTTPS 模拟设备，验证管理登录/动态码、同根页表单、设备证书分离、两个适配器功能、拒绝旧代理路由，以及 SIGTERM 取消在途请求与注销设备。不会访问生产设备。旧 [合成演示](GO-CANARY.md) 可继续用标签运行，不需要准备真实证书或设备。
