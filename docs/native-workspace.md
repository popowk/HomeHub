# HomeHub 原生设备页（显式启用）

普通 HomeHub 主页面、账号、设置和已有记录都不变。这个可选功能在现有的原生 HTTPS 入口上提供 qBittorrent、Jellyfin、OpenWrt、PeerBanHelper 和 DSM 的原生只读视图。登录后在书签页切换。每个所选设备独立运行在子进程中，内部走私有 Unix socket，不启服务器浏览器、不嵌入厂商网页、不新增对外端口。

## 开启前

- 要求启用正常证书验证的 HomeHub 原生 HTTPS，且 `HOMEHUB_DISABLE_SHARED_PROXY=1`。原生功能不能与同源的旧网页代理同时开启；原生入口拒绝旧代理、旧设备工作区和厂商资源别名。
- 同一入口以前如果打开过可执行的代理网页，切换前请从使用该入口的浏览器退出旧设备页，清除该站点的缓存和站点数据再打开。浏览器清除 Cookie 后须重新登录。这不删除服务器上的账号、设置或服务记录。
- 在原生模式下，其它设备仍出现在原导航和设置中，从局域网使用“打开设备原页”直连，不在 HomeHub 页面内加载原厂后台。不满足直连条件时会明确提示，不会尝试不安全的替代方式。
- 持久 HomeHub 会话继续由原 App 负责。更新时保持原数据目录、有效登录设置、HTTPS 入口和既有会话持久化条件，不要重新生成。设备端会话不从旧代理迁移；qBittorrent 设备账号仍须本人登录，Jellyfin 需要在原客户端允许 Quick Connect。
- 仅使用已有明确登记的内网 HTTP 服务时，第二跳依旧是设备本身的 HTTP，无链路加密，适用于确定受控的局域网。HTTPS 设备不能使用此方法绕过证书；请用有效的证书和对应的按设备 CA。

## 配置

在现有 HomeHub `HOMEHUB_DATA`（真实目录权限 0700）创建权限 0600 的 `native-workspace.json`，根据自己的配置填入**精确**的 HTTPS 入口和服务记录中的完整 URL。以下是示意，不要替换现有 `services.json`：

```json
{
  "origin": "https://192.168.10.3:8098",
  "qbittorrent": {"id": "qbittorrent", "url": "http://192.168.10.5:8095"},
  "jellyfin": {"id": "jellyfin", "url": "http://192.168.10.5:8096"}
}
```

- 每种设备最多一个，可以只登记一种。URL 必须是固定私网 IP/端口的站点根地址，没有账号、查询、片段或额外路径。PeerBanHelper 还允许精确的 /dashboard 路径。浏览器不能改变设备目标；修改设置中的设备地址后，原生访问立即不可用，只有明确同步登记并重启才会绑定新地址。
- HTTPS 设备需要在同一目录分别提供 `qbittorrent-ca.pem` 或 `jellyfin-ca.pem`；证书必须能正常验证设备 IP 地址和有效期。过期、服务器不匹配或重定向不会被自动忽略。若明文 HTTP 注册仍放有该设备的 CA 文件，会因配置冲突被拒绝。
- 无配置、不满足条件或启动失败时不启用此工作区，保留原有 HomeHub 服务行为。恢复时只需撤销上述单独配置与开关，并重启原服务；不会修改任何设备。

## 只读范围

| 配置键 | 可查看内容 | 设备连接 |
| --- | --- | --- |
| qbittorrent | 下载任务和速率 | HTTP 或 HTTPS |
| jellyfin | Quick Connect 配对、媒体库和标题 | HTTP 或 HTTPS |
| openwrt | 运行时间、内存 | HTTPS |
| peerbanhelper | 运行时间、版本 | HTTPS |
| dsm | 已授权的共享目录和子目录 | HTTPS |

后三种设备也使用上例中的 `id` 和 `url`。在同一目录分别放置对应的 `openwrt-ca.pem`、`peerbanhelper-ca.pem`、`dsm-ca.pem`。按设备本身的要求登录，DSM 支持动态验证码。只读面板不执行写操作，不提供文件下载、媒体播放或通用网页代理。

## 设备适配说明

- qBittorrent 通过 [WebUI API](https://github.com/qbittorrent/qBittorrent/wiki/WebUI-API-%28qBittorrent-5.0%29) 读取任务和速率。Jellyfin 通过 Quick Connect 配对，设备端需要本人确认。两者也可使用[独立轻量入口](native/NATIVE-LANE.md)并[单独设置信任的设备证书](native/NATIVE-LANE.md#手动信任-https-设备)。
- [OpenWrt 与 PeerBanHelper](native/openwrt-peerbanhelper-status.md) 只读取运行状态。群晖按 [File Station 权限](native/dsm-filestation-listing.md) 显示可访问目录。

## 验证

先在临时本地数据目录运行回归，再部署到已有证书和账号状态的服务。参加测试的账户自行完成设备登录，不需要通过聊天发送密码。实际覆盖以测试记录为准。
