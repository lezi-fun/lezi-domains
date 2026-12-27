// Local, synthetic domains only. Every API request is intercepted and no
// unmocked write is allowed; this check never calls a DNS/registrar service.
const assert = require('node:assert/strict')
const { chromium } = require('playwright')
const origin = new URL(process.env.FEOK_PREVIEW_ORIGIN || 'http://127.0.0.1:3001')
assert(['localhost', '127.0.0.1', '[::1]'].includes(origin.hostname))

async function exercise(browser, width) {
  const page = await browser.newPage({ viewport: { width, height: 850 }, reducedMotion: 'reduce' })
  const before = ['a.old.test', 'b.old.test']
  const after = ['a.new.test', 'b.new.test']
  const domain = { id: 3, full_domain: 'demo.site.test', root_domain: { domain: 'site.test' },
    registered_at: '2025-01-01T00:00:00Z', is_lifetime: true, status: 'active', subdomain: 'demo',
    use_default_nameservers: false, dns_synced: true, nameservers: JSON.stringify(before) }
  const labels = [
    ['delegation_unconfirmed', '委派尚未确认。请先核对父区的实际 NS，再决定是否重试。'],
    ['parent_acknowledged_child_sync_pending', '父区已接受新的 NS，本站子区仍待核对。'],
    ['domain_cleanup_unconfirmed', '释放或清理结果未确认。请先核对注册商和 DNS，再决定是否重试。'],
  ]
  let reads = 0, writes = 0
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  page.setDefaultTimeout(8000)
  await page.addInitScript(() => { localStorage.setItem('token', 'synthetic'); localStorage.setItem('locale', 'zh-CN') })
  await page.route('**/*', route => {
    const req = route.request(), url = new URL(req.url())
    if (url.origin !== origin.origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    if (req.method() === 'PUT' && url.pathname === '/api/domains/3/nameservers') {
      assert.deepEqual(req.postDataJSON(), { nameservers: after })
      domain.dns_reconciliation = labels[writes++][0]
      domain.dns_synced = false
      if (writes === 2) domain.nameservers = JSON.stringify(after)
      return route.fulfill({ status: 502, json: { code: domain.dns_reconciliation, error: 'mock-private-details' } })
    }
    assert.equal(req.method(), 'GET')
    if (url.pathname === '/api/domains') { reads++; return route.fulfill({ json: { domains: [domain] } }) }
    const json = {
      '/api/public/site-config': { site_name: 'Demo', default_nameservers: before },
      '/api/user/profile': { id: 5, username: 'test', is_admin: false, email_verified: true },
      '/api/user/plugins': { plugins: [] },
    }[url.pathname] || {}
    return route.fulfill({ json })
  })
  const show = () => page.goto(new URL('/domains?d=3', origin).href, { waitUntil: 'domcontentloaded' })
  try {
    await show()
    const ns1 = page.getByRole('textbox', { name: '名称服务器 1', exact: true })
    for (let i = 0; i < 2; i++) {
      await ns1.fill(after[0])
      await page.getByRole('textbox', { name: '名称服务器 2', exact: true }).fill(after[1])
      const n = reads
      await page.getByRole('button', { name: '保存名称服务器', exact: true }).click()
      await page.getByText(labels[i][1], { exact: true }).first().waitFor()
      await page.getByText('DNS 待核对', { exact: true }).waitFor()
      assert(reads > n, 'must re-read, not optimistically claim success')
      assert.equal(writes, i + 1, 'must not automatically replay the write')
      assert(!(await page.locator('body').innerText()).includes('mock-private-details'))
    }
    // Full reload keeps the partial state from readback, independent of a toast.
    await show()
    await page.getByText(labels[1][1], { exact: true }).waitFor()
    assert.equal(await ns1.inputValue(), after[0])
    domain.dns_reconciliation = labels[2][0]
    await show()
    await page.getByText(labels[2][1], { exact: true }).waitFor()
    assert.equal(writes, 2)
    assert.deepEqual(errors, [])
    console.log('Reconciliation OK', width)
  } finally { await page.close() }
}
async function main() {
  const browser = await chromium.launch({ executablePath: process.env.BROWSER_BIN, args: ['--disable-dev-shm-usage', '--no-sandbox'] })
  try { for (const width of [1280, 390]) await exercise(browser, width) } finally { await browser.close() }
}
main().catch(err => { console.error(err); process.exitCode = 1 })
