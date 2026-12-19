# DSM File Station · 只读目录

这是 HomeHub 原生 Go 的后端组件，不转发群晖网页，不运行浏览器。只显示该 DSM 用户实际有权列出的共享文件夹、子目录；返回名称和临时导航标识。没有文件预览、读写下载、套件中心、缩略图、递归搜索、SSH 或系统管理功能。组件不注册 HTTP 路由，也不会自行尝试发现或登录任何 NAS。

**接入约定**：可信服务端须验证 HomeHub 用户对已登记设备的权限，通过 DSM 正常登录（保留双重验证）获取该用户的 FileStation 会话，将 SID、可选 SynoToken 和授权到期时间传给 `newNativeDSMListingReader`。如果获得的会话归专用账号所有，需为该账号限制 File Station 应用权限和共享文件夹只读 ACL；会话名本身不是 ACL。不得复用管理员/其他用户的会话。按 HomeHub 用户、HomeHub 登录会话、设备和 DSM 授权分别持有 reader；退出、撤权或更换账号时 Close，授权方按需撤销上游会话。凭据不得来自浏览器转发的 Cookie，也不得落入 URL、日志、缓存或诊断包。组件本身不保存密码。只在内存中暂存至关停或本地授权时限（不超过 15 分钟）；不自动重新登录。

- `Folders(ctx, "", offset, limit)` 返回共享；后续只认同一 reader 给出的 handle。服务端限制每页 1–50 个，至多保留 256 个最近使用的目录；旧页可重新从共享进入。目录名作为文本渲染；不输出真实路径、ACL、所有者或群晖原始 JSON。
- 设备必须是服务端登记的固定内网地址和 HTTPS 端口；验证证书链和名称，可指定可信 CA。既不接受 URL 参数，也不跳转、关闭证书验证或尝试别的地址。
- 查询 `SYNO.API.Info` v1：先用 DSM 7 的 `entry.cgi`；仅在接口明确不可用时试文档中较早的固定 `query.cgi` 别名。这两次查询都不带 SID。对返回结果要求明确声明支持 `SYNO.FileStation.List` v2 + JSON 且 CGI 恰为 `entry.cgi`；不能匹配则停止，不请求报告中给出的 URL。
- 取目录只对已验证的设备 POST v2 `list_share` / `list(filetype="dir")`。不接收通用 API 路径、方法或任意文件路径。每个结果必须是被列目录的直接子项。拒绝控制/方向控制字符、斜线、反斜线及 % 的名字，并对页面、虚拟路径和报文大小设限；遇到不支持的名称整页明确报错，不会悄悄写出或读取文件。
- 这是可组合的读取组件而非“完整 DSM 代理”。需将其接到登录后受保护的 HomeHub 页面并在用户授权的 Win11→HomeHub→DSM 真实链路上验收，才能称为设备已支持。仿真测试并不代替实际版本、权限及网络验证。

协议：[Synology DSM Login Web API Guide](https://kb.synology.com/en-us/DG/DSM_Login_Web_API_Guide/2)；[API.Info 版本和 JSON 参数协商](https://kb.synology.com/en-us/DG/DSM_Login_Web_API_Guide/3)；[Synology File Station API Guide](https://global.download.synology.com/download/Document/Software/DeveloperGuide/Package/FileStation/All/enu/Synology_File_Station_API_Guide.pdf)，List 的 list_share/list。参考：[synology-typescript-api 的类型划分](https://github.com/seansfkelley/synology-typescript-api/blob/master/src/rest/FileStation.ts)；不移植 SDK，不增加第三方库。
