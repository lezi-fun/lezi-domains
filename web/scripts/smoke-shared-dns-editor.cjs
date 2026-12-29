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
  await ctx.addInitScript(()=>{localStorage.setItem('token','synthetic');localStorage.setItem('locale',sessionStorage.getItem('fixture-en')?'en-US':'zh-CN');localStorage.setItem('theme',sessionStorage.getItem('fixture-en')?'dark':'light')})
  const page=await ctx.newPage();page.setDefaultTimeout(15000)
  const zone={id:7,name:'garden.example.net',state:'ready',created_at:'2026-09-02T01:00:00Z',delegation_target:'parent_dns'}
  const domain={id:7,full_domain:'garden.registrar.net',status:'active',registered_at:'2026-09-01T01:00:00Z',expires_at:'2099-01-01T00:00:00Z',use_default_nameservers:true,dns_synced:true,nameservers:'["ns1.fixture.net","ns2.fixture.net"]'}
  const a={name:'www',type:'A',ttl:3600}
  let registered=[{...a,id:101,content:'192.0.2.55',is_active:true,synced_to_powerdns:true}],hosted=[{...a,values:['192.0.2.55'],revision:'a'.repeat(64)}]
  let capability, flattened, rejectAlias=false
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
    if(isHost&&m==='GET')return json(route,{records:hosted,domain:zone,nameservers:['ns1.fixture.net','ns2.fixture.net'],protected_sets:1,apex_alias:capability,apex_flatten:flattened})
    if(p==='/api/dns/7/records'&&m==='GET')return json(route,{records:registered})
    if(m==='GET')return json(route,{})
    const arg=req.postDataJSON();writes.push({p,m,arg})
    if(isHost&&arg.name==='@'&&['CNAME','ALIAS'].includes(arg.type)){
      if(rejectAlias) return json(route,{error:'记录已变化或受保护；请刷新后重试。'},409)
      if(m==='POST'){assert.equal(arg.type,'CNAME');assert.deepEqual(arg.values,['cdn.example.net']);hosted.push({...arg,type:'ALIAS',revision:'e'.repeat(64)})}
      else throw Error('Unexpected alias write '+m)
    }else if(isHost&&m==='POST'){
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
  const checkActions=async (edit,del)=>{
    const actions=panel.locator('tbody tr').first().locator('.dns-record-actions')
    const buttons=[actions.getByRole('button',{name:edit,exact:true}),actions.getByRole('button',{name:del,exact:true})]
    const rs=[]
    for(const button of buttons){
      assert.equal(await button.locator('svg[aria-hidden=true]').count(),1)
      rs.push(await button.evaluate(b=>{const x=b.getBoundingClientRect(),c=b.closest('td').getBoundingClientRect();return {x:x.left,r:x.right,y:x.top,b:x.bottom,w:x.width,h:x.height,cellX:c.left,cellR:c.right,style:getComputedStyle(b).textDecorationLine}}))
    }
    for(const b of rs){assert(!b.style.includes('underline'));assert(b.x>=b.cellX-1&&b.r<=b.cellR+1);if(width<=680)assert(b.w>=44&&b.h>=44)}
    assert(rs[1].x>=rs[0].r-1 || rs[1].y>=rs[0].b-1)
  }
  const snapshot=async kind=>{
    const output=process.env.FEOK_LOCAL_SCREENSHOTS
    if(output){fs.mkdirSync(output,{recursive:true});await panel.screenshot({path:path.join(output,'dns-'+kind+'-'+width+'.png'),animations:'disabled'})}
  }

  await page.goto(origin.origin+'/domains?d=7');await panel.getByText('192.0.2.55',{exact:true}).waitFor()
  const expected=await headers(),shape=await geometry();assert.equal(expected.length,5)
  await snapshot('registered');await checkActions('编辑','删除')
  await by('添加记录').click();const fields=await fieldShape();await snapshot('registered-form');await by('取消').click()
  await by('编辑').click();await value().fill('192.0.2.56');await panel.getByLabel('启用记录',{exact:true}).uncheck();await by('保存记录').click();await panel.getByText('已停用',{exact:true}).waitFor()
  const toast=page.locator('.view-toast[data-tone="success"][role="status"]')
  await toast.getByText('记录已保存。',{exact:true}).waitFor()
  assert.equal(await panel.getByText('记录已保存。',{exact:true}).count(),0)
  await page.goto(origin.origin+'/domains?d=hosted-7');await panel.getByText('192.0.2.55',{exact:true}).waitFor()
  assert.deepEqual(await headers(),expected)
  const hostedShape=await geometry()
  assert.deepEqual(hostedShape,shape)
  assert.equal(await page.getByRole('button',{name:'启用 DNSSEC',exact:true}).count(),0)
  assert.equal(await by('从 PowerDNS 同步').count(),0)
  await panel.getByText('权威已确认',{exact:true}).waitFor()
  await snapshot('hosted');await checkActions('编辑','删除')
  await by('添加记录').click();assert.deepEqual(await fieldShape(),fields);await snapshot('hosted-form')
  const combo=panel.getByRole('combobox',{name:'记录类型'})
  await combo.click();assert.equal(await page.getByRole('option',{name:'ALIAS',exact:true}).count(),0)
  assert.equal(await page.getByRole('option',{name:'NS',exact:true}).count(),0)
  await page.getByRole('option',{name:'CNAME',exact:true}).click();await panel.getByText(/未能确认权威服务支持根域别名/).waitFor();assert(await by('保存记录').isDisabled())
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
  capability={available:true};await by('刷新').click();await by('添加记录').click()
  await combo.click();await page.getByRole('option',{name:'CNAME',exact:true}).click();await value().fill('cdn.example.net')
  assert(await by('保存记录').isEnabled());await panel.getByText(/根域别名会跟随目标/).waitFor()
  assert.equal(await page.getByRole('alertdialog').count(),0)
  await by('保存记录').click();const row=panel.locator('tbody tr').filter({hasText:'CNAME · 扁平化'})
  await row.getByText('cdn.example.net',{exact:true}).waitFor();await toast.getByText('已核对权威记录。',{exact:true}).waitFor()
  assert.equal(await toast.evaluate(el=>getComputedStyle(el).position),'fixed')
  assert.equal(await panel.getByText('已核对权威记录。',{exact:true}).count(),0)
  const shot=process.env.FEOK_LOCAL_SCREENSHOTS;if(shot&&width===390) {fs.mkdirSync(shot,{recursive:true});await page.screenshot({path:path.join(shot,'hosted-alias-toast-390.png'),animations:'disabled'})}
  await toast.waitFor({state:'detached',timeout:5500})
  await by('添加记录').click();await panel.getByText(/不能与同名 A\/AAAA 并存/).waitFor();assert(await by('保存记录').isDisabled());await by('取消').click()
  await row.getByRole('button',{name:'编辑'}).click();await value().fill('other.example.net');rejectAlias=true
  await by('保存记录').click();await panel.getByRole('alert').filter({hasText:'记录已变化'}).waitFor();assert(await by('保存记录').isDisabled());assert.equal(await toast.count(),0)
  assert.equal(writes.length,6);assert.deepEqual(errors,[])
  // A signed apex uses the same editor, but status is a durable host intent.
  // Verify stale/unknown outcomes never use the ordinary positive label.
  capability={available:true,mode:'managed'}
  flattened={state:'fresh',effective_ttl:60,addresses:['93.184.216.40','2606:4700:4700::29'],last_confirmed:'2026-12-29T10:00:00Z',upstream_validated:true}
  await by('刷新').click()
  await row.getByText('地址已确认',{exact:true}).waitFor()
  await row.getByText('实际 60s',{exact:true}).waitFor()
  await row.getByText('当前权威地址',{exact:true}).click()
  await row.getByText('上游 DNSSEC 已验证',{exact:true}).waitFor()
  await row.getByText('93.184.216.40',{exact:true}).waitFor()
  if(width===390)await snapshot('hosted-signed')
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1))
  await row.getByRole('button',{name:'编辑'}).click()
  await panel.getByText(/自动刷新普通 A\/AAAA/).waitFor()
  assert(await by('保存记录').isEnabled());await by('取消').click()
  flattened={...flattened,state:'stale'}
  await by('刷新').click()
  await row.getByText('解析异常，保留上次地址',{exact:true}).waitFor()
  assert.equal(await row.locator('.positive').count(),0)
  flattened={...flattened,state:'expired',addresses:[],effective_ttl:undefined}
  await by('刷新').click();await row.getByText('暂无有效地址，等待恢复',{exact:true}).waitFor()
  flattened={...flattened,state:'conflict'}
  await by('刷新').click();await row.getByText('权威记录或签名状态需核对',{exact:true}).waitFor()
  await row.getByText('为保护已有记录，已暂停写入。',{exact:true}).waitFor()
  await page.evaluate(()=>sessionStorage.setItem('fixture-en','1'))
  hosted.push({name:'long',type:'TXT',ttl:300,values:['"'+('record-value-'.repeat(16))+'"'],revision:'f'.repeat(64)})
  for(const id of ['7','hosted-7']){
    await page.goto(origin.origin+'/domains?d='+id)
    await panel.locator('tbody tr').first().waitFor();await checkActions('Edit','Delete')
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1))
    if(width===390)await snapshot(id==='7'?'registered-en-dark':'hosted-en-dark')
  }
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1))
  console.log('PASS paired DNS editor',width,'identical table/field layout',JSON.stringify(shape),'different APIs, RRset priorities, safe constraints, delete confirmation')
  await ctx.close()
}}finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
