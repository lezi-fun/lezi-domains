# 三节点在线签名（共享数据库）

> 此处的根域 CNAME 指**站内注册域名**原有的 LUA 路径；外接托管区使用不同的[未签名 ALIAS 展开](external-dns.md#让根域跟随其他主机)，不要照此给外接别名开启在线签名。

## 为什么不用 AXFR secondary

根域 CNAME 用 PowerDNS LUA 记录现场合成。LUA 合成答案只能在持有
DNSSEC 私钥的服务器上在线签名，AXFR 同步过去的 presigned zone
在 secondary 上合成的 CNAME 没有 RRSIG。用户子域名同时开 DNSSEC
和根域 CNAME 时，验证型解析器轮到 secondary 就判 bogus
（间歇 SERVFAIL）。

## 现行架构（2026-12-15 起）

三台 NS 共用同一份 PowerDNS 数据库，各自在线签名：

- alpha（primary 节点）：面板只写它的 PowerDNS API；MariaDB
  （gmysql 后端）是唯一数据源，53 端口对外应答并在线签名。
- bravo / charlie：PowerDNS 5.1 native 模式（`primary=no`、
  `secondary=no`），`launch=gmysql` 经 Tailscale 直连 alpha 的
  MariaDB（tailnet IP:13306，专用账号按来源 IP 授权）。
- zone 数据、DNSSEC 密钥（cryptokeys 表）都在共享库里，新 zone、
  新密钥、新记录自动对三台生效，不需要 AXFR/NOTIFY/对账脚本；
  `zone-cache-refresh-interval=30`，新 zone 最迟约 30 秒在
  bravo/charlie 可答。
- charlie 公网 53 前有 dnsdist 分流：feok.uk → authoritative
  (5300)，loc/nodeloc → 链 DNS (5353)，其余 → recursor (5354)。

节点配置要点：

```ini
launch=gmysql
gmysql-host=<alpha tailnet IP>
gmysql-port=13306
gmysql-user=pdnsnode
gmysql-password=<专用密码>
gmysql-dbname=pdns
gmysql-dnssec=yes
gmysql-ssl=no
primary=no
secondary=no
enable-lua-records=yes
enable-lua-record-updates=yes
expand-alias=yes
resolver=8.8.8.8
zone-cache-refresh-interval=30
query-cache-ttl=20
negquery-cache-ttl=20
cache-ttl=20
```

注意：

- `expand-alias=yes` 必须配 `resolver=`：ALIAS 记录（用户根域
  指向 Pages 等）靠 resolver 展开成 A/AAAA，缺了 resolver 的节点
  对 ALIAS 域名只回空答案（NODATA），表现为解析时有时无
  （2026-12-16 bravo/charlie 漏配此项，用户 chat/bot.feok.uk
  绑 CF Pages 一直拿不到证书；alpha 的 compose 里一直有
  `PDNS_resolver`，重建 bravo/charlie 时文档漏了这一行）。
- 三台 PowerDNS 版本保持一致（现行 5.1.8，PowerDNS 官方源
  auth-51），避免 schema 差异。alpha 容器镜像自建
  （deploy/pdns，Ubuntu 24.04 + 官方源；pschiffe/pdns-mysql
  的 Fedora 包停在 5.1.5，2026-12-16 换自建镜像升 5.1.8）。
  入口脚本必须用 bash：compose 里 PDNS_local-address 等带连字符
  的变量名会被 dash 丢弃，配置会缺 local-address/enable-lua-*
  等关键项。enable-lua-record-updates 三台都开：面板经 alpha
  API 写根域 LUA CNAME 依赖它，bravo/charlie 无 API 监听，
  开着只为配置对齐。
- MariaDB 只绑 127.0.0.1 与 tailnet IP，账号按节点 tailnet IP
  分别授权；alpha 宕机时 bravo/charlie 仍可应答已有数据
  （连接池有缓存），但新记录无法写入。
- 旧的 AXFR secondary 配置、SQLite 库与 feok-reconcile 对账
  timer 已停用；回滚 = 恢复旧 pdns.conf（gsqlite3 + secondary）
  并重新启用对账 timer。见 docs/secondary-dns.md（历史方案）。

## MariaDB 主从（2026-12-15 起）

消除 alpha 单数据源风险：

- alpha MariaDB（compose `pdns-db`，10.5）为主库：prod override
  command 开 `--server-id=1 --log-bin --binlog-format=ROW
  --gtid-strict-mode=ON --expire-logs-days=7`。写入仍只走 alpha
  （面板 → PowerDNS API → 主库）。
- bravo（MariaDB 10.6）/ charlie（10.11）各装本地 MariaDB 从库：
  `server-id=2/3`、只绑 127.0.0.1、`read_only=ON`、
  `replicate-ignore-db=mysql`（账号变更不复制，避免从库报错）、
  `log_slave_updates=OFF`（防 GTID 乱序）。经 Tailscale 连主库
  tailnet IP:13306，复制账号 `repl` 按节点 IP 授权、仅
  REPLICATION SLAVE，密码存各机 `/root/.feok-repl-pass`（0600）。
- bravo/charlie 的 pdns 改连本地从库（`gmysql-host=127.0.0.1`），
  本地 `pdnsnode` 账号授权同前。alpha 宕机时两台仍完整应答已有
  zone（含在线签名）；恢复后复制自动追平（GTID）。
- 状态检查：从库 `SHOW SLAVE STATUS`（IO/SQL Running、
  Seconds_Behind_Master）。种子/重建：主库
  `mariadb-dump --single-transaction --master-data=1 pdns` 导入从库，
  `RESET MASTER; SET GLOBAL gtid_slave_pos='<dump 时 GTID>';`
  再 `CHANGE MASTER ... MASTER_USE_GTID=slave_pos`。
- 备份：各机 `/root/feok-backup-20261215-replication/`。
  回滚 = bravo/charlie pdns.conf 改回连 alpha 共享库并重启 pdns。
