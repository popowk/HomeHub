# 单入口设备工作区（本地预览）

这是显式开启的验证模式，不是现有生产服务的升级。默认启动方式和原端口不变。HomeHub 只在其自身的 HTTPS 根页面展示经过筛选的业务数据，不嵌入设备原始网页，不部署 Chromium，也不需要改变设备端的安全策略。

- 登录后浏览器保持在 `/`；顶部设备导航保留。开启 JavaScript 时同文档更新，禁用时表单仍提交到同一根路径。初次登录/注销使用 HomeHub 自己的登录页。
- 本次实现 qBittorrent 显式登录、只读任务/速率、断开；Jellyfin Quick Connect、已授权媒体库和标题列表、断开。没有转码/播放、下载数据、管理配置或任意 URL 管道；没有把 DSM、OpenWrt、爱快的原管理面板做成这里的设备页。
- 一个对外 HTTPS 监听。每个登记设备独占一个独立 OS 进程，通过随机私有目录的 Unix socket 与网关通信，不对外开放第二个端口。网关验证 HomeHub 会话与 CSRF；子进程只接收该设备的登记信息、限定的操作和专属会话编号。设备会话只留在相应子进程。进程不等同于独立操作系统账户/容器。
- 某个子进程退出时该设备停止服务，其他设备不重启；重启预览网关重新创建所有子进程。正常停止会注销本地会话、回收子进程和 IPC。意外强杀网关时子进程因控制管道 EOF 退出，临时 socket 目录可能残留。不会接受指向旧目录的连接作为新的会话。
- HTTPS 上游：使用按设备登记的 CA/证书，正常验证证书链、主机名和有效期；不因证书错误降级。已登记的原生内网 HTTP 设备由独立的固定 IP/端口传输访问，不将 HTTPS 改为 HTTP。浏览器入口始终验证 HTTPS；不安装系统 CA。
- 登录 Cookie 设置 Secure、HttpOnly、SameSite=Strict，命名按入口区分；进程重启后用户须重新登录。不要把管理密钥、真实密码或证书私钥放入代码或提交。

## 不碰现网的验收（Linux amd64 / macOS）

预览包内提供对应平台构建与 `isolated_portal_smoke.py`。Linux 需要 Python 3、OpenSSL、ps 和 pgrep。
只在本机回环地址动态分配端口，创建临时证书、模拟设备和一次性账户；不使用真实群晖、路由器、Jellyfin 或下载器。在来源可信、校验包内 SHA256SUMS 后执行：

```sh
python3 isolated_portal_smoke.py ./homehub-linux-amd64
```

脚本创建并在结束时清理测试服务及配置，验证根页/固定导航的数据交换、每设备独立进程、错误信任被拒、单设备退出后的故障隔离。测试脚本不是常驻服务。源码运行方式：`go build -o homehub ./cmd/homehub`，再 `python3 tools/acceptance/isolated_portal_smoke.py ./homehub`。单个网关的运维入口为 `homehub --isolated-portal /绝对路径/私有配置目录`；运行前须配置 native-https.json、入口证书与私钥、设备登记、按设备的信任文件和私有口令；测试脚本提供可复现的回环配置模板。
