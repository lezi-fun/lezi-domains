// Same registered/hosted domain ID deliberately. All APIs are loopback fixtures.
const {chromium} = require(process.env.FEOK_PLAYWRIGHT_MODULE || 'playwright')
const assert=require('node:assert/strict')
const fs=require('node:fs')
const path=require('node:path')
const origin=new URL(process.env.FEOK_PREVIEW_ORIGIN||'http://127.0.0.1:3001')
if(origin.protocol!=='http:'||!['localhost','127.0.0.1'].includes(origin.hostname))throw Error('Loopback only')
;(async()=>{
const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN||undefined,headless:true,args:['--no-sandbox']})
try{for(const width of [1280,390,320]){
  const ctx=await browser.newContext({viewport:{width,height:900},reducedMotion:width===320?'reduce':'no-preference',serviceWorkers:'block'})
  await ctx.addInitScript(()=>{localStorage.setItem('token','synthetic');localStorage.setItem('locale','zh-CN');localStorage.setItem('theme','light')})
  const page=await ctx.newPage();page.setDefaultTimeout(15000)
  const zone={id:7,name:'garden.example.net',state:'ready',created_at:'2026-09-02T01:00:00Z',delegation_target:'parent_dns'}
  const domain={id:7,full_domain:'garden.registrar.net',status:'active',registered_at:'2026-09-01T01:00:00Z',expires_at:'2099-01-01T00:00:00Z',use_default_nameservers:true,dns_synced:true,nameservers:'["ns1.fixture.net","ns2.fixture.net"]'}
  const a={name:'www',type:'A',ttl:3600}
  let registered=[{...a,id:101,content:'192.0.2.55',is_active:true,synced_to_powerdns:true}],hosted=[{...a,values:['192.0.2.55'],revision:'a'.repeat(64)}]
  const errors=[],writes=[]
  page.on('pageerror',e=>errors.push(String(e)))
  const json=(route,value,status=200)=>route.fulfill({status,contentType:'application/json',body:JSON.stringify(value)})
  await page.route('**/*',async route=>{
    const req=route.request(),u=new URL(req.url()),p=u.pathname,m=req.method()
    if(u.origin!==origin.origin)return route.abort()
    if(!p.startsWith('/api/'))return route.continue()
    if(p==='/api/public/site-config')return json(route,{site_name:'Fixture',allow_external_domains:true,default_nameservers:['ns1.fixture.net','ns2.fixture.net']})
    if(p==='/api/user/profile')return json(route,{id:1,username:'demo',domain_quota:10})
    if(p==='/api/domains')return json(route,{domains:[domain]})
    if(p==='/api/domains/7/dnssec')return json(route,{enabled:false,keys:[]})
    if(p.endsWith('/delegation-health')&&m==='GET')return json(route,{state:'unknown',reason:'parent_unconfirmed',next_check_at:new Date(Date.now()+60000).toISOString()})
    if(p==='/api/external-domains')return json(route,{enabled:true,domains:[zone],claims:[],nameservers:[]})
    const isHost=p==='/api/external-domains/7/records'
    if(isHost&&m==='GET')return json(route,{records:hosted,domain:zone,nameservers:['ns1.fixture.net','ns2.fixture.net'],protected_sets:1})
    if(p==='/api/dns/7/records'&&m==='GET')return json(route,{records:registered})
    if(m==='GET')return json(route,{})
    const arg=req.postDataJSON();writes.push({p,m,arg})
    if(isHost&&m==='POST'){
      assert.equal(arg.name,'mail');assert.equal(arg.type,'MX');assert.equal(arg.ttl,30)
      assert.deepEqual(arg.values,['10 mx1.example.net','20 mx2.example.net']);assert.equal(arg.revision,'')
      hosted.push({...arg,revision:'b'.repeat(64)})
    }else if(isHost&&m==='PUT'){
      assert.equal(arg.revision,'b'.repeat(64));assert.deepEqual(arg.values,['10 mx1.example.net','25 mx3.example.net'])
      hosted=hosted.map(v=>v.type==='MX'?{...arg,revision:'c'.repeat(64)}:v)
    }else if(isHost&&m==='DELETE'){
      assert.deepEqual(arg,{name:'mail',type:'MX',revision:'c'.repeat(64)});hosted=hosted.filter(v=>v.type!=='MX')
    }else if(p==='/api/dns/7/records/101'&&m==='PUT'){
      assert.deepEqual(arg,{type:'A',name:'www',content:'192.0.2.56',ttl:3600,priority:null,is_active:false})
      registered=[{...registered[0],...arg}]
    }else throw Error('Unexpected write '+m+' '+p)
    return route.fulfill({status:204,body:''})
  })
  const panel=page.locator('.dns-editor'), by=name=>panel.getByRole('button',{name,exact:true})
  const value=()=>panel.getByLabel('记录值',{exact:true})
  const form=()=>panel.locator('.record-form')
  const headers=()=>panel.locator('th').allTextContents()
  const fieldShape=()=>form().locator('.record-fields>label').evaluateAll(labels=>labels.map(label=>label.firstChild?.textContent))
  const geometry=()=>panel.evaluate(el=>({width:Math.round(el.getBoundingClientRect().width),grid:getComputedStyle(el).display,
    rowLayout:getComputedStyle(el.querySelector('tbody tr')).display,cols:[...el.querySelectorAll('th')].map(th=>Math.round(th.getBoundingClientRect().width)),
    control:getComputedStyle(el.querySelector('.button-primary')).borderRadius}))
  const snapshot=async kind=>{
    const output=process.env.FEOK_LOCAL_SCREENSHOTS
    if(output){fs.mkdirSync(output,{recursive:true});await panel.screenshot({path:path.join(output,'dns-'+kind+'-'+width+'.png'),animations:'disabled'})}
  }

  await page.goto(origin.origin+'/domains?d=7');await panel.getByText('192.0.2.55',{exact:true}).waitFor()
  const expected=await headers(),shape=await geometry();assert.equal(expected.length,5)
  await snapshot('registered')
  await by('添加记录').click();const fields=await fieldShape();await snapshot('registered-form');await by('取消').click()
  await by('编辑').click();await value().fill('192.0.2.56');await panel.getByLabel('启用记录',{exact:true}).uncheck();await by('保存记录').click();await panel.getByText('已停用',{exact:true}).waitFor()
  await page.goto(origin.origin+'/domains?d=hosted-7');await panel.getByText('192.0.2.55',{exact:true}).waitFor()
  assert.deepEqual(await headers(),expected)
  const hostedShape=await geometry()
  assert.deepEqual(hostedShape,shape)
  assert.equal(await page.getByRole('button',{name:'启用 DNSSEC',exact:true}).count(),0)
  assert.equal(await by('从 PowerDNS 同步').count(),0)
  await panel.getByText('权威已确认',{exact:true}).waitFor()
  await snapshot('hosted')
  await by('添加记录').click();assert.deepEqual(await fieldShape(),fields);await snapshot('hosted-form')
  const combo=panel.getByRole('combobox',{name:'记录类型'})
  await combo.click();assert.equal(await page.getByRole('option',{name:'ALIAS',exact:true}).count(),0)
  assert.equal(await page.getByRole('option',{name:'NS',exact:true}).count(),0)
  await page.getByRole('option',{name:'CNAME',exact:true}).click();await panel.getByText(/外部托管的根域不支持/).waitFor();assert(await by('保存记录').isDisabled())
  await combo.click();await page.getByRole('option',{name:'MX',exact:true}).click()
  await panel.getByLabel('主机名',{exact:true}).fill('mail');await panel.getByLabel('TTL',{exact:true}).fill('30')
  await value().fill('mx1.example.net');await by('添加记录值').click()
  await value().last().fill('mx2.example.net');await panel.getByLabel('优先级',{exact:true}).last().fill('20')
  await by('保存记录').click();const mx=panel.getByRole('row').filter({hasText:'mail'})
  await mx.getByText('20 mx2.example.net',{exact:true}).waitFor();await mx.getByRole('button',{name:'编辑'}).click()
  assert(await combo.isDisabled());assert(await panel.getByLabel('主机名',{exact:true}).evaluate(el=>el.readOnly))
  assert.equal(await value().count(),2);assert.equal(await panel.getByLabel('优先级',{exact:true}).last().inputValue(),'20')
  await panel.getByLabel('优先级',{exact:true}).last().fill('25');await value().last().fill('mx3.example.net')
  await by('保存记录').click();await mx.getByText('25 mx3.example.net',{exact:true}).waitFor()
  await mx.getByRole('button',{name:'删除'}).click();assert.equal(writes.length,3)
  await panel.getByText(/删除整个记录集/).waitFor();await by('确认删除').click();await mx.waitFor({state:'detached'})
  await panel.getByText('192.0.2.55',{exact:true}).waitFor()
  assert.equal(writes.length,4);assert.deepEqual(errors,[])
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1))
  console.log('PASS paired DNS editor',width,'identical table/field layout',JSON.stringify(shape),'different APIs, RRset priorities, safe constraints, delete confirmation')
  await ctx.close()
}}finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
