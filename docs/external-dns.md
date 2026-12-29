# 接入自有外部域名（免费 DNS 托管）

**不是转入注册商。** 用户继续在原注册商保有/续费域名，本站只提供权威 DNS。不会创建购买订单、收费、占用注册配额、改注册商 NS 或自动删除旧 DNS 记录。

## 管理员上线前

1. 先部署迁移 `000045_external_domains` 和兼容的 API，再发布前端。默认关闭。确认本站 PowerDNS API 使用正确的主服务器、后端支持 zone `account` 元数据、默认权威 NS 至少有两个且均对外服务。设置了主从 TSIG 时，也要验证实际从服务器收到了区域。
2. 在 **管理员后台 → 系统设置 → 开放免费外部域名托管** 打开。在这之前成员首页不展示新接入。关闭只停止申请、扫描和确认：已就绪区域不会被删除，拥有者可从首页“管理外部域名”继续修改记录。
3. 本站不申请证书、不变更注册商账户、NS 或 DNSSEC DS。首次上线使用自己的测试域名验证公网解析、二级 NS 分发与恢复流程。仅通过 API 读取区域不代表全球委派已完成。

## 成员接入

1. 工作台点 **接入外部域名**，输入拥有 DNS 控制权的公开注册域名或子域名，例如 `test.your-domain.com`；支持国际化输入，会转为标准 Punycode。验证、发现、导入和 API 密钥仅作用于这个完整名称对应的区域，不能取得父区或兄弟区的控制权。公共后缀、PSL 私有后缀及其租户、特殊用途名称，以及与平台/已托管区重叠的名称不可申请。为了限制权威区查询，最多支持可注册域名以下 12 层。
2. 在原 DNS 服务商发布系统给出的 `_lezi-verify.完整域名` TXT，保留直至导入成功。请区分服务商控制台“相对名称”和“全称”。挑战限时 30 分钟且绑定本人/本域；另一账户申请本身不会锁定域名。
3. 点 **验证并扫描 DNS**。在 TXT 匹配前不会创建区域或扫描其他记录。检查预览、选择需要的记录集、勾选确认，再点 **确认导入**。预览有效 10 分钟，确认时重新检查同一 TXT；没有自动后台切换。
4. 在新版区域内补齐并核对记录。分别用权威 NS 验证网站和邮件等重要业务；有旧 DS 时，先按原注册商和目标 DNS 提供方的 DNSSEC 迁移流程处理信任链，否则验证解析器可能返回 SERVFAIL。最后按页面列出的**本区实际权威 NS** 手动委派：注册域名在注册商修改；子域名只在负责父区的 DNS 服务商添加该子域的 NS 记录，不要改整个注册域名的 NS。若子域当前使用 CNAME、现有记录或 DS，请先保存旧配置并协调替代记录及信任链。保留源 DNS 配置，便于恢复；不要仅因预览成功就删除或更换原 DNS。

### 扫描不等于导出整区

使用固定 [Cloudflare DNS-over-HTTPS](https://developers.cloudflare.com/1.1.1.1/encryption/dns-over-https/make-api-requests/dns-wireformat/) 解析公开 DNS；不访问用户输入的 URL，不接受自定义解析器，也不发起区域传送。会查询根域的 A/AAAA/MX/TXT/CAA 和 DS 状态，常见名称 `www`、`mail`、`smtp`、`imap`、`autodiscover` 和 `_dmarc` 的相关类型，并用一次性名称检测通配符。注册域名 27 次发现查询；子域名多查询一次其原有 CNAME（共 28 次）以提示不兼容的区顶别名，不沿别名迁移。所有查询都以申请名称为边界，最多并行 5 个，单次操作有总时限。通配符可能合成的记录、解析冲突、不支持的格式或出错的回答不会假装成确定的数据。TTL 是递归缓存观察到的值，并不一定是原配置值。

**不能枚举所有 DNS 记录**：任意自定义子域、DKIM 选择器、验证 TXT、SRV、通配符和代理/CDN 隐藏源站等可能缺失。请备份/导出原提供方的完整清单，同权威区逐项对照。可在新版逐条添加 A、AAAA、CNAME、MX、TXT、CAA、SRV；不提供通用 BIND zone-file 导入、服务商凭证导入或 DNSSEC 金钥导入。不支持的业务类型请勿切换。不同代理、WAF、URL 转发、邮件转发等专属功能不是 DNS 记录，无法靠扫描搬迁。

### 日常管理

导入后会直接进入 **域名管理** 的所选区域。工作台的最近域名与域名管理的同一个列表包含本站注册和自有托管域名，可以按域名搜索。托管区有单独的“外部托管／待确认”状态；就绪只表示本站区域准备好，不代表公网已委派。托管不占注册域名配额。域名管理原有的 `?d=123` 继续指向注册域名，`?d=hosted-123` 指向自有托管区，即使数字相同也不会混用操作。

在详情里直接筛选、新建、修改和删除 DNS 记录，普通 TXT 文本会自动加引号。已有区域不需要重复验证。委派说明和本区实际 NS 可以按需展开；待确认区域只能继续原来的验证和导入，不会当作可用区域开放编辑。每个请求仍须经过现有的成员归属、权威标记和记录版本校验。

### 记录操作与恢复

- 按名称和类型维护整组 RRset，可分别创建、更新及二次确认删除。除常见类型外的记录、停用条目、SOA/NS、DNSSEC 元数据和验证标签不提供覆盖。TXT 每行一个值并保留引号；同一 TXT 内的多个分段不被拆成多条。
- 可以明确选择 **0 条** 记录并创建空的托管区，无需临时添加无关的 A/TXT。PowerDNS 自动生成的 SOA 和权威 NS 是必需且受保护的元数据，不计入可编辑记录数；成功前必须回读精确所有权标记、所选记录以及该区的 SOA/NS。
- PowerDNS 5.1.8 的 [gmysql](https://github.com/PowerDNS/pdns/blob/auth-5.1.8/modules/gmysqlbackend/schema.mysql.sql) 和 [gpgsql](https://github.com/PowerDNS/pdns/blob/auth-5.1.8/modules/gpgsqlbackend/schema.pgsql.sql) 后端均限制 `domains.account` 为 40 字符。新版使用 38 字符的标记，不需要改数据库字段。旧版留下的较长标记如对应尚未建区的待确认申请，重新验证并确认时会用同一持久标记派生兼容标记；无需删除申请或改 DNS。已经存在且精确匹配旧标记的区域保持原样。若权威区的标记被截断、缺失或不符，系统仍停止，需要管理员核对，绝不自动接管或删除该区域。不要因失败而更换真实域名的 NS。
- 列表返回当前 `revision`；更新、删除必须带回该版本，出现冲突先刷新。响应不确定时，刷新核对权威数据再操作。不要在本程序以外并行编辑同一个权威区域。
- 每人最多 8 个待验证申请、20 个托管区；区内最多约 100 个普通记录集，每组最多 48 个值。验证/扫描和确认资源有独立限速。
- 传输失败或权威读回不一致会停在“待确认”。不要切换 NS，使用同一账户、同一域名重新验证并完整确认原导入清单。程序只恢复附有本次私有归属标记的区域，不接管、删除或覆盖服务器上已有的同名区域。
- 外部区域与注册、收费、到期及父域委派清理完全分开。数据库结构不会自动删除存量权威数据或将区域转让给另一用户。销户、所有权交接或停用前应由运维核验、备份并安排迁出；成员端没有一键删除整区。回滚迁移会拒绝仍有区域或未过期待验证申请。

## 验证

`go test ./internal/handler -run '^TestExternal' -count=1`：内存 SQLite + Gin + 合成 DNS wire 回答 + 本机 [PowerDNS API](https://doc.powerdns.com/authoritative/http-api/zone.html) 替身，涵盖 TXT、预览、范围、拒绝越权、导入失败恢复和 RRset 按版本修改。`bash migrations/check_external_domains.sh` 使用全新的本机 PostgreSQL 测重叠并发与回滚（需要 initdb/pg_ctl/psql、Python 3、普通用户）。`web/scripts/smoke-external-dns.cjs` 只连接本机 Next 预览，拦截全部 API，覆盖管理员开关、工作台入口、确认、记录增删改和移动端；可以通过 `FEOK_PREVIEW_ORIGIN`、`BROWSER_BIN`、`FEOK_PLAYWRIGHT_MODULE` 指定本机环境。以上均不代表公网真实委派或生产主从同步已验证。

本地真实向导端到端：启动构建后的 Next 预览后设置 `FEOK_EXTERNAL_BROWSER_E2E=1 FEOK_PREVIEW_ORIGIN=http://127.0.0.1:3001`，运行 `go test ./internal/handler -run '^TestExternalOnboardingBrowser$' -count=1 -v`。Chromium 从工作台点击接入，覆盖中英文、明暗色、减弱动态、错误反馈、确认、子域/注册域名的不同委派指引。仅使用本机合成用户、DNS 和权威区。

空区回归：`go test ./internal/handler -run "TestExternalEmptyImportRecovery|TestExternalCompactMarker"` 覆盖严格 40 字符限制、新区、旧待确认申请、丢失回包、错误标记和 SOA/NS 读回失败等场景。实际浏览器回归另含 0 条记录的首次导入和旧计划恢复。

### 与站内域名共用解析工作台

域名详情的 DNS 记录区使用同一个编辑器、列布局、移动端记录卡片、筛选、保存和删除确认。外接域名的记录直接读取并写回已核验归属的权威区域，不调用站内注册域名的解析或 DNSSEC 接口。一个 RRset 中的多个值可在同一表单编辑（MX/SRV 各有自己的优先级），TTL 保留权威范围；更新和删除仍须提交读回的版本。外接域名不支持独立记录启停或自动修改父区 NS/DS。保存遇到冲突或未确认结果时，必须先刷新权威快照再重新操作。

### 让根域跟随其他主机

在 **DNS 记录 → 添加记录** 选择 **CNAME**，主机名留空或填 `@`，并填一个完整的目标主机名（如 `edge.example.net`），保存后显示 **CNAME · 扁平化**。后台写入 PowerDNS 原生 **ALIAS**。公网查询的是目标的 A/AAAA，而不是一条和 SOA/NS 冲突的 CNAME；邮件和验证记录不受影响。普通子域名选择 CNAME 的行为不变。目标失效时解析可能失败，保存成功表示权威端已读回规则，不保证目标始终可达。

* 仅在未签名的可写托管区、PowerDNS API 报告 `expand-alias=yes` 且 `resolver` 已配置时开放。不关闭 DNSSEC、不改父区 NS/DS、不使用 LUA 或单次查询的固定地址代替动态别名。在已签名区请用 A/AAAA。关闭能力后仍可按版本删除之前保存的 ALIAS。
* *部署*：`POWERDNS_HOSTED_APEX_ALIAS=auto`（默认）仅对公布单一 NS 且没有传送配置的区域自动开放。常规外接区公布至少两个 NS；即使共享数据库，也须逐台核验每个对外权威节点都能正确展开并持续刷新目标，再设置 `POWERDNS_HOSTED_APEX_ALIAS=confirmed` 并重启应用。未核验的 Anycast、共享库、外部复制或 AXFR 部署请勿确认，可以设为 `off`。即使是 `confirmed` 也不能跳过实际 PowerDNS 配置或签名状态检查。仅向 secondary 传 `ALIAS` 而它不支持展开、或一次 AXFR 展开后不再刷新，都不足以启用。[PowerDNS ALIAS 指南](https://doc.powerdns.com/authoritative/guides/alias.html)
* 保存采用当前区域的归属标记及 RRset 版本；不会自动删除已有 A/AAAA、CNAME 或动态记录。目标必须是合法的完整主机名，不接受 IP、URL、通配符或能在当前区域识别的循环。启用后如需给此区签名，请先妥善迁移/移除已有 ALIAS。

真实数据面回归：配置 `TEST_PDNS_BINARY`、`TEST_PDNS_SQLITE_SCHEMA` 和 `TEST_PDNS_MODULE_DIR`，运行 `go test ./internal/handler -run '^TestHostedApexAliasWire$' -count=1 -v`。它使用独立的临时数据库和回环端口，只查询合成目标，验证 IPv4/IPv6 跟随、NS/SOA/TXT 保留、权威端无字面 CNAME，以及签名状态和版本冲突。未提供本机 PowerDNS 时该项显式跳过。
