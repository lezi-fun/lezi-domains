// Offline UI regression. The registry and hosted primary keys deliberately collide.
// DNS, profile and registration responses are synthetic, never public network calls.
const { chromium } = require(process.env.FEOK_PLAYWRIGHT_MODULE || 'playwright')
const assert=require('node:assert/strict')
const origin=new URL(process.env.FEOK_PREVIEW_ORIGIN||'http://127.0.0.1:3001')
if(origin.protocol!=='http:'||!['localhost','127.0.0.1'].includes(origin.hostname)) throw Error('Loopback only')
;(async()=>{
 const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN||undefined,headless:true,args:['--no-sandbox']})
 try{for(const width of [1280,390,320]){
  const ctx=await browser.newContext({viewport:{width,height:840},reducedMotion:width<400?'reduce':'no-preference',serviceWorkers:'block'})
  await ctx.addInitScript(()=>{localStorage.setItem('token','synthetic');localStorage.setItem('locale','zh-CN')})
  const page=await ctx.newPage();page.setDefaultTimeout(15000);page.setDefaultNavigationTimeout(45000)
  const errs=[],writes=[],seen=[]
  page.on('pageerror',err=>errs.push(err.message))
  const hosted={id:7,name:'garden.fixture.net',state:'ready',created_at:'2026-09-02T01:00:00Z',delegation_target:'parent_dns'}
  const pending={...hosted,id:8,name:'pending.fixture.net',state:'preparing'}
  const registered={id:7,full_domain:'school.registrar.net',status:'active',registered_at:'2026-09-01T01:00:00Z',expires_at:'2099-01-01T00:00:00Z',use_default_nameservers:true,dns_synced:true,nameservers:'["ns1.fixture.net","ns2.fixture.net"]'}
  let records=[{name:'www',type:'A',values:['192.0.2.55'],ttl:300,revision:'a'.repeat(64)}],ready=false,offline=false,failOne=false,emptyReg=false
  await page.route('**/*',async route=>{
   const req=route.request(), u=new URL(req.url()),p=u.pathname,m=req.method()
   if(u.origin!==origin.origin)return route.abort()
   if(!p.startsWith('/api/'))return route.continue()
   const json=(v,k=200)=>route.fulfill({status:k,contentType:'application/json',body:JSON.stringify(v)})
   seen.push(m+' '+p);if(m!=='GET')writes.push(m+' '+p)
   if(p==='/api/public/site-config')return json({site_name:'Fixture',allow_external_domains:false})
   if(p==='/api/user/profile')return json({id:1,username:'test',is_admin:false,domain_quota:5})
   if(p==='/api/domains')return json({domains:emptyReg?[]:[registered]})
   if(p.endsWith('/delegation-health')&&m==='GET')return json({state:'unknown',reason:'parent_unconfirmed',next_check_at:new Date(Date.now()+60000).toISOString()})
   if(p==='/api/external-domains'&&u.searchParams.get('view')==='inventory')return offline?json({error:'offline'},503):json({enabled:ready,domains:[hosted,pending]})
   if(p==='/api/external-domains')return json({enabled:ready,domains:[hosted,pending],claims:[],nameservers:[]})
   if(p==='/api/external-domains/7/records'){
    if(m==='GET')return json({domain:hosted,records,nameservers:['ns1.fixture.net','ns2.fixture.net'],protected_sets:0})
    const arg=req.postDataJSON()
    if(m==='POST'){assert.deepEqual(arg.values,['"plain text"','"kept" "chunks"']);records.push({...arg,revision:'b'.repeat(64)})}
    else if(m==='PUT'){
      assert.equal(arg.revision,'b'.repeat(64));if(failOne){failOne=false;return json({error:'记录已变化或受保护；请刷新后重试。'},409)}
      records=[records[0],{...arg,revision:'c'.repeat(64)}]
    }else if(m==='DELETE'){assert.equal(arg.revision,'c'.repeat(64));records=records.slice(0,1)}else throw Error('Unexpected method')
    return route.fulfill({status:204,body:''})
   }
   if(m!=='GET')throw Error('Wrong mutation '+m+' '+p)
   if(p==='/api/dns/7/records')return json({records:[]})
   return json({})
  })
  const b=name=>page.getByRole('button',{name,exact:true}), r=name=>page.getByRole('listitem').filter({hasText:name})
  await page.goto(origin.origin+'/dashboard');await page.getByRole('link').filter({hasText:hosted.name}).click();await page.waitForURL(/d=hosted-7$/)
  await page.getByRole('heading',{name:hosted.name,exact:true}).waitFor();await page.locator('.hosted-record').getByText('www').waitFor()
  assert.equal(await b('续费').count(),0);assert.equal(seen.includes('GET /api/dns/7/records'),false)
  const filter=page.locator('aside input[type=search]');await filter.fill(hosted.name);await r(registered.full_domain).waitFor({state:'detached'});assert.equal(await r(hosted.name).count(),1)
  await filter.fill('');await r(registered.full_domain).waitFor();await page.getByRole('tab',{name:/需要处理/}).click()
  await r(pending.name).waitFor();assert.equal(await r(hosted.name).count(),0);await page.getByRole('tab',{name:/全部/}).click()
  await r(registered.full_domain).click();await page.waitForURL(/d=7$/);await page.getByText(registered.full_domain,{exact:true}).last().waitFor()
  await r(hosted.name).click();await page.waitForURL(/d=hosted-7$/);await page.reload();await b('添加记录').waitFor()
  if(width<500){assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)); assert(await page.locator('.domain-detail').evaluate(el=>el.getBoundingClientRect().top < innerHeight))}
  await b('添加记录').click();await page.getByLabel(/主机名/).fill('_verify');await page.getByRole('combobox',{name:'记录类型'}).click();await page.getByRole('option',{name:'TXT',exact:true}).click()
  await page.getByLabel('记录值',{exact:true}).fill('plain text');await b('添加记录值').click();await page.getByLabel('记录值',{exact:true}).last().fill('"kept" "chunks"');await b('保存记录').click()
  const txt=page.locator('.hosted-record').filter({hasText:'_verify'})
  await txt.getByText('"plain text"',{exact:true}).waitFor()
  await page.getByRole('searchbox',{name:'筛选记录'}).fill('plain text');assert.equal(await page.locator('.hosted-record').count(),1);await page.getByRole('searchbox',{name:'筛选记录'}).fill('')
  await txt.getByRole('button',{name:'编辑'}).click();failOne=true;await b('保存记录').click();await page.getByRole('alert').filter({hasText:'记录已变化'}).waitFor();assert.equal(writes.length,2)
  assert(await b('保存记录').isDisabled());await b('取消').click();await b('刷新').click();await txt.getByRole('button',{name:'编辑'}).click();await b('移除此值').click();await page.getByLabel('记录值',{exact:true}).fill('next');await b('保存记录').click();await txt.getByText('"next"',{exact:true}).waitFor()
  await txt.getByRole('button',{name:'删除'}).click();assert.equal(writes.length,3);await b('确认删除').click();await txt.waitFor({state:'detached'})
  await r(pending.name).click();await page.getByRole('heading',{name:'导入尚未确认'}).waitFor();assert.equal(await b('添加记录').count(),0);assert(!seen.includes('GET /api/external-domains/8/records'))
  if(width===320){ready=true;await page.reload();await page.getByRole('link',{name:'继续验证与导入'}).click();await page.getByLabel('域名或子域名',{exact:true}).waitFor();assert.equal(await page.getByLabel('域名或子域名',{exact:true}).inputValue(),pending.name)}
  await page.goto(origin.origin+'/domains?d=hosted-9999');await page.getByText(/没有找到这个域名/).waitFor();assert.equal(await b('添加记录').count(),0)
  emptyReg=true;await page.goto(origin.origin+'/domains');await r(hosted.name).waitFor()
  await page.goto(origin.origin+'/dashboard');await page.getByText('剩余注册配额').locator('..').getByText('5',{exact:true}).waitFor()
  await page.getByText('我的域名',{exact:true}).locator('..').getByText('2',{exact:true}).waitFor()
  offline=true;await page.goto(origin.origin+'/domains');await page.getByRole('alert').filter({hasText:'托管域名暂时无法加载'}).waitFor()
  offline=false;await b('重试').click();await r(hosted.name).waitFor()
  assert.deepEqual(writes,['POST','PUT','PUT','DELETE'].map(m=>m+' /api/external-domains/7/records'));assert.deepEqual(errs,[])
  console.log('PASS hosted portfolio',width,'equal ID, disabled intake, search, direct edit, revision conflict, reload, pending, quota, failure recovery');await ctx.close()
 }}finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
