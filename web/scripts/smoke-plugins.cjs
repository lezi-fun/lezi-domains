// Local production build only. All API requests are intercepted and none
// of these tests can modify a real user, provider or delegation.
const assert = require('node:assert/strict')
const { chromium } = require('playwright')
const origin = new URL(process.env.FEOK_PREVIEW_ORIGIN || 'http://127.0.0.1:3001')
assert(['localhost', '127.0.0.1', '[::1]'].includes(origin.hostname))

async function exercise(page, width) {
  const examples = ['oauth', 'powerdns', 'nameservers', 'cloudflare', 'dnspod'].map(file => require('../../plugins/examples/' + file + '.json'))
  const ns = ['a.dns.test', 'b.dns.test']
  const kinds = ['oauth', 'dns', 'nameservers', 'delegation', 'delegation']
  const admin = examples.map((manifest, i) => ({
    manifest, kind: kinds[i], enabled: true, configured: true, source: 'database', user_enabled: i > 1,
    roots: [], ...(i === 1 || i === 2 ? { nameservers: ns } : {}),
  }))
  const personal = admin.slice(2).map(p => ({ ...p, enabled: p.kind === 'nameservers', configured: p.kind === 'nameservers',
    source: p.kind === 'nameservers' ? 'personal' : 'none' }))
  const domain = { id: 3, full_domain: 'demo.site.test', root_domain: { domain: 'site.test' },
    status: 'active', subdomain: 'demo', use_default_nameservers: true, nameservers: '[]' }
  const log = []
  const errors = []
  page.on('pageerror', err => errors.push(err.message))
  await page.addInitScript(w => {
    if (['/login', '/auth/callback'].includes(location.pathname)) localStorage.removeItem('token')
    else localStorage.setItem('token', 'fixture')
    localStorage.setItem('theme', w < 500 ? 'dark' : 'light')
  }, width)
  await page.route('**/*', route => {
    const req = route.request()
    const url = new URL(req.url())
    if (url.origin !== origin.origin) return route.abort()
    const path = url.pathname
    if (!path.startsWith('/api/')) return route.continue()
    if (req.method() === 'PUT') {
      log.push([path, req.postDataJSON()])
      if (path === '/api/user/plugins/cloudflare/config') {
        Object.assign(personal[1], { source: 'personal', enabled: true, configured: true })
      }
      return route.fulfill({ status: 204 })
    }
    if (path === '/api/admin/plugins' && req.method() === 'POST') {
      const manifest = { ...examples[0], id: 'sample', name: 'Sample' }
      if (!req.postDataBuffer().includes(JSON.stringify(manifest))) return route.abort()
      admin.push({ manifest, kind: 'oauth', configured: false, enabled: false, source: 'none', roots: [] })
      return route.fulfill({ status: 201, json: { id: manifest.id } })
    }
    if (req.method() !== 'GET') return route.abort()
    const json = {
      '/api/public/site-config': { site_name: 'Demo', oauth: { nodeloc: true, github: true },
        default_nameservers: ns, login_plugins: [{ id: 'team-login', name: 'Team ID' }],
        nameserver_plugins: [{ id: 'team-ns', name: 'Team NS', nameservers: ns }] },
      '/api/user/profile': { id: 1, username: 'demo', is_admin: true, domain_quota: 10, email_verified: true },
      '/api/domains': { domains: [domain] },
      '/api/admin/plugins': { can_encrypt: true, plugins: admin, examples, callback_base: origin.origin + '/api/auth/plugins/' },
      '/api/admin/root-domains': { root_domains: [] },
      '/api/user/plugins': { can_encrypt: true, plugins: personal },
      '/api/user/plugins/cloudflare/domains/3/nameservers': { domain: domain.full_domain, nameservers: ns },
    }[path] || {}
    return route.fulfill({ json })
  })
  const go = path => page.goto(new URL(path, origin).href, { waitUntil: 'domcontentloaded' })
  const card = name => page.getByRole('article', { name, exact: true })
  const dialog = page.locator('dialog.plugin-modal[open]')
  const btn = (scope, name) => scope.getByRole('button', { name, exact: true })
  const close = () => btn(dialog, '取消').click()
  async function layout(name) {
    // Let the decorative rim settle before measuring horizontal overflow.
    await page.evaluate(async () => {
      await Promise.allSettled([...document.querySelectorAll('.plugin-card')].flatMap(el =>
        el.getAnimations({subtree: true}).filter(a => a instanceof CSSTransition).map(a => a.finished)))
    })
    const overflow = await page.evaluate(() => [...document.querySelectorAll('html,dialog[open],.plugin-card')].filter(e => e.scrollWidth > e.clientWidth + 2).map(e => [e.nodeName, e.className, e.scrollWidth, e.clientWidth]))
    assert.deepEqual(overflow, [], name + ': ' + JSON.stringify(overflow))
    if (process.env.PLUGIN_SCREENSHOTS) await page.screenshot({path: process.env.PLUGIN_SCREENSHOTS + '/' + name + width + '.png'})
  }
  try {
    await go('/admin/plugins')
    await card('Team ID').waitFor()
    await layout('admin')
    await btn(card('Team ID'), '配置插件').click()
    await dialog.getByText(origin.origin + '/api/auth/plugins/team-login/callback').waitFor()
    await dialog.locator('#plugin-auth').click()
    await page.getByRole('option', { name: 'Client secret POST' }).click()
    assert.equal(await dialog.locator('[name=client_auth]').inputValue(), 'post')
    await close()
    await btn(card('Team NS'), '配置插件').click()
    await dialog.locator('textarea').fill('a.dns.test\n b.dns.test\n')
    await btn(dialog, '保存配置').click()
    await dialog.waitFor({ state: 'hidden' })
    assert.deepEqual(log.pop(), ['/api/admin/plugins/team-ns/config', { nameservers: ns }])
    await btn(page, '上传插件').click()
    await dialog.locator('input[type=file]').setInputFiles({name: 'sample.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify({...examples[0], id: 'sample', name: 'Sample'}))})
    await btn(dialog, '安装插件').click()
    await dialog.getByText(origin.origin + '/api/auth/plugins/sample/callback').waitFor()
    await close()
    await go('/admin/root-domains?plugin=cloudflare')
    await page.locator('#parent_plugin_id').waitFor()
    assert.match(await page.locator('#parent_plugin_id').innerText(), /Cloudflare/)
    await page.locator('#dns_plugin_id').click()
    await page.getByRole('option', {name: 'Edge DNS'}).click()
    assert.match(await page.locator('#dns_plugin_id').innerText(), /Edge DNS/)
    await layout('root')
    await go('/plugins')
    await card('Cloudflare').waitFor()
    await layout('personal')
    assert.equal(await page.getByRole('switch').count(), 0)
    await btn(card('腾讯云 DNSPod'), '配置插件').click()
    await dialog.locator('[name=secret_id]').waitFor()
    assert.equal(await dialog.locator('input[type=password]').inputValue(), '')
    await close()
    await btn(card('Cloudflare'), '配置插件').click()
    await dialog.locator('[name=api_key]').fill('test-key')
    await btn(dialog, '保存配置').click()
    await btn(card('Cloudflare'), '应用到域名').click()
    assert.deepEqual(log.pop(), ['/api/user/plugins/cloudflare/config', {api_key: 'test-key'}])
    const confirm = btn(dialog, '确认更换 NS')
    assert(await confirm.isDisabled())
    await dialog.locator('#ns-source').click()
    await page.getByRole('option', { name: domain.full_domain }).click()
    await dialog.getByText(ns[0], {exact: true}).waitFor()
    assert.equal(log.length, 0)
    assert(await confirm.evaluate(async el => {
      await Promise.allSettled(el.getAnimations().map(animation => animation.finished))
      const sample = document.createElement('span')
      sample.style.color = 'var(--on-button)'
      el.append(sample)
      const readable = getComputedStyle(el).color === getComputedStyle(sample).color
      sample.remove()
      return readable
    }), 'Confirmation should use the primary button foreground')
    await layout('preview')
    await confirm.click()
    await dialog.waitFor({ state: 'hidden' })
    assert.deepEqual(log.pop(), ['/api/domains/3/nameservers', { user_plugin_id: 'cloudflare', nameservers: ns }])
    await go('/domains?d=3')
    await page.locator('.y-seg button[aria-pressed=false]').first().click()
    await btn(page, '使用插件设置 NS').click()
    await dialog.locator('#ns-source').click()
    await page.getByRole('option', { name: 'Team NS · 站点' }).click()
    await confirm.click()
    await dialog.waitFor({ state: 'hidden' })
    assert.deepEqual(log.pop(), ['/api/domains/3/nameservers', {plugin_id: 'team-ns', nameservers: ns}])
    await go('/login')
    await page.locator('a[href="/api/auth/plugins/team-login"]').waitFor()
    await layout('login')
    await page.evaluate(() => sessionStorage.setItem('feok-next-return', '/plugins'))
    await go('/auth/callback#token=fixture-oauth')
    await page.waitForURL(origin.origin + '/plugins')
    await card('Cloudflare').waitFor()
    assert.equal(await page.evaluate(() => localStorage.getItem('token')), 'fixture-oauth')
    assert.deepEqual(errors, [])
    console.log('Plugins OK', width)
  } catch (err) {
    console.error(page.url(), errors, (await page.locator('body').innerText()).slice(-450))
    throw err
  }
}
async function main() {
  const browser = await chromium.launch({ executablePath: process.env.BROWSER_BIN, args: ['--disable-dev-shm-usage'] })
  try {
    for (const width of [1440, 1024, 390]) {
      const page = await browser.newPage({ viewport: { width, height: 880 } })
      page.setDefaultTimeout(6500)
      await exercise(page, width)
      await page.close()
    }
  } finally { await browser.close() }
}
main().catch(e => { console.error(e); process.exitCode = 1 })
