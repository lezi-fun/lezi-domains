// Requires the local TestWalletBrowserFixture and a production Next server.
// The FEOK coupon/quote/order routes hit real Go handlers with a synthetic DB;
// unused site/profile navigation decoration is stubbed. Never contacts providers.
const assert=require('node:assert/strict'),fs=require('node:fs'),{chromium}=require('playwright');
const site='http://127.0.0.1:55646',api='http://127.0.0.1:55647',screens=process.env.FEOK_WALLET_SCREENSHOTS;
const real=p=>p==='/api/public/root-domains'||p==='/api/user/profile'||p==='/api/domains'||p.startsWith('/api/admin/coupons')||p.startsWith('/api/orders')||p.startsWith('/api/coupons/')||/^\/api\/payments\/\d+\/methods$/.test(p)||/^\/api\/domains\/\d+\/renew$/.test(p);
async function main(){
 const f=await (await fetch(api+'/fixture')).json()
 const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN||'/usr/bin/chromium',args:['--no-sandbox','--disable-dev-shm-usage']})
 try{
 for(const [width,language] of [[1280,'zh-CN'],[390,'en-US'],[320,'zh-CN']]){
  const p=await browser.newPage({viewport:{width,height:900},reducedMotion:'reduce'}),errors=[],orders=[]
  p.setDefaultTimeout(12000);p.on('pageerror',e=>{errors.push(e.message);console.log('PAGE ERROR',e.message)})
  await p.addInitScript(({language,width})=>{localStorage.setItem('locale',language);localStorage.setItem('token','test-fixture-only');localStorage.setItem('theme',width===390?'dark':'light')},{language,width})
  await p.route('**/*',async route=>{const req=route.request(),url=new URL(req.url()),path=url.pathname
   if(url.origin!==site)return route.abort()
   if(!path.startsWith('/api/'))return route.continue()
   if(real(path)){
    if(path==='/api/orders'&&req.method()==='POST')orders.push(req.postDataJSON())
    const res=await route.fetch({url:api+path+url.search});return route.fulfill({response:res})
   }
   return route.fulfill({json:path==='/api/public/site-config'?{site_name:'FEOK',payment_configured:true}:{}});
  })
  const take=async name=>{assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),'horizontal overflow: '+name);if(screens){fs.mkdirSync(screens,{recursive:true});await p.screenshot({path:screens+'/'+name+'-'+width+'.png',fullPage:true})}}
  await p.goto(site+'/coupons');const code=p.locator('#wallet-code')
  await code.waitFor()
  if(width===1280){for(const v of ['SUMMER20','WELCOME5','SOLO']){await code.fill(v);await p.getByRole('button',{name:'兑换到券包'}).click();await p.locator('article').filter({hasText:v}).waitFor()}}
  await p.locator('article').filter({hasText:'SUMMER20'}).waitFor();await take('wallet')
  await p.goto(site+'/checkout?subdomain=stage'+width+'&root_domain_id='+f.root.id)
  const summer=p.getByRole('checkbox',{name:/SUMMER20/}),welcome=p.getByRole('checkbox',{name:/WELCOME5/}),solo=p.getByRole('checkbox',{name:/SOLO/})
  const change=async (box,length)=>{const net=p.waitForResponse(r=>r.url().endsWith('/api/orders/calculate')&&r.request().method()==='POST'&&r.request().postDataJSON()?.coupon_ids?.length===length);await box.check();const r=await net;assert.equal(r.status(),200);return r.json()}
  assert.equal((await change(summer,1)).final_price,80)
  assert.equal((await change(welcome,2)).final_price,75)
  assert(await summer.isChecked()&&await welcome.isChecked());await take('stack')
  assert.equal((await change(solo,1)).final_price,70);assert(!(await summer.isChecked())&&!(await welcome.isChecked()))
  if(width===1280){
   const pay=p.getByRole('button',{name:/创建订单并支付|创建订单并付款|确认支付|下单并支付|立即结账|立即支付/});if(!await pay.count()){console.log('checkout buttons',await p.getByRole('button').allTextContents())}
   await pay.click();await p.waitForURL('**/payment/checkout?order_id=*')
   assert.equal(orders.length,1);assert(orders[0].request_key);assert.equal(orders[0].expected_final_minor,7000);assert.equal(orders[0].coupon_ids.length,1);assert.equal(orders[0].coupon_code,undefined)
   const id=new URL(p.url()).searchParams.get('order_id');
   // Dedicated synthetic order cleanup, through the same owner-only controller as the real order list.
   assert.equal((await fetch(api+'/api/orders/'+id+'/cancel',{method:'POST'})).status,200)
  }
  await p.goto(site+'/domains?d='+f.domain.id)
  const renew=p.locator('.domain-heading').getByRole('button',{name:/续费|Renew/i})
  await renew.click();const renewalSave=p.getByRole('checkbox',{name:/SUMMER20/}),registrationOnly=p.getByRole('checkbox',{name:/WELCOME5/})
  await registrationOnly.waitFor();assert(await registrationOnly.isDisabled());assert.equal((await change(renewalSave,1)).final_price,80)
  await take('renew')
  await p.goto(site+'/admin/coupons');await p.getByText('SUMMER20',{exact:true}).first().waitFor()
  await take('admin')
  if(width===1280){
   await p.getByRole('row').filter({hasText:'SOLO'}).getByRole('button',{name:/编辑|Edit/i}).click()
   const term=p.getByLabel(/使用场景|Usage scenario/i);await term.selectOption('renewal')
   const saved=p.waitForResponse(r=>r.request().method()==='PUT'&&r.url().includes('/api/admin/coupons/'))
   await p.getByRole('button',{name:/保存更改|保存修改|保存变更|Save changes/i}).click();assert.equal((await saved).status(),200)
   const models=await (await fetch(api+'/api/admin/coupons')).json();assert.equal(models.coupons.find(c=>c.code==='SOLO').rules.scene,'renewal')
   // Restore the synthetic campaign so both mobile runs cover the same selections.
   await p.getByRole('row').filter({hasText:'SOLO'}).getByRole('button',{name:/编辑|Edit/i}).click();await term.selectOption('')
   const restored=p.waitForResponse(r=>r.request().method()==='PUT'&&r.url().includes('/api/admin/coupons/'));await p.getByRole('button',{name:/保存更改|保存修改|保存变更|Save changes/i}).click();assert.equal((await restored).status(),200)
  }
  assert.deepEqual(errors,[]);await p.close();console.log('Verified wallet, stacking, exclusive selection and admin: '+width+' '+language)
 }
 }finally{await browser.close()}
}
main().catch(e=>{console.error(e);process.exitCode=1})
