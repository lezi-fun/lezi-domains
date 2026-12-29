# 接入后端插件：从下单到可用

插件负责和服务商交互；表单、报价、账号、订单状态和 DNS 工作台都由乐子 Domains 展示和管理。安装插件不会自动启用收费、修改委派或接管已有域名。

| 场景 | 用户看到什么 | 宿主以什么为准 |
| --- | --- | --- |
| 新域名 | 域名列表显示服务商名；结账表单按服务商要求收集资料，使用后缀当前的默认 NS | 先校验、加密保存选项；付款完成后（免费领取则在确认时）才发起注册，并向服务商另行读取注册结果 |
| FreeDNS | 领取或购买前填写需要的根记录；域名注册完可以进入工作台查看 DNS 同步状态 | 不用占位记录。先用已确认的记录创建，再核对独立子区、记录和全部 NS 后才切换上游委派 |
| 第三方登录 | 用户从站点登录按钮进入对应服务商 | 宿主处理 state 和 PKCE，并与已配置的 token/userinfo 源核对；首次涉及邮箱的绑定还要通过本站验证 |
| 付款 | 结账时选已启用的方式，看到该笔订单的具体金额与币种 | 回调不能直接开通。宿主用该笔订单绑定的商户配置查单，核对交易号、订单、金额和币种后才允许幂等地履约 |

## 管理员接入

1. 备份并迁移数据库到本分支的版本。安装后台的 HTTPS、DNS、插件加密密钥需配置妥当；先在测试后缀、测试商户中验证。
2. 在插件管理中上传审核过的 `.ldplugin`，核对包摘要、用途和它将访问的上游。安装与启用是两步。
3. **注册商**：在服务商设置中配置该插件自己的 API 凭据，按其宣称支持的后缀绑定。[通用注册商与 OAuth 协议](backend-adapters.md)；[FreeDNS 包、供应商兼容范围及示例](freedns-registrar.md)。不修改既有域名的注册商归属，不会自动改写旧占位记录。
4. **OAuth**：配置该包允许的授权/token/userinfo 端点和 client 凭据。按协议另行注册正确的回调地址。
5. **支付**：为支付方式指定已审核包、商户号、加密密钥、币种和能量换算比例。[商户配置与回调协议](payment-adapters.md)。待支付订单可继续打开收银台，也可展示由本站生成、不会把付款链接发往外部图片服务的二维码。插件还可声明独立验签；验签通过不等于到账。这里提供的是 Lezi-Payment/1 接口，并非兼容所有 Stripe、易支付或支付宝 API；暂无退款事件。

## 遇到待确认怎么办

- **钱已到账**与**域名和 DNS 已就绪**是三个不同状态。不要因浏览器返回成功页、付款回调或页面重试而重复扣款/发起注册。先以原订单查询。
- 上游写请求结果不明、订单晚到账、区已被占用或无法验证作用域时，保留原订单和记录供对账，不返回假成功。FreeDNS 不能证明前次创建属于这笔订单时不会认领它。
- 已有未标记或标记不匹配的 PowerDNS 子区不会被自动收编。PowerDNS 本身没有按 account 条件执行单次 PATCH/DELETE 的接口；不要在宿主进行操作时从外部另一个写入程序替换同名区。
- 新注册不让用户在购物页覆盖 NS；需要改委派请在所持域名的工作台操作。未实现上游所有权转移的注册商不会在本站单方面把域名转给另一账户。

已有 JSON v1 驱动和 Host API 2.0–2.3 保持独立。2.3 插件专属凭据的批准与使用范围见[宿主 API](plugin-host-api.md#plugin-credentials)，与 3.0 商户/注册商凭据不同。

### 安装界面与回执

上传 FreeDNS 注册商包会先显示「核对插件权限」，列出其固定 HTTPS 接口：GET 读取委派和记录，POST 创建域名或设置 NS。此时未安装；取消不会留下模块。用户勾选后才提交对该包摘要的确认。确认安装不等于启用或配置凭据。

若安装回执丢失，界面只按文件的 SHA-256 重新读取模块列表；「重新核对列表」不会上传第二次。相同文件已存在时无需再安装；同 ID 的不同文件不会覆盖。若浏览器不能取得独立 WASM 加附属文件的打包摘要且没有服务端回执，请人工核对已安装列表，而不要连续上传。

### Checkout field presentation

The member checkout renders the provider's validated order schema and retains exactly its field keys and types in the registrar snapshot. For `freedns-v1`, the record template lists only the manifest's `apex_ipv4` (A), `apex_ipv6` (AAAA), and `apex_txt` (TXT) fields. It starts with one address row, supports selecting or adding/removing singleton record types, and never submits placeholder addresses. At least one valid public address is required; optional empty values remain omitted. These UI checks are advisory; the Go registrar still validates the manifest, record values, ownership and digest independently. Other protocols use their declared schema fields without inventing DNS record semantics.

Run `node web/scripts/test-provider-checkout-validation.mjs` for address checks, `web/scripts/smoke-provider-checkout.cjs` against a local production Next preview (synthetic routes), and `FEOK_FREEDNS_CHECKOUT_BROWSER=1 FEOK_PREVIEW_ORIGIN=http://127.0.0.1:3001 bash scripts/test_freedns_checkout.sh` for the real Go/temporary PostgreSQL registration flow with isolated provider and authority fixtures.
