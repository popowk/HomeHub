# 单域名浏览器代理：研究与验证方案

## 目标

只使用现有 HomeHub HTTPS 域名、一个公网入口。浏览器工作区位于可信私网；用户在 HomeHub 顶部导航切换设备。设备原始网页不作为 HomeHub 的同源脚本运行，不修改设备 CSP/X-Frame-Options，不转发设备密码到 HomeHub 日志。

## 为什么路径代理无法通用

浏览器的源由协议、主机、端口决定，不由 URL 路径决定。路径代理改写 Cookie、Location 和部分请求头，但不能保证任意设备的绝对路径、动态 JavaScript、原名 Cookie、WebSocket、浏览器存储或嵌入策略兼容。禁止按任意 Referer 自动路由根路径，禁止全局移除安全响应头。

参考：https://developer.mozilla.org/en-US/docs/Web/Security/Defenses/Same-origin_policy
https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/X-Frame-Options

## 阶段一：固定设备的工作区（实验）

jlesage Chromium 官方支持 CHROMIUM_APP_URL 应用模式及 URL 路径反代。使用 `remote-browser.compose.yaml` 在 NAS 上创建一个工作区，优先验证 OpenWrt。需要可信局域网、NAS 防火墙、经过审查的 Chromium seccomp 配置及 HomeHub HTTPS 安全模式。不要暴露工作区 HTTP 端口到公网，不启用特权模式、SYS_ADMIN 或远程调试。

- BROWSER_LAN_IP：NAS 实际内网 IP。
- BROWSER_PORT：默认 5808，旧试验环境可显式设为 5811。
- BROWSER_TARGET：设备真实 URL，例如 http://192.168.2.2。
- BROWSER_PASSWORD：独立强密码。
- BROWSER_SECCOMP_PROFILE：按上游说明配置并审查的沙箱 profile，必须确认实际沙箱启用。
- BROWSER_IMAGE：验证后固定版本或 digest，避免不确定更新。

先验证 NAS 工作区独立登录和原始网页操作。然后 HomeHub 添加一个 ID 不重复的服务，如 openwrt-browser，URL 指向 NAS 上该工作区（例 http://192.168.2.5:5808），保留已有的 browser 模式配置。HomeHub 通过既有 /p/openwrt-browser/ 访问工作区。此模式需要 HTTPS，不适用当前仅 HTTP 的配置。只有验证工作区的路径代理、独立认证、WebSocket、原生设备登录均通过，才能将它作为正式入口。当前没有实际设备验证。

如需为爱快、DSM 分别试验，以不同 Compose 项目名称、独立端口、独立卷和密码创建工作区。建议逐个启动；每个配置的 2 GiB 和 2 CPU 是上限，不是实测消耗。NAS 实际资源及可用 Docker 沙箱能力需验证。也可使用隔离 VM 运行带沙箱的浏览器。

官方文档：https://github.com/jlesage/docker-chromium#routing-based-on-url-path
https://github.com/jlesage/docker-chromium#enable-usage-of-sandbox

## 阶段二：原生流式工作区（待开发）

使用自有可信客户端 + noVNC/RFB WebSocket 或经验证的 Selkies 单路径客户端。HomeHub 仅提供已认证的流式会话与控制接口；浏览器组件在隔离 VM/容器中按服务 ID 白名单导航，不能传入任意 URL、执行命令或暴露 CDP。控制通道使用仅内网且经认证加密的接口或同主机 Unix socket；短期会话绑定，注销撤销流，服务选择、防火墙和 egress ACL 限制访问设备。单管理员并发需明确接管策略。浏览器沙箱保持启用。

- 持久化每设备会话配置；先单工作区，测量后再扩展；可按需启动和回收。
- 浏览器实际访问原始设备 URL，原始 Cookie、LocalStorage、Origin 由浏览器管理。
- 客户端仅渲染画面和输入，不注入设备 JS，不采集原始密码、Cookie、请求正文或截图到诊断日志。
- 保留 WebSocket、长连接、重连、视口适配。剪贴板/文件传输默认关闭，之后按需单独授权。
- 现有路径代理不提供真正同源隔离；流客户端必须是受控可信组件。若第三方客户端仍存在 Cookie/路径兼容问题，采用本地托管的 noVNC 客户端和专用认证 WebSocket 网关，而不是放宽安全策略。

参考：https://github.com/novnc/noVNC/blob/master/docs/API.md
https://docs.linuxserver.io/selkies/user-guide/reverse-proxy/

## 验收

分别测试爱快、OpenWrt、DSM：登录/注销、切换设备及刷新后会话、登录跳转、WebSocket、原生文件操作（按需）、断网重连、HomeHub 注销后流立即失效、无法绕过 ACL 访问其他内网设备、浏览器沙箱开启。记录实际 CPU、RSS、网络用量、首屏延迟。未经过实机验收，不称为完全兼容。
