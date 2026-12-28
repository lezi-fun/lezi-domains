# Lezi Domains 插件 SDK：上传包含代码的插件

JSON v1 仍用于实例化宿主内置的注册、OAuth、PowerDNS 等驱动。V2 的 `.ldplugin` 则是 ZIP，里面有**开发者单独编译的 WebAssembly 代码**。上传一个新插件不需要重新编译后端。插件可计算候选 NS（`dns.nameservers`），也可在用户显式运行时执行一个返回纯文本的任务（`plugin.task`）。2.1 的受控宿主接口可提供指定主机的 HTTPS GET、插件私有存储和所选域名摘要；权限必须逐包批准，上传本身不授权。详见[宿主接口与离线示例](plugin-host-api.md)。预览并不更换 NS；实际变更仍由宿主验证域名所有者、活动状态、最新结果并经用户确认。

## 五分钟跑通示例

仓库附有 [Go 示例源码](../plugins/wasmplugin/examples/zone-policy/main.go)、[清单](../plugins/wasmplugin/examples/zone-policy/manifest.json) 和 [可直接验证的插件包](../plugins/wasmplugin/examples/zone-policy/dist/zone-policy.ldplugin)。蓝、绿两个池由模块自己的代码选择，不是 Go 主程序中预置的驱动。

从项目根目录运行：

```sh
pkg=plugins/wasmplugin/examples/zone-policy/dist/zone-policy.ldplugin
go run ./plugins/wasmplugin/cmd/ldplugin verify "$pkg"
printf '{"pool":"green"}\n' > /tmp/ldplugin-demo-config.json
go run ./plugins/wasmplugin/cmd/ldplugin run "$pkg" user /tmp/ldplugin-demo-config.json demo.example.net
```

结果为 `{"nameservers":["green1.example.net","green2.example.net"]}`。这两个主机名只用于演示，**不要应用到真实域名**。切换到 `"blue"` 可看到第二组输出。以上命令不会安装插件、联网或修改 DNS。

重新构建自己的包。示例使用 **TinyGo 0.45.0 + Go 1.26.12** 构建 guest；宿主工具使用项目的 Go 1.24+。不要直接使用 Go 的 WASI 目标，带系统导入的模块会被拒绝。

```sh
src=plugins/wasmplugin/examples/zone-policy
build_dir=$(mktemp -d)
tinygo build -p=2 -target=wasm-unknown -opt=z -no-debug \
  -o "$build_dir/plugin.wasm" "./$src"
go run ./plugins/wasmplugin/cmd/ldplugin pack -dir "$src" \
  -wasm "$build_dir/plugin.wasm" -out "$build_dir/zone-policy.ldplugin"
go run ./plugins/wasmplugin/cmd/ldplugin verify "$build_dir/zone-policy.ldplugin"
```

`pack` 只写新文件；固定文件顺序、时间戳和模式，相同输入产生相同 SHA-256。散列标识已装版本，**不是**发布者签名。插件包没有自动更新、远端仓库执行或代码依赖安装行为。

## 打包与 Schema

必需：`manifest.json`、`plugin.wasm`、`config.schema.json`。如清单声明 `config.user`，须提供 `user-config.schema.json`。可选 `README.md`、`LICENSE`、`locales/en-US.json`、`locales/zh-CN.json` 均仅作为有界数据。不要带目录项、嵌套可执行文件、任意路径、压缩包注释、符号链接或 SVG/HTML。运行时不在磁盘上解压。

清单仍使用 `schema_version: 2`、`runtime: "wasm"`、`entrypoint: "plugin.wasm"`。原包的 `host_api: "2.0.0"` / `"^2.0.0"` 保持原有的纯计算契约，仅限 `dns.nameservers`，不可新增宿主权限。受限宿主包使用 2.1 或 2.2（可加 `^`），只有 2.2 新增按确切 URL 和方法声明的外部写入，可声明 `dns.nameservers`、`plugin.task` 或两者；权限和导入的精确格式见[宿主接口](plugin-host-api.md)。可选 `icon` 是宿主自带的图标标识：`globe, network, server, cloud, shield, key, layers, orbit, puzzle, code, fingerprint, workflow`。不接受 URL、自定义 SVG 或脚本。

配置使用 JSON Schema 的**严格子集**。对象必须含 `type: "object"`、`properties`、`additionalProperties: false`，可含 `title`、`description` 和 `required`。最多 32 个字段，支持：

| 类型 | 附加约束 |
| --- | --- |
| 字符串 | `enum`、`minLength/maxLength`（按字符，最多 1024） |
| 整数 | `enum`、`minimum/maximum`（JS 安全整数，使用整数字面量） |
| 布尔值 | 可选 `enum` |
| 字符串数组 | `items` 是以上字符串 schema，`minItems/maxItems`（最多 32） |

不支持默认值执行、正则、嵌套对象、远程引用、`format`、`writeOnly` 或额外属性。管理员配置和每位用户配置各自独立，调用必须选择准确的 scope，不会自动回退到管理员配置。**这些字段只接受非敏感数据**：插件作者能读取本次调用的配置，生成的 NS 也可能公开。不得把令牌、密码或私钥伪装成普通文本配置。原生受信驱动的凭据不传给 WASM。

## Guest 入口（2.0 / 2.1 / 2.2 通用）

模块可以用支持此 ABI 的语言开发；只实测了上述 TinyGo 示例。导出线性内存 `memory` 和：

| 导出 | 签名 | 语义 |
| --- | --- | --- |
| `_initialize` | `() -> ()` | 可选；仅实际调用时执行，不在上传时执行 |
| `alloc` | `(i32 length) -> i32 pointer` | 为接收 UTF-8 JSON 返回可写区，0 表示失败 |
| `invoke` | `(i32 pointer, i32 length) -> i64` | 高 32 位是结果指针，低 32 位是字节长度 |

宿主传入紧凑 JSON `{"action":"resolve_nameservers","config":{"pool":"blue"},"input":{"domain":"demo.example.net"}}`。此动作的结果只能是 `{"nameservers":["ns1.example.net","ns2.example.net"]}`。禁止额外字段、重复主机或 IP；宿主再次验证并统一大小写和末尾点。拒绝的 guest 错误不把堆栈、原始输出或配置返回给用户。

## 隔离与边界

- 每次调用均为全新 wazero 解释器实例；不提供 WASI、套接字、文件、原始密钥、环境变量、时钟或数据库访问。2.0 及不申请宿主权限的 2.1/2.2 包没有宿主导入。授权后的 2.1/2.2 包只可通过单一类型化接口使用清单列出的能力，不能直接写入 DNS、操作账户或付款。
- 包 ≤32 MiB、其中的 WASM 或裸 WASM ≤16 MiB、每种配置或 schema ≤32 KiB、输出 ≤4 KiB。声明表、函数、局部变量、数据、控制嵌套、指令数和 JSON 深度另有上限；不接收 start section。
- 单实例线性内存至多 8 MiB，纯计算调用（含初始化）最多 250 ms，有宿主权限时所有代码和宿主调用合计最多 2.5 s；每个服务进程最多 4 个并发的包检查/运行，达到上限立即返回繁忙。此限制不是对 Go 进程所有内存的配额，不等同于操作系统隔离。
- 安装先检查包和 ABI，不执行 guest。安装前请核对来源及散列；隔离限制不证明输出的 NS 归你所有，也不能替你迁移记录或 DS。试验应使用独立、可丢弃的测试域名。

## 从管理界面直接上传 .wasm

在「插件中心 → 上传插件」选择本地 WebAssembly 文件。单文件模块仍须实现上文的 Lezi ABI；不支持 WASI 或任意可执行文件。简单模式中明确填写名称、唯一 ID、版本和用途；该方式声明空配置、无个人作用域及无宿主权限。不从二进制或文件名推断权限。对于需要配置、个人作用域或宿主导入的模块，选择「开发者清单」，提供原始 `manifest.json`（≤16 KiB）、`config.schema.json` 与清单声明的 `user-config.schema.json`（各 ≤32 KiB）。

`POST /api/admin/wasm-plugins` 使用 multipart。包仅需一个 `file`；裸模块用 `file`、`manifest`、`admin_schema`，按需附 `user_schema`。各字段只能出现一次。后端按 SDK 的固定顺序、时间戳封装，调用与 .ldplugin 相同的校验和安装流程。返回的 digest 是**最终归档**的 SHA-256，不是 .wasm 文件的哈希；与仅含相同清单/结构及模块且字节完全相同的 SDK 包一致，添加 README 等文件会改变 digest。建议发布者分发可核对摘要的完整包。旧包不变；上传本身不执行、不开启、不授权。每进程最多同时接收一个大文件；注册表最多 128 个包且合计不超过 512 MiB。

### Per-domain inputs (NS adapters and checkout)

The site owns all UI, billing, identity and DNS delegation. A pure WASM
`dns.nameservers` adapter with a personal configuration schema may declare an
optional **inline** `domain_input` JSON Schema inside manifest.json (not a
frontend bundle or user-profile settings). E.g.:

```json
{
  "type": "object",
  "properties": {
    "pool": {"type":"string","title":"Hosting pool","enum":["blue","green"]},
    "apex_ipv4": {"type":"string","title":"Apex IPv4","format":"ipv4"},
    "apex_ipv6": {"type":"string","title":"Apex IPv6","format":"ipv6"},
    "alias_target": {"type":"string","title":"Service hostname","format":"hostname"},
    "verification_text": {"type":"string","title":"TXT value","minLength":1,"maxLength":255}
  },
  "required": ["pool","apex_ipv4"],
  "additionalProperties": false
}
```

Use this object as the value of `manifest.domain_input`. Schema fields must be
bounded and non-secret, as with existing configuration. The supported scalar
formats `ipv4`, `ipv6`, and `hostname` are validated on the host; address and
hostname input values are canonicalized in the domain-specific envelope. Generic
TTL/integer, boolean, string enum, strings and flat lists are supported. Titles
and descriptions are plain text only. Required strings should explicitly set
`minLength: 1` to disallow blank inputs. This declaration is supported by
existing pure ABI 2.x envelopes (older servers reject the unknown manifest
member); it does not enable additional capabilities.

For this schema, the host invokes:

```json
{
  "action": "resolve_nameservers",
  "config": {},
  "input": {
    "domain":"buyer.site.test",
    "domain_input":{"pool":"green","apex_ipv4":"192.0.2.9"}
  }
}
```

The module returns the ordinary normalized nameserver list, and **never writes
DNS or provisions a provider zone** as a consequence of this call. The example
record fields are provider-specific inputs, not instructions to create DNS
records. Do not expose secrets in these fields. The current checkout path only
invokes import-free, personally configured pure NS modules for candidates under
supported locally managed parents. Legacy external registrars retain their
authoritative registration workflows. Hosted network/storage/domain-read
modules and task capabilities are deliberately excluded from pre-order
computation; no unowned candidate becomes an authorized domain resource.
Existing owned-domain NS selection and admin test run use the same declared
fields and backend schema validation.

The server re-computes candidate NS against the same buyer, plugin digest, input
and domain during order creation. A changed result fails with a fresh preview
required. A result equal to platform NS is rejected; explicitly choose site
default NS instead (those are a managed service whose names can rotate).
The confirmed custom NS list is persisted in the order, never the transient
field values or plugin settings. After a successful payment, registration
uses the persisted DNS snapshot without re-instantiating the guest; rotating
or disabling a plugin only blocks **new** computation, not a buyer's already
explicitly confirmed independent DNS choice. Pending orders cannot silently
fall back to default NS. A root-provider policy change may require operator
resolution before fulfillment; do not automatically re-charge. The existing
DNS sync/reconciliation path remains responsible for actual local NS changes.
