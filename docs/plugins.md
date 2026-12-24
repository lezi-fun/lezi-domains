# 域名插件开发指南

乐子Domain 用插件对接外部域名注册服务。管理员可以在 **管理后台 → 域名插件**（`/admin/plugins`）安装、配置和暂停插件。每个插件有独立的 ID、接口地址、密钥和后缀范围。上游处理注册和 NS 委派，本站在 PowerDNS 托管使用默认 NS 的子区。

如需让其他站点调用本站，请看[合作方 API](partner-api.md)。两类接入使用独立的开关和密钥。

## 先跑通一个示例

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

每次只上传一个文件，大小上限 16 KiB。下列字段全部必填。字段名区分大小写，重复字段、未知字段、嵌入凭据的附加字段和多余的 JSON 对象都会被拒绝。

| 字段 | 规则 |
| --- | --- |
| `schema_version` | 整数 `1` |
| `id` | 1 至 20 位，小写字母开头，其余可用小写字母、数字和短横线。`local` 保留给自有后缀，`zerexa` 和 `noxc` 为内置 ID |
| `name` | 1 至 48 个字符，展示在插件页和首页后缀选择器 |
| `version` | 三段数字，如 `1.0.0`。每段最多 5 位 |
| `driver` | `zerexa-v1` 或 `noxc-v2` |
| `description` | 1 至 200 个字符的纯文本。名称与简介均不允许尖括号和控制字符 |
| `suffixes` | 1 至 64 个不重复的小写域名，每个最多 100 个字符，不带通配符、前导点或尾点。国际化域名使用 ASCII 形式 |

`suffixes` 约束新建的绑定。已经接入的根域名继续按 `root_domains.provider` 路由，升级不会重写其 ID、价格、启用状态或历史订单。不能通过上传同名文件覆盖已有插件，也不能从编辑表单把现有后缀改派给另一家服务商。

## 协议和配置

| 协议 | 后台字段 | 运行行为 |
| --- | --- | --- |
| `zerexa-v1` | 接口地址、合作方 ID、API 密钥 | 公开查询 `GET /api/check-subdomain`。使用 Bearer 密钥向 `/api/{partner_id}/register`、`update` 和 `delete` 提交注册、修改委派和释放请求。用用户邮箱识别所有者 |
| `noxc-v2` | 接口地址、API 密钥 | 优先 `/api/partner/v1`，只有返回 `partnerKeyMismatch` 时回退到 `/api/open/v1`。检查可用性、积分和专售限制。注册后设置 NS，审核中等待支付回调重试，驳回需人工跟进退款 |

Noxc 使用开放接口密钥时，用户主动删除可尝试释放名称。合作专用接口没有删除操作。无法释放时会尝试重设委派并清理本地子区。自动扫描沿用暂停解析的策略，不能据此认定名称已释放。

后台配置的地址应是公网 HTTPS 站点，例如 `https://api.example.org`，不包含登录信息、路径、端口、查询参数或片段。后台配置的连接在实际拨号时检查目标 IP，拒绝内网、回环及链路本地地址，不跟随 HTTP 重定向。合作方 ID 允许 1 至 64 位英文字母、数字、下划线和短横线。API 密钥为不含空格的可打印 ASCII 字符，最长 4096 位。

## 部署与密钥

1. 备份数据库。在仓库根目录的 `.env` 中设置 `PLUGIN_ENCRYPTION_KEY`。建议用 `openssl rand -hex 32` 生成随机值，单独备份，并给所有 API 实例设置相同的值。配置或更改服务器密钥后重新创建 API 容器。
2. 使用 Compose 时执行 `docker compose up -d --build app frontend`。`app` 依赖 `migrate`，会先执行 [000041](../migrations/000041_domain_plugins.up.sql)。自行部署时先应用迁移，再更新 API 和前端。
3. 检查插件卡片显示的配置来源。内置 Zerexa 读取 `ZEREXA_API_BASE`、`ZEREXA_PARTNER_ID`、`ZEREXA_PARTNER_KEY`。内置 Noxc 读取 `NOXC_API_BASE`、`NOXC_PARTNER_KEY`。已使用这些变量的站点可继续使用，无需重新输入密钥。上传的插件不会继承内置凭据。

后台配置优先于环境变量。`domain_plugins` 存储清单、状态、地址、合作方 ID 和经 AES-GCM 加密的密钥。后台列表与下载清单都不返回 API 密钥。服务器加密密钥不足 32 个字符时无法保存新凭据。密钥解密失败时对应插件停止接受新注册，界面提示恢复原加密密钥或重新录入凭据。

同地址、同合作方 ID 保存时，空密钥代表保留原值。变更任一项时必须重填密钥。内置插件支持「恢复环境变量配置」。有后缀关联时请先确认服务器已有可用凭据，防止影响存量域名。

## 暂停、卸载和回退

- 暂停会隐藏公开后缀并阻止搜索、新下单、发起新支付和直接分配。已付款回调、已有域名的改 NS、暂停解析、恢复和删除仍会使用原插件。请保留相应凭据。
- 未启用且没有关联根域名的上传插件可以卸载。卸载会一并删除配置。内置插件只能暂停。不要为卸载插件而删除仍在使用的后缀。
- 回退旧二进制前，先确认所有外部后缀都能被旧版本识别。迁移回退遇到自定义插件、后台密钥或已暂停的内置开关会停止，避免静默丢失配置。

## 管理 API

以下接口要求管理员 Bearer 登录令牌。请通过 HTTPS 提交配置，避免记录请求体。

| 方法与路径 | 请求和响应 |
| --- | --- |
| `GET /api/admin/plugins` | 返回 `plugins` 和 `can_encrypt`。每项含 `manifest`、`builtin`、`configured`、`enabled`、`source`、`roots`、`base_url` 及适用的 `partner_id` |
| `POST /api/admin/plugins` | `multipart/form-data`，文件字段 `file`。成功返回 201 和 `id`。重复 ID 返回 409 |
| `PUT /api/admin/plugins/{id}/config` | JSON 字段 `base_url`、`api_key`，Zerexa 另传 `partner_id` |
| `DELETE /api/admin/plugins/{id}/config` | 内置插件恢复服务器配置 |
| `PUT /api/admin/plugins/{id}/enabled` | JSON 请求体 `{"enabled":true}` 或 `{"enabled":false}` |
| `DELETE /api/admin/plugins/{id}` | 卸载未使用的自定义插件 |

修改成功返回 204。新建根域名沿用 `POST /api/admin/root-domains`，传入 `provider` 为插件 ID、`domain` 为声明的后缀、`use_default_nameservers` 为 `true`。插件只管理上游委派，不在本地创建或修复上游父区。

## 如何支持新的 API 协议

上传的 JSON 选择内置驱动。兼容现有协议的服务商无需重新编译。全新协议需要在代码中添加驱动，再构建部署。

1. 在 [pkg](../pkg) 实现服务商客户端，明确超时、错误映射、注册幂等和域名释放语义。参考 [Zerexa 客户端](../pkg/zerexa/client.go) 和 [Noxc 客户端](../pkg/noxc/client.go)。
2. 在 [drivers.go](../plugins/drivers.go) 实现 `driver` 的 `check`、`register`、`updateNS`、`remove`，接入 `Plugin.driver` 的分派和网络限制。异步审核需保留可重试与拒绝的区别。
3. 在 [manifest.go](../plugins/manifest.go) 声明协议名，更新 [registry.go](../plugins/registry.go) 的配置校验和[配置表单](../web/features/views/AdminPlugins.jsx)。新增敏感字段时同步调整加密存储和脱敏测试。新增内置插件还要嵌入示例清单并通过新迁移添加默认行。
4. 参考[驱动测试](../plugins/drivers_test.go)和[管理 API 测试](../internal/handler/plugins_test.go)，使用本地模拟上游覆盖冲突、缺失凭据、暂停、支付重试、改 NS 和删除。提交前运行 `make check` 和 `make web-build`。
