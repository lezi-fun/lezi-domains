// Run via TestOAuthConsentBrowser with a production Next build on a loopback port.
// FEOK_SCREENSHOTS optionally saves views with a synthetic local account.
const assert = require('node:assert/strict')
const { mkdirSync } = require('node:fs')
const path = require('node:path')
const { createHash } = require('node:crypto')
const { chromium } = require(process.env.FEOK_PLAYWRIGHT_MODULE || 'playwright')
const origin = process.argv[2], callback = 'https://mail.example.test/complete'
assert.equal(new URL(origin).hostname, '127.0.0.1')
const state = 'browser fixture + &', verifier = 'browser-fixture-only-verifier-0123456789-abcdefghijklmnopqrstuvwxyz'
const params = new URLSearchParams({ client_id: 'lezi-mail', redirect_uri: callback, response_type: 'code', state,
  code_challenge_method: 'S256', code_challenge: createHash('sha256').update(verifier).digest('base64url') })
const url = (path, q = params) => origin + path + '?' + q
const deferred = () => { let resolve; const promise = new Promise(r => { resolve = r }); return { resolve, promise } }

async function main() {
  const browser = await chromium.launch({ executablePath: process.env.BROWSER_BIN || undefined, headless: true, args: ['--no-sandbox','--disable-dev-shm-usage','--disable-background-networking'] })
  try {
    const ctx = await browser.newContext({ viewport: { width: 1280, height: 840 }, serviceWorkers: 'block', reducedMotion: 'reduce' })
    await ctx.route('**/*', r => {
      const u = new URL(r.request().url())
      if (u.origin === origin) return r.continue()
      if (u.origin + u.pathname === callback) return r.fulfill({ contentType: 'text/html', body: '<title>Local synthetic callback</title>' })
      return r.abort()
    })
    const page = await ctx.newPage()
    page.setDefaultTimeout(8000)
    const jsErrors = []
    page.on('pageerror', e => jsErrors.push(e.message))
    const card = page.locator('[data-consent-state="ready"]')
    await page.goto(url('/api/oauth/authorize'))
    await page.locator('input[name=email]').fill('tier@example.com')
    await page.locator('input[name=password]').fill('oauth-browser-fixture')
    await page.getByRole('button', { name: '使用邮箱登录' }).click()
    await card.waitFor()
    assert.equal(new URL(page.url()).searchParams.get('state'), state)
    assert.equal(await card.locator('h1').textContent(), '登录到 乐子 Mail')
    assert.equal(await card.locator('.consent-account strong').textContent(), 'tieruser')
    assert.equal(await card.locator('li').count(), 4)
    assert.equal(await card.locator('.consent-return bdi').textContent(), 'mail.example.test')

    async function screenshot(name) {
      if (!process.env.FEOK_SCREENSHOTS) return
      mkdirSync(process.env.FEOK_SCREENSHOTS, { recursive:true })
      await page.screenshot({ path:path.join(process.env.FEOK_SCREENSHOTS,name+'.png'), fullPage:true, animations:'disabled' })
    }
    for (const [w,h,theme,locale] of [[1280,840,'dark','zh-CN'],[768,920,'light','en-US'],[390,844,'light','zh-CN'],[320,690,'dark','en-US']]) {
      await page.setViewportSize({width:w,height:h})
      await page.emulateMedia({reducedMotion:w===1280 ? 'no-preference' : 'reduce'})
      await page.evaluate(([theme,locale])=>{ localStorage.setItem('theme',theme);localStorage.setItem('locale',locale) },[theme,locale])
      await page.reload(); await card.waitFor()
      await page.waitForFunction(([theme,locale]) => document.documentElement.dataset.theme === theme && document.documentElement.lang === locale, [theme,locale])
      assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth <= innerWidth), 'horizontal overflow '+w)
      const [cancel,allow] = await card.getByRole('button').all()
      for (const button of [cancel, allow]) assert.ok((await button.boundingBox()).height >= 44)
      const cols = await card.locator('.consent-grid').evaluate(el=>getComputedStyle(el).gridTemplateColumns.trim().split(/\s+/).length)
      assert.equal(cols, w<=390 ? 1 : 2)
      const animation = await card.locator('.consent-grid').evaluate(el=>getComputedStyle(el).animationName)
      assert.equal(animation,w===1280 ? 'consent-in' : 'none')
      if (w===1280 || w===390) await screenshot(w===1280 ? 'FEOK-OAuth-desktop-dark' : 'FEOK-OAuth-mobile-light')
    }
    // For pending-state checks, delay the outgoing request but let the real handler decide.
    async function decision(kind) {
      const hold = deferred(), arrived = deferred()
      let posts=0
      const pattern = '**/api/oauth/authorize'
      const handler = async route => { posts++; arrived.resolve(); await hold.promise; return route.continue() }
      await page.route(pattern,handler)
      const label = kind==='approve' ? 'Allow and continue' : 'Cancel'
      const pending = kind==='approve' ? 'Authorizing' : 'Cancelling'
      const action = card.getByRole('button',{name:label, exact:true})
      if (kind==='deny') { await action.focus(); await page.keyboard.press('Enter') }
      else await action.click()
      await arrived.promise
      assert.ok(await card.getByRole('button',{name:pending,exact:true}).isDisabled())
      assert.ok((await card.getByRole('button').all()).length===2)
      for (const btn of await card.getByRole('button').all()) { assert.ok(await btn.isDisabled()); await btn.evaluate(el=>el.click()) }
      assert.equal(await card.getByRole('status').count(),1)
      hold.resolve()
      await page.waitForURL(u=>u.origin+u.pathname===callback)
      assert.equal(posts,1)
      await page.unroute(pattern,handler)
      const callbackParams = new URL(page.url()).searchParams
      assert.equal(callbackParams.get('state'),state)
      if (kind==='deny') {
        assert.equal(callbackParams.get('error'),'access_denied'); assert.equal(callbackParams.get('code'),null)
      } else {
        assert.ok(callbackParams.get('code'))
        const token = await page.request.post(origin+'/api/oauth/token',{
          headers:{Authorization:'Basic '+Buffer.from('lezi-mail:test-secret-test-secret-test-secret-0123456789').toString('base64')},
          form:{grant_type:'authorization_code',code:callbackParams.get('code'),redirect_uri:callback,code_verifier:verifier} })
        assert.equal(token.status(),200)
        const info = await page.request.get(origin+'/api/oauth/userinfo',{headers:{Authorization:'Bearer '+(await token.json()).access_token}})
        assert.equal(info.status(),200)
        const data=await info.json(); assert.equal(data.username,'tieruser'); assert.equal(data.domain_quota,13); assert.ok(!('email' in data))
      }
    }
    await decision('deny')
    const noEmail = new URLSearchParams(params); noEmail.set('scope','openid')
    await page.goto(url('/api/oauth/authorize',noEmail)); await card.waitFor()
    assert.equal(await card.locator('li').count(),3); assert.equal(await card.getByText('Email address',{exact:true}).count(),0)
    await decision('approve')
    // A known-looking client name/URL is not evidence of validation. Server must decide.
    const invalid = new URLSearchParams(params); invalid.set('client_id','unregistered-test-app')
    await page.goto(url('/oauth/authorize',invalid))
    await page.getByRole('heading',{name:'Invalid sign-in request'}).waitFor()
    assert.equal(await card.getByRole('button',{name:'Allow and continue'}).count(),0)
    assert.equal(new URL(page.url()).origin,origin)
    await page.goto(origin+'/oauth/authorize')
    await page.getByRole('heading',{name:'Invalid sign-in request'}).waitFor()
    assert.equal(await page.locator('.consent-card button').count(),0)
    // An unavailable profile should never make a permission decision on an unknown account.
    await page.route('**/api/user/profile', r=>r.abort())
    await page.goto(url('/api/oauth/authorize'))
    await page.getByRole('heading',{name:'Could not confirm your account'}).waitFor()
    assert.equal(await page.getByRole('button',{name:'Allow and continue'}).count(),0)
    await page.unroute('**/api/user/profile')
    await page.getByRole('button',{name:'Reload',exact:true}).click()
    await card.waitFor()
    assert.deepEqual(jsErrors,[])
    // Admin access requires real login and current database-backed role.
    await page.goto(origin+'/admin/oauth-applications')
    await page.getByText('Administrator access required.',{exact:true}).waitFor()
    await page.evaluate(()=>{localStorage.removeItem('token');localStorage.setItem('locale','en-US');localStorage.setItem('theme','dark')})
    await page.reload()
    await page.locator('input[name=email]').fill('admin-oauth@example.test')
    await page.locator('input[name=password]').fill('oauth-browser-fixture')
    await page.getByRole('button',{name:'Sign in with email'}).click()
    await page.getByRole('heading',{name:'OAuth applications',exact:true}).waitFor()
    await page.getByText('Environment',{exact:true}).waitFor()
    await page.setViewportSize({width:1280,height:860})
    await page.getByRole('button',{name:'Create application',exact:true}).click()
    const modal=page.locator('.oauth-admin-dialog')
    await modal.locator('input:not([type=checkbox])').first().fill('Example Studio')
    await modal.getByRole('button',{name:'globe',exact:true}).click()
    await modal.locator('textarea').fill(callback)
    await screenshot('FEOK-OAuth-admin-create')
    await modal.getByRole('button',{name:'Create and generate secret',exact:true}).click()
    await modal.getByRole('heading',{name:'Save your new client secret'}).waitFor()
    let secret=await modal.locator('input[type=password]').inputValue()
    assert.equal(secret.length,43)
    const client=await modal.locator('code').first().textContent()
    assert.ok(client.startsWith('app_'))
    await modal.getByRole('button',{name:'Saved, close'}).click()
    const appRow=page.locator('.oauth-app-row').filter({hasText:'Example Studio'})
    await appRow.waitFor()
    assert.ok(!(await page.locator('.oauth-admin-list').textContent()).includes(secret))
    await screenshot('FEOK-OAuth-admin-desktop')
    await page.setViewportSize({width:390,height:844})
    await page.evaluate(()=>{localStorage.setItem('theme','light');localStorage.setItem('locale','zh-CN')})
    await page.reload()
    await page.getByRole('heading',{name:'OAuth 应用',exact:true}).waitFor()
    await appRow.waitFor()
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth))
    await screenshot('FEOK-OAuth-admin-mobile')
    // Real registered-client consent: openid only should disclose unique account ID.
    const managed=new URLSearchParams(params);managed.set('client_id',client);managed.set('scope','openid')
    await page.goto(url('/api/oauth/authorize',managed));await card.waitFor()
    await card.getByRole('heading',{name:'登录到 Example Studio'}).waitFor()
    assert.equal(await card.locator('li').count(),1)
    await card.getByRole('button',{name:'取消',exact:true}).click()
    await page.waitForURL(u=>u.origin+u.pathname===callback)
    assert.equal(new URL(page.url()).searchParams.get('error'),'access_denied')
    await page.goto(url('/api/oauth/authorize',managed));await card.waitFor()
    await card.getByRole('button',{name:'授权并继续',exact:true}).click()
    await page.waitForURL(u=>u.origin+u.pathname===callback)
    const issued=new URL(page.url()).searchParams.get('code')
    assert.ok(issued)
    const exchange=async()=>page.request.post(origin+'/api/oauth/token',{headers:{Authorization:'Basic '+Buffer.from(client+':'+secret).toString('base64')},form:{grant_type:'authorization_code',code:issued,redirect_uri:callback,code_verifier:verifier}})
    let tokenResponse=await exchange();assert.equal(tokenResponse.status(),200)
    const auth=(await tokenResponse.json()).access_token
    const userinfo=async()=>page.request.get(origin+'/api/oauth/userinfo',{headers:{Authorization:'Bearer '+auth}})
    let identity=await userinfo();assert.equal(identity.status(),200);assert.equal(Object.keys(await identity.json()).length,2)
    await page.goto(origin+'/admin/oauth-applications');await appRow.waitFor()
    await appRow.getByRole('button',{name:'管理',exact:true}).click()
    await modal.locator('input:not([type=checkbox])').first().fill('Example Studio 2')
    await modal.getByRole('button',{name:'保存配置',exact:true}).click()
    const edited=page.locator('.oauth-app-row').filter({hasText:'Example Studio 2'})
    await edited.waitFor();assert.equal((await userinfo()).status(),200)
    await edited.getByRole('button',{name:'轮换密钥',exact:true}).click()
    await modal.getByRole('button',{name:'确认轮换',exact:true}).click()
    await modal.getByRole('heading',{name:'保存新的客户端密钥'}).waitFor()
    const rotated=await modal.locator('input[type=password]').inputValue()
    assert.notEqual(rotated,secret)
    await modal.getByRole('button',{name:'已保存，关闭',exact:true}).click()
    assert.equal((await userinfo()).status(),401)
    assert.equal((await exchange()).status(),401)
    await edited.getByRole('button',{name:'管理',exact:true}).click()
    await modal.getByLabel('启用应用',{exact:true}).uncheck()
    await modal.getByRole('button',{name:'保存配置',exact:true}).click()
    await edited.getByText('已停用',{exact:true}).waitFor()
    await page.goto(url('/oauth/authorize',managed))
    await page.getByRole('heading',{name:'无法打开授权请求'}).waitFor()
    assert.deepEqual(jsErrors,[])
    console.log('Managed OAuth browser: non-admin denied, real admin sign-in, create, exact registered branding and openid disclosure, deny/approve+exchange, cosmetic edit, rotate, disable, mobile and desktop.')
    console.log('Real Go + Next + Chromium: signed-out return; 4 width/theme/locale combinations; scoped disclosures; approve+PKCE+userinfo; denial; double submit; invalid/unknown-account recovery.')
  } finally { await browser.close() }
}
main().catch(e=>{console.error(e);process.exitCode=1})
