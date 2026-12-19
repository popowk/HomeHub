# 隔离试验（默认关闭）
HOMEHUB_ISOLATE_DEVICE_PAGES=1 仅用于测试实例。让设备页面没有 HomeHub 的浏览器来源。代理保留设备自身 CSP 和 X-Frame-Options，叠加 sandbox；HomeHub 创建的 iframe 也启用 sandbox。不允许 allow-same-origin，不放行 Origin: null，不加入通配 CORS。
旧设备可能依赖浏览器本地存储和同源 API；需要分别实测，不能把能显示登录页当成可用。不适合的设备不应回退到同源：保留旧入口，或者迁移到原生接口/独立来源。
不包含 Jellyfin 正式账户接入。上线前需检查所有可执行内容入口、API 无 CORS 放行、会话 Cookie/日志及已开旧标签页、正式 NAS 链路。
