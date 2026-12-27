// Local production build, entirely synthetic auth API/profile responses.
// A challenge token is not a session; verify its exact provider and code.
const assert = require('node:assert/strict')
const { chromium } = require('playwright')
const origin = new URL(process.env.FEOK_PREVIEW_ORIGIN || 'http://127.0.0.1:3001')
assert.equal(origin.protocol,'http:')
assert(['localhost','127.0.0.1','[::1]'].includes(origin.hostname))
const challenge='challenge-fixture-not-a-session'
const sessionToken='verified-session-fixture'
const base='/api/auth/plugins/noxc-login/email-code'
const callback='/login?next=%2Forders#oauth_email_challenge='+encodeURIComponent(challenge)+'&provider=noxc-login'
async function exercise(page,width) {
  const writes=[],errors=[]
  let allowCode=false,allowResend=false,normalUnverified=false,resendOrdinary=false
  page.on('pageerror',e=>errors.push(e.message))
  await page.addInitScript(({theme})=>{localStorage.setItem('theme',theme);localStorage.removeItem('locale')},{theme:width===1280?'light':'dark'})
  await page.route('**/*',async route=>{
    const req=route.request(),u=new URL(req.url()),p=u.pathname,m=req.method()
    if(u.origin!==origin.origin)return route.abort()
    if(!p.startsWith('/api/'))return route.continue()
    if(m==='POST'){
      const body=req.postDataJSON()||{}
      writes.push({path:p,body})
      if(p===base){
        assert.equal(body.challenge,challenge)
        if(!allowCode)return route.fulfill({status:400,json:{error:'测试：验证码不正确。'}})
        assert.equal(body.code,'012345')
        return route.fulfill({json:{token:sessionToken}})
      }
      if(p===base+'/resend'){
        assert.deepEqual(body,{challenge})
        return allowResend?route.fulfill({json:{ok:true}}):route.fulfill({status:500,json:{error:'测试：验证码发送失败。'}})
      }
      if(p==='/api/auth/login'){
        assert.equal(body.email,'fixture@example.test')
        return route.fulfill({json:{token:'ordinary-fixture',user:{email_verified:!normalUnverified}}})
      }
      if(p==='/api/user/resend-verification')return route.fulfill({status:resendOrdinary?200:429,json:resendOrdinary?{ok:true}:{error:'测试：发送频率过高。'}})
      if(p==='/api/auth/forgot-password')return route.fulfill({json:{}})
      if(p==='/api/auth/verify-email')return route.fulfill({status:400,json:{error:'invalid'}})
      if(p==='/api/auth/register')return route.fulfill({json:{email_verification_sent:false}})
      return route.abort()
    }
    const data={
      '/api/public/site-config':{site_name:'乐子Domain',oauth:{nodeloc:false,github:true},login_plugins:[{id:'noxc-login',name:'Noxc'}]},
      '/api/user/profile':{id:1,username:'fixture',is_admin:false,domain_quota:5,email_verified:true},
      '/api/orders':{orders:[]}
    }
    if(p==='/api/user/profile')assert(['Bearer '+sessionToken,'Bearer ordinary-fixture'].includes(req.headers().authorization))
    return route.fulfill({json:data[p]||{}})
  })
  const go=p=>page.goto(origin.origin+p,{waitUntil:'domcontentloaded'})
  const card=page.locator('.account-card')
  const toast=page.locator('.account-notice')
  const input=page.locator('input[name=code]')
  const verify=page.getByRole('button',{name:'验证并登录',exact:true})
  const resend=page.getByRole('button',{name:/重新发送验证码/})
  const flush=async()=>{await page.waitForTimeout(280)}
  await page.clock.install()
  await go(callback)
  await input.waitFor()
  await toast.waitFor()
  assert.equal(await toast.locator('strong').innerText(),'邮箱尚未在服务商处验证')
  assert.equal(await page.evaluate(()=>location.hash),'')
  assert.equal(await page.evaluate(()=>localStorage.getItem('token')),null)
  assert.equal(writes.length,0)
  assert.equal(await page.getByText('忘记密码？',{exact:true}).count(),0)
  assert.equal(await page.getByText('创建账户',{exact:true}).count(),0)
  assert(await resend.isDisabled())
  if(width===320) assert.equal(await toast.evaluate(el=>getComputedStyle(el).animationName),'none')
  await flush()
  if (width===390 && process.env.FEOK_AUTH_SCREEN_DIR) await page.screenshot({path:process.env.FEOK_AUTH_SCREEN_DIR+'/feok-auth-notice-mobile.png',animations:'disabled'})
  const before=await input.boundingBox()
  await page.clock.fastForward(4600);await page.clock.fastForward(300)
  await toast.waitFor({state:'detached'})
  assert(await card.getByText(/完成首次登录/).count())
  const after=await input.boundingBox()
  if (width===390 && process.env.FEOK_AUTH_SCREEN_DIR) await page.screenshot({path:process.env.FEOK_AUTH_SCREEN_DIR+'/feok-auth-challenge-mobile.png',animations:'disabled'})
  assert(Math.abs(before.y-after.y)<1,'toast must not move the form')
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),true)
  // Invalid six-digit code is persistently shown and never establishes a session.
  await input.fill('999999');await verify.click()
  const inline=card.getByRole('alert')
  await inline.getByText('测试：验证码不正确。').waitFor()
  assert.deepEqual(writes.at(-1).body,{challenge,code:'999999'})
  await page.clock.fastForward(8000)
  assert(await inline.isVisible());assert.equal(await page.evaluate(()=>localStorage.getItem('token')),null)
  // Background throttling must not extend the original cooldown.
  await page.clock.fastForward(65000)
  await resend.click();await inline.getByText('测试：验证码发送失败。').waitFor()
  assert.equal(writes.at(-1).path,base+'/resend')
  allowResend=true;await resend.click();await toast.getByText('验证码已重新发送').waitFor()
  assert(await resend.isDisabled());assert.equal(await inline.count(),0)
  await toast.getByRole('button',{name:'关闭提示'}).click();await page.clock.fastForward(250)
  await toast.waitFor({state:'detached'})
  // Real cancellation clears the challenge without creating a token; normal links return.
  await card.getByRole('button',{name:'返回登录',exact:true}).click()
  await card.getByRole('link',{name:'忘记密码？',exact:true}).waitFor()
  await card.getByRole('link',{name:'创建账户',exact:true}).waitFor()
  assert.equal(await input.count(),0)
  // Repeat challenge and complete a valid code with leading zero.
  // The OAuth callback navigates from the provider to a fresh document, not a
  // same-document hash update after an explicit cancellation.
  await go(callback);await page.reload({waitUntil:'domcontentloaded'});await input.waitFor();await input.fill('012345');allowCode=true
  await verify.click();await page.waitForURL(/\/orders(?:\?|$)/)
  assert.equal(await page.evaluate(()=>localStorage.getItem('token')),sessionToken)
  assert.deepEqual(writes.at(-1).body,{challenge,code:'012345'})
  assert.deepEqual(errors,[])
  console.log('OAuth challenge / timed floating notice / errors / resend / normal links / verified login OK',width)
  // Additional desktop flow: unfaked resend failure, password and verify states.
  if(width===1280){
    await page.evaluate(()=>localStorage.removeItem('token'));await go('/login')
    normalUnverified=true
    await page.locator('input[name=email]').fill('fixture@example.test')
    await page.locator('input[name=password]').fill('synthetic-pass')
    await card.getByRole('button',{name:'使用邮箱登录'}).click()
    await card.getByRole('heading',{name:'邮箱尚未验证'}).waitFor()
    await card.getByRole('link',{name:'忘记密码？',exact:true}).waitFor()
    await card.getByRole('link',{name:'创建账户',exact:true}).waitFor()
    await card.getByRole('button',{name:'重新发送验证邮件并继续'}).click()
    await card.getByRole('alert').getByText('测试：发送频率过高。').waitFor()
    assert.equal(await page.evaluate(()=>localStorage.getItem('token')),null)
    await card.getByRole('button',{name:'暂不发送，继续登录'}).click()
    await page.waitForURL(/\/dashboard/)
    assert.equal(await page.evaluate(()=>localStorage.getItem('token')),'ordinary-fixture')
    await page.evaluate(()=>localStorage.removeItem('token'));await go('/forgot-password')
    await page.locator('input[name=email]').fill('fixture@example.test')
    await card.getByRole('button',{name:'发送重设链接'}).click()
    await card.getByRole('status').getByText(/如果此邮箱关联账户/).waitFor()
    await go('/verify-email?token=fixture')
    await card.getByRole('alert').getByText(/验证链接无效或已过期/).waitFor()
    console.log('Ordinary email permission preserved / resend error remains / password and verify feedback OK')
  }
}
async function main(){
  const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN,args:['--disable-dev-shm-usage','--no-sandbox']})
  try {
    for(const width of [390,320,1280]){
      const page=await browser.newPage({viewport:{width,height:width===320?650:850},isMobile:width<500,hasTouch:width<500,reducedMotion:width===320?'reduce':'no-preference'})
      page.setDefaultTimeout(12000)
      try {await exercise(page,width)} catch(e){console.error(page.url(),(await page.locator('body').innerText()).slice(-1300));throw e}
      finally{await page.close()}
    }
  } finally {await browser.close()}
}
main().catch(e=>{console.error(e);process.exitCode=1})
