# 合作方 API（方向 B）接入文档

乐子Domain（feok.uk）按 Noxc 合作方协议 v2 实现的服务端接口：
合作方服务端以**专用服务账号 key** 调用本站，在本站根域名下注册子域名并改 NS 委派。

- **partnerId**：`lezidomains`（本站在 Zerexa / nic.fj.kg 侧的合作方 id）
- **接口地址**：`https://feok.uk/api/partner/v1`
- **鉴权**：`Authorization: Bearer nk_<64 位十六进制>`，key 由乐子Domain 管理员在后台「合作方 API」生成，通过安全渠道单独提供；库里只存哈希，撤销立即生效，最多同时 10 把有效 key。
- 所有接口 JSON；失败统一 `{ "success": false, "message": "...", "<标志>": true }`，无 `code` 字段。
- key 只能放合作方服务端环境变量，不得下发浏览器；本组接口不开浏览器跨域。

## 接口一览

| 方法 | 路径 | 用途 |
| :---- | :---- | :---- |
| GET | `/roots` | 可注册后缀清单与默认后缀 |
| GET | `/check?label=&root=` | 可用性、价格、配额预检 |
| POST | `/domains` | 注册子域名 |
| GET | `/domains` | 列出合作方名下域名（最多 200） |
| GET | `/nameservers?fqdn=` | 读取当前 NS 委派 |
| POST | `/nameservers` | 整体替换 NS 委派（2–10 台） |

## 本站口径（与协议的差异点）

- **无积分池**：`cost`/`pay` 为根域名年价（feok.uk 为 100 能量/年口径的数值），
  专用服务账号配额无限（quota=-1 哨兵）；`points` 回大数并带 `unlimited: true`，`enough` 恒为 true。
  实际收费与结算以双方约定为准，接口本身不扣款。
- **注册即开通**：`status` 恒为 `approved`（无待审核队列），有效期 1 年。
  注册走本站保留名/长度/格式规则：label 3–63 字符、小写字母数字连字符、
  不能以连字符开头结尾、多字符纯数字不允许；保留名（含 alpha/bravo/charlie/delta/epsilon 等 NS 名）不可注册。
- **不支持优惠码**：传 `discountCode` 返回 `400 discountInvalid`。
- **域名归属**：注册在专用服务账号名下并标记 `partner_id=lezidomains`；
  只有这类域名可经本组接口改 NS，其余返回 `403 notPartnerDomain`。
- **NS 委派**：整体替换语义，先写新委派、成功后才删本站 child zone；
  上游失败返回 `502 nsUpstreamFailed` 且旧委派原样保留。委派到合作方 DNS 后，
  解析由合作方管理，本站记录不再被递归解析。
- 未提供：域名删除、转移、续费、WHOIS 隐私、DNS 记录读写——需要时联系站长或后续约定。

## 错误标志

`needApiKey`（401 未带 key）、`partnerKeyMismatch`（403 key 无效/已撤销）、
`partnerDisabled`（403 总开关未开）、`rootApplyPaused`、`reserved`、
`discountInvalid`、`domainNotFound`、`notPartnerDomain`、`domainSuspended`、
`nsInvalid`（400，NS 参数非法且旧委派不变）、`nsUpstreamFailed`（502）。
同名重复注册返回 `409`，不会重复占用配额；超时后先 `GET /domains` 对账再重试。

## 本站接入外部域名服务

Zerexa 和 Noxc 由[域名插件](plugins.md)管理。本站的合作方 API 只开放自有后缀，避免把外部后缀转交给下游或绕过注册流程。暂停外部插件不影响合作方访问本站自有后缀。

### Zerexa 示例

本站面板同时上架合作方后缀 `fj.kg` / `awa.bz` / `ccp.tw`
（`root_domains.provider='zerexa'`，迁移 000040），定价与 feok.uk 一致
100 能量/年、1000 终身；对方渠道不限量。

- 可用性：搜索与下单前调对方公开 `GET /api/check-subdomain`。
- 注册：支付成功后调 `POST /api/lezidomains/register`
  （Bearer 密钥取自后台加密配置或 `ZEREXA_PARTNER_KEY`），
  `email` 为用户本站邮箱，`nameservers` 传本站四 NS——
  解析与 DNS 记录管理留在本站 PowerDNS（只建 child zone，委派在上游）。
  同邮箱重复提交幂等；上游失败则支付事务回滚、回调重试恢复。
- 改 NS：调对方 `POST /api/lezidomains/update` 后同步本地 zone。
- 配置：`ZEREXA_API_BASE`（默认 https://nic.fj.kg）、
  `ZEREXA_PARTNER_ID`（默认 lezidomains）、`ZEREXA_PARTNER_KEY`（未配且无后台密钥时暂停新注册）。
