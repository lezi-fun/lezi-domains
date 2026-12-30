# GitHub App 活动（可选） / GitHub App activity (optional)

此活动默认关闭。它属于可配置的**折扣券**活动，不是充值、能量余额或现金奖励，也不要求用户进行任何 GitHub 操作才能正常使用 FEOK。请先阅读 [GitHub Acceptable Use Policies](https://docs.github.com/en/site-policy/acceptable-use-policies/github-acceptable-use-policies)（尤其是关于不真实互动、奖励诱导的规定）。奖励 Star 可能违反这些规定；管理员应评估并承担这一风险，确认政策后才能启用。**不建议为获得互动量而启用本活动，也不要鼓励创建多个账号、批量操作或不真实互动。** 软件不会替用户 Star、取消 Star、修改仓库，不收集 Personal Access Token。

## GitHub App 管理员设置

1. 在 GitHub 创建专门的 GitHub App，配置其用户授权回调地址为后台显示的唯一精确地址。例如生产站点的 `FRONTEND_URL=https://feok.uk` 时为 `https://feok.uk/activity/github/callback`。不要填写动态传入的 redirect URL。
2. 只授予仓库 Metadata 读取权限和用户 Starring **读取**权限；不要授予任何写权限、其它仓库或用户资料权限。确保部署使用的 App / 安装能够读取目标公开仓库。使用 GitHub App 的 Client ID（不是 App ID）及 Client Secret。无需 App 私钥、安装令牌、传统 OAuth App/PAT，不启用设备流。
3. 确保 API 服务配置至少 32 字符的 `PLUGIN_ENCRYPTION_KEY`；它用于加密 Client Secret 和短寿命状态的 PKCE verifier。密钥应与数据库分开安全保管。修改密钥之前应计划重新配置，不能直接轮换而期望已有密文继续可读。
4. 在「管理 → 活动中心」填写该 App 的 Client ID、Client Secret、目标公开仓库 owner/repo、优惠券有效期（1–365 天，默认 30），确认 GitHub 政策提示后保存启用。Secret 只写，可保留而不回显；更换 Client ID 会清空旧密钥。启用/禁用、编辑活动配置都会使旧授权失效。此过程不会请求 GitHub。部署实际验证前须由运营人员遵守 GitHub 政策。

官方 API 版本和协议：[GitHub App user access token web flow](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-user-access-token-for-a-github-app)；[read-only star lookup](https://docs.github.com/en/rest/activity/starring#check-if-a-repository-is-starred-by-the-authenticated-user)。后台配置与测试均未授权真实 App、真实用户或生产请求。

## 用户流程与安全边界

- 已登录、邮箱已验证、状态正常的 FEOK 用户先主动授权绑定 GitHub 身份。绑定专用于活动，不隐式合并账户、不改变登录凭据；如果已有正常 GitHub 登录绑定，则数字 GitHub ID 必须与之匹配。账号的一次活动绑定不能由前端任意替换。
- 用户自行打开 GitHub 网站；领取时再次主动以相同身份授权。后端使用 S256 PKCE、10 分钟有效且绑定当前 FEOK 用户的一次性 state，仅接受 GitHub App 用户访问令牌。这些令牌仅在请求过程中存在，不持久化，返回的 refresh token 不读取/保存。
- 后端固定 HTTPS 域名、严格限定目标仓库标识，先确认仓库公开且匹配，再使用 `GET /user/starred/{owner}/{repo}`。只有 HTTP 204 可以发券；404 无法确认 star，其它状态（权限不足、限流、超时等）也不发券。授权失败请重新开始，状态不能重放。不会发送写请求至 GitHub API。
- 奖励固定为一张 50 NL 抵扣券、一次可用、可与其他可叠加券（例如每日签到券）叠加使用；在券包内直接可见，付款时仍使用同一套服务端优惠券约束。领取事务会重新核对活动配置、账号状态和 GitHub numeric ID，且每个 FEOK 用户及每个 GitHub ID 全生命周期最多获奖一次。活动配置变化、删除/重新创建账号或解绑都不会重置已领奖记录。记录仅保留防重复发放所必要的 numeric ID、获奖账号 ID、券 ID、仓库和时间。用户昵称仅用于活动绑定的显示。
- 不存储 GitHub 邮箱、其他个人资料、访问令牌，不用名字、截图或客户端声明当作核验依据。App 令牌授权本身由 GitHub 管理；用户仍可在 GitHub 的授权应用设置撤销访问。没有自动 Star、定期轮询真实用户或重新发奖的工作。
- 本地测试仅注入内存模拟 HTTP 传输，不连接真实 GitHub。上线需 API 主机能够访问 GitHub 固定 HTTPS API。代理访问、真实 GitHub App 安装、生产配置未测试，若 GitHub 禁用接口或调整权限，活动会拒绝授予奖励。
- 迁移 60 的降级保护会拒绝删除含绑定、已配置或已发奖的业务数据；停用活动无需降级，已发优惠券按签发时规则仍可使用。
