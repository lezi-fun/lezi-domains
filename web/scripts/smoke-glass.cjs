// Run against the local production build with Playwright and optionally BROWSER_BIN.
const assert = require('node:assert/strict')
const { chromium } = require('playwright')
const origin = new URL(process.env.FEOK_PREVIEW_ORIGIN || 'http://127.0.0.1:3001')
assert(['localhost', '127.0.0.1', '[::1]'].includes(origin.hostname))

async function fixture(page) {
  await page.route('**/*', route => {
    const url = new URL(route.request().url())
    if (url.origin !== origin.origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    assert.equal(route.request().method(), 'GET')
    const json = {
      '/api/public/root-domains': { root_domains: [{ id: 1, domain: 'feok.test', is_free: true }] },
      '/api/public/stats': { total_domains: 12, total_users: 8 },
      '/api/user/profile': { id: 1, username: 'demo', is_admin: true, domain_quota: 10 },
      '/api/domains': { domains: [] },
      '/api/admin/domains': { domains: [], total: 0 },
      '/api/admin/root-domains': { root_domains: [] },
      '/api/admin/dashboard-stats': { total_domains: 12, total_users: 8, total_revenue: 0 },
    }[url.pathname] || {}
    return route.fulfill({ json })
  })
}

// Wait for pointer writes and finite transitions only. A held card keeps breathing.
async function surface(card) {
  return card.evaluate(async el => {
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))
    const transitions = el.getAnimations({ subtree: true }).filter(a => a instanceof CSSTransition)
    await Promise.allSettled(transitions.map(a => a.finished))
    const face = getComputedStyle(el, '::after')
    const matrix = face.transform === 'none' ? new DOMMatrix() : new DOMMatrix(face.transform)
    return {
      state: el.dataset.glass, tilt: matrix.m13, scale: matrix.m11, light: face.backgroundImage,
      rim: getComputedStyle(el, '::before').backgroundImage, body: getComputedStyle(el).transform,
      strength: Number(face.getPropertyValue('--glass-light')), animation: face.animationName,
    }
  })
}

async function desktop(page) {
  await page.goto(origin.href)
  await page.locator('.hero-visual button:enabled').waitFor()
  await page.evaluate(() => document.fonts.ready)
  const card = page.locator('.feature').nth(1)
  await card.evaluate(el => el.scrollIntoView({ block: 'center', behavior: 'instant' }))
  const box = await card.boundingBox()
  const move = (x, y) => page.mouse.move(box.x + x * box.width, box.y + y * box.height)
  await move(.15, .1)
  const left = await surface(card)
  await move(.85, .85)
  const right = await surface(card)
  assert(left.tilt * right.tilt < 0)
  assert.notEqual(left.light, right.light)
  assert.notEqual(left.rim, right.rim)
  assert.equal(right.body, 'none')
  assert.deepEqual(await card.boundingBox(), box)

  await page.mouse.down()
  const pressed = await surface(card)
  assert.equal(pressed.state, 'press')
  assert(pressed.scale < 1 && pressed.tilt * right.tilt < 0)
  assert(pressed.strength > right.strength)
  assert.notEqual(pressed.animation, 'none')
  await move(.08, .995)
  const dragged = await surface(card)
  assert.equal(dragged.state, 'press')
  assert(dragged.tilt * pressed.tilt < 0)
  await page.mouse.up()
  const released = await surface(card)
  assert.equal(released.state, 'hover')
  assert(released.scale > 1)
  await move(.5, -.12)
  const idle = await surface(card)
  assert.equal(idle.state, undefined)
  assert.equal(idle.tilt, 0)
  assert.equal(idle.strength, 0)

  await move(.2, .3)
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await move(.8, .6)
  const reduced = await surface(card)
  assert.equal(reduced.state, undefined)
  assert.equal(reduced.tilt, 0)
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  await page.locator('#home-domain').click()
  await page.keyboard.type('demo')
  assert.equal(await page.locator('#home-domain').inputValue(), 'demo')
  assert.equal((await surface(page.locator('.search-frame'))).tilt, 0)
  await page.locator('.search-frame [role="combobox"]').click()
  await page.getByRole('listbox').waitFor()
  await page.keyboard.press('Escape')

  await page.evaluate(() => {
    localStorage.setItem('token', 'fixture')
    localStorage.setItem('theme', 'light')
  })
  for (const [path, selector] of [['/dashboard', '.stat'], ['/admin', '.metric-card'], ['/admin', '.y-link-tile']]) {
    if (new URL(page.url()).pathname !== path) await page.goto(new URL(path, origin).href)
    const tile = page.locator(selector).first()
    await tile.hover({ position: { x: 25, y: 22 } })
    assert.notEqual((await surface(tile)).tilt, 0, selector)
    await page.evaluate(() => window.dispatchEvent(new Event('blur')))
    assert.equal((await surface(tile)).state, undefined)
  }

  // The first pointer movement on a streamed route can precede passive effects.
  await page.locator('.y-link-tile[href="/admin/domains"]').click()
  const table = page.locator('section.y-panel').first()
  await table.hover({ position: { x: 10, y: 30 } })
  await page.waitForFunction(() => !document.documentElement.matches(':active-view-transition'))
  const panel = await surface(table)
  assert.equal(panel.state, 'hover')
  assert.equal(panel.tilt, 0)
  assert(panel.strength > 0)
}

async function touch(page) {
  await page.goto(origin.href)
  await page.locator('.hero-visual button:enabled').waitFor()
  const card = page.locator('.feature').first()
  await card.evaluate(el => el.scrollIntoView({ block: 'center', behavior: 'instant' }))
  const { x, y } = await card.boundingBox()
  const client = await page.context().newCDPSession(page)
  const finger = (type, dy) => client.send('Input.dispatchTouchEvent', {
    type, touchPoints: dy == null ? [] : [{ x: x + 55, y: y + dy }],
  })
  await finger('touchStart', 72)
  const held = await surface(card)
  assert.equal(held.state, 'touch')
  assert.equal(held.tilt, 0)
  const start = await page.evaluate(() => scrollY)
  await finger('touchMove', 126)
  await finger('touchMove', 176)
  await finger('touchEnd')
  await page.waitForFunction(before => scrollY < before, start)
  assert.equal((await surface(card)).state, undefined)
  assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
}

async function run() {
  const browser = await chromium.launch({ executablePath: process.env.BROWSER_BIN, args: ['--disable-dev-shm-usage'] })
  try {
    for (const [test, width, height] of [[desktop, 1360, 830], [touch, 390, 844]]) {
      const page = await browser.newPage({ viewport: { width, height }, isMobile: test === touch, hasTouch: test === touch })
      const errors = []
      page.on('pageerror', error => errors.push(error.message))
      await fixture(page)
      await test(page)
      assert.deepEqual(errors, [])
      console.log('Glass OK', test.name)
      await page.close()
    }
  } finally { await browser.close() }
}
run().catch(error => { console.error(error); process.exitCode = 1 })
