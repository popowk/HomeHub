# HomeHub 原生轻量入口

一个独立启动的 Go 进程，在同一个网页根路径展示 qBittorrent 任务/速率、Jellyfin 配对/媒体库/片名。只有 HomeHub 登录页用 `/login`。不加载或代理设备网页，不安装 Chromium，不转发媒体流，也不接管现有 HomeHub 的路由、更新服务或数据目录。

## 启动前

- 浏览器入口只使用 HTTP，无需入口证书或私钥。仅本机访问可绑定 `127.0.0.1:18443`。局域网访问时，将 `listen` 设为本机具体的私网地址，例如 `192.168.2.3:18443`，浏览器打开 `http://192.168.2.3:18443/`。不接受通配地址、公网地址、8080 或 8098。
- **HTTP 会明文传输密码、动态码和会话 Cookie。** 仅在可信网络直连使用，不要将此端口映射到公网。
- 以普通服务账号运行，单独准备绝对路径的配置目录，权限 `0700`，不使用符号链接。设备不必都配置，但必须至少配置一个。
- 使用设备现有入口，不要求改动其他程序。默认按 HTTPS 校验对应设备证书；若 qBittorrent 或 Jellyfin 本来就只开 HTTP，可以单独明确登记，见下文。Jellyfin 配对依赖其现有 Quick Connect 功能；未启用时不会修改设备。
- 默认校验模式下，HTTPS 设备证书的 SAN 应匹配 `tls_name`，不填写时则必须匹配 `address` 的 IP。

目录中的文件：

| 文件 | 用途 |
| --- | --- |
| `native-lane.json` | 固定登记的监听地址及设备 |
| `native-lane.password` | 新建且只在此入口使用的 16–256 字节管理密码，`0600` |
| `native-lane.totp`（可选） | 独立的 Base32 动态验证码密钥，`0600`；存在即启用验证 |
| `qbittorrent-ca.pem` / `jellyfin-ca.pem` | 为启用校验的 HTTPS 设备提供可信证书，各自加载，不共用；HTTP 设备不得留下此文件 |

```json
{
  "listen": "127.0.0.1:18443",
  "qbittorrent": {"address": "192.168.20.14:9443", "tls_name": "qbit.example.test"},
  "jellyfin": {"address": "192.168.20.15:8920"}
}
```

以上是示例地址，不是可直接用的设备配置。设备地址只接受固定的私网或本机 IP 与端口；如填写 `tls_name`，请填小写完整 DNS 名（如 `qbit.example.test`）。该字段只用于证书校验和虚拟主机，不改变拨号地址，也不从请求接收目标 URL。

### 局域网 HTTPS 设备忽略证书校验

在 `native-lane.json` 中为需要的设备单独设置 `insecure_skip_verify`，保存并重启原生入口。下面的示例假设 Jellyfin 已开启 HTTPS，qBittorrent 沿用 HTTP。

```json
{
  "listen": "192.168.2.3:18443",
  "qbittorrent": {"existing_http_address": "192.168.2.5:8095"},
  "jellyfin": {"address": "192.168.2.5:8920", "insecure_skip_verify": true}
}
```

省略该字段或设为 `false` 时，仍需对应设备的 CA 文件。设为 `true` 时仅允许固定私网 IP，忽略该设备的 CA 文件、证书链、有效期与主机名校验。此时 HTTPS 仍加密，但无法确认设备身份，可能连接到冒充设备的服务。页面会提示该状态。仅在可信局域网使用。该选项不能与 `existing_http_address` 同时填写，不影响浏览器入口或其他设备。

### 局域网 HTTP 设备

如果对应服务**原本就在局域网以 HTTP 提供**，只改 HomeHub 的对应登记项，例如：

```json
"qbittorrent": {"existing_http_address": "192.168.20.14:8095"},
"jellyfin": {"existing_http_address": "192.168.20.14:8096"}
```

以上两行是配置片段。此选项逐设备生效，只接受 RFC 1918 私网 IPv4 或 IPv6 ULA 的字面 IP 加端口，不支持域名、公网、回环或链路本地地址。不得同时指定 `address` / `tls_name` 或对应 CA 文件。选择前请核对这确实是该程序的 HTTP 监听口；**设备账号、密码或配对令牌会在 HomeHub 到该设备之间以明文传输**。仅在明确接受这段 LAN 的风险时使用。HomeHub 登录使用 HTTP，保留同源和 CSRF 验证。登记为 HTTPS 的设备不会自动降级，证书错误或重定向只会导致本次访问失败。仅访问内建功能需要的 API，不运行浏览器，也不访问或更改设备 SSH、系统或反代配置。

```sh
CGO_ENABLED=0 go build -trimpath -o ./homehub-native-lane ./cmd/homehub
./homehub-native-lane --native-lane /absolute/path/to/private-native-lane
```

没有 `--native-lane` 时不会启用这个入口。启动成功后，打开日志提示的 HTTP 地址。不同服务进程勿共用浏览器里的敏感会话；用单独的浏览器配置做第一次验收。

- 登录使用新建的入口密码。qBittorrent 的设备密码只提交给登记的设备，不保存；Jellyfin 在原设备上确认配对码。仅展示只读数据。
- 退出 HomeHub 会撤销该登录的设备会话。收到 SIGTERM 或 Ctrl+C 会停止入口、取消请求并尽力注销上游。会话只保存在内存，重启后需重新登录。
- HTTPS 设备证书到期时更新对应证书；如果更换签发链，也一并更新对应的信任文件。配置和证书在启动时加载，更新文件后重启这个独立进程。
- 这不是宝塔安装说明、不确认真实设备兼容，也不替换 8098。只有独立入口端到端通过、真实设备按登记的现有协议验证后再考虑整合。

## 回归

```sh
go test -race -count=1 ./...
go test -race -count=1 -tags homehub_native_canary ./...
go vet ./...
go vet -tags homehub_native_canary ./...
```

启动回归使用真实命令分支、临时密码和独立的回环 HTTPS 模拟设备，验证管理登录/动态码、同根页表单、设备证书分离、两个适配器功能、拒绝旧代理路由，以及 SIGTERM 取消在途请求与注销设备。不会访问生产设备。旧 [合成演示](GO-CANARY.md) 可继续用标签运行，不需要准备真实证书或设备。
