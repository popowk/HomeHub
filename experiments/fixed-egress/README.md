# 隔离工作区：每个设备只有一个固定网络出口（Linux 合成试验）

目的：验证在同一 HomeHub 页面操作设备时，不靠设备代理子目录、当前选中标签、DNS 黑名单或浏览器请求拦截来区分流量。**只测试了合成设备，不是可转发真实设备的程序，不要放到 8098、局域网或公网。**

## 数据路径

    每个设备独立的 Linux netns（只有 loopback）
    非 root、无 capabilities、开启沙箱的 Chromium
         ↓ 原生 HTTPS 站点与路径，不改设备响应
    本命名空间内的设备专用 loopback 转接
         ↓ 只接受 open-v1 的专属 AF_UNIX 能力通道
    宿主无特权 Broker → 此工作区预先选定的单一合成 TCP 地址和端口

宿主从不把外部网络 socket 交给工作进程；传过 Unix 控制通道的只是新建的 Unix 字节流。客户端不能传 URL、IP、端口、设备编号、任意命令或脚本。每个工作进程只继承自己的一条控制句柄，没有共享文件系统 socket 名称，也没有公网监听。并发数、单连接空闲时间和总寿命有界；撤销时关掉既有连接，之后不再发新流。TLS 在 Chromium 与设备之间端到端验证，转接不终止 TLS。不需要修改 CSP/X-Frame-Options。HomeHub 门户 URL/根路径保持不变；设备内部 URL 不在用户浏览器的地址栏出现。

本实现**只接受宿主 127.0.0.1 和非特权端口**。演示的证书由每次运行现建的测试 CA 签发，仅加入进程专用的临时 HOME；不更改系统信任库、路由、宿主接口、防火墙、Nginx 或实际设备。测试前先检查新 netns 与父 netns 不同、只有 lo、没有 IPv4 路由，再只启用其 loopback，并清零进程 capabilities。

## 运行测试

依赖：Linux（允许普通用户创建 user/network namespace）、util-linux 的 unshare、Python 3.11+。测试的依赖版本：cryptography 50.0.0、Playwright 1.62.0、util-linux 2.41.5、可启用沙箱的 Chromium 156、certutil。没有安装脚本，不降级安全设置；条件不满足时测试应失败，不得写实测通过。Linux Chromium 的独立 NSS 信任库参见[上游文档](https://chromium.googlesource.com/chromium/src/+/main/docs/linux/cert_management.md)。

    python3 -B test_boundary.py
    python3 -B test_chromium_ns.py /absolute/path/to/sandbox-capable-chromium

- 8 项合成测试：两个隔离网络命名空间并发，直接 IPv4 TCP、UDP、IPv6 及对方端口不可达；只发给固定设备；拒绝伪造的目标指令；有效 TLS 成功，错误名称、不可信 CA、过期叶证书被拒；并发限额、新旧连接撤销及不可配置生产地址。
- 1 项单独的 Chromium 端到端测试：真实非特权沙箱浏览器在空网络命名空间中打开含原生安全头的 HTTPS /dashboard，点击 /status；错误主机名由 Chromium 拒绝。

## 实机前仍缺的门槛

- 在已认证的 HomeHub 端实施每用户、每设备的授权、预算和撤销；由受信注册表提供静态地址、协议/端口、正确的证书主机名和必要的设备专属 CA。不得将 host/port 作为用户会话接口参数，也不能给整个后端开放网段或把控制通道跨进程复用。
- 由受约束的启动器为每个设备创建独立 browser/网络/文件系统/进程上下文，禁挂宿主 socket、凭据和其他设备的用户目录，限制系统调用、I/O 和资源；没有第二块网卡/路由、DNS、外连 UDP 或调试监听。丢弃特权后才启动浏览器。对注册表变化、授权失效、退出按设备销毁。此测试没有验证完整的生产容器或整个宿主文件系统隔离。
- 明确只允许目标设备自身提供的 Web 服务。如果页面依赖 SSO、CDN、媒体、其他端口或外链，当前应报「未批准依赖」而非放宽到所有地址。Jellyfin 外网播放、不代传媒体、中文输入、生产登录、七个真实设备和外网路径不在本次验证范围。
- HTTPS 校验名称、链和有效期；内网配置若合法使用 HTTP，不具有 TLS 对端身份保护，不得自动把 HTTPS 降级。正式公网管理入口须 HTTPS。
