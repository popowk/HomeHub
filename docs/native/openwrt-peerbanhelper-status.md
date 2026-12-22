# OpenWrt 与 PeerBanHelper 原生状态适配器

适配器运行在 HomeHub 的 Go 进程中。每次读状态只发一个上游请求，不启动浏览器，不依赖 JavaScript 或插件，不转发设备网页。启用方法见[原生设备页](../native-workspace.md)。

| 设备 | 固定上游能力 | 只返回给 HomeHub 的数据 |
| --- | --- | --- |
| OpenWrt | HTTPS `POST /ubus`，JSON-RPC 2.0 `call` → `system.info`，参数 `{}` | 运行秒数、总内存字节、空闲内存字节（free，不是 available） |
| PeerBanHelper | HTTPS `GET /api/general/status`，官方角色 `USER_READ` | 运行秒数、可识别的版本号；非版本文本省略 |

## 集成条件

1. 门户先鉴别用户、服务器端会话及其设备权限，再构建下列 reader。注册地址是固定私网或回环 IP:端口，另存证书名称和可选专用根 CA。域名只用于验证证书与 HTTP Host，不能改变实际拨号地址。禁止把前端表单、查询参数、Host、转发头、目标 URL 当作设备注册。配置变更需要丢弃旧实例。
2. OpenWrt 需要已启用受认证的 HTTPS ubus 接口。将专用 rpcd 账户得到的有效临时会话注入 reader。该账户只需获得下列 ACL 的读权限，不需要 root、写权限、脚本执行、UCI 或 `*`。此代码不创建账户、不获取管理员密码、不自动改路由器。会话过期/ACL 被拒，需要操作者通过正常登录流程重新授权；不猜密码，不重试失效凭据。
3. PBH 使用设备管理员提供的 token；凭据仅放在 HTTP Authorization 头。上游可能只有一个能写的 WebUI token；`USER_READ` 是**该路由**的角色，不代表该 token 原本只有读权限。因此不能把 token 发给页面或写日志，也不能启用任意 API 转发。无需关闭跨域保护。
4. 凭据绑定到服务器端 (HomeHub 用户、会话、设备) 的特定 reader；不要跨用户共享实例。此模块不做跨会话凭据缓存。会话退出、超时或设备换绑时调用 `Close()` 并丢弃实例。上游拒绝凭据或限流后，不再发送原凭据；等管理员确认限流解除或凭据轮换后再生成新 reader。
5. 用户浏览器只接收固定字段；不返回上游网页、所有系统信息、客户端 IP、路径、Java 参数或原始错误。若只有 HTTP 内网端口，必须先提供证书与域名/IP SAN 匹配的已验证 HTTPS 上游，本适配器不会降级或代替 TLS 判定。

最小权限组示例（运维参考，不由程序写入）：

```json
{
  "homehub-system-info": {
    "description": "Read uptime and memory",
    "read": {"ubus": {"system": ["info"]}}
  }
}
```

服务端集成调用（示意，不是浏览器的 API）：

```go
r, err := newNativeOpenWrtStatusReader(registered, currentOpenWrtSID)
// 或 newNativePBHStatusReader(registered, currentPBHToken)
if err != nil { return err } // 已分类；不要记录凭据
defer r.Close() // 多次刷新时，将 Close 安排在会话生命周期末尾
snapshot, err := r.Status(request.Context())
if err != nil { return err }
// 仅将 snapshot 渲染为页面。
```

## 核验范围

在不连接实际设备的条件下，用本地 TLS 模拟服务验证调用方法、认证头和 RPC 参数、回包 ID、字段裁剪、登录失败停发、证书和名称错误、重定向、HTML 登录页、响应大小和设备间隔离。正常结果不是完整 LuCI/Passwall 或 PBH 后台，不包括延迟测试、封禁、设置、日志、下载器控制。尚未验证用户固件及 PBH 实例的 HTTPS、已授予的权限、已发布页面或登录体验。

## 协议依据

- OpenWrt [uhttpd JSON-RPC 分派及 ACL 校验](https://github.com/openwrt/uhttpd/blob/master/ubus.c)、[procd 实际 system.info 字段](https://github.com/openwrt/procd/blob/master/system.c)、[LuCI ACL 文件格式](https://github.com/openwrt/luci/blob/master/modules/luci-base/root/usr/share/rpcd/acl.d/luci-base.json)。
- PeerBanHelper 官方 [状态路由和字段](https://github.com/PBH-BTN/PeerBanHelper/blob/297fc7fdf2a6215d7f06a954c56ba8ec1d4104fc/src/main/java/com/ghostchu/peerbanhelper/module/impl/webapi/PBHGeneralController.java)、[Bearer 认证](https://github.com/PBH-BTN/PeerBanHelper/blob/297fc7fdf2a6215d7f06a954c56ba8ec1d4104fc/src/main/java/com/ghostchu/peerbanhelper/web/JavalinWebContainer.java)、[WebAPI 文档入口与失败限制](https://docs.pbh-btn.com/docs/network/http-server/)。
