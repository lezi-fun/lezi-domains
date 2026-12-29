# 个人 DNS API

在工作区打开 **DNS API 密钥**（`/dns-keys`）。选择一个自己的域名、用途、权限、有效期（1–365 天），生成后**只显示一次完整密钥**。在服务端密钥库保存，遗失后撤销重建；轮换时先生成新密钥，更新脚本并核对，再撤销旧密钥。每个账号最多 20 个有效密钥，24 小时最多签发 40 次。

此凭据只服务于 `/api/member/v1`，不是登录 JWT、管理员或合作方 API 密钥。每一个密钥绑定一个域名的种类、内部 ID、名称及所有者；不授权未来创建的其他域名。它不能注册、转移、续费、变更 NS/DS、开启 DNSSEC、委派、管理其他密钥，或访问个人资料。签发与使用时都要检查区域归属和状态。站内域名须有效且使用本站 NS；外部域名须已验证并完成托管。修改记录不会改变注册商的委派。

每次请求只通过 **HTTPS** 的 `Authorization: Bearer …` 头鉴权；不支持 URL 查询参数、Cookie 或登录 JWT。不要把密钥写入 URL、前端脚本、shell 历史、CI 输出或 `curl -v`。以下命令假定密钥库注入 `LEZI_DNS_KEY`，并已设置自己的服务域名 `LEZI_ORIGIN`（例如 `https://dns.example`）；只在确认的服务器和测试域名上尝试写操作。

| 权限 | 作用 |
| --- | --- |
| `records:read` | 查询该域名记录 |
| `records:create` | 新增，不包含修改或删除 |
| `records:update` | 修改，不包含新增或删除 |
| `records:delete` | 单独授权删除 |

**站内域名。** 将 `DOMAIN_ID`、`RECORD_ID` 替换为自身数据。管理页的「如何调用 API」显示对应查询路径；读取列表可得到记录 ID。此版站内写入支持 A、AAAA、CNAME、MX、TXT，TTL 60–86400。主机名用相对名称或 `@`，不能通过更新改名、换类型或禁用记录。

```sh
# 读
curl -fsS --header "Authorization: Bearer $LEZI_DNS_KEY" \
  "$LEZI_ORIGIN/api/member/v1/domains/$DOMAIN_ID/records"

# 新增（需要 records:create）
curl -fsS --header "Authorization: Bearer $LEZI_DNS_KEY" \
  --header 'Content-Type: application/json' \
  --data '{"name":"www","type":"A","content":"192.0.2.10","ttl":300}' \
  "$LEZI_ORIGIN/api/member/v1/domains/$DOMAIN_ID/records"

# 更新（需要 records:update）
curl -fsS -X PUT --header "Authorization: Bearer $LEZI_DNS_KEY" \
  --header 'Content-Type: application/json' \
  --data '{"content":"192.0.2.11","ttl":300}' \
  "$LEZI_ORIGIN/api/member/v1/domains/$DOMAIN_ID/records/$RECORD_ID"
```

站内记录的响应表示**本站已接收**。权威同步沿用工作区原有的异步流程；再 GET 记录并检查 `synced_to_powerdns`，不要把刚返回的 200 当成全球解析已生效。DELETE `.../records/:recordId` 需要额外删除权限，请先核对记录。

**外部托管域名。** 使用不同的命名空间 `/api/member/v1/external-domains/:domainId/records`。GET 返回 RRset 而不是单行记录。POST 仅在同名同类型 RRset 不存在时新增；PUT 仅替换目标 RRset，必须传 GET 获得的当前 `revision`，不能用 PUT 新建或改变其他 RRset；DELETE 也要求 `revision` 和单独的删除权限。身份、托管标记及可编辑类型在同一个权威区处理器核实。

```json
{"name":"www","type":"A","ttl":300,"values":["192.0.2.10"]}
```

更新时，在上面的请求中加上 `"revision":"复制 GET 返回的 revision"`，`values` 填目标 RRset 的**完整**值集合。收到 409 请重新读取对比；502 或网络中断时**先核对再重试**，不要盲目重复提交。

托管区的 GET 包含 `apex_alias: {available, reason?}`。能力为真时，用 `{"name":"@","type":"CNAME","ttl":300,"values":["edge.example.net"]}` 新建根域别名；也接受显式 `ALIAS`。GET 返回实际类型 `ALIAS` 和规范化目标，PUT/DELETE 必须交回 GET 的 `revision`。真 CNAME 仍只在非区顶提供。接口不会自动覆盖冲突记录，也不会更改 DNSSEC 或父区委派。参见[部署要求](external-dns.md#让根域跟随其他主机)。

**限制和运维。** 每个有效密钥共用数据库配额，每分钟最多 60 次。入口还有基于实际连接对端的有界速率限制；多实例请在可信反向代理另设流量限制。429 请遵从 Retry-After。服务只存随机凭据的 SHA-256 校验值、公开标识及末四位；列表不返回原文或校验值。反向代理不要记录 Authorization 或请求体。数据库迁移 000046 回退前必须先撤销所有有效个人密钥，删除的数据不等于可恢复的旧密钥。
