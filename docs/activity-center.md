# 活动中心 / Activity center

会员在工作区「活动中心」(`/activity`) 签到，在「优惠券」(`/coupons`) 查看已发的券。活动只发站内订单抵扣券，不增加 NL 钱包余额，也不是现金。**签到和 GitHub 活动互相独立**，不绑定 GitHub 仍可签到。

## 每日签到

管理员在 `/admin/activity` 填写 Cloudflare Turnstile 的 sitekey 和 secret，配置奖励规则后再开启。初始默认关闭，无奖励规则；也可以单开签到、不发券。会员只收到站点公钥；私钥仅以加密形式保存在后端，管理员查看设置也不返回明文。首次配置需要设置不少于 32 字符的 `PLUGIN_ENCRYPTION_KEY`，并将 `FRONTEND_URL` 设为本站公开 HTTPS 源。

* 以服务端 `Asia/Shanghai`（北京时间）自然日计数，午夜换日，而不是从上次签到起满 24 小时。漏签不会扣累计天数，连续天数从下次签到重新计起；不支持补签。
* 一条每日规则每天最多发一张；首签规则只在首次签到时触发。连续或累计满指定天数各有独立里程碑，每个里程碑每个账户只领一次。同日命中几条就分别入券包；在同一个数据库事务中记签到、计里程碑、发券，任一项失败都不会部分发放。新设的里程碑在下一次命中条件的签到时判断，不批量补发。
* 可分别设定面额（NL，最多两位小数）、可用次数、有效期天数、允许单用/叠加、适用全部注册与续费或仅其一。生成的券只归签到者，不能转送券码；结账和使用次数遵循[已有券包规则](coupon-wallet.md)。
* 普通签到需要已登录且可用的 FEOK 账户；GitHub 奖励还需要已验证的本地邮箱。签到不会改变登录、邮箱验证、支付或结账权限。
* 开启前在 Cloudflare Widget 里加入本站确切 hostname。浏览器按需加载 challenge 并提交 token；Go 固定向 Siteverify 发送 POST，校验结果、用途 `daily_checkin`、本站 hostname 及五分钟有效期，并在本站记录短期 token 摘要以阻止重复核验。失败、过期或不可用时不签到、不发券。凭据轮换后若出现失败，请重新刷新挑战，不要改为仅前端校验。
* 中国大陆专用 Turnstile 部署使用不同的验证域名，本实现只对接 Cloudflare 国际 Siteverify。若部署的 CSP 有限制，需允许 `https://challenges.cloudflare.com` 的官方脚本和 iframe。详细说明见 [Cloudflare Siteverify](https://developers.cloudflare.com/turnstile/get-started/server-side-validation/)。
* 建议：先在测试站打开一条短期小面额规则，确认手机与桌面的「签到 → 领券 → 结账选择」流程，再决定线上规则。首签奖励不会在安装迁移时开启。

GitHub App 是独立的管理员自选活动；参阅[只读权限、回调设置和平台政策说明](activity-github.md)。不要将访问个人资料或 Star 作为普通签到条件。

## 部署与回归

先备份数据库，依序应用券包迁移 58、签到迁移 59、GitHub 活动迁移 60，再切换后端和前端。新迁移不主动启用活动、不发真实优惠券。回滚只能在没有配置/业务数据的库中进行；非空库应恢复一致性备份。会员与管理员各有独立的鉴权 API；请勿缓存活动页、回调或 API，也不要在反向代理记录回调查询串、请求体、临时 OAuth code/state 或挑战 token。

* `GET /api/activity` 查看当前用户签到、奖励、规则；`POST /api/activity/checkin {"token":"…"}` 签到。
* `GET|PUT /api/admin/activity` 管理签到配置；会员无权修改。GitHub 有独立设置/绑定端点。
* 在一次性本地数据库运行 `bash scripts/check-activity-pg.sh`；不要向生产数据库运行测试。所有集成测试使用模拟的 Cloudflare/GitHub，不能代替真实站点配置验收。
* 浏览器验收：先在 `web` 运行 `FEOK_API_ORIGIN=http://127.0.0.1:55657 npm run build`，准备 Node 可加载的 Playwright 和 Chromium（可设 `BROWSER_BIN`），再从根目录运行 `FEOK_ACTIVITY_RUN_BROWSER=1 bash scripts/check-activity-pg.sh`。可选 `FEOK_ACTIVITY_SCREENSHOTS` 指定本地截图目录；`ACTIVITY_GO_FLAGS=-race` 打开并发检测。以上均为本地模拟用户。

**English:** Members check in at **Activities**; their personal coupons arrive in **Coupon wallet**. Days use the server's Asia/Shanghai calendar. Missing a day resets only the streak, never the lifetime total. Staff can define daily, first, streak and cumulative rewards with their own eligibility and validity. GitHub linking is optional for check-in. Neither campaign is active until an administrator configures and enables it.
