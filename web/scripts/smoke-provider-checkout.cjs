const assert=require('node:assert/strict')
const path=require('node:path'),fs=require('node:fs')
const {chromium}=require(process.env.FEOK_PLAYWRIGHT_MODULE||'playwright')
const origin=new URL(process.env.FEOK_PREVIEW_ORIGIN||'http://127.0.0.1:3001')
assert.equal(origin.hostname,'127.0.0.1')
const recordSchema={type:'object',additionalProperties:false,properties:{
 apex_ipv4:{type:'string',title:'根记录 IPv4 (A)'},apex_ipv6:{type:'string',title:'根记录 IPv6 (AAAA)'},apex_txt:{type:'string',title:'根记录 TXT (可选)',maxLength:255}}}
const genericSchema={type:'object',additionalProperties:false,required:['region'],properties:{
 region:{type:'string',title:'Region',enum:['ap','eu']},target:{type:'string',title:'Hostname',format:'hostname'},enabled:{type:'boolean',title:'Enable setting'},limit:{type:'integer',title:'Limit',minimum:1,maximum:20},addresses:{type:'array',title:'Addresses',items:{type:'string',format:'ipv4'},maxItems:2}}}
const digest='a'.repeat(64)
;(async()=>{
const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN||undefined,args:['--no-sandbox','--disable-dev-shm-usage']})
try{for(const [width,theme] of [[1280,'light'],[390,'dark'],[320,'dark']]){
 const ctx=await browser.newContext({viewport:{width,height:850},deviceScaleFactor:width===390?3:1,reducedMotion:width===320?'reduce':'no-preference',serviceWorkers:'block',isMobile:width<500,hasTouch:width<500})
 await ctx.addInitScript(theme=>{localStorage.setItem('token','synthetic');localStorage.setItem('locale','zh-CN');localStorage.setItem('theme',theme)},theme)
 const page=await ctx.newPage();page.setDefaultTimeout(15000)
 const writes=[],errors=[],quotes=[]
 page.on('pageerror',e=>errors.push(String(e)))
 const root=(id,extra)=>({id,domain:id===1?'us.ci':id===2?'example.net':'kz.ci',provider:'fixture',provider_name:'Fixture provider',is_free:false,use_default_nameservers:true,price_per_year:1,registrar_digest:digest,...extra})
 const roots=[root(1,{registrar_schema:recordSchema,registrar_protocol:'freedns-v1'}),root(2,{registrar_schema:genericSchema}),root(3,{registrar_protocol:'freedns-v1',registrar_schema:{type:'object',additionalProperties:false,properties:{apex_ipv6:recordSchema.properties.apex_ipv6}}})]
 await page.route('**/*',async route=>{
   const req=route.request(),u=new URL(req.url()),p=u.pathname,m=req.method()
   if(u.origin!==origin.origin)return route.abort()
   if(!p.startsWith('/api/'))return route.continue()
   const ok=(v,k=200)=>route.fulfill({status:k,contentType:'application/json',body:JSON.stringify(v)})
   if(p==='/api/public/site-config')return ok({site_name:'Fixture',payment_configured:true})
   if(p==='/api/user/profile')return ok({id:1,username:'fixture',email_verified:true,domain_quota:5})
   if(p==='/api/public/root-domains')return ok({root_domains:roots})
   if(p==='/api/orders/calculate'){quotes.push(req.postDataJSON());return ok({base_price:1,final_price:1})}
   if(p==='/api/orders'){writes.push(req.postDataJSON());return ok({order:{id:88,final_price:1,status:"pending"}})}
   if(p==='/api/payments/88/methods')return ok({order_number:'MOCK-88',energy:1,order_status:'pending',methods:[],nodeloc:true})
   if(m==='GET')return ok({})
   throw Error('Unexpected mutation '+m+' '+p)
 })
 const host=page.locator('.provider-checkout'),rows=host.locator('.checkout-record'),add=host.getByRole('button',{name:/添加记录/})
 const submit=page.getByRole('button',{name:/创建订单并支付|创建订单并付款|确认支付|下单并支付/})
 const value=(key)=>host.locator('[data-field="'+key+'"] input:not([type=hidden])')
 const type=i=>rows.nth(i).getByRole('combobox',{name:/记录类型/})
 const select=async(i,label)=>{await type(i).click();await page.getByRole('option',{name:label,exact:true}).click()}
 const audit=async()=>{
   assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),'page overflow')
   const out=await page.locator('.checkout-layout,.checkout-stack,.provider-checkout,.checkout-years,.provider-control').evaluateAll(nodes=>nodes.map(n=>({className:n.className,rect:n.getBoundingClientRect().right})).filter(r=>r.rect>innerWidth+1))
   assert.deepEqual(out,[])
   const input=host.locator('.provider-control:is(input,textarea)').first()
   if(await input.count()){const effective=await input.evaluate(el=>({height:el.getBoundingClientRect().height,border:getComputedStyle(el).borderTopWidth,radius:getComputedStyle(el).borderRadius,font:getComputedStyle(el).fontSize}));assert(effective.height>=44&&effective.border==='1px'&&parseFloat(effective.radius)>=8&&parseFloat(effective.font)>=16)}
 }
 const snap=async name=>{if(process.env.FEOK_LOCAL_SCREENSHOTS){fs.mkdirSync(process.env.FEOK_LOCAL_SCREENSHOTS,{recursive:true});await host.screenshot({path:path.join(process.env.FEOK_LOCAL_SCREENSHOTS,name+'-'+width+'.png'),animations:'disabled'})}}
 await page.goto(origin.origin+'/checkout?subdomain=sample&root_domain_id=1');await submit.waitFor();await rows.first().waitFor()
 assert.equal(await rows.count(),1);assert.equal(await value('apex_ipv4').inputValue(),'')
 await audit();await snap('empty-template')
 await submit.click();await host.getByText(/至少填写一项有效/).waitFor();assert.equal(writes.length,0)
 await select(0,'AAAA');await value('apex_ipv6').fill('2001:db8::10');await submit.click()
 await host.getByText(/有效的公网 IPv6 地址/).waitFor();assert.equal(writes.length,0)
 await value('apex_ipv6').fill('2606:4700:4700::1111');await add.click()
 await value('apex_ipv4').fill('1.1.1.1');await type(0).click();assert.equal(await page.getByRole('option',{name:'A',exact:true}).count(),0);await page.keyboard.press('Escape')
 await add.click();await value('apex_txt').fill('key=sample')
 assert.equal(await rows.count(),3);assert(await add.isDisabled())
 await host.getByRole('button',{name:'移除记录 A',exact:true}).click()
 assert.equal(await rows.count(),2);await add.click();await value('apex_ipv4').fill('1.1.1.1')
 await host.getByText('资料就绪',{exact:true}).waitFor();await audit();await snap('three-records')
 await page.getByRole('radio',{name:'3',exact:true}).click();await page.waitForFunction(()=>!document.querySelector('.checkout-summary .loading'));assert.equal(await value('apex_txt').inputValue(),'key=sample')
 await submit.click();await page.waitForURL(/\/payment\/checkout\?order_id=88$/)
 assert.equal(writes.length,1);assert.equal(writes[0].years,3)
 assert.deepEqual(writes[0].registrar,{digest,fields:{apex_ipv4:'1.1.1.1',apex_ipv6:'2606:4700:4700::1111',apex_txt:'key=sample'}})
 await page.goto(origin.origin+'/checkout?subdomain=generic&root_domain_id=2');await submit.waitFor();await host.getByRole('combobox',{name:'Region'}).waitFor();await audit()
 await submit.click();await host.getByText('请完成此必填项目。',{exact:true}).waitFor();assert.equal(writes.length,1)
 await host.getByRole('combobox',{name:'Region'}).click();await page.getByRole('option',{name:'ap',exact:true}).click()
 await host.getByLabel('Hostname',{exact:true}).fill('not a host');await submit.click();await host.getByText(/所要求的 IP 地址或主机名格式/).waitFor();assert.equal(writes.length,1)
 await host.getByLabel('Hostname',{exact:true}).fill('');await host.getByText('资料就绪',{exact:true}).waitFor();await snap('generic-schema')
 await submit.click();await page.waitForURL(/\/payment\/checkout\?order_id=88$/);assert.equal(writes.length,2);assert.deepEqual(writes[1].registrar,{digest,fields:{region:'ap'}})
 await page.goto(origin.origin+'/checkout?subdomain=ipv6&root_domain_id=3');await rows.first().waitFor();assert(await add.isDisabled());await type(0).click();assert.equal(await page.getByRole('option').count(),1);await page.keyboard.press('Escape');await audit()
 assert.deepEqual(errors,[]);assert( quotes.some(q=>q.years===3))
 console.log('PASS provider checkout',width,theme,'no overflow, singleton selected record types, invalid addresses, blank optional, exact synthetic checkout payload')
 await ctx.close()
}}finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
