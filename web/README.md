# 乐子Domain

全站使用 Next.js 16 App Router 和 React 19，公开页面、用户工作区、结账、支付回调、域名设置和管理后台都由 `web` 提供。前端仅向 Go 服务转发 `/api/*` 和 `/health`。

## 本地开发

使用 Node.js 22 或 24，在本目录执行以下命令。

```bash
cp .env.example .env.local
npm ci
npm run dev
```

打开 http://127.0.0.1:3001 。默认 Go API 为 http://127.0.0.1:18000 。直接运行 Go 时，按实际地址修改 `FEOK_API_ORIGIN`。此值在构建时写入转发配置，修改后需要重新构建。前端与 Go API 无需分别对浏览器开放跨域访问。

```bash
npm run build
npm run typecheck
npm start
```

`npm start` 将静态资源复制到独立运行目录，默认监听 `127.0.0.1:3001`。可以使用 `FEOK_BIND_HOST` 和 `PORT` 调整监听地址。Docker 直接运行独立服务，静态资源已在构建阶段复制。

## 生产部署

在项目根目录配置 `.env`，将 `FRONTEND_URL` 设为不带尾斜杠的公开站点地址，并为 NodeLoc 配置同一站点下的 `/api/auth/nodeloc/callback`。已有环境可以用 `docker compose up -d --build app frontend` 更新两项服务。前端容器经 Compose 网络访问 `http://app:8000`，宿主机默认端口分别为前端 3001、API 18000。

将原来指向静态站点的根路径改为反向代理。下面的 Nginx 片段放在已有的 HTTPS 站点配置内，保留已有证书配置。若上游单独代理 `/api/`，也要在该路径关闭缓冲，以便授权回调在完成前显示进度。

```nginx
# 只给管理员插件安装端点较大的请求体，不放宽全站上限。
location = /api/admin/wasm-plugins {
    client_max_body_size 33m;
    client_body_timeout 120s;
    proxy_pass http://127.0.0.1:3001;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_request_buffering off;
    proxy_read_timeout 135s;
    proxy_cache off;
}

location / {
    proxy_pass http://127.0.0.1:3001;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_cache off;
    proxy_buffering off;
}
```

上线后检查首页、`/dashboard`、`/admin`、`/pages/documentation` 和 `/health`。登录页支持邮箱、NodeLoc 和 GitHub。旧的 `/domains/<id>/dns` 链接会转到同一域名的管理页。用户仍可通过 `/domains?d=<id>` 定位具体域名。

### 更新后仍出现旧版仪表盘

部署新版前端后，清除 CDN 和反向代理中旧的页面及 RSC 缓存，包含 `/dashboard`、`/auth/callback`、工作区和后台各路径的查询参数变体。已经缓存的响应可能在过期前不会向源站获取新的缓存策略。建议只对 `/_next/static/` 开启长期缓存，页面和登录接口遵循源站的 `Cache-Control`，并保留查询参数和 `Vary`。

仪表盘链接带有构建版本参数 `v`，旧登录流程保存的仪表盘地址会在回跳时更新。多实例部署应使用相同的构建产物，或在同一次发布的各个构建中统一设置 `NEXT_DEPLOYMENT_ID`。每次发布使用新值。

在 `web` 目录分别检查源站和公开站点。以下检查只读页面响应头，无需登录。

```bash
node scripts/check-cache.mjs http://127.0.0.1:3001
node scripts/check-cache.mjs https://feok.uk
```

## 太阳系背景验收

星图由根布局持有，首页只负责给出镜头位置。地球在界面中约 28 秒公转一圈；
行星间的公转、自转周期按不同幅度压缩，逆行方向保留。这是示意图，不是实时星历。
光照和地表各自使用 72 帧贴图。浏览器在相邻帧之间连续混合，光照跟随公转，地表跟随自转。
系统开启“减少动态效果”后，八颗行星和太阳停在静态构图。

可选的本机浏览器测试：在能解析 `playwright` 的测试环境中，启动已构建前端，运行
`FEOK_PREVIEW_ORIGIN=http://127.0.0.1:3001 node scripts/smoke-solar-motion.cjs`。
可用 `BROWSER_BIN` 指定 Chromium。它拦截 API，只使用本地模拟数据，检查首页→登录→返回时的
动画连续性、相邻帧混合、反向自转、循环衔接、不同宽度和减少动态效果。行星纹理已随仓库提交；只有重画纹理时才需 Python、NumPy 和 Pillow：
`python scripts/generate-solar-textures.py`。

## 玻璃卡片交互验收

鼠标移动时，高光沿卡片表面和边缘移动。按住会压低玻璃层，松开后回弹。文字和点击区域保持原位，表单和长列表只改变光影。触屏按住时有柔光，滑动仍可滚动页面。开启减少动态效果后保留静态卡片。

使用上面的本地 Playwright 环境运行 `node scripts/smoke-glass.cjs`，可检查按压和拖动、路由切换、表单输入、触屏滚动以及减少动态效果。

## 沙箱插件与 OAuth 图标验收

启动上面的已构建前端。在能解析 `playwright` 的环境中，`FEOK_PREVIEW_ORIGIN=http://127.0.0.1:3001 node scripts/smoke-wasm-plugins.cjs` 检查表单、图标、权限与失败状态；该套件拦截 API。可用 `FEOK_WASM_SAMPLE` 指定 SDK 示例包，可用 `BROWSER_BIN` 指定 Chromium。

要验证真实的浏览器上传和客体执行，在仓库根目录运行：

```bash
FEOK_WASM_BROWSER_E2E=1 FEOK_PREVIEW_ORIGIN=http://127.0.0.1:3001 \
  go test ./internal/handler -run '^TestWasmPluginBrowserE2E$' -count=1 -v
```

该测试只接受回环地址，使用临时 SQLite、真实插件路由及 wazero、本地模拟 PowerDNS；验证预览零写入、明确确认后只提交一次，不访问线上或真实服务商。

大文件和图标的端到端验证：构建时将 `FEOK_API_ORIGIN` 设为 `http://127.0.0.1:18000`（默认值），仅启动前端，不启动 API；测试会在该端口启动临时 Go 服务。随后在仓库根目录运行：

```bash
FEOK_UPLOAD_BROWSER_E2E=1 FEOK_PREVIEW_ORIGIN=http://127.0.0.1:3001 \
  go test ./internal/handler -run '^TestPluginUploadBrowserE2E$' -count=1 -v
```

此测试经真实 Next 上传入口安装大于 11 MiB 的裸模块和整包，运行 TinyGo 示例，并在登录页和会员 NS 菜单验证图标保存与恢复。

## 搜索收录与分享

公开 HTTPS 部署使用可信的 `FRONTEND_URL` 生成 canonical、社交预览、`/robots.txt`、`/sitemap.xml` 和首页 WebSite 数据；不根据访客的 Host、查询参数或登录状态拼接地址。前端运行环境需与 Go 使用相同的 `SITE_NAME` / `SITE_DESCRIPTION`，以及可访问同一 Go 服务的 `FEOK_API_ORIGIN`。Compose 已传入这几项。预发环境请设 `FEOK_INDEXING=off`，本机和未设置公开 HTTPS 地址时默认不收录。

站点地图仅列出公开固定页面与数据库中已发布的文档、公告；不列用户域名、WHOIS、登录、会员/后台、支付或 API。新页面默认 noindex，已公开的页面才单独放行。robots 不代替访问控制：私人页面保留自身登录和鉴权机制，允许爬虫看到 noindex 指令。界面可在浏览器切换英文，但没有独立英文 URL，故不发布虚假的 hreflang。

运行 `npm run build && npm run typecheck && node scripts/smoke-seo.mjs` 会用同一生产构建和仅本机的 CMS 模拟服务，检查 HTML（包括无 JavaScript 的页面摘要）、分享卡、正确 host、robots、站点地图及不收录场景。每类最多列出 5,000 篇最近修改的已发布内容。公告摘要请求不增加浏览量。缺失文档/公告使用 Next notFound 和 noindex；已有流式布局在首批 HTML 已返回时可能带 HTTP 200 而非 404。收录和实际搜索排名由搜索引擎决定。

宿主 API 2.1 的界面测试：`FEOK_PREVIEW_ORIGIN=http://127.0.0.1:3001 node scripts/smoke-plugin-host.cjs`。此浏览器测试使用拦截的 HTTP 合同，检查独立站点/个人授权、摘要、用户明确同意、选择已拥有的域名、手动运行与纯文本结果；不连接任何真实 DNS 或外部 HTTPS 主机。

真实宿主任务验收：按上述方式启动已构建前端，在仓库根目录运行 `FEOK_HOST_BROWSER_E2E=1 FEOK_PREVIEW_ORIGIN=http://127.0.0.1:3001 go test ./internal/handler -run '^TestWasmHostBrowserE2E$' -count=1 -v`。使用 SDK 的 workspace-check 示例包、实际插件路由和临时 SQLite，验证明确运行前没有存储写入、站点和用户存储隔离、选择已验证的外部域名，以及撤销同意和删除个人存储。无线上操作。
