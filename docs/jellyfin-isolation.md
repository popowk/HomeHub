# Jellyfin 独立设备入口：可选内网试点

默认不启用。不改原有 8098、服务配置或外部入口，也不启用其他设备的独立代理。**开启条件与浏览器行为测试通过，真实 Jellyfin 和 Win11 Edge 尚需验收。**

## 用法

在试点 HTTPS HomeHub 选择 Jellyfin，点「在当前标签页登录 Jellyfin」，然后点「继续到 Jellyfin」。在独立的设备域名下用浏览器密码管理器选择账号，并自行确认登录。登录页可点「返回 HomeHub」；回到设备页时，浏览器复用 Jellyfin 自己的会话。若浏览器不在登录框内给出建议，可点「直接打开 Jellyfin」，在同一标签页顶层登录后用浏览器返回。

HomeHub 不设设备密码库。浏览器只向 Jellyfin 的独立域提交设备密码；账号应在新域的设备登录页首次保存或选择。不能保证自动填充跨来源的嵌入框。如果 Jellyfin 原有 CSP 或 X-Frame-Options 不允许被 HomeHub 嵌入，仍需在独立页面使用；程序不会删除这些限制。这个试点只承载使用 Jellyfin 原生 Web 授权头和 HttpOnly 会话 Cookie 的普通登录。需要 JS 读写 Cookie 或外部认证重定向的插件、SSO 和通行密钥不在试点范围内。

## 仅由部署者设置

在 HomeHub 数据目录放置专用配置 `jellyfin-isolated-https.json`。例如（示例地址需替换，仅限内网）：

```json
{
  "listen": "10.77.25.3:9443",
  "portal_origin": "https://hub.hh.home.arpa:9443",
  "device_origin": "https://jelly.hh.home.arpa:9443",
  "client_ipv4": "10.77.25.8",
  "upstream": "https://10.77.25.5:8920"
}
```

- 只在可信内网 DNS 配置两个完整域名，指向同一私网 IP 和 HTTPS 监听端口。两个域名必须同站点、不同域名，且位于 `.home.arpa`。不加公网 DNS、不转发到公网、不经会改写来源的反代。配置的是一个已确认的内网浏览器 IPv4，不是网关/反代机器 IP；现有的 8098 保留不动。
- 另备 `jellyfin-isolated-https.crt`、`jellyfin-isolated-https.key` 两个专用文件。使用新密钥、非通配符叶证书，SAN 只列两个准确名称，需支持 TLS 服务端认证，被该客户端的浏览器信任。私钥权限为仅所有者可读（如 `0600`）。不复用路由器、NAS 或旧面板的证书/私钥，不关闭证书校验。程序不会配置本机或浏览器信任。
- 只接受注册为 `jellyfin`、访问模式为「自动」或「代理」的既有设备。同一已注册的私网 IPv4 必须另外提供可正常验证的 Jellyfin HTTPS `8920` 上游；原有 `8096` 的配置和访问不变。可以利用现有的 `upstream-ca/jellyfin.pem` 信任该上游专用 CA。证书必须能验证上游 IP（原服务已启用对应的验证名称时也可使用其现有信任配置）。没有上游 HTTPS 时不启用本试点，不自动退回 HTTP。
- 配置、新证书或已注册目标有变更时，需要由部署者重新核对后重启。配置无效只暂停这一个新入口，不影响原有监听。移走专用 JSON 并重启即可停用。
- 入口核对 TLS SNI、Host、端口和客户端实际 IPv4。短期一次性交接只用已登录的 HomeHub 门户提交，不在 URL 放令牌；新的设备入口 Cookie 不发给 HomeHub 或其他设备。退出 HomeHub 后，关联的设备代理会话及请求停止。新端口不得与已有 `native-https.json` 的端口相同，即使绑定地址不同。两个域名可共用单个新 HTTPS 监听，不能用同一域名不同路径实现密码隔离。
