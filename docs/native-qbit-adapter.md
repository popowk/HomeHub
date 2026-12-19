# HomeHub: qBittorrent 原生只读适配器（未启用）

基线：popowk/HomeHub PR #37，fa518064d93e008870c5bf354a23c02e8950cc06。压缩包为两份新增 Go 文件及本文；没有修改正式程序、配置、仓库或设备。服务端不运行浏览器，不代理原厂页面。接口依据：[qBittorrent 上游 WebUI v5 文档](https://github.com/qbittorrent/qBittorrent/wiki/WebUI-API-%28qBittorrent-5.0%29)。

## 本次实现

- 唯一会话操作：POST /api/v2/auth/login、POST /api/v2/auth/logout。兼容官方旧版 200 + Ok. 及新版 204；两者均须有效会话 Cookie。新版 401 和上游风控 403 均不重试。
- 两个只读操作：GET /api/v2/torrents/info?limit=50 读取至多 50 个任务；GET /api/v2/transfer/info 读取总下载、上传速度。任务只含任务名称、状态、进度（0…1）、下载/上传字节每秒。列表与全局速度是两个顺序读取，不是同一时刻的原子快照；任一步失败不交付半份结果。
- 后端只接收受信配置里的私网/环回 IP+端口。可另给与证书匹配的 TLS 名称；连接仍只拨注册 IP，不重新解析 DNS、不跟随重定向、不读取系统代理，也不接受浏览器指定的 URL、路径或请求头。不自动从 HTTPS 降级到 HTTP。
- 只允许已验证的 TLS 1.2+。私有 CA 由管理员经可信渠道取得并按设备传入，否则使用系统信任。拒绝身份不符、过期或不受信证书。安全测试使用本机 TLS 模拟服务和专用测试 CA，不依赖 NAS 或外网。
- 用户名与密码仅用于这一次上游认证，不写盘、不日志记录，不提供给浏览器；无明文凭据保管库。Go 进程内存不承诺物理擦除。每次 Login 返回独立、不对外暴露的会话，只保留匹配的 Cookie 名/值；默认支持 SID、服务端返回的 QBT_SID_<端口>，也支持管理员指定定制 Cookie 名。只向同一注册设备发送。收到 401/403 就停止使用会话；本地最长 15 分钟，遇更短 Cookie 有效期则提前失效。
- 不回传原始 JSON、Cookie、磁盘路径、哈希、跟踪器 URL 或上游错误文本。任务名、状态仍是外部数据，前端须用 textContent / 模板文本转义而非 innerHTML。

## 集成边界

本包没有路由、监听器、默认设备、前端开关、自动登录或部署脚本。将两份 .go 文件放入对应基线的 cmd/homehub 后可测试；单独复制不会打开功能。由 HomeHub 服务器创建 newQBitRODevice(qbitROConfig{Addr: ..., TLSName: ..., Roots: ...})，调用 Login(ctx, username, password) -> session，Snapshot(ctx) -> typed data，Logout(ctx)。不要向用户开放一个通用“请求设备接口”的动作，不能接受前端指定后端注册项或上游凭据 Cookie。

会话归属的上层必须将 (已验证的 HomeHub 用户, 当前登录会话, 授权设备) 绑定到专属句柄，每次请求重新校验权限；切换/撤权/退出须使旧视图失效并调用 Logout。浏览器不能持有设备 Cookie；必须做入口身份验证、CSRF 防护、登录限速和并发控制、错误或访问日志脱敏、停止轮询时释放资源。Logout 无论上游成功与否都会本地失效；上游未连通时会话可能保留至其自身超时，不能假称已远程注销。凭据不得经不受保护的浏览器入口采集。

现有已知 NAS qBittorrent 地址为明文 HTTP，而此适配器仅实现经过认证的 HTTPS 连接；没有宣称这台设备已接通。先为该设备准备证书匹配、可信的 HTTPS 入口，或另行设计经明确授权的本地传输策略后再实测。当前无增量同步、分页、磁力/添加/删除/暂停/恢复、文件操作、媒体传输或原厂管理界面。

## 已验证

Mac mini Go 1.26.0，在实际 PR #37 临时副本执行（不改用户仓库）：

- go test -race -count=1 -run '^TestQBitRO' ./cmd/homehub：通过。
- go test -race -count=1 ./cmd/homehub：通过（16.785s）。
- go vet ./cmd/homehub：通过。
- 单独运行 qBittorrent 测试，Go JSON 输出报告 39 个 pass 事件（含分组和子测试，不是 39 个独立端到端用例）。覆盖字段投影、TLS 名称/证书信任、重定向、会话归属/过期、上游封禁退让、两代登录响应、Cookie 范围、畸形或过大数据、不泄露错误及注销失败。
- 未连接真实 qBittorrent、未上 Win11 Edge 验收、未上线 8098。

