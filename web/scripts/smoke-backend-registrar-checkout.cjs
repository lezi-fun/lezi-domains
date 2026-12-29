// PostgreSQL + real handlers in TestPGRegistrarBrowserCheckout. Provider exchange,
// payment initiation and local DNS are fixtures; never use a public origin.
const assert=require('node:assert/strict')
const {chromium}=require('playwright')
const [origin,root,digest,mode]=process.argv.slice(2)
assert.equal(new URL(origin).hostname,'127.0.0.1')
;(async()=>{
 const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN,args:['--disable-dev-shm-usage']})
 try {
  const free=mode==='free', label=free?'freebuyer':'paidbuyer'
  const page=await browser.newPage({viewport:{width:free?390:1440,height:900},locale:'zh-CN'})
  page.setDefaultTimeout(9000)
  const writes=[],forbidden=[], errors=[]
  page.on('pageerror',e=>errors.push(String(e)))
  const endpoint='/api/'+(free?'domains':'orders')
  await page.route('**/*',r=>{
    const u=new URL(r.request().url())
    if(u.origin!==origin){forbidden.push(u.href);return r.abort()}
    if(['/api/user/wasm-plugins','/api/orders/nameserver-preview'].includes(u.pathname) || (u.pathname.startsWith('/api/payments/') && r.request().method()!=='GET'))forbidden.push(u.pathname)
    if(r.request().method()==='POST'&&['/api/domains','/api/orders'].includes(u.pathname))writes.push([u.pathname,r.request().postDataJSON()])
    return r.continue()
  })
  await page.addInitScript(()=>localStorage.setItem('token','synthetic-checkout'))
  await page.goto(origin+'/checkout?subdomain='+label+'&root_domain_id='+root,{waitUntil:'domcontentloaded'})
  const submit=page.getByRole('button',{name:free?/确认领取|Confirm claim/:/创建订单并支付|创建订单并付款|Create order and pay|确认支付|下单并支付/})
  await submit.click()
  await page.getByText(/请填写并核对服务商要求的资料|Review the required provider fields/).waitFor()
  assert.equal(writes.length,0)
  assert.equal(await page.locator('.checkout-ns,#checkout-ns').count(),0)
  await page.getByRole('combobox',{name:'Region'}).click()
  await page.getByRole('option',{name:'ap',exact:true}).click()
  const result=page.waitForResponse(r=>new URL(r.url()).pathname===endpoint&&r.request().method()==='POST')
  await submit.click()
  const answer=await result
  const body=await answer.json()
  assert(answer.ok(),JSON.stringify(body))
  if(free) {
   await page.waitForURL(origin+'/domains')
  } else {
   assert(Number.isSafeInteger(body.order?.id))
   await page.waitForURL(origin+'/payment/checkout?order_id='+body.order.id)
   const method=page.getByRole('radio',{name:/NodeLoc/})
   await method.waitFor()
   assert.equal(await method.isChecked(),false)
  }
  assert.equal(writes.length,1)
  const [path,payload]=writes[0];assert.equal(path,endpoint)
  assert.equal(payload.subdomain,label);assert.equal(payload.root_domain_id,Number(root))
  assert.deepEqual(payload.registrar,{digest,fields:{region:'ap'}});assert(!Object.hasOwn(payload,'initial_ns'))
  assert.deepEqual(forbidden,[]);assert.deepEqual(errors,[])
  console.log(mode+': required field blocked empty POST; selected region reached real handler, no checkout NS override.')
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
