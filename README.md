# 乐子Domain — 二级域名分发

乐子Domain 是一个二级域名分发服务（100 能量/年、1000 能量终身，用 NodeLoc 能量支付）：注册账号后领取 `你的名字.feok.uk`，在面板里自助管理全部 DNS 记录（A / AAAA / CNAME / TXT / MX / SRV / CAA / NS 委派等），支持 DNSSEC、域名健康扫描与滥用举报。

> 本项目基于 [nodeloc/yunamo](https://github.com/nodeloc/yunamo)（MIT 许可证）改造，保留原版权声明；品牌改为乐子Domain、默认后缀 feok.uk，新增三节点 PowerDNS primary/secondary 同步（TSIG + autoprimary）与保留名黑名单。

## 架构

- **后端**：Go（Gin + GORM），PostgreSQL + Redis
- **前端**：[Next.js 16 + React 19](web-next/README.md)，独立运行，/api 反代 Go 后端
- **DNS**：自建 PowerDNS Authoritative。每个被领取的子域名是一个独立 child zone，父 zone 写 NS 委派
- **多节点**：三台 NS 共用同一份 PowerDNS 数据库（gmysql 经 Tailscale），各自在线签名，LUA 合成答案每台带 RRSIG；面板只写 alpha 的 API，新 zone/密钥自动对三台生效。详见 [docs/online-signing.md](docs/online-signing.md)

生产部署的三个 NS：

| NS | 节点 |
|---|---|
| alpha.feok.uk | 面板写入 + 在线签名 |
| bravo.feok.uk | 在线签名（共享库） |
| charlie.feok.uk | 在线签名（共享库） |

## 快速部署（单机）

```bash
cp .env.example .env   # 改掉所有密钥：DB_PASSWORD、JWT_SECRET、POWERDNS_API_KEY 等
docker compose --profile powerdns up -d --build
```

- Next.js 面板默认监听 `127.0.0.1:3001`（`FRONTEND_PORT`），Go API 监听 `127.0.0.1:18000`（`APP_PORT`）。将站点反向代理到面板，并把 `FRONTEND_URL` 设为对外地址。
- PowerDNS 绑 53 端口（`DNS_BIND_IP` 可指定绑定 IP），API 只绑本机
- 首个管理员：先在面板注册普通账号，再改库 `UPDATE users SET is_admin=TRUE WHERE email='你@邮箱';`
- 管理员在后台添加根域名（如 `feok.uk`），勾选免费（IsFree）即开放免费领取，默认每人配额 5 个；根域名也可设为付费（如 feok.uk 现行 100 NL/年、1000 NL 终身，经 NodeLoc 能量支付）
- 最后到注册商把根域名 NS 委派到你的 NS 主机名并填 glue 记录

## 管理员分配域名

在「管理后台 → 域名 → 新增域名」中选择用户、输入名称并选择后缀。有效期默认 1 年，可选 1 至 10 年或「永久」。永久域名无需续费，仍受已有的滥用和健康检查规则约束。付费订单的计费和期限规则保持不变。

升级时先部署 Go API，再部署 Next.js，或同时更新两端。新版表单在旧 API 上会禁用「永久」，避免按默认年限创建。新版本无需迁移数据库，沿用 `expires_at` 的 9999 年约定，客户端通过 `is_lifetime` 判断永久状态。

## 多节点 secondary 同步（历史方案）

> 生产现行是三节点共享数据库在线签名，见
> [docs/online-signing.md](docs/online-signing.md)。以下 AXFR
> secondary 方案仅作参考/回滚，DNSSEC + 根域 CNAME 组合下
> secondary 合成答案无签名，会间歇 bogus。

primary 的 `.env`：

```ini
PDNS_PRIMARY=yes
PDNS_ALLOW_AXFR_IPS=<secondary1 IP>,<secondary2 IP>
PDNS_ALSO_NOTIFY=<secondary1 IP>,<secondary2 IP>
POWERDNS_TSIG_KEY_NAME=feok-axfr
```

在 primary 上生成 TSIG 密钥并对已有 zone 激活（新 zone 由程序自动激活）：

```bash
pdnsutil generate-tsig-key feok-axfr hmac-sha256
pdnsutil activate-tsig-key feok.uk feok-axfr primary
```

每台 secondary（原生安装 `pdns-server` + SQLite 后端即可）`/etc/powerdns/pdns.conf`：

```ini
launch=gsqlite3
gsqlite3-database=/var/lib/powerdns/pdns.sqlite3
secondary=yes
autosecondary=yes
allow-unsigned-autoprimary=no
allow-unsigned-notify=no
allow-notify-from=<primary IP>
local-address=<本机公网IP>
```

然后导入同一把 TSIG 密钥并登记 autoprimary：

```bash
pdnsutil import-tsig-key feok-axfr hmac-sha256 '<密钥>'
pdnsutil autoprimary add <primary IP> alpha.feok.uk
```

> 建议 primary 与 secondary 之间走内网/VPN（如 Tailscale）互通 AXFR/NOTIFY，`allow-axfr-ips` 只放行 secondary 的内网 IP。

## 保留名

系统内置保留名黑名单（NS 名、基础设施、品牌与钓鱼高频词），存于 `system_settings.subdomain_blacklist`，管理员可在后台修改。1–2 字符短名默认不开放（最短 3 字符）。

## 许可证

MIT。Copyright (c) 2026 nodeloc、Copyright (c) 2026 lezi-fun，见 [LICENSE](LICENSE)。
