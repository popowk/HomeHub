# Jellyfin 原生只读适配器 v1（未启用）

这是 HomeHub 的 Go 源码增量和测试，不是可运行的新版本。未安装路由，未改配置、反向代理或 8098。服务端不启动浏览器，不抓取或执行 Jellyfin 网页；用户可以留在 HomeHub 根页面。下面的 /api/v1/... 是后台数据接口，不是用户需要访问的二级页面。

## 用户流程

1. 已登录的 HomeHub 用户点击「连接 Jellyfin」，看到一次性的 6 位配对码。
2. 在**已登录的 Jellyfin 客户端**打开 Quick Connect，确认这是自己的 HomeHub 并输入这 6 位码。HomeHub 不自动批准、不接收 Jellyfin 密码。
3. 同一 HomeHub 会话内继续轮询，授权后显示此 Jellyfin 用户可见的媒体库名称、选中库的电影和剧集片名。每页最多 30 项；没有图片、文件路径、用户资料、视频流、iframe 或 Jellyfin 原版全部功能。这也不是其他设备网页的通用代理。
4. 断开时 HomeHub 立即清除本地会话，尽力注销这一特定上游 token。若上游不可达，HomeHub 提示失败但不会恢复本地凭据。若进程崩溃或远端注销失败，用户可在 Jellyfin 设备列表撤销这一 HomeHub 设备。未确认配对在 Jellyfin 端按其自身超时失效。

## 固定接口及映射

接口根：/api/v1/native/jellyfin/ 。POST 请求只接受 application/json 的空对象 {}；客户端不得提供 URL、凭据、用户 ID 或任意请求头。获取媒体库后只接受服务端在同一会话实际返回过的库 ID。

| HomeHub 接口 | 上游 Jellyfin v10.11.6 官方 API | 前端得到 |
| --- | --- | --- |
| POST pair | POST /QuickConnect/Initiate | pending、六位码，或 connected |
| POST poll | GET /QuickConnect/Connect；获准后 POST /Users/AuthenticateWithQuickConnect | pending / connected |
| GET libraries | GET /UserViews；不含外部或隐藏内容，当前用户由 token 决定 | 库 ID 和名称 |
| GET titles?library=ID&page=0 | GET /Items；固定字段，当前用户，指定授权库，递归 Movie/Series，禁图禁用户数据 | 片名、类别、页号和 more 标记 |
| POST logout | POST /Sessions/Logout（仅注销本次访问令牌） | disconnected，或注销状态不确定的错误 |

## 接线边界

- 把两个 Go 文件放入 cmd/homehub 同一 package；不需要第三方 Go 依赖。保留原有默认「不启用」。从可信服务端设备配置创建一个适配器实例；origin 只支持 HTTPS 根地址，dial 是明确登记的局域网或回环 IP 和端口且与 origin 端口相同。已验证系统受信 CA 或设备专用 CA、证书主机名、有效期；拒绝不受信链、名称不符和重定向。可给同一已登记 IP 指定证书覆盖的设备 DNS 名，不用关闭验证。不读取系统代理或使用客户端传入主机。当前代码不透传 HTTP、Cookie、Authorization 或浏览器传来的其他请求头。
- 只把 handler(gate) 挂到上述固定后台前缀，不注册通配反向代理。gate 必需验证活动的 HomeHub 登录会话、当前用户访问该设备的权限，写操作还须同时验证可信 Origin 和 HomeHub CSRF 防护；返回服务器确定的高熵会话 ID，不能使用账号名或客户端自报身份。使用反代后的准确受信 HTTPS 入口，禁止让其他站点脚本访问接口。与 HomeHub 注销、重置、设备配置更改和权限撤销联动调用 revoke(已核验的会话ID)；更换设备时关闭原实例使用的连接。上游会话过期不是 HomeHub 登录过期，应分别提示。
- Web 前端只用文本节点渲染 title/kind，不用 innerHTML。不得持久化配对码，勿把配对码、响应、请求体或原始 URL 打入访问日志、诊断导出或分析服务。Jellyfin 自己的固定轮询接口把 secret 放在查询字符串内，代理/上游日志务必隐藏查询参数和 Authorization。设置 HomeHub 可见请求的适当频率限制；本组件单设备最多 32 个会话，每会话最多一个正在执行的操作，轮询限 5 秒，待批准 3 分钟、授权后固定有效 30 分钟。凭据只在进程内，断电后需要重新配对。HTTP 错误不回传上游正文或原始 URL。
- 开发/验收：在已有 HomeHub 模块中运行 go test -race -count=3 -run '^TestNativeJellyfin' ./cmd/homehub。已在 Go 1.26.0/darwin-arm64 的 HomeHub 包源码临时副本上实际运行，10 个测试各 3 次通过；这不代表现网验收或所有项目测试通过。测试仅访问本机自动分配端口的独立模拟 TLS 服务，包含授权分支、资料库/片名、用户隔离、CSRF 接线、错误证书、轮询限频、超时、注销并发竞态、输出过滤。
- 真机验收仍需：NAS 可从 HomeHub 到达的已验证 HTTPS 入口、开启 Quick Connect、用户在已登录 Jellyfin 客户端输入一次配对码；核对各账号可见库与真实电影/剧集名称，并在 Win11 登录后的 HomeHub 前端检查浏览/翻页/注销。只有纯 HTTP 的设备入口不能用于本适配器；可在受管设备上配置匹配 DNS 名的证书，使用受信私有 CA 或有权管理的 HTTPS 反代。无真实账号测试、无 Win11 前端、无视频播放或通用代理验收。

## 官方接口校对

Jellyfin 10.11.6 源码（接口合约基线，不据此假定 NAS 一定是此版本）：

- [发起及查看配对结果](https://github.com/jellyfin/jellyfin/blob/v10.11.6/Jellyfin.Api/Controllers/QuickConnectController.cs)
- [配对结果兑换用户令牌](https://github.com/jellyfin/jellyfin/blob/v10.11.6/Jellyfin.Api/Controllers/UserController.cs)
- [当前用户的资料库视图](https://github.com/jellyfin/jellyfin/blob/v10.11.6/Jellyfin.Api/Controllers/UserViewsController.cs)
- [查询媒体条目](https://github.com/jellyfin/jellyfin/blob/v10.11.6/Jellyfin.Api/Controllers/ItemsController.cs)
- [注销特定会话](https://github.com/jellyfin/jellyfin/blob/v10.11.6/Jellyfin.Api/Controllers/SessionController.cs)
