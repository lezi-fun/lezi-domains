// Entirely offline member portfolio, fake PowerDNS result and real production Next frontend.
const {chromium,webkit}=require(process.env.FEOK_PLAYWRIGHT_MODULE||'playwright')
const assert=require('node:assert/strict'), fs=require('node:fs')
const origin=new URL(process.env.FEOK_PREVIEW_ORIGIN||'http://127.0.0.1:3001')
if(origin.protocol!=='http:'||!['localhost','127.0.0.1'].includes(origin.hostname))throw Error('Loopback only')
const engine=process.env.FEOK_BROWSER_ENGINE==='webkit'?webkit:chromium
;(async()=>{
 const browser=await engine.launch(engine===webkit?{headless:true}:{headless:true,executablePath:process.env.BROWSER_BIN||undefined,args:['--no-sandbox']})
 try {
  for(const width of [1280,390,320]){
   const ctx=await browser.newContext({viewport:{width,height:850},deviceScaleFactor:width<500?2:1,isMobile:width<500,hasTouch:width<500,colorScheme:width===320?'light':'dark',reducedMotion:width===320?'reduce':'no-preference',serviceWorkers:'block',acceptDownloads:true})
   await ctx.addInitScript(()=>{localStorage.setItem('token','synthetic');localStorage.setItem('locale','zh-CN')})
   const page=await ctx.newPage();page.setDefaultTimeout(20000);page.setDefaultNavigationTimeout(45000)
   const errs=[],writes=[],revision='a'.repeat(64)
   page.on('pageerror',e=>errs.push(e.message))
   const zone={id:7,name:'garden.fixture.net',state:'ready',created_at:'2026-09-01T01:00:00Z',delegation_target:'parent_dns'}
   const registered={id:7,full_domain:'school.registrar.net',status:'active',registered_at:'2026-09-01T01:00:00Z',expires_at:'2099-01-01T00:00:00Z',use_default_nameservers:true,dns_synced:true,nameservers:'["ns1.fixture.net","ns2.fixture.net"]'}
   let scenario='delegated',removed=false,zonePresent=true,readWait=false
   const ns=['ns1.fixture.net','ns2.fixture.net'], rrsets=[{name:'www.garden.fixture.net.',type:'A',ttl:300,records:[{content:'192.0.2.11',disabled:false}]}]
   const managed={name:'@',type:'ALIAS',ttl:120,values:['edge.fixture.net.']}
   await page.route('**/*',async route=>{
    const req=route.request(),u=new URL(req.url()),p=u.pathname,m=req.method()
    if(u.origin!==origin.origin)return route.abort()
    if(!p.startsWith('/api/'))return route.continue()
    const json=(v,k=200)=>route.fulfill({status:k,contentType:'application/json',body:JSON.stringify(v)})
    if(p==='/api/public/site-config')return json({site_name:'Fixture',allow_external_domains:true})
    if(p==='/api/user/profile')return json({id:1,username:'fixture',domain_quota:5})
    if(p==='/api/domains')return json({domains:[registered]})
    if(p==='/api/external-domains')return json({enabled:true,domains:removed?[]:[zone],claims:[],nameservers:ns})
    if(p==='/api/external-domains/7/records'&&m==='GET')return json({domain:zone,records:[{name:'www',type:'A',values:['192.0.2.11'],ttl:300,revision}],nameservers:ns,protected_sets:0})
    if(p.endsWith('/delegation-health'))return json({state:'healthy',expected_nameservers:ns,next_check_at:new Date(Date.now()+60000).toISOString()})
    if(p==='/api/external-domains/7/removal-info'&&m==='GET')return json(removed?{removed:true,name:zone.name}:{name:zone.name,state:zone.state,revision,nameservers:ns,zone_present:zonePresent,rrsets:zonePresent?rrsets:undefined,managed_apex_alias:zonePresent?managed:undefined})
    if(p==='/api/external-domains/7'&&m==='DELETE'){
     const data=req.postDataJSON();assert.deepEqual(data,{confirm_name:zone.name,revision,waited_for_ttl:true});writes.push(scenario)
     if(scenario==='delegated')return json({error:'父区仍指向本站权威 NS。'},409)
     if(scenario==='pending'){zone.state='deleting';zonePresent=false;return json({error:'删除结果尚未确认。已保留域名归属。'},502)}
     readWait=true;await new Promise(r=>setTimeout(r,250));removed=true;readWait=false
     return json({removed:true,name:zone.name})
    }
    if(m!=='GET')throw Error('Unexpected mutation '+m+' '+p)
    return json({})
   })
   const b=(n)=>page.getByRole('button',{name:n,exact:true})
   const item=n=>page.getByRole('listitem').filter({hasText:n})
   await page.goto(origin.origin+'/domains')
   await item(zone.name).waitFor()
   // The two actions formerly occupied identical mobile grid coordinates.
   const con=page.locator('#domain-picker .portfolio-connect-action'),reg=page.locator('#domain-picker .portfolio-register-action')
   await con.waitFor();await reg.waitFor()
   await page.waitForTimeout(400)
   const [a,z]=await Promise.all([con.boundingBox(),reg.boundingBox()])
   assert(a&&z)
   assert(!(a.x<z.x+z.width&&z.x<a.x+a.width&&a.y<z.y+z.height&&z.y<a.y+a.height),'action bounds overlap')
   assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1))
   // Click dispatch can only work if the intended link is the topmost hit.
   await con.scrollIntoViewIfNeeded()
   assert(await con.evaluate(el=>{const r=el.getBoundingClientRect();return el.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2))}))
   if(process.env.FEOK_SCREEN_DIR)await page.screenshot({path:process.env.FEOK_SCREEN_DIR+'/hosted-header-'+width+'.png'})
   await con.click();await page.waitForURL(/\/external-domains$/);await page.getByLabel('域名或子域名',{exact:true}).waitFor()
   await page.goto(origin.origin+'/domains?d=hosted-7')
   await b('删除外部域名').click()
   const dialog=page.getByRole('dialog',{name:'删除外部域名'})
   await dialog.waitFor()
   const confirm=dialog.getByRole('button',{name:'确认删除托管区'})
   const field=dialog.getByLabel('输入完整域名确认')
   const ack=dialog.getByRole('checkbox')
   await field.waitFor()
   assert(await confirm.isDisabled())
   await field.fill('incorrect.net');await ack.check();assert(await confirm.isDisabled())
   await field.fill(zone.name);await ack.uncheck();assert(await confirm.isDisabled())
   // Backup is local browser download; no additional mutation or permission.
   const downloadPromise=page.waitForEvent('download')
   await dialog.getByRole('button',{name:'下载 DNS 记录备份 (JSON)'}).click()
   const download=await downloadPromise;assert.equal(download.suggestedFilename(),zone.name+'-dns.json')
   const buf=fs.readFileSync(await download.path(),'utf8');assert.deepEqual(JSON.parse(buf).rrsets,rrsets);assert.deepEqual(JSON.parse(buf).managed_apex_alias,managed)
   await dialog.getByText(/备份包括根域别名的目标/).waitFor()
   await ack.check()
   if(process.env.FEOK_SCREEN_DIR)await page.screenshot({path:process.env.FEOK_SCREEN_DIR+'/hosted-remove-'+width+'.png'})
   assert(await dialog.evaluate(el=>{const d=el.getBoundingClientRect();return d.x>=-1&&d.right<=innerWidth+1&&d.height<=innerHeight+1}))
   await confirm.click();await dialog.getByRole('alert').filter({hasText:'父区仍指向本站'}).waitFor()
   assert.equal(writes.length,1);assert.equal(await item(zone.name).count(),1)
   await dialog.getByRole('button',{name:'重新读取确认资料'}).click()
   await field.fill(zone.name);await ack.check();scenario='pending'
   await confirm.click();await dialog.getByRole('alert').filter({hasText:'删除结果尚未确认'}).waitFor()
   assert.equal(await item(zone.name).count(),1)
   await dialog.getByRole('button',{name:'取消'}).click()
   await page.getByRole('heading',{name:'删除结果待确认'}).waitFor()
   assert.equal(await b('添加记录').count(),0)
   await b('核对删除').click();await field.waitFor()
   assert.equal(await dialog.getByRole('button',{name:'下载 DNS 记录备份 (JSON)'}).count(),0)
   await field.fill(zone.name);await ack.check()
   scenario='confirmed';await confirm.click()
   await item(zone.name).waitFor({state:'detached'});await item(registered.full_domain).waitFor()
   assert(!page.url().includes('hosted-7'))
   assert.deepEqual(writes,['delegated','pending','confirmed'])
   assert.deepEqual(errs,[])
   console.log('PASS hosted removal',width,'distinct header actions, correct click, safe confirmation, backup, pending and receipt, same-ID registered row retained')
   await ctx.close()
  }
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
