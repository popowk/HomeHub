# 单窗口流式代理选型

保留单 HomeHub HTTPS/WSS 入口，不改写设备 HTML、JS、Cookie 或 iframe 策略。设备原始网页在远端浏览器中运行。

| 项目 | 形态 | 结论 |
|---|---|---|
| Xpra | Linux seamless 应用窗口、HTML5、断开重连 | 优先验证 |
| Selkies | 单应用/桌面流、WebSocket/WebRTC | 性能对照，验证实际版本和显卡支持 |
| lwfa | Wayland 每窗口 H.264/HEVC + WebCodecs | 实验候选，审查安全、硬件依赖及维护 |
| Guacamole + RemoteApp | HTML5 RDP 单应用，需支持 RemoteApp 的服务端 | Windows/RDP 环境备用，Linux 集成成本较高 |
| ThinLinc | 单应用配置 + Web Access | 商业许可及组件成本需核对 |
| Waypipe | Wayland 应用转发 | 无原生 HTML5 客户端，暂不适合 |
| noVNC/KasmVNC | 桌面或单应用 kiosk 视图 | 简单可靠的基线，不是真正逐窗口协议 |

官方资料：
- https://xpra-org.github.io/xpra/Usage/Seamless.html
- https://github.com/Xpra-org/xpra-html5
- https://xpra-org.github.io/xpra/Usage/Apache-Proxy.html
- https://selkies.io/
- https://github.com/ngodn/lwfa
- https://guacamole.apache.org/doc/gug/configuring-guacamole.html
- https://www.cendio.com/resources/docs/tag/profiles.html
- https://wayland.freedesktop.org/faq

Xpra 试验：独立 Linux VM/容器，非 root 用户，启用 Chromium 沙箱，先用单个 Chromium 窗口访问 OpenWrt；验证 Xpra HTML5 客户端的子路径 WebSocket、连接认证、独立窗口切换、浏览器会话、中文输入、剪贴板、重连、关闭会话及真实内存/CPU/流量。不同窗口不是安全隔离，单管理员模型先验证；不将 Xpra 服务、远程调试或命令执行接口直接暴露公网。HomeHub 只允许预配置服务 ID 对应的目标，访问控制、可信证书和网络 ACL 保留。不承诺绕过自签名证书错误。试验未完成前不标记兼容。
