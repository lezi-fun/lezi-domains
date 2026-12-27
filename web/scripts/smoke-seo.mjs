// Run after npm run build, from web/. All backend and HTTP requests are local.
// Reuses one production artifact across two deployment origins and staging mode.
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { createServer } from 'node:http'
import { once } from 'node:events'
import { setTimeout as delay } from 'node:timers/promises'

const requests = []
const cms = (title, slug) => ({ id: 7, title, slug, is_published: true,
  content: '## 使用说明\n真实文档摘要。<script>SHOULD_NOT_PUBLISH</script>', author_name: 'DO_NOT_EXPOSE_OWNER' })
const api = createServer((req, res) => {
  requests.push({ url: req.url, auth: req.headers.authorization, cookie: req.headers.cookie })
  const fixtures = {
    '/api/public/search-entries': { entries: [
      { kind: 'pages', key: 'guide', updated_at: '2026-01-02T03:04:05Z' },
      { kind: 'announcements', key: '7', updated_at: '2026-01-03T03:04:05Z' },
      { kind: 'pages', key: '../admin' }, { kind: 'domain', key: 'user.zone' },
    ] },
    '/api/public/pages/guide': cms('配置 DNS', 'guide'),
    '/api/public/pages/draft': { ...cms('PRIVATE_TITLE', 'draft'), is_published: false },
    '/api/public/announcements/7?preview=1': cms('服务更新'),
  }
  if (req.url === '/api/public/pages/offline') res.writeHead(503, { 'Content-Type': 'application/json' }).end('{}')
  else if (Object.hasOwn(fixtures, req.url)) res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(fixtures[req.url]))
  else res.writeHead(404, { 'Content-Type': 'application/json' }).end('{}')
})

async function listen(server) {
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  return server.address().port
}
const apiPort = await listen(api)
async function app(env, run) {
  const portFinder = createServer()
  const port = await listen(portFinder)
  await new Promise(resolve => portFinder.close(resolve))
  const proc = spawn(process.execPath, ['scripts/start.mjs'], { env: { ...process.env, PORT: String(port),
    FEOK_BIND_HOST: '127.0.0.1', FEOK_API_ORIGIN: 'http://127.0.0.1:' + apiPort,
    FEOK_INDEXING: 'auto', SITE_NAME: '测试服务', SITE_DESCRIPTION: '配置中的站点描述',
    NEXT_TELEMETRY_DISABLED: '1', ...env }, stdio: ['ignore', 'pipe', 'pipe'] })
  let log = ''; proc.stdout.on('data', b => log += b); proc.stderr.on('data', b => log += b)
  async function get(path, headers = {}) {
    const r = await fetch('http://127.0.0.1:' + port + path, {headers: {
      'User-Agent': 'Twitterbot', 'Accept': 'text/html', ...headers }, redirect:'manual', signal:AbortSignal.timeout(12000)})
    return { status:r.status, headers:r.headers, body:await r.text() }
  }
  try {
    let ready = false
    for(let i=0;i<100;i++) {
      if(proc.exitCode !== null) break
      try { if ((await get('/robots.txt')).status === 200) { ready = true; break } } catch {}
      await delay(100)
    }
    assert.ok(ready, log)
    await run(get)
  } finally {
    if(proc.exitCode === null) { const closed = once(proc, 'close'); proc.kill(); await closed }
  }
}
const html = s => s.replace(/<script\b[^>]*>[\s\S]*?<\/script>/gi, '')
const head = s => html(s).match(/<head>([\s\S]*?)<\/head>/)?.[1] || html(s)
const tags = (s, pattern) => Array.from(s.matchAll(pattern), m => m[0])
const matches = (s, pattern, explain) => assert.match(s, pattern, explain)
try {
  await app({FRONTEND_URL:'https://portal.example.org'}, async get => {
    const foreign = {Host:'staging.invalid', 'X-Forwarded-Host':'wrong.invalid',Cookie:'private_fixture=must_not_traverse',Authorization:'Bearer isolated-fixture'}
    const home = await get('/?utm_source=test',foreign)
    assert.equal(home.status,200)
    const h = head(home.body)
    matches(h,/<title>二级域名注册与 DNS 管理 · 测试服务<\/title>/)
    matches(h,/<link rel="canonical" href="https:\/\/portal\.example\.org\/"\s*\/?>/)
    matches(h,/<meta property="og:image" content="https:\/\/portal\.example\.org\/og-image-1200x630.png"/)
    matches(h,/<meta name="twitter:card" content="summary_large_image"/)
    matches(h,/<meta name="description" content="配置中的站点描述"/)
    matches(h,/<meta name="robots" content="index, follow"/)
    assert.doesNotMatch(h,/staging\.invalid|wrong\.invalid|127\.0\.0\.1/)
    assert.ok((await get('/og-image-1200x630.png')).headers.get('content-type')?.startsWith('image/png'))
    const structured = JSON.parse(home.body.match(/<script type="application\/ld\+json">([^<]+)<\/script>/)[1])
    assert.deepEqual([structured['@type'],structured.url,structured.name],['WebSite','https://portal.example.org/','测试服务'])
    matches(head((await get('/?subdomain=private-project')).body),/name="robots" content="noindex, nofollow"/)
    for(const p of ['/status','/sponsor','/report','/acceptable-use','/announcements']) {
      const {body,status}=await get(p); assert.equal(status,200,p)
      matches(head(body),new RegExp('rel="canonical" href="https://portal.example.org'+p+'"'),p)
      assert.ok(tags(html(body),/<h1\b[^>]*>/g).length >= 1,'server heading: '+p)
    }
    for(const [p,title] of [['/pages/guide','配置 DNS'],['/announcements/7','服务更新']]){
      const {body,status}=await get(p,foreign);assert.equal(status,200,p)
      matches(head(body),new RegExp('<title>'+title+' · 测试服务</title>'))
      matches(html(body),/真实文档摘要/);matches(head(body),/property="og:type" content="article"/)
      assert.doesNotMatch(body,/SHOULD_NOT_PUBLISH|DO_NOT_EXPOSE_OWNER/)
    }
    for(const p of ['/pages/missing','/pages/draft','/announcements/404']){
      const r=await get(p);matches(r.body,/name="robots" content="noindex/); assert.doesNotMatch(r.body,/PRIVATE_TITLE/)
      // The existing root Suspense shell can flush HTTP 200 before notFound().
      // In either response mode the missing content must have no canonical and carry noindex.
      assert.ok([200,404].includes(r.status),p);assert.doesNotMatch(head(r.body),/rel="canonical"/,p)
      assert.match(r.body,/没有找到这个页面|NEXT_HTTP_ERROR_FALLBACK;404/,p)
    }
    const streamed=await get('/pages/guide',{'User-Agent':'Googlebot'});matches(html(streamed.body),/<title>配置 DNS · 测试服务<\/title>/);matches(html(streamed.body),/真实文档摘要/)
    const offline=await get('/pages/offline');assert.equal(offline.status,200);matches(offline.body,/name="robots" content="noindex/);assert.doesNotMatch(head(offline.body),/rel="canonical"/)
    for(const p of ['/login','/admin','/dashboard','/plugins','/payment/success','/auth/callback','/whois/user.example','/domain-health']){
      const {headers,body}=await get(p);assert.equal(headers.get('x-robots-tag'),'noindex, nofollow',p)
      matches(head(body),/name="robots" content="noindex, nofollow"/,p);assert.doesNotMatch(head(body),/rel="canonical"/,p)
    }
    const robots=await get('/robots.txt');matches(robots.body,/Sitemap: https:\/\/portal\.example\.org\/sitemap\.xml/);matches(robots.body,/Disallow: \/api\//)
    const xml=await get('/sitemap.xml')
    matches(xml.body,/<loc>https:\/\/portal\.example\.org\/pages\/guide<\/loc>/)
    matches(xml.body,/<loc>https:\/\/portal\.example\.org\/announcements\/7<\/loc>/)
    matches(xml.body,/<lastmod>2026-01-02T03:04:05.000Z<\/lastmod>/)
    assert.doesNotMatch(xml.body,/admin|domain-health|whois|user.zone|login|\/docs<|private|staging.invalid/)
  })
  await app({FRONTEND_URL:'http://localhost:3001'}, async get => {
    matches((await get('/robots.txt')).body,/Disallow: \/(\s|$)/)
    assert.doesNotMatch((await get('/sitemap.xml')).body,/<loc>/)
    const h = head((await get('/')).body);matches(h,/noindex, nofollow/);assert.doesNotMatch(h,/localhost|rel="canonical"|og:url/)
  })
  await app({FRONTEND_URL:'https://preview.example.org',FEOK_INDEXING:'off'},async get=>{
    matches((await get('/robots.txt')).body,/Disallow: \/(\s|$)/)
    assert.doesNotMatch((await get('/sitemap.xml')).body,/<loc>/)
  })
  assert.ok(requests.length && requests.every(r=>r.auth===undefined && r.cookie===undefined))
  assert.ok(requests.filter(r=>r.url.includes('announcements/')).every(r=>r.url.endsWith('?preview=1')))
  console.log('Passed public and private production HTML, canonical/social/JSON-LD, published CMS previews, sitemap, noindex and staging checks; no production traffic.')
} finally { await new Promise(resolve => api.close(resolve)) }
