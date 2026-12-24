# Yunamo 历史修复记录

> 这里记录了上游改造初期的变更。当时的部署和补丁命令已过时，当前步骤见[仓库首页](../../README.md)。

基线：`nodeloc/yunamo` main @ 2026-10-18（不含仓库里误提交的 `api`/`main` 两个 24MB 二进制）。
改动共 22 个文件，`go build ./...`、`go vet ./...`、`go test ./...` 均通过。

## 改了什么

| # | 问题 | 修复 | 文件 |
|---|------|------|------|
| 1 | 扫描器 SSRF：用户把 A 记录指向内网/云元数据（169.254.169.254 等），服务器会去访问 | 新增 `blockedIP` + `guardedDialContext` + `dialTLSGuarded`，拒绝回环/私有/链路本地/CGNAT/组播/保留地址，HTTP 与 SSL 扫描统一走过滤 | `internal/scanner/ssrf.go`（新增）、`scanner.go` |
| 2 | 迁移里硬编码默认管理员 `admin@opendomain.local` | 迁移 000007 不再插入默认管理员；新增 000034 清理旧库中的该账号 | `migrations/000007_*`、`migrations/000034_*` |
| 3 | 登录无限流，密码仅 6 位，可暴力破解 | `/api/auth/login` 加 Redis 限流（IP 20 次 / 账号 10 次 / 15 分钟），Redis 不可用时 fail-open | `internal/handler/user.go`、两个 i18n json |
| 4 | JWT 只验签不查状态：被封禁/冻结/删除用户的旧 token 仍可用；管理员降权后旧 token 仍是管理员 | `AuthMiddleware` 每次请求查库校验账号存在且 `status=active`，管理员标志取数据库实时值；并限定签名算法为 HS256 | `internal/middleware/auth.go`、`internal/router/router.go` |
| 5 | 支付流程把密钥、签名、回调参数打到 stdout | 删除全部 `[DEBUG]` 敏感日志（密钥/签名/token hash/回调参数），只保留状态码级日志 | `internal/handler/payment.go` |
| 6 | 默认弱密钥：JWT/PDNS/CyberPanel 默认值可预测 | 启动时校验：生产环境 `JWT_SECRET` 为默认/过短则拒绝启动；CyberPanel 密钥不安全时拒绝加密存储凭据（fail-closed）；compose 用 `:?` 强制提供 JWT_SECRET | `cmd/api/main.go`、`internal/handler/cyberpanel.go`、`docker-compose.yml`、`.env.example` |
| 7 | DNS 记录校验弱：IPv6 只判“含冒号”，CNAME/NS/MX 不校验域名 | 用 `net.ParseIP` 严格校验 IP；新增 `isValidHostname`；更新记录时也补上校验（原来只在创建时校验） | `internal/handler/dns.go` |
| 8 | 仓库卫生：提交了 49MB 二进制、无 LICENSE | `.gitignore` 忽略 `/api` `/main` `/bin/`；新增 MIT `LICENSE` | `.gitignore`、`LICENSE` |
| 9 | （附带）无 `.env` 文件时无法启动 | `viper.ReadInConfig` 对“文件不存在”不再报错，纯环境变量部署可用 | `internal/config/config.go` |
| 10 | 域名额度券可绕过上限：`count >= quota` 时用 +1 券，若持有数已超配额，判断永远为真 → 可无限领域名 | 配额判定移入注册事务并锁用户行；要求 `已用 + 1 <= 配额 + 券增量`；额度券每人只能用一次（忽略 IsReusable）；券用量改为条件更新，防并发超过 MaxUses | `internal/handler/domain.go`、`internal/handler/coupon.go` |

新增测试：`internal/scanner/ssrf_test.go`、`internal/handler/dns_validation_test.go`、`internal/handler/domain_quota_test.go`（额度券 4 个回归用例）。
