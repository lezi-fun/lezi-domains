// Real FEOK pages and local Go/PostgreSQL fixture. Only the Cloudflare
// client widget and GitHub's browser authorization are substituted.
// Every unexpected non-loopback request is denied.
const { chromium } = require('playwright')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const site='http://127.0.0.1:55656',api='http://127.0.0.1:55657'
const output=process.env.FEOK_ACTIVITY_SCREENSHOTS
const widgetFixture=`
window.turnstile={
 render(container,opts){
  if(opts.action!=='daily_checkin'||opts.sitekey!=='local-fixture-sitekey')throw new Error('invalid synthetic widget parameters')
  container.replaceChildren()
  const btn=document.createElement('button')
  btn.type='button';btn.textContent='Complete local verification';btn.dataset.testid='fixture-verify'
  btn.style.cssText='padding:12px;background:#d9e3e8;color:#17222c;border:1px solid #94a3b8;border-radius:8px;max-width:100%;'
  btn.onclick=()=>opts.callback('fixture-only-'+(window.__fixtureMode||'success')+'-'+crypto.randomUUID())
  container.append(btn)
  return 'local-widget'
 },
 remove(){document.querySelector('[data-testid="fixture-verify"]')?.remove()},
 reset(){}
}`
const real=(p)=>p.startsWith('/api/activity')||p.startsWith('/api/admin/activity')||p.startsWith('/api/coupons/')||p==='/api/user/profile'
async function main(){
 const fixture=await(await fetch(api+'/fixture')).json()
 assert(process.env.FEOK_ACTIVITY_FIXTURE_ID&&fixture.fixture_id===process.env.FEOK_ACTIVITY_FIXTURE_ID,'refusing a different test fixture')
 const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN||'/usr/bin/chromium',args:['--no-sandbox','--disable-dev-shm-usage']})
 try{
 for(const [width,locale,theme,token] of [[1280,'zh-CN','light',fixture.one],[390,'en-US','dark',fixture.two],[320,'zh-CN','light',fixture.admin]]){
   const page=await browser.newPage({viewport:{width,height:900},reducedMotion:'reduce'})
   page.setDefaultTimeout(15000)
   const errors=[],writes=[],oauth=[],callbackResponses=[]
   page.on('pageerror',e=>errors.push(e.message))
   page.on('response',r=>{const u=new URL(r.url());if(u.origin===site&&u.pathname==='/activity/github/callback'&&r.request().isNavigationRequest())callbackResponses.push(r.headers())})
   await page.addInitScript(({locale,theme,token})=>{localStorage.setItem('locale',locale);localStorage.setItem('theme',theme);localStorage.setItem('token',token)},{locale,theme,token})
   await page.route('**/*',async route=>{
     const req=route.request(),url=new URL(req.url()),p=url.pathname
     if(url.origin==='https://challenges.cloudflare.com'&&p==='/turnstile/v0/api.js')return route.fulfill({contentType:'application/javascript',body:widgetFixture})
     if(url.origin==='https://github.com'&&p==='/login/oauth/authorize'){
       assert.equal(url.searchParams.get('redirect_uri'),'https://feok.test/activity/github/callback')
       assert.equal(url.searchParams.get('code_challenge_method'),'S256');assert.equal(url.searchParams.has('scope'),false)
       assert.equal(url.searchParams.get('state').length,43)
       oauth.push(url.searchParams.get('state'))
       return route.fulfill({status:302,headers:{Location:site+'/activity/github/callback?state='+url.searchParams.get('state')+'&code=fixture-browser-code'}})
     }
     if(url.origin!==site)return route.abort()
     if(!p.startsWith('/api/'))return route.continue()
     if(real(p)){
       if(req.method()!=='GET')writes.push([p,req.method()])
       // The built Next server must proxy the original same-origin request.
       return route.continue()
     }
     return route.fulfill({json:p==='/api/public/site-config'?{site_name:'FEOK',payment_configured:true}:{}})
   })
   const take=async label=>{
      assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),'horizontal overflow: '+label+' '+width)
      if(output){fs.mkdirSync(output,{recursive:true});await page.screenshot({path:output+'/'+label+'-'+width+'.png',fullPage:true,animations:'disabled'})}
   }
   const button=page.getByTestId('activity-checkin')
   const entry=await page.goto(site+'/activity')
   assert.match(entry.headers()['cache-control'],/no-store/)
   assert.match(entry.headers()['x-robots-tag'],/noindex/)
   await button.waitFor()
   assert(await button.isDisabled(),'check-in button enabled before widget completion')
   await page.getByTestId('fixture-verify').waitFor()
   await take('activity-before')
   if(width===390){
     await page.evaluate(()=>{window.__fixtureMode='invalid'})
     await page.getByTestId('fixture-verify').click()
     const denied=page.waitForResponse(r=>r.url().endsWith('/api/activity/checkin')&&r.request().method()==='POST')
     await button.click()
     assert.equal((await denied).status(),400)
     await page.getByRole('alert').filter({hasText:/rejected/i}).waitFor()
     await take('activity-invalid')
     assert.equal((await(await fetch(api+'/api/activity',{headers:{Authorization:'Bearer '+token}})).json()).total,0)
     await page.evaluate(()=>{window.__fixtureMode='success'})
   }
   await page.getByTestId('fixture-verify').click()
   const completed=page.waitForResponse(r=>r.url().endsWith('/api/activity/checkin')&&r.request().method()==='POST')
   await button.click()
   const r=await completed;assert.equal(r.status(),200)
   const data=await r.json();assert.equal(data.checked_in,true);assert.equal(data.total,1);assert.equal(data.granted.length,2)
   await page.getByTestId('activity-day-status').getByText(/已签到|Done/).waitFor()
   assert.match(await page.getByTestId('activity-total').textContent(),/^1/)
   assert.match(await page.getByTestId('activity-streak').textContent(),/^1/)
   assert.match(await page.getByTestId('activity-rewards').textContent(),/50/)
   await take('activity-after')
   // Reload must not reveal another check-in button or award more coupons.
   const count=writes.filter(([path])=>path==='/api/activity/checkin').length
   await page.reload()
   await page.getByTestId('activity-day-status').getByText(/已签到|Done/).waitFor()
   assert.equal(await button.count(),0)
   assert.equal(writes.filter(([path])=>path==='/api/activity/checkin').length,count)
   if(width===1280){
     const bind=page.getByTestId('activity-github-bind')
     await bind.click()
     await page.getByTestId('activity-github-callback').getByText(/账号绑定完成/).waitFor()
     assert.equal(new URL(page.url()).search,'')
     await take('github-bound')
     await page.getByRole('link',{name:'返回活动中心'}).click()
     await page.getByTestId('activity-github-status').getByText(/fixture-only-account/).waitFor()
     await page.getByTestId('activity-github-claim').click()
     await page.getByTestId('activity-github-callback').getByText(/50 NL 优惠券已到账/).waitFor()
     assert.equal(oauth.length,2);assert.notEqual(oauth[0],oauth[1])
     assert.equal(callbackResponses.length,2);for(const h of callbackResponses){assert.match(h['cache-control'],/no-store/);assert.match(h['x-robots-tag'],/noindex/);assert.equal(h['referrer-policy'],'no-referrer')}
     await take('github-claimed')
     await page.getByRole('link',{name:'返回活动中心'}).click()
     await page.getByText('已领取',{exact:true}).first().waitFor()
     assert.equal(await page.getByTestId('activity-github-claim').count(),0)
   }
   await page.goto(site+'/coupons')
   await page.locator('article').first().waitFor()
   const cards=await page.locator('article').all()
   assert.equal(cards.length,width===1280?3:2)
   await take('wallet')
   if(width===320){
     await page.goto(site+'/admin/activity')
     await page.getByTestId('activity-save').waitFor()
     assert.equal(await page.getByTestId('activity-secret').inputValue(),'')
     assert.equal(await page.getByTestId('github-client-secret').inputValue(),'')
     await take('admin-activity')
     const enabled=page.getByTestId('activity-enabled')
     await enabled.uncheck()
     const saved=page.waitForResponse(r=>r.url().endsWith('/api/admin/activity')&&r.request().method()==='PUT')
     await page.getByTestId('activity-save').click();assert.equal((await saved).status(),200)
     const adminRead=await(await fetch(api+'/api/admin/activity',{headers:{Authorization:'Bearer '+token}})).json();assert.equal(adminRead.enabled,false);assert.equal(adminRead.secret_configured,true)
     await page.goto(site+'/activity');await page.getByTestId('activity-day-status').waitFor()
     assert.equal(await page.getByTestId('activity-checkin').count(),0)
   }
   assert.deepEqual(errors,[],'runtime page errors')
   await page.close()
   console.log('Verified real activity UI, wallet and '+(width===1280?'mock GitHub authorization':width===390?'invalid challenge recovery':'admin configuration')+': '+width+' '+locale+' '+theme)
 }
 }finally{await browser.close()}
}
main().catch(error=>{console.error(error);process.exitCode=1})
