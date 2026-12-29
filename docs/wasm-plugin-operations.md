# 可执行插件：从试装到启用

JSON v1 继续选择受信任的内置 Go 驱动。可执行插件使用单独的 V2 目录、数据库表和 HTTP 路由，不能替代内置 OAuth、付款、注册或 DNS 服务协议。首个扩展点 `dns.nameservers` 根据非敏感配置计算 NS。2.1 Host API 增加由用户手动启动的 `plugin.task` 及三个受限宿主能力；默认无授权。既有 2.0 纯计算包继续工作，不需要新增授权。2.3 开始支持[插件专属密钥和 Authorization](plugin-host-api.md#plugin-credentials)。没有 WASI、通用网络、文件、平台密钥或任意数据库/支付宿主接口。

## 一次安全试用

1. 备份数据库并保留服务器现有的 `PLUGIN_ENCRYPTION_KEY`，运行全部迁移至 **000048**（含 000044），配套发布后端和前端。没有有效加密密钥（至少 32 字符）不能设置配置。不要用丢弃旧密钥的办法换密钥。
2. 从可信开发者取得 `.ldplugin`，通过独立渠道核对预期 SHA-256。后台上传的包以**停用**状态安装；不执行入口函数、不开放用户权限、不写 DNS。此版本不提供签名验证或远程市场，不把摘要当作作者身份认证。
3. 配置界面由包内受限 JSON Schema 生成。配置为整份、只写替换并加密保存。普通字段仅填写非敏感值。令牌只填在标记为密钥的输入框。保存会清除留空的可选密钥，保留的值需要重新填写。旧版受信驱动的凭据配置不受影响。
4. 2.1 至 2.3 的手动任务或含宿主权限的包，先核对实际包摘要、声明的网络域名和其他权限，再在插件中心分别明确批准站点和个人作用域。管理员可在启用前用测试域名运行站点配置，检查它输出的 NS；这不验证服务商托管状态、可达性或 DNSSEC，也不会写入 DNS。站点启用允许管理员使用站点 resolver 接口。开放个人配置是另一个独立开关，且包必须有个人 schema。
5. 普通用户只可运行本人配置，不能调用站点配置。需要宿主授权的包须本人明确同意当前摘要与权限。保存配置不改 DNS。针对**本人活跃域名**预览后，仔细核对显示的目标域名与完整 NS。只有显式确认才走现有域名委派流程；服务器锁定域名、复核所有权与状态、重新执行当前包及该用户的配置并核对 NS。如有变化返回 409，重新预览。
6. 首次真实切换请选可丢弃的测试子域，先核对目标权威服务器上的 A/AAAA、MX、TXT 及父区 DS。**切换到外部 NS 会移除本地子区，不复制记录**。取消个人配置、停用插件或卸载都不会撤销已经发布的 DNS。切回默认 NS 不等于从备份恢复。

## 导入时的权限审核

上传含联网、私有存储、密钥读取、认证头或选定域名读取权限的 `.ldplugin` / `.wasm` 时，服务端验证完整包并返回 HTTP 428（`plugin_import_review`），此时**没有安装或授权写入**。弹窗显示请求的读取目标、写入 URL 和方法、插件可见的配置字段、存储与域名数据范围、可用作用域和包摘要。核对 `admin_secrets` 和 `user_secrets` 中的字段名。只给可信包和可信目标授权，持有明文的代码可以加工并外发凭据。

取消便结束。本次明确同意后才会重新提交相同文件，以 `import_action=confirm-review` 和 `review_digest=<已核对的 SHA-256>` 确认。裸模块的摘要覆盖规范打包后的模块、清单和结构。任一字节不同返回 409；不会授予站点/个人运行权限或启用插件。API 客户端首次请求可用 `import_action=check-or-install`；纯计算包仍直接返回 201，需权限的 2.1 至 2.3 包不能绕过审核。先发布后端再配套前端：旧客户端不支持 428 时不能导入需审核的包，已安装包与授权不变。无需新增数据库迁移。

## HTTP 入口

所有路径均在站点 `/api` 下。运维脚本须使用现有管理员/用户认证；不要复用浏览器会话、管理员凭据或平台密钥。建议为每个插件单独签发权限最小的服务令牌。

| 操作 | 请求 | 说明 |
| --- | --- | --- |
| 列出 / 安装 | `GET /admin/wasm-plugins`；`POST /admin/wasm-plugins` | 完整包上限 32 MiB，裸 WASM 上限 16 MiB。[直接上传](plugin-sdk.md#从管理界面直接上传-wasm) 需明确的清单与结构。无额外权限或已确认的包返回 201、ID 和 SHA-256；需要审核时先返回 428。 |
| 保存站点配置 | `PUT /admin/wasm-plugins/:id/config` | `{"config":{...}}`，含密钥字段的配置还必须带同级 `digest`。整份替换，不会向页面读回明文。 |
| 单独设置开关 | `PUT /admin/wasm-plugins/:id/state` | 提交 `enabled`、`user_enabled` 其中一个或两者。前者需要可用的站点配置；后者需要包内个人 schema。 |
| 站点试算 / 已启用的站点计算 | `POST /admin/wasm-plugins/:id/test` 或 `.../:id/resolve` | `{"domain":"demo.example.net"}`。都仅限管理员，均无 DNS 写入。 |
| 列出 / 保存个人配置 | `GET /user/wasm-plugins`；`PUT /user/wasm-plugins/:id/config` | 密钥字段保存时也要求 `digest`。仅返回允许个人使用或本人已有配置/同意/存储的插件，不返回站点 schema、站点配置或他人设置；附带当前摘要的适用授权状态。 |
| 预览 | `GET /user/wasm-plugins/:id/domains/:domainID/nameservers` | 返回 `{domain,nameservers}`。输出不能包含任意附加字段。仅经授权的 2.1 至 2.3 包可在计算中发起受限读调用。 |
| 确认 | `PUT /domains/:domainID/nameservers` | 使用 `{"wasm_user_plugin_id":"zone-policy","nameservers":[...]}`；不能与 v1 选择器、站点选择器或默认 NS 同时使用。 |
| 清理 | `DELETE /user/wasm-plugins/:id/config`；`DELETE /admin/wasm-plugins/:id` | 个人清理同时删除本人该插件存储和同意；后者要求两个开关均关且无任何个人配置，并清除剩余宿主权限及站点存储。绝不自动删除个人配置以便卸载。 |

同 ID 再上传返回 409，不覆盖既有代码、授权或设置。可用独立 ID 并排试用新版，逐个试算和授权后停用旧版。没有后台自动更新、任意二进制回滚或记录迁移。迁移 000047 down 在宿主授予、个人同意或存储仍存在时拒绝执行；000044 down 在任一包或个人配置仍存在时拒绝执行。

## 验证范围

`go test ./internal/handler -run TestWasmPluginLifecycleAndOwnedDNS -v` 使用可重复构建的真实 `zone-policy.ldplugin`、两个测试用户，以及本机模拟的 PowerDNS 服务。它验证上传与权限、站点/个人配置隔离、真实模块输出、旧预览和失效权限被拒、确认后写入并读回；不访问真实账户和外部 DNS。另可运行 `go test ./plugins/wasmplugin ./internal/wasmstore` 核对包、沙箱及输出契约。

## Host API 2.1 至 2.3 的授权与运行

可直接从仓库下载 [Workspace Check 示例](../plugins/wasmplugin/examples/workspace-check/dist/workspace-check.ldplugin)，核对 Git 修订和独立摘要。安装后保存空配置对象；先授予管理员权限并启用站点，运行两次，第一次写入私有标记，第二次读到它。若开放个人范围，须分别批准个人权限并由每位用户明确同意；管理员的标记不会出现在个人配置中。有已注册或已验证外部域名的账号可以选择其域名试运行。未验证、停用或他人域名不可读。

| 操作 | 请求与范围 |
| --- | --- |
| 宿主权限批准 / 撤销 | `PUT /admin/wasm-plugins/:id/host-grants`，`{"digest":"当前SHA256","scope":"admin","approved":true}`。也可选择 `user`；每个作用域独立整体批准准确声明的权限。false 撤回。 |
| 个人同意 / 撤销 | `PUT /user/wasm-plugins/:id/host-consent`，`{"digest":"当前SHA256","consented":true}`。必须先启用个人使用、批准个人作用域。 |
| 手动任务 | `POST /admin/wasm-plugins/:id/run` 或 `POST /user/wasm-plugins/:id/run`，`{"digest":"当前SHA256"}`，可附 `domain_kind`（registered/external）和 `domain_id`（两项均指定）。成功只返回 `{message}` 纯文本。 |

| 已开放 | 边界 |
| --- | --- |
| `http.get` | 整份明确批准的精确 HTTPS 主机名（最多 8 个），只读 GET，默认不含认证信息，无任意请求头、请求体、代理或跳转；DNS 解析后检查所有地址并固定到公网地址，正常 TLS 校验，不允许内网、特殊地址、本机接口地址。2 秒单次预算，最大原始 JSON 12 KiB；4xx/5xx 仅状态、body=null，不回传错误体。决定授权时只选择可信只读 API；插件可把其输入或自身配置放入 URL，远端 GET 仍可能产生日志或其他副作用；不要给不可信包任何联网权限。部署需能读取本机接口地址，否则出站拒绝；出口防火墙还应禁止组织自定义的公开管理网段。 |
| `http.post` / `http.put` / `http.patch` / `http.delete`（2.2 起） | 各自匹配完整 HTTPS URL，显式手动运行一次最多一个外部写请求，其他入口禁止。与本地存储不同，外部结果无法回滚，不自动重试。 |
| `secrets.get`（2.3） | 获取本插件当前作用域内 `writeOnly` 字段的明文。用户不能读取站点或其他用户的密钥。 |
| `authorization`（2.3） | 允许向已批准的目标发送 `Authorization` 头，包括由宿主代填密钥。获准目标可收到凭据。 |
| `storage.get` / `storage.set` | 每个实际登录者、插件摘要及 admin/user 作用域独立加密保存最多 32 个键，每值最多 2048 字节 UTF-8。预览与 DNS 再确认只读。仅显式任务可暂存写入，任务、输出验证或事务失败则全部不提交。 |
| `domain.read` | 只能读取本次选择并验证所有权的有效域名名称、种类、状态。管理员的任意测试域名不是所有权证明，管理员不能借此读取别人的域名。无任意查询、区文件、注册凭证、DNS 记录写入。 |

授予按不可变包 SHA-256 和作用域；安装、配置、启用均不会自动批准。普通用户可撤回同意，管理员撤销个人作用域时清除所有个人同意，重新批准必须重新征得个人同意。撤销在当前受限事务完成后生效；保留既有隔离存储以便重新授权；删除个人配置才清除个人存储和同意。卸载/重装即使字节相同也不会继承原有权限与存储。已经发布的 DNS 不因此回滚。

单次宿主执行最多 8 次调用、2.5 秒执行窗口，全局执行槽仅 4 个；每进程每账号、插件和作用域最多 16 次宿主执行/分钟。多实例部署还应配网关限流。DNS 预览和确认重新计算，在域名锁及包锁保护下核对当前授权、当前配置及完整 NS 后才走既有委派；该 DNS 路径的宿主网络只允许 GET，并非 DNS 变更结果或外部 API 可用性的证明。

**尚未开放**：平台或其他插件的密钥访问、OAuth/支付/注册/记录写入宿主 API、事件订阅、自动任务、任意文件/SQL、任意网络端口、WASI、Shell、市场签名与自动更新。使用现有可信 Go 驱动和独立业务接口，不把运行时安全沙箱当作第三方插件作者信用背书。

开发者调用协议见 [Host API SDK](plugin-host-api.md)。运行 `go test ./internal/handler -run TestHostedWasm` 验证真实宿主执行、作用域授权、本人域名读取、DNS 再确认及失败后不提交存储；`go test ./internal/wasmhost ./internal/wasmstore ./plugins/wasmplugin` 验证隔离、额度与本机模拟 HTTPS/DNS 安全边界。这些测试不联系真实域名或生产提供商。
