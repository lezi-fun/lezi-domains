# 插件开发与接入指南

管理员在 **管理后台 → 插件中心**（`/admin/plugins`）下载示例、安装 JSON 清单、填写服务参数，并独立控制「站点接入」和「允许用户自行配置」。普通用户在 **工作区 → 我的插件**（`/plugins`）管理自己的连接。上传的清单只选择已编译的驱动，不能运行脚本、指定网络请求或携带密钥。

| 示例清单 | `driver` | 站点用途 | 用户能单独配置的内容 |
| --- | --- | --- | --- |
| [zerexa.json](../plugins/zerexa.json) | `zerexa-v1` | 域名注册、委派与释放 | 仅管理员 |
| [noxc.json](../plugins/noxc.json) | `noxc-v2` | 注册、积分与审核 | 仅管理员 |
| [oauth.json](../plugins/examples/oauth.json) | `oauth2-userinfo-v1` | OAuth 登录入口 | 仅管理员 |
| [noxc-login.json](../plugins/examples/noxc-login.json) | `oauth2-userinfo-v1` | Noxc 账号登录 | 仅管理员 |
| [powerdns.json](../plugins/examples/powerdns.json) | `powerdns-v1` | 按根域名选择权威服务器 | 仅管理员 |
| [cloudflare.json](../plugins/examples/cloudflare.json) | `cloudflare-v4` | 在 Cloudflare 父区管理 NS 委派 | API Token，读取本人域名的 NS |
| [dnspod.json](../plugins/examples/dnspod.json) | `dnspod-v3` | 在腾讯云 DNSPod 父区管理 NS 委派 | SecretId、SecretKey，读取本人域名的 NS |
| [nameservers.json](../plugins/examples/nameservers.json) | `nameservers-v1` | 共享可选的 NS 预设 | 私有 NS 预设，无需密钥 |

Zerexa 和 Noxc 随程序内置。其余六个示例需要手动安装，初始状态均为关闭。每个 ID 对应一个实例。要同时接入两套同协议的账号或多组预设，可以修改清单的 ID、名称和简介后分别安装。

如需让其他站点调用本站，请看[合作方 API](partner-api.md)。两类接入使用独立的开关和密钥。

独立可执行的 `.ldplugin` 包不使用下面的内置驱动清单；其操作范围与部署要求见[可执行插件的安装与权限](wasm-plugin-operations.md)，编写并打包 `dns.nameservers`、`plugin.task` 和[宿主能力](plugin-host-api.md)扩展见 [TinyGo SDK 示例](plugin-sdk.md)。Host API 2.3 支持[插件专属密钥与 Authorization](plugin-host-api.md#plugin-credentials)，与下文 JSON v1 驱动的凭据分开管理。

## 插件图标

清单可选填 `"icon": "fingerprint"`，不填时按驱动使用本地图标；已有 JSON 清单无需修改。插件中心、个人卡片和对应的 OAuth 登录按钮使用同一标识。可选值：`globe`、`network`、`server`、`cloud`、`shield`、`key`、`layers`、`orbit`、`puzzle`、`code`、`fingerprint`、`workflow`。该字段只选择内置符号，不能填写图片网址、SVG 或 HTML。图标不代表提供方身份认证。

## 开放个人接入

1. 管理员在插件中心下载 Cloudflare、DNSPod 或 NS 预设示例，点「上传插件」安装。若只供用户使用，关闭弹出的站点配置窗口，点卡片上的「允许用户自行配置」。站点开关可保持关闭，无需提供站点账号。
2. 用户进入「我的插件」，选择「配置插件」。云服务凭据只需要读取区域信息的权限。自定义预设每行填一个不同的 NS 主机名，共 2 至 8 个，系统会统一小写并去掉尾点。保存连接不会更改任何域名。
3. 使用云服务时，请先在服务商处接入完整域名（如 `demo.site.example`），确认套餐支持托管这个子域，并准备好 A、AAAA、MX 等解析记录。仅接入 `site.example` 不会自动匹配子域。
4. 点「应用到域名」并选择自己名下的活跃域名，或在「域名管理 → 自定义 NS → 使用插件设置 NS」选择个人连接或站点预设。确认预览的目标和 NS 后再提交。服务器会重新读取并比对 NS，结果变化时返回 409，重新选择后再确认。

**变更影响**　外部 NS 生效后，系统会移除本站托管的子区。原解析记录不会被自动复制到新服务商。删除个人连接、暂停个人权限或修改预设不会改变已提交的委派。如需恢复，在域名管理切回默认 NS 并检查解析记录。个人凭据从不用于站点父区写入。

## 接入 OAuth 登录

安装登录示例，在服务商登记配置窗口中显示的精确回调地址，如 `https://site.example/api/auth/plugins/team-login/callback`。部署时把 `FRONTEND_URL` 设为对外 HTTPS 地址，并确保网关转发 `/api/auth/plugins/` 下的请求。把下表中的参数填入站点配置，再开启「站点接入」。

| 配置字段 | 要求 |
| --- | --- |
| `client_id`、`client_secret` | 服务商分配的应用凭据，密钥仅写入后端 |
| `authorize_url`、`token_url`、`userinfo_url` | 完整公网 HTTPS URL，含路径，不带端口、查询、片段或登录信息 |
| `client_auth` | `basic`（默认）或 `post` |
| `scopes` | 空格分隔，默认 `openid profile email` |

登录页从公开配置读取入口。用户点击后访问 `GET /api/auth/plugins/{id}`。驱动使用授权码和 PKCE S256，请求与回调绑定同一个浏览器、插件 ID 和配置版本，初始校验 Cookie 有效期 10 分钟。回调通过 Bearer 令牌请求 UserInfo，必须返回用户 ID（`sub` 或 `id`，字符串或数字）和有效的 `email`，可选 `preferred_username`/`username`。除下述 `noxc-login` 外，`email_verified` 明确为 `false` 时拒绝登录；服务商未返回该字段时按管理员已信任该服务商处理。服务商已验证的邮箱首次登录时自动绑定同邮箱的已有账号，一个账号可以绑定多个 OAuth 身份。响应可以是标准格式，也可以是 `{success, data}` 信封包装。

Noxc 登录使用 `noxc-login` 示例清单。在 Noxc 登记回调地址 `https://feok.uk/api/auth/plugins/noxc-login/callback`（自建站点替换为自己的域名），站点配置填：`authorize_url` 为 `https://nic.299282.xyz/oauth/authorize`，`token_url` 为 `https://nic.299282.xyz/oauth/token`，`userinfo_url` 为 `https://nic.299282.xyz/oauth/userinfo`，`scopes` 为 `user:read`，`client_auth` 用 `basic`。Noxc 的 UserInfo 返回用户 ID 与邮箱即可登录；若 `email_verified` 为 `false`，首次登录会向该邮箱发送 6 位验证码（10 分钟有效、最多尝试 5 次、60 秒后可重发），验码成功后才绑定同邮箱账号或新建账号，之后同一 Noxc 账号直接登录、不再发码。

账号按插件 ID 和 `sub` 识别（`oauth_identities` 表，一个账号可绑定多个 OAuth）。新用户获得普通权限；同邮箱已有账号在邮箱所有权确认后自动绑定。只接入信任的身份提供方，暂停前为用户保留登录渠道。已有账号绑定时只能轮换密钥，不能更换端点、客户端或卸载。

## 配置权威服务器和云端父区

新增根域名时，注册服务、父区 NS 委派和权威 DNS 托管各自独立。默认沿用站点 PowerDNS。使用插件时保持「使用默认 NS」开启。根域名创建后不能在编辑表单切换插件，避免把已有域名误派到另一组服务器。

| 驱动 | 配置 API 字段 | 权限与办理方式 |
| --- | --- | --- |
| `powerdns-v1` | `base_url`、`server_id`（默认 `localhost`）、`api_key`、`nameservers` | 公网 HTTPS 源地址，API 需支持区域、记录和所用的 DNSSEC 操作。填写 2 至 8 个权威主机名，创建根域名时保存快照 |
| `cloudflare-v4` | `api_key` 填 API Token | 个人连接需要 Zone Read，站点连接另需对应区域的 DNS Read / Edit |
| `dnspod-v3` | `secret_id` 填 SecretId，`api_key` 填 SecretKey | 个人连接需要 `DescribeDomain`，站点另需 `DescribeRecordList`、`CreateRecord` 和 `DeleteRecord` |
| `nameservers-v1` | `nameservers` | JSON 字符串数组，例如 `["ns1.example.org","ns2.example.org"]` |

例如，先在 Cloudflare 接入 `site.example`，给站点配置只覆盖该区域的 Token。创建根域名时选本地注册、Cloudflare 父区和 Edge DNS 权威托管。分配 `demo.site.example` 时，系统先在 Edge DNS 创建子区，再在 Cloudflare 父区写入指向 Edge DNS 的 NS。切换到用户自己的 DNSPod 时，个人连接只读取分配的 NS，父区仍用站点的 Cloudflare 凭据更新。

- 云端父区只适用于本地注册的根域名。Zerexa 和 Noxc 已负责上游委派，可另外选择子区 PowerDNS。
- 云驱动只处理匹配子域、带 `lezi-domains:delegation` 标记的 NS。发现未标记的 NS 会停止，请人工核对。Cloudflare 使用批处理，DNSPod 先增加再删除，部分失败后核对实际记录并重试。
- 云端父区不代理任意 A、AAAA、TXT 或 DS 操作。使用默认 NS 时，普通记录由所选 PowerDNS 托管。使用外部 NS 时，到托管服务商维护解析和 DNSSEC，并检查父区旧 DS 是否需要移除。
- 保存配置只检查格式和密钥存储。启用前应使用测试域名完成创建、查询、更改、停用、恢复和删除验证。不要把真实凭据写入清单、测试或日志。

## 域名注册示例

1. 在插件页选择 Zerexa Domain 或 Noxc 卡片上的「下载示例」。仓库里的 [zerexa.json](../plugins/zerexa.json) 和 [noxc.json](../plugins/noxc.json) 就是两张卡片实际使用的文件。
2. 复制一份，把 `id` 改成新的小写标识，更新名称、简介和上游授权给你的后缀。不要在文件里放地址、密钥或脚本。原样上传内置示例会收到 ID 冲突提示。
3. 点击「上传插件」，选择 UTF-8 编码的 `.json` 文件并安装。新插件默认暂停，安装成功会自动打开配置。上传清单不会新增根域名、切换现有后缀或访问网络。
4. 在「配置插件」里输入服务商的 HTTPS 地址和 API 密钥。使用 Zerexa 协议时还要填合作方 ID。核对地址，Zerexa 注册请求会把域名所有者邮箱发给该服务商。保存只验证格式和密钥存储，不能证明上游已经授权。
5. 启用插件后点击「接入」，在新增根域名表单里选择后缀、定价和开放状态。也可从「根域名 → 添加根域名 → 注册服务」进入。建议先在测试环境完成查询、注册和改 NS，再对用户开放。

下面的 `studio.json` 可直接用于试装。`studio.example` 是示例占位域名，实际注册需要服务商提供可用的后缀和凭据。

```json
{
  "schema_version": 1,
  "id": "studio",
  "name": "Studio Domains",
  "version": "1.0.0",
  "driver": "zerexa-v1",
  "description": "为工作室项目提供域名注册和 NS 委派。",
  "suffixes": ["studio.example"]
}
```

## 清单格式

原生驱动每次上传一个 JSON 清单，大小上限 64 KiB（旧 API 为 16 KiB）。除注册插件专用的 `suffixes` 外，下列字段均必填。字段名区分大小写，重复字段、未知字段、嵌入凭据的附加字段和多余的 JSON 对象都会被拒绝。

| 字段 | 规则 |
| --- | --- |
| `schema_version` | 整数 `1` |
| `id` | 1 至 20 位，小写字母开头，其余可用小写字母、数字和短横线。`local` 保留给自有后缀，`zerexa` 和 `noxc` 为内置 ID。登录插件另保留 `github`、`google`、`nodeloc`、`partner`、`fossbilling`、`email` |
| `name` | 1 至 48 个字符，用于展示插件名称 |
| `version` | 三段数字，如 `1.0.0`。每段最多 5 位 |
| `driver` | 选用文首示例表中的协议标识 |
| `description` | 1 至 200 个字符的纯文本。名称与简介均不允许尖括号和控制字符 |
| `suffixes` | 注册插件必填，其他类型禁止传入。1 至 64 个不重复的小写域名，每个最多 100 个字符，不带通配符、前导点或尾点。国际化域名使用 ASCII 形式 |

`suffixes` 约束新建的绑定。已经接入的根域名继续按 `root_domains.provider` 路由，升级不会重写其 ID、价格、启用状态或历史订单。不能通过上传同名文件覆盖已有插件，也不能从编辑表单把现有后缀改派给另一家服务商。

## 注册协议与配置

| 协议 | 后台字段 | 运行行为 |
| --- | --- | --- |
| `zerexa-v1` | 接口地址、合作方 ID、API 密钥 | 公开查询 `GET /api/check-subdomain`。使用 Bearer 密钥向 `/api/{partner_id}/register`、`update` 和 `delete` 提交注册、修改委派和释放请求。用用户邮箱识别所有者 |
| `noxc-v2` | 接口地址、API 密钥 | 优先 `/api/partner/v1`，只有返回 `partnerKeyMismatch` 时回退到 `/api/open/v1`。检查可用性、积分和专售限制。注册后设置 NS，审核中等待支付回调重试，驳回需人工跟进退款 |

Noxc 开放接口支持主动释放名称；合作专用接口只支持重设委派。开放接口释放失败时不会自动改做第二种写操作。扫描处置不要求释放 Noxc 名称。重设失败或清理结果不确定时，保留本地域名与记录，不报告删除成功。参见[委派切换与异常核对](plugin-reconciliation.md)。

后台配置的地址应是公网 HTTPS 站点，例如 `https://api.example.org`，不包含登录信息、路径、端口、查询参数或片段。后台配置的连接在实际拨号时检查目标 IP，拒绝内网、回环及链路本地地址，不跟随 HTTP 重定向。合作方 ID 允许 1 至 64 位英文字母、数字、下划线和短横线。API 密钥为不含空格的可打印 ASCII 字符，最长 4096 位。

## 部署与密钥

1. 备份数据库。在仓库根目录的 `.env` 中设置 `PLUGIN_ENCRYPTION_KEY`。建议用 `openssl rand -hex 32` 生成随机值，单独备份，并给所有 API 实例设置相同的值。配置或更改服务器密钥后重新创建 API 容器。
2. 使用 Compose 时执行 `docker compose up -d --build app frontend`。`app` 依赖 `migrate`，会按顺序执行本版本的迁移：内置驱动与个人配置使用 [000042](../migrations/000042_plugin_providers.up.sql)，多 OAuth 绑定与邮箱验证码使用 [000043](../migrations/000043_oauth_identities_email_challenges.up.sql)，沙箱包与独立配置使用 [000044](../migrations/000044_wasm_plugins.up.sql)，2.1 宿主授予、个人同意与隔离存储使用 [000047](../migrations/000047_wasm_host.up.sql)，插件上传与图标使用 [000048](../migrations/000048_plugin_upload_icons.up.sql)。原有根域名的新绑定字段默认为空，继续使用原来的服务器。自行部署时先应用迁移，再更新 API 和前端。
3. 检查插件卡片显示的配置来源。内置 Zerexa 读取 `ZEREXA_API_BASE`、`ZEREXA_PARTNER_ID`、`ZEREXA_PARTNER_KEY`。内置 Noxc 读取 `NOXC_API_BASE`、`NOXC_PARTNER_KEY`。已使用这些变量的站点可继续使用，无需重新输入密钥。上传的插件不会继承内置凭据。

后台配置优先于环境变量。`domain_plugins` 存储清单、状态、地址、合作方 ID 和经 AES-GCM 加密的密钥。后台列表与下载清单都不返回 API 密钥。服务器加密密钥不足 32 个字符时无法保存新凭据。密钥解密失败时对应插件停止接受新注册，界面提示恢复原加密密钥或重新录入凭据。

个人凭据独立存放在 `user_plugin_configs`，按用户和插件 ID 隔离。个人列表不会返回站点配置，站点列表也不返回个人配置。空密钥只在现有连接参数未改变时保留原值。请勿直接覆盖服务器加密密钥，否则原有站点和个人凭据都将无法解密。内置插件支持「恢复环境变量配置」。有后缀关联时请先确认服务器已有可用凭据，防止影响存量域名。

## 暂停、卸载和回退

- 暂停注册插件会隐藏公开后缀并阻止搜索、新下单、发起新支付和直接分配。已付款回调、已有域名的改 NS、暂停解析、恢复和删除仍会使用原插件。请保留相应凭据。
- 暂停权威服务器或父区插件只阻止新增根域名绑定，存量服务仍需凭据。暂停个人接入后，用户可以删除自己的配置，但不能新增、编辑或应用。
- 关闭站点和个人接入，且没有关联根域名或登录账号后，可以卸载上传的插件。卸载会一并删除所有用户在该插件下保存的配置和密钥。内置插件只能暂停。不要为卸载插件而删除仍在使用的后缀。
- 回退旧二进制前，先确认所有外部后缀都能被旧版本识别。迁移回退遇到自定义插件、后台密钥或已暂停的内置开关会停止，避免静默丢失配置。

## 管理 API

以下接口要求管理员 Bearer 登录令牌。请通过 HTTPS 提交配置，避免记录请求体。

| 方法与路径 | 请求和响应 |
| --- | --- |
| `GET /api/admin/plugins` | 返回 `plugins`、`examples`、`callback_base` 和 `can_encrypt`。每项含 `kind`、`user_enabled`、 `manifest`、`builtin`、`configured`、`enabled`、`source`、`roots`、`base_url` 及适用的 `partner_id` |
| `POST /api/admin/plugins` | `multipart/form-data`，文件字段 `file`。成功返回 201 和 `id`。重复 ID 返回 409 |
| `PUT /api/admin/plugins/{id}/config` | 按前述驱动传入配置。注册插件用 `base_url`、`api_key`，Zerexa 另传 `partner_id` |
| `DELETE /api/admin/plugins/{id}/config` | 内置插件恢复服务器配置 |
| `PUT /api/admin/plugins/{id}/enabled` | JSON 请求体 `{"enabled":true}` 或 `{"enabled":false}` |
| `PUT /api/admin/plugins/{id}/users` | 仅云端父区和 NS 预设支持。传入 `{"enabled":true}` 开放个人使用，传入 `false` 关闭 |
| `DELETE /api/admin/plugins/{id}` | 卸载未使用的自定义插件 |

修改成功返回 204。新建根域名沿用 `POST /api/admin/root-domains`。例如下列请求把云端父区和权威服务组合到同一个根域名上。若注册服务为外部插件，将 `provider` 设为注册插件 ID，`domain` 设为该清单声明的后缀，并省略 `parent_plugin_id`。

```json
{
  "domain": "site.example",
  "provider": "local",
  "dns_plugin_id": "edge-dns",
  "parent_plugin_id": "cloudflare",
  "use_default_nameservers": true,
  "is_active": true,
  "is_free": true
}
```

## 个人 API

以下接口使用当前用户的 Bearer 登录令牌。服务端从会话确定用户 ID。

| 方法与路径 | 请求和响应 |
| --- | --- |
| `GET /api/user/plugins` | 可用插件、自己保存的非密钥参数、配置状态和 `can_encrypt` |
| `PUT /api/user/plugins/{id}/config` | 按上表提交云服务凭据或 NS 预设，成功返回 204 |
| `DELETE /api/user/plugins/{id}/config` | 仅删除当前用户的该项配置，成功返回 204 |
| `GET /api/user/plugins/{id}/domains/{domainID}/nameservers` | 返回本人活跃域名的 `domain` 和 `nameservers`，不修改委派 |
| `PUT /api/domains/{domainID}/nameservers` | 确认后传入 `user_plugin_id` 与完整的 `nameservers` 数组。使用站点预设时改传 `plugin_id`。恢复默认时仅传 `{"use_default_nameservers":true}` |

`GET /api/public/site-config` 的 `login_plugins` 只包含登录插件的 ID、名称及可选的内置图标标识（`icon`），`nameserver_plugins` 包含站点预设的 ID、名称和 NS。个人连接不会出现在公开接口里。

## 如何支持新的 API 协议

上传的 JSON 选择内置驱动。兼容现有协议的服务商无需重新编译。全新协议需要在代码中添加驱动，再构建部署。

1. 在 [pkg](../pkg) 实现服务商客户端，明确超时、错误映射、注册幂等和域名释放语义。参考 [Zerexa 客户端](../pkg/zerexa/client.go) 和 [Noxc 客户端](../pkg/noxc/client.go)。
2. 新登录协议参考 [services.go](../plugins/services.go)，云服务参考 [delegation.go](../plugins/delegation.go)。个人接入还需在 [personal.go](../plugins/personal.go) 明确允许的类型、权限和个人凭据用途。注册协议在 [drivers.go](../plugins/drivers.go) 实现 `driver` 的 `check`、`register`、`updateNS`、`remove`，接入 `Plugin.driver` 的分派和网络限制。异步审核需保留可重试与拒绝的区别。
3. 在 [manifest.go](../plugins/manifest.go) 声明协议名，更新 [options.go](../plugins/options.go) 的配置校验和[配置表单](../web/features/views/PluginFields.jsx)。新增敏感字段时同步调整加密存储和脱敏测试。新增内置插件还要嵌入示例清单并通过新迁移添加默认行。
4. 参考[服务商测试](../plugins/providers_test.go)和[账号隔离测试](../internal/handler/plugin_providers_test.go)，使用本地模拟上游覆盖冲突、缺失凭据、暂停、支付重试、改 NS 和删除。提交前运行 `make check` 和 `make web-build`。本地启动生产构建后，可在已安装 Playwright 的环境运行 `node web/scripts/smoke-plugins.cjs` 验证桌面和手机流程，测试会拦截所有 API 请求。

### 登录与 NS 插件图标

管理员可在插件卡片「设置图标」中选择内置图标或上传 PNG（最多 64 KiB、宽高均不超过 256）。PNG 由后端重新解码并等比缩至最长边 64 像素，只保存像素，不保留原文件或元数据，不加载远程 URL、SVG 或 HTML。图标是面向用户的公开品牌素材，不要上传私密图片。选择「默认」恢复清单图标或驱动默认图标。设置适用于原生 OAuth、DNS/委派/NS 预设和声明 `dns.nameservers` 的 WASM：登录按钮、站点或个人 NS 选择器、管理及个人卡片显示对应图标。管理员对 WASM 图标的修改绑定当前 digest；图标不修改包、配置密文、OAuth 身份、启停或授权。

- [Host-owned registrar and OAuth backend adapter packages (API 3.0)](backend-adapters.md): installation, exact HTTP contract, checkout fields, credential custody and readback.


### DNSSEC 能力声明

对于 schema v1 的 `powerdns-v1` 权威托管插件，确认其服务器和数据库后端实际支持 DNSSEC 签名及 DS RRset 操作后，可在插件清单中明确声明 `"dnssec": true`。省略或写 `false` 均表示没有声明支持；旧清单默认不提供新建 DNSSEC 签名的入口。内置本地权威服务无插件清单，沿用原有能力。

此声明不能为其他驱动新增实现。当前注册商（Zerexa、Noxc、WASM/FreeDNS）及远端父区委派（Cloudflare、DNSPod）适配器没有宿主可用的 DS 写入/撤销接口，因此即使子区 PowerDNS 能签名，也不会提供新开启 DNSSEC 的按钮/API。WASM 不因自定义属性获得 DNSSEC 权限。管理员在受支持的本地根区仍需到注册商发布根域 DS，父区尚未签名时不会宣称信任链完整。

已有签名即使失去新开启资格仍能查看；停用时必须先移除父区 DS（远端父区须到原服务商移除并等待 TTL），已有本地签名的 DS 修复机制继续维护，不会因新能力规则删除已有记录。域名状态接口分别返回 `supported`（宿主实现与绑定能力）、`can_enable`（当前域名状态、父区可读性允许新开启）和 `enabled`（实际子区签名状态）。缺省能力视为未声明，而不是自动开启。
