# HomeHub

家庭内网服务统一管理入口。顶部标签、原网页嵌入、配置持久化，适用于爱快 Docker、群晖及普通 Linux Docker。

## 安装一次，自动更新

镜像 `ghcr.io/popowk/homehub:latest`（GitHub Actions 首次成功构建后可用；GHCR 包须允许目标设备拉取）。

Docker 配置：容器端口 8080，宿主机建议 8098，持久化 /data，开机自启。设置 HOMEHUB_PASSWORD（至少16字符的随机密码），HOMEHUB_AUTO_UPDATE=1，HOMEHUB_UPDATE_INTERVAL=1800。非 root UID/GID 10001；宿主目录需要其写权限。Compose 用户复制 .env.example 为 .env 后修改，再运行 docker compose up -d。

公网必须使用 HTTPS，设置 HOMEHUB_ORIGIN=https://你的域名；反代保持 Host、支持 WebSocket，禁止直接暴露 8098。仅可信内网初测允许 HOMEHUB_INSECURE_HTTP=1 且 HOMEHUB_ORIGIN=http://实际IP:8098。公网不要使用 HTTP 测试模式。

每 30 分钟检查固定 GitHub Releases 最新稳定版本，下载对应架构二进制及 SHA256SUMS，校验版本和哈希，保留前版并在启动健康检查失败时回滚。更新重启应用，登录会话需要重新登录，配置不受影响。不访问 Docker Socket，不更新基础镜像或 supervisor 本身；系统依赖安全更新仍需重新拉取镜像。SHA256 校验不是独立代码签名。备份 /data，特别是 services.json；不要把密码提交到 Git。

## 服务设置

预置 iKuai 192.168.2.1、OpenWrt 192.168.2.2、NAS 192.168.2.5:5000（仅示例，按需修改）。默认直连；HTTPS 页面内嵌 HTTP 通常会被浏览器阻止，可独立打开。外网单域名模式仅针对兼容的代理应用。

- direct：客户端直接打开原 URL，外网需 VPN 或独立网络访问。
- prefix：上游原生支持 /p/服务ID/ 基础路径，保留前缀。
- strip：去除前缀，适用于相对资源路径应用；不做任意 HTML/JS 重写。
- 不兼容的应用：当前使用独立窗口/VPN；远程浏览器为后续功能。

代理支持 HTTP、WebSocket、流式转发、部分重定向及 Cookie 路径适配。保持上游 TLS 校验及 iframe 安全头，不强行绕过。代理应用共享浏览器 origin，可能影响 HomeHub 及其他服务，**仅限完全可信的自用服务，不能将不可信应用接入**；不同路径并不是安全边界。URL 仅允许固定的 RFC1918 / ULA IP。每次代理请求验证会话，不提供任意 URL 转发。公网建议额外设置 VPN/身份认证与 MFA，DSM、路由器和 Docker 等管理界面尤其如此。

## 发布

main 提交触发测试、容器健康检查、amd64/arm64 镜像构建及稳定 Release。PR 只测试。查看 Actions 和 Releases 确认成功后安装。当前未对具体 iKuai、DSM、LuCI 固件验证子路径代理兼容性。

## 诊断反馈与检查更新

顶部「诊断与更新」可下载 `homehub-diagnostics-日期.zip`，含脱敏 report.json 和 events.json（最近 500 条）。点击具体服务的「测试连接」可查看响应码、超时、证书错误、iframe 限制和跳转类型，测试不带登录凭据且不跟随重定向。代理事件只记录服务 ID、响应状态、耗时和分类，不记录地址、请求路径、请求内容、密码、Cookie、Token 或原始错误。服务 ID 仍可能含个人标识，分享前请检查。诊断事件保存在 /data，两个 256 KiB 文件滚动保留，避免爱快磁盘持续增长。

「检查新版本」只查询公开 Release，不强制重启；实际安装仍由原有定时更新器执行。新镜像更新器增加状态文件，旧容器通过二进制热更新获得诊断 UI，但没有更新器细节状态，除非以后主动刷新一次镜像。普通版本更新不必重装。

## 服务管理与代理兼容性

服务设置支持表单新增、删除、上下排序与 JSON 导入导出。路径代理对服务 Cookie 做命名空间及路径适配，并限制跳转到当前服务，禁止代理 Service Worker，避免部分跨服务冲突。旧代理 Cookie 不再沿用，更新后可能需要重新登录原服务。依赖 JavaScript 直接读写原始 Cookie、绝对资源路径、跨域登录或 Service Worker 的应用可能不兼容；仍应使用直连/VPN。路径代理不是安全隔离，公网管理入口建议使用额外 MFA 与访问控制。

## 服务状态与配置备份

首页显示后端探测状态（最多4个并发，一轮结束后等待60秒），浏览器每30秒读取缓存，不会对每次页面访问重新探测所有设备。HTTP 401/403 等标为受限，5xx/429 标为异常，网络错误标为无法连接；不代表页面登录或嵌入成功。只在状态变化时记录监控事件，诊断包包含脱敏探测结果。每次修改配置前自动保留上一份配置，最多5份，位于 /data/backups，配置包含私网地址，不会打入诊断包。设置中可单独下载配置，恢复时导入对应 JSON 并保存。

新容器更新器支持「立即更新」（提交请求，更新器检查后仅安装更新的稳定版，保留原有哈希校验和回滚）；原有容器热更新仍支持定时检查，但不会显示不受支持的按钮。更新时会中断短暂会话。暂不增加宿主机 Docker 权限。

## 可选：单域名远程浏览器兼容模式（实验性）

对于不支持子路径或 iframe 的设备管理页，可在群晖上独立部署 remote-browser.compose.yaml（jlesage/chromium）。上游支持 URL 子路径代理及 WebSocket；HomeHub 添加一个服务，ID 例如 browser，地址例如 http://192.168.2.5:5808，访问模式选择「远程浏览器组件」。其他服务顶部的「远程浏览器」按钮可复制其内网地址并切换到浏览器工作区，再在 Chromium 地址栏粘贴。HomeHub 必须启用 HTTPS 安全配置，仍只需外部的 HomeHub 域名。支持情况需要在实际容器验证，当前不保证上游登录 Cookie/iframe 完全兼容；不自动操作目标网页，不开启 CDP。

远程浏览器是一台能访问内网的共享单管理员工作区，独立强密码、外层 MFA/VPN、仅允许 HomeHub 主机连接浏览器端口（不映射 WAN），禁用 Web 终端、文件管理、VNC 端口、远程调试。不挂载宿主数据或 Docker socket；组件内部 HTTP 只适用于受控私网链路，跨不可信网络请改为受信任的 HTTPS。必须按 https://github.com/jlesage/docker-chromium#enable-usage-of-sandbox 配置合适的 seccomp 沙箱支持；不具备条件时使用隔离虚拟机，不使用 SYS_ADMIN/特权模式。Chromium 镜像独立更新，HomeHub 应用仍自动更新。
