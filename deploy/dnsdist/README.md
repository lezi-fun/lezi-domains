# dnsdist auth 后缀路由自动对账

防止 bravo（zy03129）/ charlie（ZY86847）两机 dnsdist 的 `smnAuth` 后缀列表
漏项复发：新后缀/新 zone 上线后若忘了手工加 dnsdist 路由，查询会落到
recursor/链 DNS 而不是 PowerDNS auth。alpha / delta 无 dnsdist，不涉及。

## 机制

- `feok-dnsdist-reconcile.sh`（ser916 与 zy 各一份，systemd timer 每 2 分钟）：
  - 数据源：alpha PowerDNS 全部 zone 名
    （ser916 走 docker `feok-pdns-db` 容器内查询，凭据用容器环境变量、不打印；
    zy 走本机 pdns 副本库 `gmysql-*`，DR 提升 bravo 为主库后同一路径继续工作，
    库不可达时安全闸门放弃整轮、不清空）
    ∪ 静态种子后缀 `seed-suffixes.txt`（现 21 条）。
  - 祖先约简：父后缀已覆盖的 zone 不单独写（`*.feok.uk` 只写 `feok.uk`），
    种子后缀始终保留。
  - 安全闸门（任一触发整轮放弃、保留旧配置、journal 告警）：
    数据源不可达 / zone 列表为空 / 缺 `feok.uk` /
    zone 或期望条数较上次成功骤降 >50% / zone 名不合正则 /
    种子文件缺失、为空或缺 `feok.uk`。
  - `flock` 防重入；ser916 偶数分钟、zy 奇数分钟错峰，
    目标机 apply 另有 flock 串行化，两边同时跑也不会互相踩。
- `feok-dnsdist-apply.sh`（bravo / charlie 本机）：
  - stdin 接收期望后缀列表，逐条正则校验，必须含 `feok.uk`。
  - 只替换 `smnAuth:add` 块（标记注释
    `-- BEGIN/END feok-dnsdist-reconcile managed smnAuth` 之间；
    首次运行替换原有连续 `smnAuth:add` 行并加标记），其余配置不动。
  - `dnsdist --check-config` 校验（1.8.3 与 2.0.x 均支持）通过才原子替换
    （同目录 tmp + mv，保持 `root:_dnsdist 640`）；内容无变化不重启。
  - 变更时备份上一份（`dnsdist.conf.bak-reconcile-<时间>`，保留最近 5 份），
    重启 dnsdist 后 `dig SOA feok.uk / test1.lezi.chat` 验 `aa`；
    验证失败自动回滚上一份并再次重启验证。
  - 注：bravo/charlie 的 dnsdist 不监听 `127.0.0.1:53`
    （`127.0.0.53` 是 systemd-resolved），验证用配置中第一个 IPv4 监听地址。

## 通道

- ser916 → bravo：ser916 现有 root 密钥（原有通道）。
- ser916 → charlie：原无通道。已把 ser916 现有公钥以
  `restrict,from="100.96.3.56",command="/usr/local/sbin/feok-dnsdist-apply.sh"`
  形式加进 charlie `authorized_keys`——只能跑 apply，不能开 shell。
- zy → charlie：zy 生成专用密钥 `/root/.ssh/id_ed25519_dnsdist_reconcile`，
  公钥以同样的 forced-command 形式（`from="100.92.52.40"`）加进 charlie。
- 私钥只在宿主机上，不进 app、不进仓库。

## 部署位置

| 文件 | ser916 | zy（bravo） | charlie |
| --- | --- | --- | --- |
| `feok-dnsdist-reconcile.sh` | `/usr/local/sbin/` | `/usr/local/sbin/` | — |
| `feok-dnsdist-apply.sh` | — | `/usr/local/sbin/` | `/usr/local/sbin/` |
| `seed-suffixes.txt` | `/etc/feok-dnsdist/` | `/etc/feok-dnsdist/` | — |
| `targets.txt` | `targets.ser916.txt` 内容 | `targets.zy.txt` 内容 | — |
| service + timer | `/etc/systemd/system/`（偶数分钟） | `/etc/systemd/system/`（奇数分钟） | — |

状态文件 `/var/lib/feok-dnsdist/last-success.txt`（上次成功的 zone/期望条数，
骤降闸门基准）。zy 上只新增本 timer，不动 DR 待命 unit 与保留端口
（3001/13001/18000/16379/16380）。

## 日志与告警

- journal：`journalctl -u feok-dnsdist-reconcile.service`（ser916 / zy），
  目标机 `journalctl -t feok-dnsdist-apply`。
- 安全闸门放弃：`daemon.warning`（journal 中搜 `safety gate`），退出码 0，
  配置保持不变，下轮自动重试。
- 目标应用失败（含回滚）：`daemon.err`，service 退出码 1
  （`systemctl status feok-dnsdist-reconcile.service` 可见 failed）。

## 日常操作

- 新增合作后缀：先把后缀加进两机 `/etc/feok-dnsdist/seed-suffixes.txt`
  并同步本目录 `seed-suffixes.txt`，2 分钟内自动下发两机；
  已有 zone 的后缀即使漏加种子，对账也会从 pdns zone 列表补回。
- 合法的大规模删 zone（条数骤降 >50%）会被闸门拦下：
  确认无误后删两机 `/var/lib/feok-dnsdist/last-success.txt` 再等下一轮。
- 手工跑一轮：`systemctl start feok-dnsdist-reconcile.service`
  或直接 `/usr/local/sbin/feok-dnsdist-reconcile.sh`。

## 回滚

- 停对账：两机 `systemctl disable --now feok-dnsdist-reconcile.timer`，
  dnsdist 配置停留在当前列表，不受影响。
- 恢复某机旧配置：用 `/etc/dnsdist/dnsdist.conf.bak-reconcile-*`
  覆盖 `/etc/dnsdist/dnsdist.conf` 后 `systemctl restart dnsdist`
  （先停 timer，否则下轮会再对账回来）。
- 撤通道：删 charlie `authorized_keys` 中两条
  `*-dnsdist-reconcile-to-charlie` 行（原文件备份
  `~/.ssh/authorized_keys.bak-20261229-dnsdist-reconcile`）。
- 不涉及 DNSSEC / DS，不要动。
