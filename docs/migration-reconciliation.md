# 迁移 000043 分支冲突：合并前检查（方案，不是执行脚本）

**当前宿主能力分支独立基于已发布的域名平台提交 `2403f02`。不要直接把它部署到已执行另一种 000043 的数据库。** 主线 `2f96a58`（首次 Noxc 登录邮件验证码）新增了 `000043_oauth_identities_email_challenges`；域名平台已经发布 `000043_wasm_plugins`，随后有 000044 外部域名、000045 个人 DNS API、000046 宿主权限与存储。两套 43 的内容不同，并非同一迁移。

现有 golang-migrate 只记录版本与 dirty 标记。版本为 43 不代表两套表均存在。不要合并两个同号文件、盲目 force 版本、删除已有表、回滚已发布迁移、重新执行所有 DDL，或直接使用 Compose 启动跨分支升级。

## 第一步：在拟合并/升级前做只读清点

先备份全库、确认运行中的应用提交和迁移目录，拿到管理员对升级窗口的确认。在**目标数据库**由运维执行只读元数据检查（不导出账号、密钥、挑战内容或域名数据）：

```sql
BEGIN READ ONLY;
SELECT version, dirty FROM schema_migrations;
SELECT name, to_regclass('public.' || name) IS NOT NULL AS present
FROM (VALUES ('wasm_plugin_packages'),('wasm_plugin_personal_configs'),
             ('oauth_identities'),('oauth_email_challenges'),
             ('external_domains'),('external_domain_claims'),('member_dns_keys'),
             ('wasm_plugin_host_grants'),('wasm_plugin_host_consents'),('wasm_plugin_host_values')) AS t(name);
SELECT table_name,column_name,data_type,is_nullable,column_default
FROM information_schema.columns
WHERE table_schema='public' AND table_name IN
 ('wasm_plugin_packages','wasm_plugin_personal_configs','oauth_identities','oauth_email_challenges',
  'external_domains','external_domain_claims','member_dns_keys',
  'wasm_plugin_host_grants','wasm_plugin_host_consents','wasm_plugin_host_values')
ORDER BY table_name,ordinal_position;
SELECT conrelid::regclass AS relation, conname, pg_get_constraintdef(oid) AS definition
FROM pg_constraint WHERE conrelid IN (
  to_regclass('public.wasm_plugin_packages'),to_regclass('public.wasm_plugin_personal_configs'),
  to_regclass('public.oauth_identities'),to_regclass('public.oauth_email_challenges'),
  to_regclass('public.external_domains'),to_regclass('public.external_domain_claims'),
  to_regclass('public.member_dns_keys'),to_regclass('public.wasm_plugin_host_grants'),
  to_regclass('public.wasm_plugin_host_consents'),to_regclass('public.wasm_plugin_host_values')
) ORDER BY relation,conname;
ROLLBACK;
```

另核对已发布索引、外部域名命名空间触发器/锁、外键定义以及版本一致性；没有 `schema_migrations`、dirty=true、部分表/约束或不明版本均是停止条件，不凭表名自动认定迁移已完整执行。清点只需 schema 元数据，不读敏感值。不要对实际库运行本项目的测试迁移脚本；该脚本只创建新的临时 PostgreSQL。

## 第二步：设计专门的协调分支

以下方案须经过独立审查及从备份恢复的三类演练后，才能执行；当前分支没有执行协调或改动已发布迁移编号。

| 已确认布局 | 未来处理（先在副本演练） |
| --- | --- |
| 干净 42 或以前 | 采用一个统一、无重复编号的迁移目录，保留已发布 WASM 43–46 文件；再执行新增唯一编号的 OAuth 协调迁移（例如 48，取实际尚未分配版本，本分支已用 47 扩大插件包容量并添加展示图标）。 |
| WASM 43–46，OAuth 表不存在 | 保持现有迁移历史，继续执行尚未应用的 WASM/域名/API/宿主迁移，再创建 OAuth 两表和安全的旧身份回填。已有插件、密文、域名、API 密钥不变。 |
| OAuth 43，WASM 43 表不存在 | 不能直接运行域名平台 44–46。使用**单独、经过审批的事务性预检桥接工具**，在停写窗口/互斥锁下验证已应用的完整 OAuth 43，并仅创建缺失的、与已发布 WASM 43 完全相同的 schema/index/FK。不修改版本数字，写独立的协调记录。之后统一迁移器执行 44–46；新增 OAuth 协调迁移验证已存在的两张表及索引/外键、保留数据，不重复建表或覆盖已绑定身份。 |
| 同时存在、部分存在、dirty 或不明手工布局 | 停止。比对真实结构、备份和历史后人工选择针对性修复；拒绝仅用 IF NOT EXISTS 忽略不兼容字段。 |

统一目录必须只有一个有效 43；将另一支的原始 DDL 保留为可审核的历史资料而不是混入 golang-migrate 活动目录。用后续**新编号**的协调迁移/桥接显式补齐两种历史，锁定已知分支 schema，验证 OAuth 唯一 provider/subject、users 外键、现有登录身份和挑战；回填仅写缺失的、仍可验证的旧绑定，不合并其他人的账号、不覆盖冲突。既有 hostname/域名记录、密钥 verifier、plugin digest/授权/密文、DNS 状态和加密密钥全部保留。不能把 `migrate down` 当作撤销真实 DNS 或 OAuth 账号合并。

至少从三个版本副本（42、已发布域名平台 45/46、OAuth 主线 43）运行全量迁移，在真实 PostgreSQL 验证数据与约束一致、并发停止条件、升级后双方功能/API/浏览器、失败事务无部分提交、恢复备份可用。任何未知/脏状态立即停；协调版发布前核对最新主线、后续迁移编号与生产实际历史。当前独立分支**尚不包含**新主线的邮件验证码与多 OAuth 身份存储改动。

本分支的 000047_plugin_upload_icons 仅用于已确认沿 WASM 43→46 升级的数据库。它不解决两套 43 的冲突，不可应用于只有 OAuth 43 的数据库。回滚 47 前必须显式恢复自定义图标及移除大于旧上限的包，否则回滚会拒绝而不改数据。
