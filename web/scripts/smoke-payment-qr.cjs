// Intercept every API and external navigation; test only the local browser UI.
const assert=require('node:assert/strict')
const {chromium}=require('playwright')
const origin=new URL(process.env.FEOK_PREVIEW_ORIGIN||'http://127.0.0.1:3001')
assert(['127.0.0.1','localhost','[::1]'].includes(origin.hostname))
const fixture=Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4////fwAJ+wP9mFO8GQAAAABJRU5ErkJggg==','base64')
async function run(browser,width,locale){
 const page=await browser.newPage({viewport:{width,height:900}})
 const zh=locale==='zh-CN',tr=(cn,en)=>zh?cn:en
 let paid=false,requests=0,ex=0,errors=[]
 await page.addInitScript(({locale})=>{localStorage.setItem('theme','dark');localStorage.setItem('locale',locale);localStorage.setItem('token','qr-fixture')},{locale})
 page.on('pageerror',e=>errors.push(e.message))
 await page.route('**/*',async route=>{
  const req=route.request(),url=new URL(req.url()),p=url.pathname
  if(['data:','blob:'].includes(url.protocol))return route.continue()
  if(url.origin!==origin.origin){ex++;return route.abort()}
  if(!p.startsWith('/api/'))return route.continue()
  const ok=json=>route.fulfill({json})
  if(p==='/api/payments/12/adapter/qr'){requests++;assert.equal(req.method(),'GET');assert.equal(req.headers().authorization,'Bearer qr-fixture');assert.equal(url.search,'');return route.fulfill({status:200,headers:{'content-type':'image/png','cache-control':'private,no-store','referrer-policy':'no-referrer','x-payment-qr-expiry':String(Date.now()+120000)},body:fixture})}
  if(p==='/api/payments/12/methods')return ok({order_number:'QR-ORDER-12',order_status:paid?'paid':'pending',energy:2,nodeloc:false,methods:[],attempt:{state:paid?'paid':'pending',currency:'CNY',amount_minor:25,checkout_url:paid?undefined:'https://pay.example.test/checkout/opaque',funds_received:paid,dns_synced:false}})
  if(req.method()!=='GET')throw Error('unexpected payment write '+p)
  return ok(({ '/api/public/site-config':{site_name:'Demo',default_nameservers:['ns.example.test'],payment_configured:true},'/api/user/profile':{id:5,username:'test',is_admin:true,email_verified:true},'/api/domains':{domains:[]} })[p]||{})
 })
 try{
  await page.goto(new URL('/payment/checkout?order_id=12',origin).href,{waitUntil:'domcontentloaded'})
  const qr=page.getByRole('button',{name:tr('扫码支付','Scan to pay'),exact:true})
  await qr.waitFor();assert.equal(requests,0);await qr.click()
  const pic=page.getByAltText(tr('当前订单的付款二维码','QR code for this order'))
  await pic.waitFor();await pic.evaluate(i=>i.decode())
  await page.waitForFunction(()=>document.documentElement.scrollWidth<=innerWidth+2)
  assert.equal(requests,1);assert.match(await pic.getAttribute('src'),/^blob:/)
  await page.getByRole('button',{name:tr('关闭二维码','Close QR code'),exact:true}).click()
  assert.equal(await pic.count(),0)
  await qr.click();await pic.waitFor()
  paid=true;await page.getByRole('button',{name:tr('刷新订单','Refresh order'),exact:true}).click()
  await page.getByText(tr('付款已确认','Payment confirmed'),{exact:true}).waitFor()
  assert.equal(await qr.count(),0);assert.equal(await pic.count(),0);assert.equal(ex,0);assert.deepEqual(errors,[])
  console.log('Payment QR UI passed',width,locale)
 }finally{await page.close()}
}
;(async()=>{const b=await chromium.launch({executablePath:process.env.BROWSER_BIN||'/usr/bin/chromium',args:['--no-sandbox','--disable-dev-shm-usage']});try{await run(b,1280,'en-US');await run(b,390,'zh-CN')}finally{await b.close()}})().catch(e=>{console.error(e);process.exitCode=1})
