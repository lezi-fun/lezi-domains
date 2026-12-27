# 可执行插件：从试装到启用

JSON v1 继续选择受信任的内置 Go 驱动。可执行插件使用单独的 V2 目录、数据库表和 HTTP 路由，不能替代内置 OAuth、付款、注册或 DNS 服务协议。首个扩展点是 `dns.nameservers`：上传包中的实际程序根据自己的配置和指定域名计算 NS。没有 WASI、通用网络、文件、密钥或数据库宿主接口。

## 一次安全试用

1. 备份数据库并保留服务器现有的 `PLUGIN_ENCRYPTION_KEY`，运行迁移 **000043**，配套发布后端和前端。没有有效加密密钥（至少 32 字符）不能设置配置。不要用丢弃旧密钥的办法换密钥。
2. 从可信开发者取得 `.ldplugin`，通过独立渠道核对预期 SHA-256。后台上传的包以**停用**状态安装；不执行入口函数、不开放用户权限、不写 DNS。此版本不提供签名验证或远程市场，不把摘要当作作者身份认证。
3. 配置界面由包内受限 JSON Schema 生成。配置为整份、只写替换并加密保存。**只填写非敏感值**：模块能读取所属作用域的配置，结果可能成为公开 DNS 数据。不要放密码、Token 或私钥。旧版受信驱动的凭据配置不受影响。
4. 管理员可在启用前用测试域名运行站点配置，检查它输出的 NS；这不验证服务商托管状态、可达性或 DNSSEC，也不会写入 DNS。站点启用允许管理员使用站点 resolver 接口。开放个人配置是另一个独立开关，且包必须有个人 schema。
5. 普通用户只可运行本人配置，不能调用站点配置。保存配置不改 DNS。针对**本人活跃域名**预览后，仔细核对显示的目标域名与完整 NS。只有显式确认才走现有域名委派流程；服务器锁定域名、复核所有权与状态、重新执行当前包及该用户的配置并核对 NS。如有变化返回 409，重新预览。
6. 首次真实切换请选可丢弃的测试子域，先核对目标权威服务器上的 A/AAAA、MX、TXT 及父区 DS。**切换到外部 NS 会移除本地子区，不复制记录**。取消个人配置、停用插件或卸载都不会撤销已经发布的 DNS。切回默认 NS 不等于从备份恢复。

## HTTP 入口

所有路径均在站点 `/api` 下。运维脚本须使用现有管理员/用户认证；不能把浏览器会话、管理员凭据或供应商凭据给 WASM。

| 操作 | 请求 | 说明 |
| --- | --- | --- |
| 列出 / 安装 | `GET /admin/wasm-plugins`；`POST /admin/wasm-plugins` | 上传仅一个名为 `file` 的 multipart 文件，最大 4 MiB，成功 201 返回 ID、SHA-256 摘要。 |
| 保存站点配置 | `PUT /admin/wasm-plugins/:id/config` | `{"config":{...}}`；整份替换，不会向页面读回明文。 |
| 单独设置开关 | `PUT /admin/wasm-plugins/:id/state` | 提交 `enabled`、`user_enabled` 其中一个或两者。前者需要可用的站点配置；后者需要包内个人 schema。 |
| 站点试算 / 已启用的站点计算 | `POST /admin/wasm-plugins/:id/test` 或 `.../:id/resolve` | `{"domain":"demo.example.net"}`。都仅限管理员，均无 DNS 写入。 |
| 列出 / 保存个人配置 | `GET /user/wasm-plugins`；`PUT /user/wasm-plugins/:id/config` | 仅返回允许个人使用或本人已有配置的插件，不返回站点 schema、站点配置或他人设置。 |
| 预览 | `GET /user/wasm-plugins/:id/domains/:domainID/nameservers` | 返回 `{domain,nameservers}`。输出不能包含任意附加字段或第三方请求。 |
| 确认 | `PUT /domains/:domainID/nameservers` | 使用 `{"wasm_user_plugin_id":"zone-policy","nameservers":[...]}`；不能与 v1 选择器、站点选择器或默认 NS 同时使用。 |
| 清理 | `DELETE /user/wasm-plugins/:id/config`；`DELETE /admin/wasm-plugins/:id` | 后者要求两个开关均关且无任何个人配置。绝不自动删除个人配置以便卸载。 |

同 ID 再上传返回 409，不覆盖既有代码、授权或设置。可用独立 ID 并排试用新版，逐个试算和授权后停用旧版。没有后台自动更新、任意二进制回滚或记录迁移。迁移 000043 down 在任一包或个人配置仍存在时拒绝执行。

## 验证范围

`go test ./internal/handler -run TestWasmPluginLifecycleAndOwnedDNS -v` 使用可重复构建的真实 `zone-policy.ldplugin`、两个测试用户，以及本机模拟的 PowerDNS 服务。它验证上传与权限、站点/个人配置隔离、真实模块输出、旧预览和失效权限被拒、确认后写入并读回；不访问真实账户和外部 DNS。另可运行 `go test ./plugins/wasmplugin ./internal/wasmstore` 核对包、沙箱及输出契约。
