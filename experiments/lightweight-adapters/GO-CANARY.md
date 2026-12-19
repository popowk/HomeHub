# 本机模拟体验：单根页 Go 适配器

这是针对 qBittorrent 和 Jellyfin 的**只读功能切片**，不是整站反代。页面切换、配对和刷新都是普通 HTML 表单在同一标签页提交到 `/`；只有 HomeHub 自己的登录使用 `/login`。不加载设备 HTML，不需要 JavaScript、Chromium、截图或视频流。

普通构建不包含合成体验的测试启动器，也不会给原 HomeHub 注册实验路由。独立的真实 HTTPS 运行入口见 [Native Lane](NATIVE-LANE.md)。合成体验只由显式执行的测试启动：创建一次性 HomeHub 账号系统、临时签名密钥、两个本地 HTTPS 模拟设备和随机分配的回环端口，两分钟后退出。不读现有配置、不连接真实设备、不占 8098。

## 在同一台电脑上试用

在仓库根目录，使用 go.mod 要求的 Go 版本：
```sh
HOMEHUB_NATIVE_PREVIEW=1 HOMEHUB_NATIVE_PREVIEW_PASSWORD=local-demo-password \
  go test -tags homehub_native_canary -v -count=1 -timeout 3m \
  -run '^TestNativePortalPreview$' ./cmd/homehub
```
用临时浏览器配置打开输出的 `http://127.0.0.1:临时端口`，输入上面的一次性演示密码。不要输入真实设备密码。
- **qBittorrent**：使用模拟账号 `preview-user`、密码 `demo-only` 连接，再点“刷新任务与速率”。只显示任务和速度，不执行下载、删除或配置操作。
- **Jellyfin**：生成配对码，五秒后检查，再查看媒体库和片名。模拟设备会批准配对，真实设备仍需要用户在 Jellyfin 中确认；此处不连接真实 Jellyfin、不播放媒体。
- **退出 HomeHub**：同时注销该登录的设备会话。另一个 HomeHub 登录不能读取它们。

## 自动回归

```sh
go test -race -count=1 -tags homehub_native_canary -run '^TestNativePortalCanary' ./cmd/homehub
go test -race -count=1 -tags homehub_native_canary ./...
go vet -tags homehub_native_canary ./...
```

HTTP 测试驱动从页面提取实际按钮和表单字段，以真实网络请求验证页面和两个适配器；不以“返回 200”代替功能验收。还覆盖另一登录不可复用设备会话、注销取消在途请求、来源和表单令牌检查、未知动作和路径拒绝。不能将这些结果当作宝塔部署、Win11 Edge 或用户真实设备的兼容性验收。

入口只接受准确的回环监听地址和直连回环客户端。不信任转发头，不接受用户提交的上游地址。适配器只拨号到各自登记的本地模拟服务，分别校验 TLS。设备会话仅在服务端，输出由 Go 模板按文本转义；生产端口不承载这个实验。
