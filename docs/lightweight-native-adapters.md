# 无服务端浏览器的页内访问

服务端不运行 Chromium、无头浏览器或桌面串流。浏览器留在 HomeHub 的一个域名、一个端口和页面 `/`。设备选择和动作由 HomeHub 的固定接口明确传递，不把 `/p/设备/` 或 `/s/设备/` 作为挂载路径。

## 方案结论

[Go ReverseProxy](https://github.com/golang/go/blob/master/src/net/http/httputil/reverseproxy.go)、[Caddy](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy#rewrites) 和 [Traefik](https://github.com/traefik/traefik/blob/master/pkg/muxer/http/matcher.go) 可以在目标明确时保留上游路径；它们不能从相同来源的两个 `/login` 或 `/api` 请求知道来自哪个设备，也不能建立浏览器来源隔离。[WHATWG 同源规则](https://html.spec.whatwg.org/multipage/browsers.html#origins) 不以路径或后端进程作区分。因此不使用「最后选中设备」转发，也不把原厂网页脚本送到 HomeHub 的同一个来源。

轻量方案借鉴 [Homepage 的按服务映射](https://gethomepage.dev/widgets/authoring/metadata/)：HomeHub 自己渲染页面，服务端仅调用设备注册时固定的、厂商支持的接口。每个用户和设备分别保存会话；不把上游 Cookie、令牌、HTML 或脚本交给浏览器，不向上游转发 HomeHub 凭据。HTTPS 继续验证设备证书。不支持的操作要明示，不能把状态卡片或原厂直连视为完整厂商界面。

## 已核实的候选接口

| 服务 | 可做 / 尚未确认 |
| --- | --- |
| qBittorrent | [WebUI API v5](https://github.com/qbittorrent/qBittorrent/wiki/WebUI-API-%28qBittorrent-5.0%29)：任务列表、速度、增量刷新；每项写操作需单独设计、核验。 |
| Jellyfin | [官方 SDK](https://typescript-sdk.jellyfin.org/)：服务状态、用户授权、媒体库；暂不把服务信息当登录、媒体库或播放。 |
| OpenWrt | [LuCI 的最小权限 ACL](https://git.openwrt.org/project/luci/tree/modules/luci-base/root/usr/share/rpcd/acl.d/luci-base.json)：先做已授权的系统/接口状态；Passwall 延迟测试另验。 |
| DSM | [DSM API 登录和版本发现](https://kb.synology.com/en-us/DG/DSM_Login_Web_API_Guide/2)：先做 File Station 授权列表；原厂桌面和套件中心不是同一交付。 |
| PeerBanHelper | [官方 WebAPI](https://docs.pbh-btn.com/docs/network/http-server/)：核对安装版本后接入基础统计和列表。 |
| DPanel | [官方插件权限规范](https://dpanel.cc/manual/system-plugin)：先确认安装版本能提供限定范围的只读概览，不接全权 Docker socket。 |
| iKuai | [官方 SNMP](https://m.ikuai8.com/support/ymgn/lyym/2019-12-13-06-35-05/snmp.html)：可做只读状态；不代替原厂登录和导航。 |

先验证两项轻量适配是否满足使用需求，再逐项推进。需在 Win11 Edge 对真实设备验收；模拟测试不能作为更新正式 `8098` 的依据。
