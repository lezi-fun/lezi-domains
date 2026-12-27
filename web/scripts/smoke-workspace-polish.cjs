// Loopback-only production frontend regression. All API replies are fixture data;
// a request that could change an order, user, or provider is rejected.
const assert = require('node:assert/strict')
const { chromium } = require('playwright')
const origin = new URL(process.env.FEOK_PREVIEW_ORIGIN || 'http://127.0.0.1:3107')
assert(['127.0.0.1', 'localhost', '[::1]'].includes(origin.hostname))
const delay = ms => new Promise(resolve => setTimeout(resolve, ms))

async function exercise(browser, width, english, reduced) {
  const page = await browser.newPage({ viewport: { width, height: 860 },
    reducedMotion: reduced ? 'reduce' : 'no-preference' })
  page.setDefaultTimeout(9000)
  const say = (zh, en) => english ? en : zh
  const errors = []
  const mutations = []
  const orderQueries = []
  let ordersFail = true
  let healthFail = true
  let statsFail = true
  let pendingFail = true
  let adminFail = true
  const longDomain = 'long-domain-name-for-mobile-wrapping-fixture-0123456789.example.test'
  const order = { id: 1, full_domain: longDomain, order_number: 'ORDER-2026-TEST-0001', status: 'pending',
    years: 2, created_at: '2026-12-27T01:00:00Z', expires_at: '2030-12-27T01:00:00Z', final_price: 24,
    base_price: 30, discount_amount: 6 }
  page.on('pageerror', error => errors.push(error.message))
  await page.addInitScript(({ width, english }) => {
    if (location.protocol !== 'http:' && location.protocol !== 'https:') return
    localStorage.setItem('token', 'fixture-only')
    localStorage.setItem('locale', english ? 'en-US' : 'zh-CN')
    localStorage.setItem('theme', width === 1440 ? 'light' : 'dark')
  }, {width, english})
  await page.route('**/*', async route => {
    const url = new URL(route.request().url())
    if (url.origin !== origin.origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    if (route.request().method() !== 'GET') { mutations.push(url.pathname); return route.abort() }
    const path = url.pathname
    const fail = () => route.fulfill({status: 503, json: {error: 'fixture unavailable'}})
    if (path === '/api/orders') {
      const status = url.searchParams.get('status') || ''
      const n = Number(url.searchParams.get('page') || 1)
      orderQueries.push([status, n])
      if (ordersFail) { ordersFail = false; return fail() }
      if (status === 'paid') {
        await delay(250)
        return route.fulfill({json: {orders: [{...order, id: 2, full_domain: 'paid.example.test', status: 'paid'}], total: 1}}).catch(() => {})
      }
      return route.fulfill({json: {orders: status === 'expired' ? [] : [order], total: status ? 1 : 21}})
    }
    if (path === '/api/public/domain-health' && healthFail) { healthFail = false; return fail() }
    if (path === '/api/public/health-statistics' && statsFail) { statsFail = false; return fail() }
    if (path === '/api/public/pending-domains' && pendingFail) { pendingFail = false; return fail() }
    if (path === '/api/admin/dashboard-stats' && adminFail) { adminFail = false; return fail() }
    const json = {
      '/api/public/site-config': { site_name: 'Demo', currency_symbol: '¥' },
      '/api/user/profile': { id: 1, username: 'fixture', is_admin: true, domain_quota: 10, email_verified: true },
      '/api/domains': {domains: []},
      '/api/public/domain-health': {health_reports: [{domain_id: 1, domain_name: longDomain,
        overall_health: 'healthy', http_status: 'online', dns_status: 'resolved', ssl_status: 'valid',
        safe_browsing_status: 'safe', virustotal_status: 'clean', uptime_percentage: 99.9}],
        pagination: {page: 1, page_size: 20, total: 1, total_pages: 1}},
      '/api/public/health-statistics': {total_domains: 15, healthy_domains: 12, degraded_domains: 2, down_domains: 1},
      '/api/public/pending-domains': {pending_domains: [{id: 1, full_domain: 'held.example.test', status: 'healthy', root_domain: {domain: 'example.test'}}],
        pagination: {page: 1, per_page: 50, total: 81, total_pages: 2}},
      '/api/admin/dashboard-stats': {total_users: 31, total_domains: 22, total_revenue: 12.5},
    }[path] || {}
    return route.fulfill({json})
  })
  const go = path => page.goto(new URL(path, origin).href, {waitUntil: 'domcontentloaded'})
  const body = path => page.locator('.portal[data-path="' + path + '"]')
  const retry = scope => scope.getByRole('button', { name: say('重新加载', 'Retry'), exact: true })
  const failure = scope => scope.getByText(say('暂时无法加载数据', 'Could not load data'), {exact: true})
  async function layout(label) {
    // Wait for finite glass/view/dialog transitions before measuring or taking a screenshot.
    if (!reduced) await delay(400)
    const bad = await page.evaluate(() => [...document.querySelectorAll('html, dialog[open], [class*=orderFilters], [class*=orderRows] li')]
      .filter(el => el.scrollWidth > el.clientWidth + 3)
      .map(el => [el.nodeName, el.className, el.scrollWidth, el.clientWidth]))
    if (bad.length) console.error(await page.evaluate(() => [...document.querySelectorAll('body *')].map(el => ({ node: el.nodeName, c: String(el.className).slice(0, 150), right: el.getBoundingClientRect().right, width: el.clientWidth, scroll: el.scrollWidth })).filter(el => el.right > innerWidth + 3 && el.width > 0).slice(0,25)))
    assert.deepEqual(bad, [], label + ' at ' + width)
    if (process.env.POLISH_SCREENSHOTS) await page.screenshot({path: process.env.POLISH_SCREENSHOTS + '/' + label + '-' + width + '.png'})
  }
  try {
    await go('/orders')
    const orders = body('/orders')
    await failure(orders).waitFor()
    assert.equal(await orders.getByText(say('还没有订单', 'No orders yet'), {exact: true}).count(), 0)
    await retry(orders).click()
    const filter = orders.getByRole('group', {name: say('订单状态筛选', 'Filter by order status')})
    const details = () => orders.getByRole('button', {name: say('查看详情', 'View details'), exact: true}).filter({visible:true})
    await details().waitFor()
    await layout('orders')
    for (const el of await filter.getByRole('button').all()) assert((await el.boundingBox()).height >= (width <= 640 ? 44 : 42))
    const opener = details()
    await opener.click()
    const dialog = page.locator('dialog[open]')
    await dialog.getByRole('heading', {name: say('订单详情', 'Order details')}).waitFor()
    assert(await dialog.evaluate(el => el.matches(':modal') && el.contains(document.activeElement)))
    if (reduced) assert.equal(await dialog.evaluate(el => getComputedStyle(el).animationName), 'none')
    await layout('order-detail')
    await page.keyboard.press('Escape')
    await dialog.waitFor({state:'hidden'})
    assert(await opener.evaluate(el => el === document.activeElement), 'native dialog should restore focus')
    await orders.getByRole('button', {name: say('下一页', 'Next'), exact: true}).click()
    await details().waitFor()
    assert.deepEqual(orderQueries.at(-1), ['', 2])
    const paid = filter.getByRole('button', {name: say('已支付', 'Paid'), exact: true})
    const expired = filter.getByRole('button', {name: say('已过期', 'Expired'), exact: true})
    await paid.click()
    await expired.click()
    await orders.getByText(say('没有符合条件的订单', 'No matching orders'), {exact:true}).waitFor()
    await delay(300)
    assert.deepEqual(orderQueries.at(-1), ['expired', 1])
    assert.equal(await orders.getByText('paid.example.test', {exact:true}).count(), 0)
    await orders.getByRole('button', {name: say('查看全部订单', 'View all orders'), exact:true}).click()
    await details().waitFor()
    assert.deepEqual(orderQueries.at(-1), ['', 1])
    assert.equal(mutations.length, 0)

    await go('/domain-health')
    const health = body('/domain-health')
    await failure(health).first().waitFor()
    await retry(health).first().click()
    await retry(health).click()
    await health.getByText('15', {exact:true}).waitFor()
    await health.getByText('99.9%', {exact:true}).waitFor()
    assert.equal(await failure(health).count(), 0)
    await layout('health')

    await go('/pending-domains')
    const pending = body('/pending-domains')
    await failure(pending).waitFor()
    await retry(pending).click()
    await pending.getByText('held.example.test', {exact:true}).waitFor()
    await pending.getByText('81', {exact:true}).waitFor()
    await pending.getByText(say('本页健康', 'Healthy on this page'), {exact:true}).waitFor()
    await layout('pending')

    await go('/admin')
    const admin = body('/admin')
    await failure(admin).waitFor()
    assert.equal(await admin.locator('.metric-card').getByText('—', {exact:true}).count(), 3)
    await retry(admin).click()
    await admin.locator('.metric-card').getByText('31', {exact:true}).waitFor()
    await layout('admin')
    assert.deepEqual(errors, [])
    assert.deepEqual(mutations, [])
    console.log('Workspace polish OK', width, english ? 'en' : 'zh', reduced ? 'reduced-motion' : 'normal-motion')
  } catch (err) {
    console.error(page.url(), errors, (await page.locator('body').innerText()).slice(-1000))
    throw err
  } finally { await page.close() }
}

;(async () => {
  const browser = await chromium.launch({executablePath: process.env.BROWSER_BIN, args: ['--disable-dev-shm-usage']})
  try {
    if (process.env.POLISH_DESKTOP_ONLY !== '1') {
      await exercise(browser, 320, false, true)
      await exercise(browser, 390, true, false)
    }
    await exercise(browser, 1440, false, false)
  } finally { await browser.close() }
})().catch(error => { console.error(error); process.exitCode = 1 })
