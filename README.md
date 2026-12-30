# 乐子Domain — 二级域名分发

乐子Domain 是一个二级域名分发服务（100 能量/年、1000 能量终身，用 NodeLoc 能量支付）：注册账号后领取 `你的名字.feok.uk`，在面板里自助管理全部 DNS 记录（A / AAAA / CNAME / TXT / MX / SRV / CAA / NS 委派等），支持 DNSSEC、域名健康扫描与滥用举报。

> 本项目基于 [nodeloc/yunamo](https://github.com/nodeloc/yunamo)（MIT 许可证）改造，保留原版权声明；品牌改为乐子Domain、默认后缀 feok.uk，支持多节点 PowerDNS 在线签名与保留名黑名单。

- [优惠券中心：兑换、叠加规则、使用次数与结账](docs/coupon-wallet.md)
- [活动中心：Turnstile 每日签到、连续和累计奖励、GitHub App 配置](docs/activity-center.md)

## 架构

- **后端**：Go（Gin + GORM），PostgreSQL + Redis
- **前端**：[Next.js 16 + React 19](web/README.md)，独立运行，/api 反代 Go 后端
- **DNS**：自建 PowerDNS Authoritative。每个被领取的子域名是一个独立 child zone，父 zone 写 NS 委派
- **多节点**：三台 NS 共用同一份 PowerDNS 数据库（gmysql 经 Tailscale），各自在线签名，LUA 合成答案每台带 RRSIG；面板只写 alpha 的 API，新 zone/密钥自动对三台生效。详见 [docs/online-signing.md](docs/online-signing.md)

生产部署的三个 NS：

| NS | 节点 |
|---|---|
| alpha.feok.uk | 面板写入 + 在线签名 |
| bravo.feok.uk | 在线签名（共享库） |
| charlie.feok.uk | 在线签名（共享库） |

## 目录与开发入口

| 目录 | 用途 |
| --- | --- |
| [web](web/README.md) | 唯一前端，包含公开页面、用户工作区和管理后台 |
| [cmd/api](cmd/api) · [internal](internal) | Go 入口、路由、业务逻辑和定时扫描 |
| [plugins](plugins) | 登录、注册与 DNS 插件、协议驱动和[开发指南](docs/plugins.md) |
| [pkg](pkg) | PowerDNS 和上游 API 客户端等公共库 |
| [migrations](migrations) · [deploy/pdns](deploy/pdns) | 数据库迁移和 DNS 镜像 |
| [docs](docs/README.md) | 接入协议、部署说明与历史记录 |

运行 `make help` 查看命令。Go 1.24 和 Node.js 22/24 环境下，先运行 `make deps web-install`，再用 `make check` 运行单元测试和类型检查，或用 `make build web-build` 构建两端。

## 快速部署（单机）

```bash
cp .env.example .env   # 设置 APP_ENV=production，替换数据库密码、JWT_SECRET、PowerDNS 密钥等
docker compose --profile powerdns up -d --build
```

- Next.js 面板默认监听 `127.0.0.1:3001`（`FRONTEND_PORT`），Go API 监听 `127.0.0.1:18000`（`APP_PORT`）。将站点反向代理到面板，并把 `FRONTEND_URL` 设为对外地址。
- PowerDNS 绑 53 端口（`DNS_BIND_IP` 可指定绑定 IP），API 只绑本机
- 首个管理员：先在面板注册普通账号，再改库 `UPDATE users SET is_admin=TRUE WHERE email='你@邮箱';`
- 管理员在后台添加根域名（如 `feok.uk`），勾选免费（IsFree）即开放免费领取，默认每人配额 5 个；根域名也可设为付费（如 feok.uk 现行 100 NL/年、1000 NL 终身，经 NodeLoc 能量支付）
- 最后到注册商把根域名 NS 委派到你的 NS 主机名并填 glue 记录

## 从双前端版本升级

- Next.js 工程已从 `web-next/` 迁至 `web/`。Compose 服务名、端口和对外路径保持不变。自定义 CI、进程管理器和反向代理脚本如有工作目录设置，请同步调整。
- 更新前先备份两处未跟踪的环境文件。在 `web/` 核对原有配置，仅迁入当前使用的 Next.js 变量，特别是 `FEOK_API_ORIGIN`。本地运行请用 `make web-install web-build` 重建，避免沿用旧依赖。容器部署步骤见下文。
- 仓库保留历史提交，旧前端可从迁移前的 Git 版本查看。

## 插件中心

在「管理后台 → 插件中心」下载示例、上传 JSON 清单并配置 OAuth、Zerexa、Noxc、PowerDNS、Cloudflare、腾讯云 DNSPod 和 NS 预设。站点可按根域名配置权威服务器和父区 NS 委派。管理员开放个人使用后，用户可以在「我的插件」保存自己的云服务凭据和 NS 预设，预览并确认更换域名服务器。支持的协议、接入流程与管理接口见[插件开发指南](docs/plugins.md)。其他服务调用本站仍用[合作方 API](docs/partner-api.md)。

也可以上传包含独立代码的 `.ldplugin` 包，无需重新编译 Go 主程序。兼容 2.0 纯计算沙箱；Host API 2.1 还支持 `plugin.task` 手动任务及经摘要、作用域和个人明确授权的有限宿主能力：指定域名的 HTTPS GET、按身份隔离的加密 KV、所选域名的最小元数据。2.2 可为手动任务逐地址申请 POST / PUT / PATCH / DELETE。2.3 支持[按插件和作用域读取密钥、发送 Authorization 请求头](docs/plugin-host-api.md#plugin-credentials)。只需要 Bearer 认证时，可让宿主代填，无需授予明文读取权限。导入含宿主权限的包时先弹出实际权限、配置字段与文件摘要，确认安装与授予运行权限是两步。默认拒绝，无 WASI、文件、平台密钥、任意命令或支付接口。管理员试运行不会修改 DNS；个人委派必须先预览再确认。安装与禁用见[可执行插件运维](docs/wasm-plugin-operations.md)，编写和打包 TinyGo 示例见[插件 SDK](docs/plugin-sdk.md)。这里不提供插件市场或在线覆盖升级。

**分支迁移提示：** 另一个 OAuth 主线也使用了 000043 编号。若已应用该分支，暂不要直接部署此分支，先看[迁移协调检查](docs/migration-reconciliation.md)。

升级时先备份数据库，按顺序执行当前版本的全部迁移（可执行插件基础需要 `000043`，宿主权限与存储需要 `000046`，请执行全部当前迁移）。已有 Compose 部署可运行 `docker compose up -d --build app frontend`，API 启动前会自动执行迁移。原有 `ZEREXA_*`、`NOXC_*` 环境配置继续生效。要保存站点或个人密钥，请在根目录 `.env` 设置并妥善备份 `PLUGIN_ENCRYPTION_KEY`，可用 `openssl rand -hex 32` 生成。所有 API 实例使用同一值。

## 外部域名、个人 DNS API 与公开页面

- 开启 **后台 → 系统设置 → 开放免费外部域名托管** 后，成员可以在工作台验证自己的域名或子域名，选择要导入的公开记录，再取得权威 NS。子域名在父区单独委派，无需更换整个域名的注册商 NS。不会自动改委派或搬齐记录。[接入和迁移说明](docs/external-dns.md)
- **工作台 → DNS API 密钥** 可创建仅限一个域名、按读写删授权、可撤销的密钥。已注册和外部托管域名使用不同的接口地址。[请求示例与限制](docs/member-dns-api.md)
- 上线时按顺序迁移到至少 `000046`，配置可信的 `FRONTEND_URL`；预发设置 `FEOK_INDEXING=off`。只有公开页面、已发布文档和公告进入站点地图，用户域名和 API 不收录。[搜索与分享配置](web/README.md#搜索收录与分享)

开发者可用普通用户运行 `bash scripts/check-domain-platform-migrations.sh`，在**全新临时 PostgreSQL** 中实际应用 `000001..000046`，核对精确包摘要权限、并发命名空间冲突和四项受保护回滚；需 `pg_config`、PostgreSQL 服务端工具及 Python 3。脚本不连接部署数据库。

## 管理员分配域名

在「管理后台 → 域名 → 新增域名」中选择用户、输入名称并选择后缀。有效期默认 1 年，可选 1 至 10 年或「永久」。永久域名无需续费，仍受已有的滥用和健康检查规则约束。付费订单的计费和期限规则保持不变。

升级时先部署 Go API，再部署 Next.js，或同时更新两端。新版表单在旧 API 上会禁用「永久」，避免按默认年限创建。永久域名沿用 `expires_at` 的 9999 年约定，客户端通过 `is_lifetime` 判断永久状态。

## 保留名

系统内置保留名黑名单（NS 名、基础设施、品牌与钓鱼高频词），存于 `system_settings.subdomain_blacklist`，管理员可在后台修改。1–2 字符短名默认不开放（最短 3 字符）。

## 许可证

MIT。Copyright (c) 2026 nodeloc、Copyright (c) 2026 lezi-fun，见 [LICENSE](LICENSE)。
