# 可独立借鉴的开源实现

以下只参考接口、设计和行为，在 HomeHub 现有 Go 程序中独立实现。不引入原项目、框架、服务端浏览器、新数据库或额外服务。各出处的许可不同；本清单不复制源码、模板、图片或文案。

| 参考出处 | 在 HomeHub 中借什么 | 不借什么 |
| --- | --- | --- |
| [autobrr/go-qbittorrent：Maindata](https://github.com/autobrr/go-qbittorrent/blob/main/maindata.go) | qBittorrent 可按 `rid` 增量刷新；服务器要求全量更新时重建任务列表。 | 不搬完整客户端。 |
| [Jellyfin：Quick Connect](https://github.com/jellyfin/jellyfin/blob/master/Jellyfin.Api/Controllers/QuickConnectController.cs) / [UserViews](https://github.com/jellyfin/jellyfin/blob/master/Jellyfin.Api/Controllers/UserViewsController.cs) | 设备现有登录会话批准配对；只渲染授权媒体库，未启用时明确提示。 | 不借视频转码、播放器、媒体转发和服务器。 |
| [synology-api：Auth](https://github.com/N4S4/synology-api/blob/master/synology_api/auth.py) | 使用 DSM API.Info 查询接口路径和支持版本，再请求经过授权的 File Station 功能。 | 不写死全部设备接口，也不声称恢复 DSM 原厂页面。 |
| [OpenWrt LuCI：RPC](https://github.com/openwrt/luci/blob/master/modules/luci-base/htdocs/luci-static/resources/rpc.js) | 每个动作声明固定 RPC 对象/方法与参数；区分权限不足、接口不存在、响应错配和超时。 | 不暴露任意 RPC 透传。 |
| [Home Assistant：DataUpdateCoordinator](https://github.com/home-assistant/core/blob/dev/homeassistant/helpers/update_coordinator.py) | 同一个设备只轮询一次，多张卡共享结果；没人看时停轮询，旧数据注明最后成功时间。 | 不引入 Python 服务或 HA。 |
| [htmx：hx-sync](https://github.com/bigskysoftware/htmx/blob/master/www/content/attributes/hx-sync.md) | 用浏览器自带的 AbortController 取消旧只读请求，响应显示前复核设备 ID 和选择序号。 | 不引入 htmx，不自动重放写请求。 |
| [Prometheus blackbox_exporter：HTTP prober](https://github.com/prometheus/blackbox_exporter/blob/master/prober/http.go) | 用 Go 标准库诊断连接与 TLS 用时，区分 DNS、TCP、证书和首字节。 | 不部署 Prometheus 或 exporter。 |
| [Uptime Kuma：Monitor](https://github.com/louislam/uptime-kuma/blob/master/server/model/monitor.js) / [Glance：Monitor](https://github.com/glanceapp/glance/blob/main/internal/glance/widget-monitor.go) | 连续失败再判离线；认证失败与网络不通分开；设备可达不等于功能验收成功。 | 不引入 Node、通知框架或任何模板。 |

| [Homarr：群晖适配器](https://github.com/homarr-labs/homarr/blob/dev/packages/integrations/src/synology/synology-integration.ts#L23-L48) | 设备基础资料和存储信息先显示，SMART 或升级状态单独失败不拖垮整页。 | 不引入 Homarr、Node 或插件系统。 |
| [PeerBanHelper：状态控制器](https://github.com/PBH-BTN/PeerBanHelper/blob/297fc7fdf2a6215d7f06a954c56ba8ec1d4104fc/src/main/java/com/ghostchu/peerbanhelper/module/impl/webapi/PBHGeneralController.java#L107) | 参考实际版本中具备 `USER_READ` 权限的状态路由，仅渲染版本和运行指标。 | 不开放控制、调试或原厂整站代理。 |
| [Homepage：适配器端点声明](https://gethomepage.dev/widgets/authoring/metadata/) | 每种服务用固定动作表映射上游路径，只返回本页所需的数据。 | 不引入整个面板或框架。 |

落地顺序：先 qBittorrent 的任务和速率、Jellyfin 的配对和媒体库；其次补设备切换不显示旧数据、轮询去重和脱敏诊断；再按设备支持情况接 OpenWrt、群晖等。无公开能力时保留「未适配」状态。
