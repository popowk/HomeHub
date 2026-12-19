# HomeHub · 无浏览器设备面板 (独立原型)

仅需 Python 3.10+ 标准库与 OpenSSL CLI，不含服务端 Chromium、Playwright、Xpra、浏览器扩展、远程桌面或屏幕视频流。客户端正常使用 Edge 等浏览器。

**仅供本机离线体验**：源码附带两台模拟 HTTPS 设备，自动生成一天有效的临时证书并严格校验；不会访问用户局域网、改动宝塔上的 HomeHub 或读取任何实际账户凭据。门户和夹具都只绑定 127.0.0.1；启动时输出的端口是临时端口，不是已部署的 8098。

## 三步体验
1. 解压，在包含本文件的目录运行 `python3 demo.py`（Windows 可用 `py -3 demo.py`；需要已安装 OpenSSL 且在 PATH）。
2. 本机打开终端给出的地址，在页面输入终端显示的临时口令。点「qBittorrent」查看任务名、进度和状态，点「Jellyfin」查看服务器名称与版本；刷新、切换与退出均不离开同一根路径。按 Ctrl+C 退出，临时密钥与证书会被清除。
3. 运行 `python3 -m unittest -v` 验证 HTTP 入口、上游 TLS、数据和会话隔离。自选已空闲的本机监听端口可用 `python3 demo.py --port 8137`。服务不会打开浏览器或修改防火墙。

## 什么是真实的，什么是模拟的
- 网页、网关、HTTPS 请求、证书链与主机名检查、上游超时与数据过滤均真实运行。仅接受 `POST /` 的固定命令；不接受用户指定的 URL、方法、目录或主机。
- qBittorrent 只读 `GET /api/v2/torrents/info?limit=50`；会话通过服务端维护的模拟 SID 鉴别。模拟 SID 验证服务替代实际 WebUI 登录，程序不从浏览器读取或向设备转发门户 Cookie。它不包含能够登录真实 qBittorrent 的流程。
- Jellyfin 仅读取公开、无需账号的 `GET /System/Info/Public`。没有冒称实现媒体库、视频播放、账号登录。
- 两个设备采用同一个网关 API，但每个门户会话只拥有一个当前视图；切换、超时、退出后旧视图无效。页面只渲染本地组件与白名单 JSON 字段；不渲染设备返回的 HTML、脚本和图片，也没有任意 URL 抓取、设备写操作或登录密码预填。临时门户 Cookie 仅用于回环 HTTP 演示；公网入口需要正确的 TLS、Secure Cookie 和用户级权限。
- 它证明了“同域一个端口，根路径内切换，宝塔不运行浏览器”的**原生面板**路线，不是“原厂管理页通用透明反代”。没有接入 iKuai、OpenWrt 或群晖，也没有在 Win11 Edge、真实路由器或宝塔验收。要展示更多原厂功能需使用设备正式接口逐项实现，设备未提供时不宣称支持。
- 模拟器与轻量 HTTP 服务使用 Python 标准库，仅供演示；不得暴露公网、不得直接替换线上 8098。生产需嵌入现有已认证服务、匹配用户权限、对接真实授权、做速率限制并处理运行时版本差异。

## 上游资料
- [qBittorrent：WebUI API v5](https://github.com/qbittorrent/qBittorrent/wiki/WebUI-API-%28qBittorrent-5.0%29)
- [Jellyfin：服务端 SystemController](https://github.com/jellyfin/jellyfin/blob/master/Jellyfin.Api/Controllers/SystemController.cs)（Public 系统信息）
- [Jellyfin：官方 OpenAPI 服务](https://api.jellyfin.org/)

## 文件
`gateway.py` 固定只读设备适配器与 UI 入口；`index.html` 原生单页；`demo.py` 临时证书和两台模拟设备；`test_gateway.py` 回归用例。没有第三方 Python 依赖。

## 验证记录
在 Linux x86_64、Python 3.12.16、OpenSSL 3.5.10 上：12 项 HTTP/TLS 回归全部通过；可用 `python3 verify.py` 检查内存与可选的前端流程。Node 测试使用 DOM 桩驱动真实页面脚本，通过真实 HTTP/TLS 完成登录 → qBittorrent → Jellyfin → 刷新 → 退出；**没有在浏览器里测过排版、键盘或真实登录**。Node 只用于这个额外测试，并非运行依赖。

单次样本：Python 进程包含门户和两个模拟 HTTPS 设备，启动后空闲 VmRSS 20,920 KiB（20.4 MiB）；完成一次模拟 UI 会话后 22,420 KiB（21.9 MiB）。来源为 Linux /proc/self/status；不含测试客户端、OS 文件缓存，也不是宝塔上的部署测量或内存上限。
