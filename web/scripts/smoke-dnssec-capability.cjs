// Browser regression through production Next routes; only loopback/synthetic API.
const assert=require('node:assert/strict')
const {chromium}=require(process.env.FEOK_PLAYWRIGHT_MODULE||'playwright')
const origin=new URL(process.env.FEOK_PREVIEW_ORIGIN||'http://127.0.0.1:3001')
if(origin.protocol!=='http:'||!['localhost','127.0.0.1'].includes(origin.hostname))throw Error('loopback fixture required')
;(async()=>{
const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN||undefined,headless:true,args:['--no-sandbox','--disable-dev-shm-usage']})
try{for(const width of [1280,320]){
 const ctx=await browser.newContext({viewport:{width,height:900},reducedMotion:width===320?'reduce':'no-preference',serviceWorkers:'block'})
 await ctx.addInitScript(()=>{localStorage.setItem('token','synthetic');localStorage.setItem('locale','zh-CN')})
 const page=await ctx.newPage();page.setDefaultTimeout(15000)
 const status={1:{supported:false,can_enable:false,external_parent:true},2:{supported:true,can_enable:true},3:{},4:{supported:false,can_enable:false,enabled:true,external_parent:true,keys:[{id:1,keytype:'ksk',algorithm:'ECDSAP256SHA256',dnskey:'257 3 13 ABCD',ds:['1234 13 2 ABCD']}]}}
 const zones=Object.keys(status).map(n=>({id:Number(n),domain:'root'+n+'.example.net',provider:'local',use_default_nameservers:true,is_active:true,nameservers:'["ns1.example.net","ns2.example.net"]',is_free:true}))
 const domains=zones.map(z=>({id:z.id,root_domain:z,full_domain:'child.'+z.domain,status:'active',registered_at:'2026-01-01T00:00:00Z',expires_at:'2099-01-01T00:00:00Z',use_default_nameservers:true,dns_synced:true,nameservers:z.nameservers}))
 const writes=[],errors=[];page.on('pageerror',e=>errors.push(String(e)))
 await page.route('**/*',async route=>{
  const req=route.request(),u=new URL(req.url()),p=u.pathname,m=req.method()
  if(u.origin!==origin.origin)return route.abort()
  if(!p.startsWith('/api/'))return route.continue()
  const json=(v,k=200)=>route.fulfill({status:k,contentType:'application/json',body:JSON.stringify(v)})
  if(p==='/api/user/profile')return json({id:1,username:'fixture',is_admin:true,domain_quota:10})
  if(p==='/api/public/site-config')return json({site_name:'Fixture',default_nameservers:['ns1.example.net','ns2.example.net']})
  if(p==='/api/domains')return json({domains})
  if(p==='/api/admin/root-domains')return json({root_domains:zones})
  if(p==='/api/admin/plugins')return json({plugins:[]})
  if(p.endsWith('/delegation-health')&&m==='GET')return json({state:'unknown',reason:'parent_unconfirmed',next_check_at:new Date(Date.now()+60000).toISOString()})
  if(p==='/api/external-domains')return json({enabled:false,domains:[{id:2,name:'hosted.example.net',state:'ready'}],claims:[]})
  if(p==='/api/external-domains/2/records')return json({records:[],nameservers:['ns1.example.net','ns2.example.net'],protected_sets:0})
  if(/^\/api\/dns\/\d+\/records$/.test(p)&&m==='GET')return json({records:[]})
  const matched=p.match(/^\/api\/(?:domains|admin\/root-domains)\/(\d+)\/dnssec(?:\/(enable|disable))?$/)
  if(matched){
   const [,id,action]=matched
   if(m==='GET')return json({enabled:false,zone_exists:true,keys:[],ds_records:[],parent_signed:false,chain_valid:false,...status[id]})
   writes.push([p,m])
   if(action==='enable'){assert.equal(id,'2');status[id].enabled=true}
   else if(action==='disable'){assert.equal(id,'4');status[id].enabled=false}
   else throw Error('wrong DNSSEC call')
   return json({enabled:false,zone_exists:true,keys:[],...status[id]})
  }
  if(m==='GET')return json({})
  throw Error('Unexpected write '+m+' '+p)
 })
 const panel=page.locator('.dns-editor'),b=name=>page.getByRole('button',{name,exact:true})
 const open=async id=>{await page.goto(origin.origin+'/domains?d='+id);await panel.waitFor();await panel.getByText('还没有 DNS 记录。',{exact:true}).waitFor()}
 const apex=async()=>{await panel.getByRole('button',{name:'添加记录',exact:true}).click();await panel.getByRole('combobox',{name:'记录类型'}).click();await page.getByRole('option',{name:'CNAME',exact:true}).click();await panel.getByLabel('记录值',{exact:true}).fill('target.example.net')}
 for(const id of [1,3]){
  await open(id)
  await page.getByText(/正在检查签名状态/).waitFor({state:'detached'})
  assert.equal(await b('启用 DNSSEC').count(),0)
  await apex()
  await panel.getByText(/不支持根域 CNAME 所需/).waitFor()
  assert(await b('保存记录').isDisabled())
  assert.equal(await b('一键开启 DNSSEC 并保存').count(),0)
 }
 await open(2);await b('启用 DNSSEC').waitFor();await apex();await b('保存记录').click()
 await b('一键开启 DNSSEC 并保存').waitFor();await page.getByRole('alertdialog').getByRole('button',{name:'取消',exact:true}).click()
 await b('启用 DNSSEC').click();await b('停用 DNSSEC').waitFor()
 await open(4);await b('停用 DNSSEC').waitFor();await page.getByText('1234 13 2 ABCD',{exact:true}).waitFor()
 assert.equal(await b('启用 DNSSEC').count(),0);await b('停用 DNSSEC').click()
 await page.getByText(/删除 DS 记录并等待/).waitFor();await b('确认停用').click()
 await page.locator('.dnssec-card').waitFor({state:'detached'})
 await open('hosted-2');assert.equal(await b('启用 DNSSEC').count(),0)
 await apex();await panel.getByText(/外部托管的根域不支持 CNAME/).waitFor()
 assert(await b('保存记录').isDisabled());assert.equal(await b('一键开启 DNSSEC 并保存').count(),0)
 // Admin roots must use the same explicit capability. Reset fixture for the page.
 status[2].enabled=false;status[4].enabled=true
 await page.goto(origin.origin+'/admin/root-domains')
 const rootRow=id=>page.getByRole('row').filter({hasText:'root'+id+'.example.net'})
 const manage=id=>rootRow(id).locator('button[title="管理 DNSSEC"]')
 await rootRow(1).getByRole('button',{name:'未支持',exact:true}).click()
 const modal=page.locator('.modal.modal-open').filter({hasText:'DNSSEC'})
 await modal.waitFor();await modal.getByText('未支持',{exact:true}).waitFor()
 assert.equal(await modal.getByRole('button',{name:'启用 DNSSEC',exact:true}).count(),0)
 await page.keyboard.press('Escape').catch(()=>{})
 // Use explicit modal close button if Escape is not wired on this legacy surface.
 if(await modal.count())await modal.locator('.modal-action button').click()
 await manage(2).click();await modal.getByRole('button',{name:'启用 DNSSEC',exact:true}).waitFor()
 if(await modal.count())await modal.locator('.modal-action button').click()
 await manage(4).click();await modal.getByRole('button',{name:'停用 DNSSEC',exact:true}).waitFor()
 assert.equal(await modal.getByRole('button',{name:'启用 DNSSEC',exact:true}).count(),0)
 assert.deepEqual(writes,[['/api/domains/2/dnssec/enable','POST'],['/api/domains/4/dnssec/disable','POST']])
 assert.deepEqual(errors,[]);console.log('PASS DNSSEC member/admin capability',width,'supported, undeclared, remote, active legacy, hosted, apex prompts, no wrong writes')
 await ctx.close()
}}finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
