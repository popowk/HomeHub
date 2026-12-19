# 三种原生只读面板：集成预览（非 8098 上线版）

此阶段在现有 HomeHub 根页和账号/设置的基础上，将 OpenWrt、PeerBanHelper、DSM 三种接口接到自己的子进程。选择设备时自动进入该受限面板。需要登录时由使用者在面板中正常授权，不能绕过设备口令、验证码或 ACL。设备口令和令牌不保存在 HomeHub 的配置、日志或浏览器存储；临时授权只在其独立进程中可用，最多 15 分钟（设备规定更短则更短）。

| 设备 | 原生界面范围 | 仍不包含 |
| --- | --- | --- |
| OpenWrt | 受认证的 `/ubus`：读运行时长、总/空闲内存 | LuCI 管理菜单、Passwall 延迟、改网关或写配置 |
| PeerBanHelper | 官方 `USER_READ` 状态：运行时长和版本 | 后台设置、规则修改、封禁/解封 |
| DSM | DSM 正规 FileStation 授权、按当前账号只读共享目录和子目录；保留动态验证码 | 原厂桌面、套件中心、文件内容/编辑/下载、SSH |
| DPanel | 独立查证，未接入 | 现有公开登录是创始管理员；其概览可能初始化监控容器，不能作为无副作用的限权只读 API |
| 爱快 | 独立查证，未接入 | 未找到公开的对应本地管理 API；SNMP 需另行确认已有授权，且不等同于厂商后台 |

此预览要求以前两项相同的入口隔离。附加三个服务分别需已有可信 HTTPS，其证书要匹配登记 IP 地址且未过期；没有 HTTPS 或可信证书时不改其它设备，也不切换成低要求的连接。PeerBanHelper 的服务列表可保留精确的 `/dashboard` 入口；worker 只会读取该固定地址上的官方状态路径，绝不转发浏览器传入的路径。

仅在隔离环境测试时，在既有私有 `native-workspace.json` 按同一 `{"id":"服务 ID","url":"已保存的完整 HTTPS URL"}` 格式追加 `openwrt`、`peerbanhelper` 或 `dsm`；在相同的私有数据目录提供对应核验过的 `openwrt-ca.pem`、`peerbanhelper-ca.pem`、`dsm-ca.pem`。不要把口令、令牌或私钥写入登记 JSON。

官方协议来源：
- [OpenWrt uhttpd ubus HTTP 分派及 ACL](https://lxr.openwrt.org/source/uhttpd/ubus.c)，[rpcd 会话定义](https://git.openwrt.org/project/rpcd/tree/session.c)，[现有 LuCI ACL 分工](https://git.openwrt.org/project/luci/tree/modules/luci-base/root/usr/share/rpcd/acl.d/luci-base.json)
- [PeerBanHelper 公开 Web API](https://docs.pbh-btn.com/docs/network/http-server/)，[官方实现的状态路由和角色](https://github.com/PBH-BTN/PeerBanHelper/blob/297fc7fdf2a6215d7f06a954c56ba8ec1d4104fc/src/main/java/com/ghostchu/peerbanhelper/module/impl/webapi/PBHGeneralController.java)
- [Synology DSM 登录指南](https://global.download.synology.com/download/Document/Software/DeveloperGuide/Os/DSM/All/enu/DSM_Login_Web_API_Guide_enu.pdf)，[File Station API 指南](https://global.download.synology.com/download/Document/Software/DeveloperGuide/Package/FileStation/All/enu/Synology_File_Station_API_Guide.pdf)

只有真实服务、版本、授权、设备入口证书和主要用法验收后才可以标为已适配；此批次不替换线上入口。
