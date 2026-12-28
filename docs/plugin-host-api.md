# WASM 宿主接口 2.1 / 2.2：让独立插件调用平台服务

例如，一个「工作区检查」插件可以读取**本次选中的域名**是否活跃，并记住当前用户上一次检查的标记。它不需要数据库密码、用户 ID 或供应商 API Key。可直接使用[独立编译的 TinyGo 源码](../plugins/wasmplugin/examples/workspace-check/main.go)、[清单](../plugins/wasmplugin/examples/workspace-check/manifest.json)和[预构建包](../plugins/wasmplugin/examples/workspace-check/dist/workspace-check.ldplugin)。

## 在本地跑通，不连接生产数据

在仓库根目录运行：

```sh
pkg=plugins/wasmplugin/examples/workspace-check/dist/workspace-check.ldplugin
tmpdir=$(mktemp -d)
printf '{}\n' > "$tmpdir/config.json"
go run ./plugins/wasmplugin/cmd/ldplugin verify "$pkg"
go run ./plugins/wasmplugin/cmd/ldplugin demo-task "$pkg" user "$tmpdir/config.json"
go run ./plugins/wasmplugin/cmd/ldplugin demo-task "$pkg" admin "$tmpdir/config.json" demo.example.net
```

第一次命令中的摘要可用于核对**包字节**，不证明发布者身份。`demo-task` 将真实 WebAssembly 程序运行两次，结果带 `"mode":"offline-demo"`；第一次存入标记，第二次可读回。每条演示命令重新建立内存存储。域名信息是合成数据，无 HTTP、DNS 查询、数据库或生产写入。构建方法与[纯计算包](plugin-sdk.md)相同：将 `src` 改为 `plugins/wasmplugin/examples/workspace-check`，使用相同的 TinyGo 版本和编译选项。

## 请求权限和执行入口

```json
{
  "host_api": "2.1.0",
  "capabilities": ["plugin.task"],
  "permissions": {
    "network": ["api.example.net"],
    "storage": true,
    "domain_read": true,
    "secrets": false
  }
}
```

这是清单片段，不是完整包。只列出确有用途的能力。支持 `"2.1.0"` 和 `"^2.1.0"`；旧包 `"2.0.0"` / `"^2.0.0"` 不会随升级获得任何权限。每个受限权限默认关闭。未知字段、重复键、错误类型、未实现的敏感权限（例如 `secrets:true`）在安装时拒绝，而非忽略。网络列表最多 8 个不同的**精确小写 ASCII 主机名**；允许合法 Punycode。不允许通配符、IP、端口、特殊网络名称或 URL。安装、启用、授予宿主权限、开放用户使用是不同的操作；权限声明不是授权。只有包已经声明权限时才允许导入宿主函数，反之有声明必须存在正确签名的导入。

`alloc`、`invoke`、可选的 `_initialize` 和返回指针编码仍与[原 ABI](plugin-sdk.md)相同：

- `dns.nameservers`：`resolve_nameservers` 的输入是 `{"domain":"demo.example.net"}`；结果仍严格是 2–8 个合法且不重复的主机名。预览和确认均不允许调用 `storage.set`。委派仍由站点在用户确认后复核所有权、有效状态和当前 NS 结果；该动作不赋予插件 DNS 写权限。
- `plugin.task`：`run` 的输入是 `{}`，或调用方绑定并授权的 `{"domain":"demo.example.net"}`。结果严格为 `{"message":"已完成"}`，不超过 512 个 Unicode 字符，不可含 HTML 标记、换行、控制字符或其他字段；作为纯文本展示。包可同时声明这两种能力，但一次仅执行一个动作。

## 2.2：限定外部写入

仅 `host_api: "2.2.0"`（或 `"^2.2.0"`）且含 `plugin.task` 才接受 `http_write`。作为清单片段：

```json
{
  "host_api": "2.2.0",
  "capabilities": ["plugin.task"],
  "permissions": {
    "http_write": [
      {"url":"https://notify.example.net/v1/events","methods":["POST"]},
      {"url":"https://notify.example.net/v1/status","methods":["PUT","PATCH","DELETE"]}
    ]
  }
}
```

每条规则绑定一个**完整固定 URL 和大写方法集合**，最多 8 个不重复 URL。只允许标准 HTTPS 端口（不写端口）、规范路径（必须有 `/`）；不支持查询、通配、片段、百分号编码、动态路径或自定义请求头。不从旧 `network` GET 名单继承写权限，反之亦然。选择专用的受信 API，不要批准通用代理。站点和个人权限仍分别审核；每位成员还需单独同意。

| guest 方法 | 参数 | 用途 |
| --- | --- | --- |
| `http.post` / `http.put` / `http.patch` | `{"url":"https://notify.example.net/v1/events","body":{"status":"ready"}}` | 匹配对应方法和地址；传入 JSON 对象，编码后最多 2 KiB。 |
| `http.delete` | `{"url":"https://notify.example.net/v1/status"}` | 仅精确 DELETE 规则；不能携带请求体。 |

写操作复用 GET 的 TLS、解析/地址固定、并发和响应限制，不带平台凭据，也不接受响应头或重定向。**每次显式手动任务最多一次外部写入**。试运行、计算 NS、安装、授权或启用时均不发送写请求。手动运行 HTTP 接口除摘要外须传 `confirm_external_write: true`；界面上对应「确认运行外部写入任务」。外部服务可在响应丢失、超时、guest 陷阱或本地事务失败前已经处理写入。本站不自动重试、不承诺撤回或跨系统恰好一次；出现结果未确认，先向提供方核对再决定是否重试。

## 唯一可导入的函数

```text
module: lezi_host_v2   name: call
(i32 request_ptr, i32 request_len, i32 response_ptr, i32 response_capacity) -> i32
```

请求和响应均为 UTF-8 JSON。输入指向 guest 内存中的 `{"method":"storage.get","params":{"key":"visited"}}`。预先提供可写的响应缓冲区，**成功返回写入的正字节数，失败统一返回 -1**。不传递诊断、堆栈、上游错误体或密钥。边界错误、未获授权、超限或 host 失败会使整次调用失败，即便 guest 吞掉 -1 或试图返回“成功”。不要靠失败探测权限；按清单开发，并妥善处理失败和超时。

| 方法 | params（精确字段） | 成功的响应 |
| --- | --- | --- |
| `http.get` | `{"url":"https://api.example.net/status"}` | `{"status":200,"body":{"state":"ready"}}`。只返回状态码和有界 JSON，不返回响应头；204/205 或 4xx/5xx 的 `body` 是 `null`。不跟随重定向。 |
| `storage.get` | `{"key":"visited"}` | `{"found":false}`，或 `{"found":true,"value":"yes"}`。不存在不是运行失败。 |
| `storage.set` | `{"key":"visited","value":"yes"}` | `{"stored":true}`，表示本次任务暂存成功；只有整个任务成功后才提交。仅显式 `plugin.task/run`。 |
| `domain.read` | `{}` | `{"domain":"demo.example.net","kind":"external","status":"active"}`（示例）。仅本次已授权域名的最小摘要；不能指定目标账号、任意域名、域名 ID 或原始资源。 |

存储键为 1–64 个 ASCII 字母、数字、点、短横线或下划线，首字符必须是字母或数字。单值不超过 2 KiB 的 UTF-8 文本。存储由宿主根据已安装版本和调用者隔离，不接受 guest 指定的命名空间。不要写入密码或私钥。

HTTP 仅限明确批准的公开 HTTPS 目的地。URL 不含用户名、密码、显式端口或片段；不允许传入认证信息、自定义请求头或 Cookie；GET 没有请求体。即使目标位于名单中，宿主仍须验证 DNS 结果和实际连接地址，不连接私网、元数据服务或返回的跳转地址。不要把敏感信息放入 URL、查询字符串、配置或数据字段。**允许网络就意味着目的域名可能看到插件发送的数据**，包括它有权读取的输入；GET 也不能保证第三方服务器没有副作用。调用失败不会撤回已经发出的外部请求。

## 资源限制和宿主职责

- 每次执行创建独立内存；无 WASI、文件、通用套接字、进程、SQL、原始凭据或平台支付权限。显式宿主服务仅在 `invoke` 期间可用；初始化或分配器调用会被拒绝。在上传和验证包时不执行 guest。
- 每次最多 8 次宿主调用；请求 ≤4 KiB，guest 响应缓存 ≤24 KiB；所有 guest 和 host 操作合计 ≤2.5 秒（无宿主权限仍为 250 ms）。模块内存 ≤8 MiB，最后的 guest 输出 ≤4 KiB。其他静态限制与 SDK 2.0 相同。
- Go 入口 `wasmplugin.InvokeWithHost(ctx,p,scope,action,config,input,broker)` 接受已认证宿主设置的作用域。未提供 broker 时，申请宿主权限的包直接拒绝，不会自动退化为另一身份。用 `p.HostPermissions()`、`p.HasCapability(name)` 读取不可变权限快照；用于展示的 `p.Manifest` 不应作为授权依据。
- broker 必须再次核对精确包摘要、当前用户或站点授权、当前域名归属、有效状态及配额，遵守上下文截止时间；存储写入与成功结果原子提交。不能用一个返回所有数据的通用 HTTP 代理/数据库代理替代。站点操作说明见[安装、配置与授权](wasm-plugin-operations.md)。
- 此接口不包含直接写 DNS、读取记录全集、下载用户密钥、付款或变更账户；这些能力与开放给 WASM 的可调用方法不同。既有 JSON v1 内置驱动继续工作。
