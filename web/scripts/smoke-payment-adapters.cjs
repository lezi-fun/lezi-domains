// Local UI contract only. Browser routes intercept merchant and API requests;
// no payment, DNS operation, credential from a real merchant, or external
// provider is used.
const assert=require('node:assert/strict')
const {chromium}=require('playwright')
const origin=new URL(process.env.FEOK_PREVIEW_ORIGIN||'http://127.0.0.1:3001')
assert(['127.0.0.1','localhost','[::1]'].includes(origin.hostname))
const method={id:7,title:'Test Pay',currency:'CNY',amount_minor:25}
const pkg={manifest:{id:'testpay',name:'Test Pay plugin',version:'1.2.3',schema_version:2,host_api:'3.0.0',runtime:'wasm',capabilities:['backend.payment'],backend:{callback_verification:'guest',endpoints:{create:'https://pay.example.test/create',verify:'https://pay.example.test/query'}}},digest:'a'.repeat(64)}
const credential='test-merchant-secret-'.repeat(2)
async function exercise(browser,width,locale){
 const zh=locale==='zh-CN', tr=(cn,en)=>zh?cn:en
 const page=await browser.newPage({viewport:{width,height:900}})
 const errors=[],writes=[]
 let state=null,config=[],interrupted=false
 let closedAttempt={state:"closed",currency:"CNY",amount_minor:25,funds_received:false,dns_synced:false}
 const checkout='https://pay.example.test/checkout/opaque'
 await page.addInitScript(({locale,width})=>{
   localStorage.setItem('theme',width<500?'dark':'light')
   localStorage.setItem('locale',locale)
   localStorage.setItem('token','synthetic')
 },{locale,width})
 page.on('pageerror',err=>{errors.push(err.message);console.log('Page exception',page.url(),err.message)})
 page.setDefaultTimeout(15000)
 await page.route('**/*',async route=>{
  const req=route.request(), url=new URL(req.url()), p=url.pathname, verb=req.method()
  if(url.href==='https://pay.example.test/native-fixture')return route.fulfill({status:200,contentType:'text/html',body:'<h1>Intercepted native payment fixture</h1>'})
  if(url.origin!==origin.origin)throw Error('unexpected external route '+url.href)
  if(!p.startsWith('/api/'))return route.continue()
  const ok=(json,status=200)=>route.fulfill({json,status})
  if(verb==='GET'){
   if(p==='/api/payments/14/methods')return ok({order_number:'TEST-14',energy:2,order_status:'cancelled',methods:[],nodeloc:false,attempt:closedAttempt})
   if(p==='/api/payments/13/methods')return ok({order_number:'TEST-13',energy:2,order_status:'pending',methods:[],nodeloc:true})
   if(p==='/api/payments/12/methods')return ok({order_number:'TEST-12',energy:2,order_status:state?.state==='paid'?'paid':'pending',methods:!state?[method]:[],nodeloc:!state,attempt:state})
   if(p==='/api/admin/payment-adapters')return ok({methods:config})
   if(p==='/api/admin/plugins')return ok({plugins:[],can_encrypt:true})
   if(p==='/api/admin/wasm-plugins')return ok({plugins:[pkg],can_encrypt:true})
   const json={
    '/api/public/site-config':{site_name:'Demo',default_nameservers:['ns.example.test'],payment_configured:true},
    '/api/user/profile':{id:5,username:'test',is_admin:true,email_verified:true},'/api/domains':{domains:[]}
   }[p]||{}
   return ok(json)
  }
  writes.push(p)
  if(p==='/api/payments/14/adapter/query'){
   closedAttempt={...closedAttempt,state:'review',funds_received:true}
   return ok({attempt:closedAttempt})
  }
  if(p==='/api/payments/13/initiate')return ok({redirect_url:'https://pay.example.test/native-fixture'})
  if(p==='/api/payments/12/adapter'){
   assert.deepEqual(req.postDataJSON(),{method_id:7,amount_minor:25,currency:'CNY'})
   state={state:'pending',currency:'CNY',amount_minor:25,checkout_url:checkout,funds_received:false,dns_synced:false}
   if(interrupted)return route.abort()
   return ok({attempt:state})
  }
  if(p==='/api/payments/12/adapter/query'){
   state={...state,state:'paid',funds_received:true,dns_synced:false}
   return ok({attempt:state})
  }
  if(p==='/api/admin/payment-adapters'){
   const b=req.postDataJSON()
   assert.deepEqual(b,{plugin_id:'testpay',digest:pkg.digest,title:'Test Pay plugin',merchant:'merchant-fixture',currency:'CNY',rate_num:25,rate_den:2,secret:credential})
   delete b.secret
   config=[{...b,id:7,enabled:true}]
   return ok(config[0],201)
  }
  if(p==='/api/admin/payment-adapters/7/disable'){config[0].enabled=false;return route.fulfill({status:204})}
  throw Error('unexpected write '+p)
 })
 const go=p=>page.goto(new URL(p,origin).href,{waitUntil:'domcontentloaded'})
 const confirm=()=>page.getByRole('alertdialog').getByRole('button',{name:tr('确认','Confirm'),exact:true}).click()
 const button=(name)=>page.getByRole('button',{name,exact:true})
 const assertWidth=()=>page.waitForFunction(()=>document.documentElement.scrollWidth<=innerWidth+2)
 try {
  await go('/payment/checkout?order_id=12')
  await page.getByText('Test Pay',{exact:true}).waitFor()
  await page.evaluate(()=>{localStorage.removeItem('token');window.dispatchEvent(new StorageEvent('storage',{key:'token'}))})
  await page.getByText(tr('请先登录','Sign in to continue'),{exact:true}).waitFor()
  assert.equal(await page.getByText('Test Pay',{exact:true}).count(),0)
  await page.evaluate(()=>{localStorage.setItem('token','synthetic');window.dispatchEvent(new StorageEvent('storage',{key:'token'}))})
  await page.getByText('Test Pay',{exact:true}).waitFor()
  await page.getByRole('radio',{name:/Test Pay/}).check()
  await button(tr('确认支付方式','Confirm payment method')).click()
  await page.getByRole('alertdialog').getByRole('button',{name:tr('取消','Cancel'),exact:true}).click()
  assert.equal(writes.length,0)
  await button(tr('确认支付方式','Confirm payment method')).click()
  interrupted=true // server committed one initiation but response dropped
  await confirm()
  await page.getByRole('link',{name:tr('继续现有付款','Continue existing payment')}).waitFor()
  assert.equal(await page.getByRole('link',{name:tr('继续现有付款','Continue existing payment')}).getAttribute('href'),checkout)
  assert.equal(await page.getByRole('link',{name:tr('继续现有付款','Continue existing payment')}).getAttribute('referrerpolicy'),'no-referrer')
  assert.equal(await page.getByRole('link',{name:tr('继续现有付款','Continue existing payment')}).getAttribute('rel'),'noreferrer')
  await assertWidth()
  assert.equal(writes.length,1)
  await go('/payment/processing?order_id=12')
  await button(tr('核对支付结果','Query payment')).click()
  await page.getByText(tr('已确认到账','Receipt verified'),{exact:true}).waitFor()
  await page.getByText(tr('等待配置或核对','Awaiting configuration or review'),{exact:true}).waitFor()
  assert.equal(writes.filter(v=>v.endsWith('/adapter')).length,1)
  state.dns_synced=true
  await button(tr('刷新订单','Refresh order')).click()
  await page.getByText(tr('已同步','Synchronized'),{exact:true}).waitFor()
  state={...state,state:'review',checkout_url:null,dns_synced:false}
  await go('/payment/processing?order_id=12')
  await page.getByText(tr('需要核对','Review required'),{exact:true}).waitFor()
  assert.equal(await page.getByRole('link',{name:tr('继续现有付款','Continue existing payment')}).count(),0)
  assert.equal(await button(tr('确认支付方式','Confirm payment method')).count(),0)
  await assertWidth()
  await go('/payment/processing?order_id=14')
  await page.getByText(tr('付款已关闭','Payment closed'),{exact:true}).waitFor()
  await page.getByText(tr('关闭不等于退款','Closing is not a refund'),{exact:false}).waitFor()
  assert.equal(await page.getByRole('link',{name:tr('继续现有付款','Continue existing payment')}).count(),0)
  assert.equal(await button(tr('确认支付方式','Confirm payment method')).count(),0)
  await button(tr('核对支付结果','Query payment')).click()
  await page.getByText(tr('需要核对','Review required'),{exact:true}).waitFor()
  await page.getByText(tr('已确认到账','Receipt verified'),{exact:true}).waitFor()
  assert.equal(await button(tr('核对支付结果','Query payment')).count(),0)
  assert.equal(await button(tr('确认支付方式','Confirm payment method')).count(),0)
  assert.equal(await page.getByRole('link',{name:tr('继续现有付款','Continue existing payment')}).count(),0)
  assert.equal(writes.filter(v=>v.endsWith('/adapter')).length,1)
  assert.equal(writes.filter(v=>v==='/api/payments/14/adapter/query').length,1)
  await go('/admin/plugins')
  await button(tr('配置支付','Configure payment')).click()
  const dlg=page.locator('dialog[open]')
  await dlg.getByText(tr('可读取此次回调正文及指定签名并自行验签；不能读取商户密钥或决定发货。','May verify the callback body and designated signature; cannot read merchant keys or authorize fulfillment.'),{exact:true}).waitFor()
  await dlg.locator('[name=merchant]').fill('merchant-fixture')
  await dlg.locator('[name=rate_num]').fill('25')
  await dlg.locator('[name=rate_den]').fill('2')
  await dlg.locator('[name=secret]').fill(credential)
  const save=dlg.getByRole('button',{name:tr('保存并启用新版本','Save and enable new version')})
  assert.equal(await save.isDisabled(),true)
  await dlg.getByRole('checkbox').check()
  await save.click()
  await page.getByRole('article',{name:'Test Pay plugin',exact:true}).getByText(tr('凭据仅可写入','Write-only credentials'),{exact:true}).waitFor()
  assert(!(await page.locator('body').innerText()).includes(credential))
  await page.getByRole('article',{name:'Test Pay plugin',exact:true}).getByRole('button',{name:tr('暂停','Pause'),exact:true}).click()
  await confirm()
  await page.getByRole('article',{name:'Test Pay plugin',exact:true}).getByText(tr('已暂停','Paused'),{exact:true}).waitFor()
  await assertWidth()
  await go('/payment/checkout?order_id=13')
  await page.getByRole('radio',{name:/NodeLoc/}).check()
  await button(tr('确认支付方式','Confirm payment method')).click()
  await page.getByText('Intercepted native payment fixture',{exact:true}).waitFor()
  // Start fresh documents in alternating streamed boundaries. A stored English
  // locale and an already resolved session must not change the SSR placeholder
  // during selective hydration or initiate a new merchant operation.
  for (const id of [14,12,14]) {
   await go('/payment/processing?order_id='+id)
   await page.getByText(tr('需要核对','Review required'),{exact:true}).waitFor()
  }
  assert.deepEqual(errors,[])
  assert.deepEqual(writes,['/api/payments/12/adapter','/api/payments/12/adapter/query','/api/payments/14/adapter/query','/api/admin/payment-adapters','/api/admin/payment-adapters/7/disable','/api/payments/13/initiate'])
  console.log('Payment adapter UI passed',width,locale)
 }finally{await page.close()}
}
;(async()=>{const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN||'/usr/bin/chromium',args:['--no-sandbox','--disable-dev-shm-usage']})
try {await exercise(browser,1280,'en-US');await exercise(browser,390,'zh-CN')}finally{await browser.close()}})().catch(e=>{console.error(e);process.exitCode=1})
