// Synthetic HTTP contract UI test. No real accounts, DNS, or HTTPS providers.
const assert=require('node:assert/strict')
const {chromium}=require('playwright')
const origin=new URL(process.env.FEOK_PREVIEW_ORIGIN||'http://127.0.0.1:3001')
assert(origin.protocol==='http:'&&['127.0.0.1','[::1]','localhost'].includes(origin.hostname))
const schema={type:'object',additionalProperties:false,properties:{}}
const digest='b'.repeat(64), admin='/api/admin/wasm-plugins', user='/api/user/wasm-plugins'
const declared={network:['api.example.net','public-api.example.net'],storage:true,domain_read:true}
const task={id:'read-check',name:'Zone Health Task',version:'2.1.0',runtime:'wasm',schema_version:2,host_api:'^2.1.0',capabilities:['plugin.task'],permissions:declared,icon:'workflow'}
const combo={...task,id:'combo-ns',name:'Host + DNS',capabilities:['plugin.task','dns.nameservers']}
const pure={...task,id:'pure-ns',name:'Legacy NS',host_api:'^2.0.0',capabilities:['dns.nameservers'],permissions:undefined}
const only={...task,id:'zero-task',name:'Task Without Host',permissions:{}}
const malformed={...task,id:'unknown',name:'Unsupported Host',permissions:{secrets:true}}
const domain={id:7,full_domain:'owned.site.test',status:'active',subdomain:'owned',root_domain:{domain:'site.test'},nameservers:'[]',use_default_nameservers:true}
const output='<img src="https://evil.invalid/x" onerror="alert(1)">\nTask complete'
async function exercise(page,width) {
 const actions=[],errors=[],external=[]
 let enabled=false, userEnabled=false, ga=false,gu=false,consent=false,config=false,failure=false
 let opened=false
 const data=p=>({manifest:p,digest,admin_schema:schema,user_schema:schema,configured:p.id==='read-check'?opened?config:true:true,
  enabled:p.id==='read-check'?(opened?config&&userEnabled:enabled):true,user_enabled:p.id==='read-check'?userEnabled:true,
  host_admin_granted:p.id==='read-check'?ga:false,host_user_granted:p.id==='read-check'?gu:false,host_consented:p.id==='read-check'?consent:false})
 await page.addInitScript(w=>{localStorage.setItem('token','synthetic');localStorage.setItem('theme',w<500?'dark':'light')},width)
 page.on('pageerror',e=>errors.push(e.message))
 await page.route('**/*',async route=>{
  const req=route.request(),u=new URL(req.url()),p=u.pathname,m=req.method()
  if(u.origin!==origin.origin){external.push(u.host);return route.abort()}
  if(!p.startsWith('/api/'))return route.continue()
  const reply=(json,status=200)=>route.fulfill({json,status}), done=()=>route.fulfill({status:204})
  if(m==='GET'){
   if(p===admin||p===user){
    opened=p===user
    return reply({can_encrypt:true,plugins:[task,combo,pure,only,malformed].map(q=>{
      const v=data(q);if(opened){delete v.admin_schema;delete v.host_admin_granted}
      return v
    })})
   }
   return reply({
    '/api/user/profile':{id:9,is_admin:!opened,username:'fixture',email_verified:true},
    '/api/public/site-config':{site_name:'Plugin Fixture'},
    '/api/admin/plugins':{plugins:[],examples:[],can_encrypt:true},
    '/api/user/plugins':{plugins:[],can_encrypt:true},
    '/api/domains':{domains:[domain,{...domain,id:8,status:'suspended',full_domain:'disabled.test'}]},
    '/api/external-domains':{enabled:true,domains:[{id:7,name:'external.test',state:'ready'},{id:8,name:'preparing.test',state:'preparing'}],claims:[]}
   }[p]||{})
  }
  const b=req.postDataJSON()
  actions.push({m,p,b})
  if(m==='PUT'&&p===admin+'/read-check/state'){if('enabled'in b)enabled=b.enabled;if('user_enabled'in b)userEnabled=b.user_enabled;return done()}
  if(m==='PUT'&&p===admin+'/read-check/host-grants'){
    assert.equal(b.digest,digest);assert.deepEqual(Object.keys(b).sort(),['approved','digest','scope'])
    if(b.scope==='admin')ga=b.approved;else if(b.scope==='user'){gu=b.approved;if(!gu)consent=false}
    return done()
  }
  if(m==='PUT'&&p===user+'/read-check/config'){config=true;return done()}
  if(m==='PUT'&&p===user+'/read-check/host-consent'){assert.equal(b.digest,digest);consent=b.consented;return done()}
  if(m==='POST'&&p.endsWith('/read-check/run')){
   assert.equal(b.digest,digest);assert(p.startsWith(admin)?ga&&enabled:gu&&consent&&config)
   return failure?reply({error:'raw diagnostic'},409):reply({message:output})
  }
  throw Error('unexpected request '+m+' '+p)
 })
 const go=path=>page.goto(origin.origin+path,{waitUntil:'domcontentloaded'})
 const dlg=page.locator('dialog.host-modal[open]')
 const card=page.getByRole('article',{name:task.name,exact:true})
 const btn=(scope,name,exact=true)=>scope.getByRole('button',{name,exact})
 const adminApproval=()=>btn(card,/审核站点权限/,false)
 const userApproval=()=>btn(card,/审核个人权限/,false)
 const confirm=()=>page.getByRole('alertdialog').getByRole('button',{name:'确认',exact:true}).click()
 const close=()=>btn(dlg,'关闭').last().click()
 async function review(open,expected,revoke=false){
  await open.click();await dlg.getByText(digest,{exact:true}).waitFor()
  for(const host of declared.network)await dlg.getByText(host,{exact:true}).waitFor()
  await dlg.getByText('独立持久化存储').waitFor();await dlg.getByText('读取选定域名',{exact:true}).waitFor()
  const submit=btn(dlg,revoke?'确认撤销':expected)
  assert(await submit.isDisabled());await dlg.getByRole('checkbox').check();await submit.click()
  await dlg.waitFor({state:'hidden'})
 }
 async function fit(){await page.waitForFunction(()=>document.documentElement.scrollWidth<=innerWidth+1);assert(!await page.locator('[open].host-modal,.wasm-card').evaluateAll(es=>es.some(e=>e.scrollWidth>e.clientWidth+2)))}
 await go('/admin/plugins');await card.waitFor()
 assert(await btn(card,'运行任务').isDisabled())
 await page.getByRole('article',{name:'Task Without Host'}).getByRole('button',{name:/审核站点权限/}).waitFor()
 assert.equal(await page.getByRole('article',{name:'Unsupported Host'}).locator('.host-action').count(),0)
 assert.equal(await page.getByRole('article',{name:'Legacy NS'}).locator('.host-action').count(),0)
 await card.getByRole('switch').click();await confirm()
 await page.waitForFunction(()=>document.querySelector('[aria-label="Zone Health Task"] [role="switch"]').getAttribute('aria-checked')==='true')
 assert(await btn(card,'运行任务').isDisabled());assert.deepEqual(actions.pop().b,{enabled:true})
 await review(adminApproval(),'批准所列全部权限')
 assert.deepEqual(actions.pop().b,{digest,scope:'admin',approved:true});assert.equal(gu,false)
 await btn(card,'运行任务').click()
 await dlg.getByRole('combobox').waitFor();assert.equal(actions.length,0)
 await dlg.getByRole('combobox').click()
 assert.equal(await page.getByRole('option',{name:/disabled.test|preparing.test/}).count(),0)
 await page.getByRole('option',{name:/external.test/}).click();assert.equal(actions.length,0)
 await fit();await btn(dlg,'运行任务').click();await dlg.locator('.host-result').waitFor()
 assert.equal(await dlg.locator('pre').textContent(),output)
 assert.equal(await dlg.locator('.host-result img').count(),0)
 assert.deepEqual(actions.pop().b,{digest,domain_kind:'external',domain_id:7})
 await close()
 await review(userApproval(),'批准所列全部权限');assert.deepEqual(actions.pop().b,{digest,scope:'user',approved:true})
 await card.getByRole('button',{name:/允许用户自行配置/}).click();await confirm()
 await page.waitForFunction(()=>document.querySelector('[aria-label="Zone Health Task"] [aria-pressed]').getAttribute('aria-pressed')==='true')
 assert.deepEqual(actions.pop().b,{user_enabled:true})
 await go('/plugins');await card.waitFor()
 assert(await btn(card,'运行任务').isDisabled())
 await review(btn(card,/审核并同意权限/,false),'同意所列权限')
 assert.deepEqual(actions.pop().b,{digest,consented:true})
 assert(await btn(card,'运行任务').isDisabled())
 await btn(card,'配置插件').click();await page.locator('.wasm-modal[open]').getByRole('button',{name:'保存配置'}).click()
 await page.locator('.wasm-modal[open]').waitFor({state:'hidden'});assert.deepEqual(actions.pop().b,{config:{}})
 await btn(card,'运行任务').click();await dlg.getByRole('combobox').click()
 await page.getByRole('option',{name:/owned.site.test/}).click();assert.equal(actions.length,0)
 await btn(dlg,'运行任务').click();await dlg.locator('.host-result').waitFor();assert.deepEqual(actions.pop().b,{digest,domain_kind:'registered',domain_id:7})
 failure=true;await btn(dlg,'运行任务').click();await dlg.getByRole('alert').waitFor()
 assert(await btn(dlg,'运行任务').isDisabled());assert(!await dlg.getByText('raw diagnostic').count());actions.pop()
 await close()
 await review(btn(card,/撤销个人同意/,false),'',true);assert.deepEqual(actions.pop().b,{digest,consented:false})
 assert(await btn(card,'运行任务').isDisabled())
 assert.equal(await card.getByRole('button',{name:'应用到域名',exact:true}).count(),0)
 const pureCard=page.getByRole('article',{name:'Legacy NS'});await btn(pureCard,'应用到域名').waitFor()
 assert.equal(await page.getByRole('article',{name:'Host + DNS'}).getByRole('button',{name:'应用到域名',exact:true}).count(),0)
 await fit();assert.equal(actions.length,0);assert.deepEqual(errors,[]);assert(!external.includes('evil.invalid'))
 console.log('host scopes, digest review, consent, explicit task, safe output and legacy NS OK',width)
}
async function main(){
 const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN,args:['--disable-dev-shm-usage']})
 try {for(const width of [1280,320]){
  const page=await browser.newPage({viewport:{width,height:850},reducedMotion:width===320?'reduce':'no-preference'})
  page.setDefaultTimeout(12000)
  try {await exercise(page,width)}catch(e){console.error(page.url(),(await page.locator('body').innerText()).slice(-1400));throw e}finally{await page.close()}
 }}finally{await browser.close()}
}
main().catch(e=>{console.error(e);process.exitCode=1})
