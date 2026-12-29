// Go checkout fixture + built Next; payment initiation has no external side effect.
const assert=require('node:assert/strict')
const {chromium}=require('playwright')
const origin=process.argv[2]
assert.equal(new URL(origin).hostname,'127.0.0.1')
;(async()=>{
 const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN,args:['--disable-dev-shm-usage']})
 try{
 for(const [width,name] of [[390,'testbuyer'],[1440,'largeguest']]){
  const page=await browser.newPage({viewport:{width,height:900},locale:'zh-CN',reducedMotion:width===390?'reduce':'no-preference'})
  const errors=[],external=[],pay=[]
  page.on('pageerror',e=>errors.push(e.message))
  page.on('request',r=>{if(r.method()==='POST'&&/\/api\/orders$/.test(r.url()))pay.push(r.postDataJSON())})
  await page.route('**/*',r=>{const u=new URL(r.request().url());if(u.origin===origin||['data:','blob:'].includes(u.protocol))return r.continue();external.push(u.href);return r.abort()})
  await page.addInitScript(()=>localStorage.setItem('token','synthetic-checkout'))
  const nsRequests=[]
  page.on('request',r=>{if(/\/(user\/wasm-plugins|orders\/nameserver-preview)(?:\?|$)/.test(r.url()))nsRequests.push(r.url())})
  // The user has a configured NS plugin. Even then checkout always uses defaults.
  await page.goto(origin+'/checkout?subdomain='+name+'&root_domain_id=1',{waitUntil:'domcontentloaded'})
  const payButton=page.getByRole('button',{name:/创建订单并支付|创建订单并付款|Create order and pay|确认支付|下单并支付/})
  await payButton.click({trial:true})
  assert.equal(await page.locator('.checkout-ns,#checkout-ns').count(),0)
  assert.equal(await page.getByRole('heading',{name:/域名服务器|Nameservers/i}).count(),0)
  if(process.env.FEOK_CHECKOUT_SCREEN_FILE&&width===1440)await page.screenshot({path:process.env.FEOK_CHECKOUT_SCREEN_FILE,animations:'disabled',fullPage:true})
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+2))
  await payButton.click()
  await page.waitForURL(origin+'/fixture-paid')
  assert.equal(pay.length,1)
  assert(!Object.hasOwn(pay[0],'initial_ns'))
  assert.deepEqual(nsRequests,[])
  assert.deepEqual(errors,[]);assert.deepEqual(external,[])
  await page.close()
  console.log('Actual checkout',width,': default DNS, no NS panel, plugin lookup, preview, or order override')
 }
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
