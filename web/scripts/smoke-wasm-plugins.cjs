// Browser-level UI contract. Only local pages and intercepted APIs. This suite
// verifies exact multipart/JSON and interaction, not provider or live DNS health.
const assert = require('node:assert/strict')
const {readFileSync} = require('node:fs')
const {createHash} = require('node:crypto')
const {chromium} = require('playwright')
const origin = new URL(process.env.FEOK_PREVIEW_ORIGIN || 'http://127.0.0.1:3001')
assert(['127.0.0.1','localhost','[::1]'].includes(origin.hostname))
const sample = process.env.FEOK_WASM_SAMPLE ? readFileSync(process.env.FEOK_WASM_SAMPLE) : Buffer.from('multipart fixture; parsing is covered by Go tests')
const digest=createHash('sha256').update(sample).digest('hex')
const schema={type:'object',additionalProperties:false,required:['region','weight','active','hosts'],properties:{
  region:{type:'string',title:'机房',enum:['edge','east']},weight:{type:'integer',title:'权重',minimum:0,maximum:10},
  active:{type:'boolean',title:'允许'},hosts:{type:'array',title:'服务器',minItems:2,maxItems:2,items:{type:'string',minLength:3,maxLength:64}},
  note:{type:'string',title:'备注',maxLength:50},
}}
const ns=['a.dns.test','b.dns.test']
const defaults=['alpha.ns.test','bravo.ns.test','charlie.ns.test','delta.ns.test']
const previous=['alpha.old.test','bravo.old.test','charlie.old.test']
const domain={id:3,full_domain:'demo.site.test',root_domain:{domain:'site.test'},status:'active',subdomain:'demo',use_default_nameservers:true,nameservers:JSON.stringify(previous)}
const perms={schema_version:2,id:'edge-demo',name:'Edge Resolver',version:'1.0.0',runtime:'wasm',host_api:'^2.0.0',capabilities:['dns.nameservers'],icon:'layers'}
const native={manifest:{id:'native-demo',name:'Native Resolver',version:'1.1.0',driver:'nameservers-v1',description:'demo'},kind:'nameservers',source:'database',configured:true,enabled:true,user_enabled:true}
const adminRoot='/api/admin/wasm-plugins'
const userRoot='/api/user/wasm-plugins'
async function exercise(page,width) {
  const errs=[],writes=[],external=[]
  let listedDomain=domain
  let installed=false,adminConfig=false,open=false,userOff=false,userConfig=false,site=false,wrongPreview=false,conflict=false,partial=false,badSchema=false,locked=false
  const record={manifest:perms,digest,admin_schema:schema,user_schema:schema,configured:false,enabled:false,user_enabled:false}
  await page.addInitScript(w=>{
    localStorage.setItem('theme',w<500?'dark':'light')
    if(location.pathname==='/login')localStorage.removeItem('token');else localStorage.setItem('token','local-ui-fixture')
  },width)
  page.on('pageerror',e=>errs.push(e.message))
  await page.route('**/*',async route=>{
    const r=route.request(),u=new URL(r.url()),p=u.pathname,method=r.method()
    if(u.origin==='https://cloudflare-dns.com'&&p==='/dns-query'&&method==='GET')return route.fulfill({json:{Answer:[]}})
    if(u.origin!==origin.origin){ external.push(u.hostname);return route.abort() }
    if(!p.startsWith('/api/'))return route.continue()
    const ok=(json,status=200)=>route.fulfill({status,json})
    const done=()=>route.fulfill({status:204})
    if(method==='GET'){
      if(p===adminRoot)return ok({can_encrypt:!locked,plugins:installed?[{...record,configured:adminConfig,enabled:site,user_enabled:open}]:[]})
      if(p===userRoot)return ok({can_encrypt:!locked,plugins:!installed||(!open&&!userConfig)?[]:[{manifest:perms,digest,user_schema:badSchema?{type:'object',additionalProperties:false,properties:{password:{type:'string',format:'password'}}}:schema,
        configured:userConfig,user_enabled:open&&!userOff,enabled:userConfig&&open&&!userOff&&!locked}]})
      if(p===userRoot+'/edge-demo/domains/3/nameservers')return ok({domain:wrongPreview?'wrong.example':domain.full_domain,nameservers:ns})
      const maps={
        '/api/public/status':{status:'operational',nameservers:defaults,root_domains:[]},
        '/api/public/site-config':{site_name:'Feok',default_nameservers:defaults,oauth:{github:true,nodeloc:false},login_plugins:[{id:'team-id',name:'Team ID',icon:'key'},{id:'bad-id',name:'Other ID',icon:'https://not-a-real-host.invalid/other.svg'}]},
        '/api/user/profile':{id:1,is_admin:true,username:'fixture',email_verified:true},
        '/api/admin/plugins':{plugins:[native],examples:[],can_encrypt:true},
        '/api/user/plugins':{plugins:[{...native,source:'personal'}],can_encrypt:true},
        '/api/domains':{domains:[listedDomain]},
        '/api/domains/3/dnssec':{enabled:true,keys:[],parent_signed:true,ds_pending:true,ds_published:false,chain_valid:false},
      }
      return ok(maps[p]||{})
    }
    if(p===adminRoot&&method==='POST'){
      assert.match(r.headers()['content-type'],/multipart\/form-data.*boundary=/)
      assert(r.postDataBuffer().includes(sample));writes.push([p,'file']);installed=true
      return ok({id:perms.id,digest},201)
    }
    const body=r.postDataJSON()
    writes.push([p,body])
    if(p===adminRoot+'/edge-demo/config'){adminConfig=true;return done()}
    if(p===adminRoot+'/edge-demo/test'){return ok({domain:body.domain,nameservers:ns})}
    if(p===adminRoot+'/edge-demo/state'){if('enabled'in body)site=body.enabled;if('user_enabled'in body)open=body.user_enabled;return done()}
    if(p===userRoot+'/edge-demo/config'){userConfig=method!=='DELETE';return done()}
    if(p==='/api/domains/3/nameservers')return partial?ok({error:'internal provider detail should not be echoed'},502):conflict?ok({error:'配置已变化，请重新读取'},409):done()
    throw Error('Unexpected write '+method+' '+p)
  })
  const go=p=>page.goto(new URL(p,origin).href,{waitUntil:'domcontentloaded'})
  const card=()=>page.getByRole('article',{name:'Edge Resolver',exact:true})
  const dlg=page.locator('dialog.plugin-modal[open]')
  const btn=(root,text)=>root.getByRole('button',{name:text,exact:true})
  const close=()=>dlg.getByRole('button',{name:'关闭',exact:true}).last().click()
  const option=async (q,name)=>{await q.click();await page.getByRole('option',{name,exact:true}).click()}
  const confirm=()=>page.getByRole('alertdialog').getByRole('button',{name:'确认',exact:true}).click()
  async function assertWidth(){
    await page.waitForFunction(()=>document.documentElement.scrollWidth<=innerWidth+1)
    const bad=await page.locator('dialog[open], .wasm-card').evaluateAll(es=>es.some(e=>e.scrollWidth>e.clientWidth+2))
    assert(!bad)
  }
  async function fillSettings(){
    await option(dlg.getByRole('combobox',{name:'机房'}),'east')
    await dlg.locator('[name=weight]').fill('0')
    await option(dlg.getByRole('combobox',{name:'允许'}),'否')
    await dlg.locator('[name=hosts]').fill('a.dns.test\nb.dns.test\n')
  }
  const expected={config:{region:'east',weight:0,active:false,hosts:ns}}
  await go('/admin/plugins')
  await page.getByText('还没有模块。',{exact:false}).waitFor()
  await btn(page,'上传插件').click()
  await dlg.locator('input[type=file]').setInputFiles({name:'sample.ldplugin',mimeType:'application/zip',buffer:sample})
  await btn(dlg,'安装插件').click()
  await card().waitFor()
  assert.deepEqual(writes.pop(),[adminRoot,'file'])
  assert(await card().locator('[data-plugin-icon=layers]').count())
  await card().locator('summary').click();await card().getByText(digest,{exact:true}).waitFor()
  assert(await card().getByRole('switch').isDisabled())
  await btn(card(),'配置插件').click();await fillSettings();await assertWidth()
  await btn(dlg,'用 JSON 编辑列表').click()
  assert.deepEqual(JSON.parse(await dlg.locator('[name=hosts]').inputValue()),ns)
  await dlg.locator('[name=hosts]').fill('{"wrong":2}')
  await btn(dlg,'保存配置').click()
  await dlg.getByRole('alert').waitFor();assert.equal(writes.length,0)
  await dlg.locator('[name=hosts]').fill(JSON.stringify(ns))
  await btn(dlg,'保存配置').click();await dlg.waitFor({state:'hidden'})
  assert.deepEqual(writes.pop(),[adminRoot+'/edge-demo/config',expected])
  await btn(card(),'试运行').click();await dlg.getByLabel('测试域名').fill(domain.full_domain);await btn(dlg,'计算 NS').click()
  await dlg.getByRole('status').getByText(ns[0]).waitFor();await close()
  assert.deepEqual(writes.pop(),[adminRoot+'/edge-demo/test',{domain:domain.full_domain}])
  await card().getByRole('button',{name:/允许用户自行配置/}).click();await confirm()
  await page.waitForFunction(()=>document.querySelector('.wasm-card .plugin-personal')?.getAttribute('aria-pressed')==='true')
  assert.deepEqual(writes.pop(),[adminRoot+'/edge-demo/state',{user_enabled:true}])
  assert.equal(site,false,'personal permission must not enable site')
  await go('/plugins');await card().waitFor();assert.equal(await card().getByRole('switch').count(),0)
  await btn(card(),'配置插件').click();await fillSettings();await btn(dlg,'保存配置').click()
  await dlg.waitFor({state:'hidden'});assert.deepEqual(writes.pop(),[userRoot+'/edge-demo/config',expected])
  await btn(card(),'应用到域名').click()
  assert(await btn(dlg,'确认更换 NS').isDisabled())
  wrongPreview=true
  await option(dlg.locator('#ns-source'),domain.full_domain)
  await dlg.getByRole('alert').waitFor()
  assert(await btn(dlg,'确认更换 NS').isDisabled())
  await btn(dlg,'取消').click();wrongPreview=false
  await btn(card(),'应用到域名').click();await option(dlg.locator('#ns-source'),domain.full_domain)
  await dlg.getByText(ns[0],{exact:true}).waitFor();assert.equal(writes.length,0)
  await assertWidth()
  conflict=true
  await btn(dlg,'确认更换 NS').click();await dlg.getByRole('alert').waitFor()
  assert(await btn(dlg,'确认更换 NS').isDisabled())
  assert.deepEqual(writes.pop(),['/api/domains/3/nameservers',{nameservers:ns,wasm_user_plugin_id:'edge-demo'}])
  conflict=false;await option(dlg.locator('#ns-source'),domain.full_domain)
  await btn(dlg,'确认更换 NS').click();await dlg.waitFor({state:'hidden'})
  assert.deepEqual(writes.pop(),['/api/domains/3/nameservers',{nameservers:ns,wasm_user_plugin_id:'edge-demo'}])
  await go('/status')
  const statusNS=page.locator('.y-card .y-domain')
  await statusNS.nth(3).waitFor()
  assert.deepEqual(await statusNS.allTextContents(),defaults)
  await go('/domains?d=3')
  await page.getByText('DS 记录等待自动同步。',{exact:true}).waitFor()
  assert.equal(await btn(page,'发布 DS').count(),0)
  await page.locator('.y-seg button[aria-pressed=false]').first().click()
  const fields=page.locator('input[aria-label^="名称服务器 "]')
  await fields.nth(3).waitFor()
  const values=()=>fields.evaluateAll(xs=>xs.map(x=>x.value))
  assert.deepEqual(await values(),defaults)
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+2))
  await btn(page,'使用插件设置 NS').click();await option(dlg.locator('#ns-source'),'Edge Resolver · WASM')
  await dlg.getByText(ns[1],{exact:true}).waitFor()
  partial=true;await btn(dlg,'确认更换 NS').click()
  await dlg.getByText(/委派结果尚未确认/).waitFor()
  assert(await btn(dlg,'确认更换 NS').isDisabled());assert(await dlg.locator('#ns-source').isDisabled())
  assert(!await dlg.getByText('internal provider detail should not be echoed').count())
  assert.deepEqual(writes.pop(),['/api/domains/3/nameservers',{nameservers:ns,wasm_user_plugin_id:'edge-demo'}])
  await btn(dlg,'取消').click();partial=false;assert.equal(writes.length,0)
  const provider=defaults.map(host=>host.replace('.ns.', '.provider.'))
  listedDomain={...domain,root_domain:{...domain.root_domain,dns_plugin_id:'provider',nameservers:JSON.stringify(provider)}}
  await go('/domains?d=3')
  await page.locator('.y-seg button[aria-pressed=false]').first().click()
  await fields.nth(3).waitFor()
  assert.deepEqual(await values(),provider)
  listedDomain={...listedDomain,use_default_nameservers:false}
  await go('/domains?d=3')
  await fields.nth(2).waitFor()
  assert.deepEqual(await values(),previous)
  assert.equal(writes.length,0)
  listedDomain=domain
  console.log('Status and default NS agree, provider and custom NS preserved',width)
  badSchema=true;await go('/plugins');await btn(card(),'配置插件').click()
  await dlg.getByRole('alert').waitFor();assert.equal(await dlg.locator('[type=password]').count(),0)
  assert(await btn(dlg,'替换配置').isDisabled());await close()
  badSchema=false;locked=true;await go('/plugins')
  await card().getByText(/服务器配置密钥不可用/).waitFor();assert(await btn(card(),'配置插件').isDisabled())
  locked=false;userOff=true;await go('/plugins')
  await card().getByText(/个人使用已暂停/).waitFor();assert.equal(await btn(card(),'应用到域名').count(),0)
  await assertWidth()
  await go('/login')
  await page.locator('a[href="/api/auth/plugins/team-id"] [data-plugin-icon=key]').waitFor()
  await page.locator('a[href="/api/auth/plugins/bad-id"] [data-plugin-icon=oauth2-userinfo-v1]').waitFor()
  assert(!external.includes('not-a-real-host.invalid'))
  assert.deepEqual(writes,[]);assert.deepEqual(errs,[])
  console.log('WASM package + configuration + preview/commit + native icons OK',width)
}
async function main(){
  const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN,args:['--disable-dev-shm-usage']})
  try{for(const width of [1280,390,320]){
    const page=await browser.newPage({viewport:{width,height:850},reducedMotion:width===320?'reduce':'no-preference'})
    page.setDefaultTimeout(9500)
    try{await exercise(page,width)}catch(e){console.error(page.url(),(await page.locator('body').innerText()).slice(-900));throw e}
    finally{await page.close()}
  }}finally{await browser.close()}
}
main().catch(e=>{console.error(e);process.exitCode=1})
