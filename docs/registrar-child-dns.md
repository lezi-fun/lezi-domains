# 注册商子区：上线与核对

适用于宿主管理的 WASM 注册商 + PowerDNS 子区。旧版内置注册商、自有父区与外部域名接入沿用各自的流程。

- **已付款不是 DNS 已生效。** 只有注册商回读的域名、所有者、NS，与本站 PowerDNS 的子区标记、实际顶点 NS 及预期记录都一致，才能确认开通。此回读不等于全球递归缓存均已更新。
- **旧区不自动认领。** 每次签发用独立的 36 字符 PowerDNS account。名称相同、标记缺失/被截断、不同注册代次、缺少任一 NS，均不足以通过。请核对本地登记、权威服务和上游记录后人工处理。不要靠覆盖标记、直接删除现有区或反复切换 NS 修复。
- **回到默认 NS。** 宿主先准备并核对本站的用户记录，再变更上游委派。缺失区可从支持的已保存记录原子重建；现有区的数据不被引导流程覆盖。数据库以外、从未保存过的记录无法自动恢复。查询记录不应代替核对权威 NS。
- **临时暂停不是释放。** 延迟的暂停/恢复任务在重新锁定并检查注册代次、所有者及当前状态后运行。最终释放需要注册商确认和子区删除回读；失败保留本地证据。
- **部署约束。** PowerDNS 并未提供按 account 条件执行 PATCH/DELETE 的原子接口。应让宿主独占其管理的子区；不要让独立管理员、运维脚本或另一个发行系统在同一子区变更过程中替换整个区域。标记不是用来对抗掌握 PowerDNS 管理员密钥的系统。

## 本地实测

常规 Go 测试覆盖未标记/外部区、丢失 ACK、NS 不完整、重新签发、与变更回读。可选测试只接受本机 PowerDNS 二进制、gsqlite3 模块目录、SQLite schema；它自行创建临时数据库、临时凭据和回环 DNS/HTTP 监听器，不接受已有服务地址。

```sh
TEST_PDNS_BINARY=/usr/sbin/pdns_server \
TEST_PDNS_MODULE_DIR=/usr/lib/x86_64-linux-gnu/pdns \
TEST_PDNS_SQLITE_SCHEMA=/usr/share/pdns-backend-sqlite3/schema/schema.sqlite3.sql \
go test ./pkg/powerdns -run TestRegistrarChildDisposablePDNS -count=1 -v
```

该测试验证 API 回读、解析器实际取得 A/AAAA/TXT 与四个 NS、异代删除被拒绝，以及合法删除后区确实不存在。
