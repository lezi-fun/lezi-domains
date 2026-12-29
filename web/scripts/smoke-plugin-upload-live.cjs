// Only run through TestPluginUploadBrowserE2E: real Next rewrite/streaming route,
// Go handlers, temporary SQLite registry and actual wazero; no real credentials.
const {chromium}=require('playwright')
const assert=require('node:assert/strict')
const {join}=require('node:path')
const {statSync}=require('node:fs')
const [origin,dir,token,marker]=process.argv.slice(2)
assert(new URL(origin).protocol==='http:'&&['127.0.0.1','[::1]'].includes(new URL(origin).hostname))
async function main(){
 const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN,args:['--disable-dev-shm-usage']})
 try{
  const page=await browser.newPage({viewport:{width:390,height:844},hasTouch:true,reducedMotion:'reduce'})
  page.setDefaultTimeout(10000)
  const errors=[]
  page.on('pageerror',e=>errors.push(e.message))
  const external=[]
  await page.route('**/*',r=>{const u=new URL(r.request().url());if(u.origin===new URL(origin).origin||['data:','blob:'].includes(u.protocol))return r.continue();external.push(u.hostname);return r.abort()})
  const api=path=>new URL('/api/'+path,origin).href
  const header={Authorization:'Bearer '+token}
  const registry=api('admin/wasm-plugins')
  // No writes until the correct synthetic Go backend responds through Next.
  const probe=await page.request.get(registry,{headers:header});assert.equal(probe.status(),200)
  const probeData=await probe.json();assert.equal(probeData.upload_limits.wasm_bytes,16*1024*1024)
  assert(probeData.plugins.some(p=>p.digest===marker))
  assert.equal((await page.request.get(registry)).status(),401)
  assert.equal((await page.request.get(registry,{headers:{Authorization:'Bearer '+token+'-member'}})).status(),403)
  await page.addInitScript(t=>{if(location.pathname==='/login')localStorage.removeItem('token');else localStorage.setItem('token',t+(['/plugins','/domains'].includes(location.pathname)?'-member':''))},token)
  const go=p=>page.goto(new URL(p,origin).href,{waitUntil:'domcontentloaded'})
  const dlg=page.locator('dialog.plugin-modal[open]'),btn=(p,n)=>p.getByRole('button',{name:n,exact:true}),card=n=>page.getByRole('article',{name:n,exact:true})
  await go('/admin/plugins')
  // Regression for the FreeDNS single-endpoint registrar. This exact bundle
  // previously obtained a legitimate 428 which the UI called "unknown".
  const fdFile=join(__dirname,'../../plugins/wasmplugin/examples/backend-adapter/freedns.ldplugin')
  const chooseFD=async()=>{await btn(page,'上传插件').click();await dlg.locator('input[name=file]').setInputFiles(fdFile)}
  const fdStatus=async()=>(await(await page.request.get(registry,{headers:header})).json()).plugins.find(p=>p.manifest.id==='freedns-registry')
  assert(!await fdStatus())
  await chooseFD()
  await btn(dlg,'安装插件').click()
  await dlg.getByRole('heading',{name:'核对插件权限'}).waitFor()
  await dlg.getByText('https://dash.freedns.my/api.php',{exact:true}).waitFor()
  await dlg.getByText(/GET 核对委派与解析记录，POST/).waitFor()
  assert(await btn(dlg,'确认安装').isDisabled());assert(!await fdStatus())
  await btn(dlg,'取消安装').click();assert(!await fdStatus())
  // A future host protocol must neither be acknowledged nor mislabeled as a
  // transport failure. The synthetic change affects only the preview response.
  const mode=async value=>assert.equal((await page.request.put(api('admin/test-upload-mode'),{headers:header,data:{mode:value}})).status(),204)
  await mode('future-review');await chooseFD();await btn(dlg,'安装插件').click()
  await dlg.getByRole('alert').getByText(/要求先审核权限/).waitFor()
  assert.equal(await btn(dlg,'确认安装').count(),0)
  await btn(dlg,'取消').click()
  assert(!await fdStatus())
  // Commit the real local installation, lose its response, and temporarily
  // fail the first list read. Recheck and duplicate select must send no POST.
  let posts=0
  const countWrites=req=>{if(req.url()===registry&&req.method()==='POST')posts++}
  page.on('request',countWrites)
  await mode('lose-committed-reply')
  await chooseFD();await btn(dlg,'安装插件').click();await dlg.getByRole('checkbox').check();await btn(dlg,'确认安装').click()
  await dlg.getByRole('heading',{name:'核对插件安装'}).waitFor()
  await dlg.getByText(/目前无法读取模块列表/).waitFor()
  assert.equal(posts,2);assert(await fdStatus())
  assert.equal(await btn(dlg,'安装插件').count(),0)
  await btn(dlg,'重新核对列表').click();await dlg.waitFor({state:'hidden'})
  await card('FreeDNS').waitFor()
  assert.equal(posts,2);const installedFD=await fdStatus()
  assert.equal(installedFD.enabled,false);assert(!installedFD.host_admin_granted)
  await chooseFD();await btn(dlg,'安装插件').click();await dlg.waitFor({state:'hidden'})
  assert.equal(posts,2,'the exact duplicate already in the list needs only GET')
  page.off('request',countWrites)
  console.log('PASS: FreeDNS registrar upload review + cancellation, unknown protocol fail-closed, lost 201 and failed initial GET recovered with GET only, duplicate without POST; registry entry paused.')
  const reviewUpload=async()=>{await btn(page,'上传插件').click();await dlg.locator('input[name=file]').setInputFiles(join(dir,'review.ldplugin'));await btn(dlg,'安装插件').click();await dlg.getByRole('heading',{name:'核对插件权限'}).waitFor()}
  const installedReview=async()=>(await (await page.request.get(registry,{headers:header})).json()).plugins.find(p=>p.manifest.id==='review-browser')
  const fileDigest=require('node:crypto').createHash('sha256').update(require('node:fs').readFileSync(join(dir,'review.ldplugin'))).digest('hex')
  for (const width of [320,1440]){
   await page.setViewportSize({width,height:850});await reviewUpload()
   await dlg.getByText('https://notify.example.net/v1/check',{exact:true}).waitFor()
   await dlg.getByText('https://notify.example.net/v1/entry',{exact:true}).waitFor()
   for (const method of ['POST','PATCH','DELETE'])await dlg.getByText(method,{exact:true}).waitFor()
   await dlg.getByText(fileDigest,{exact:true}).waitFor()
   await dlg.getByText('label',{exact:true}).waitFor()
   assert(await btn(dlg,'确认安装').isDisabled());assert(!await installedReview())
   assert(await dlg.evaluate(el=>el.scrollWidth<=el.clientWidth+2))
   assert(await dlg.getByRole('checkbox').isEnabled())
   const boxes=await dlg.locator('label.host-check').evaluate(el=>[el.firstElementChild,el.lastElementChild].map(n=>n.getBoundingClientRect()).map(r=>({x:r.x,y:r.y,w:r.width})))
   assert(boxes[0].w>=16&&boxes[0].w<30&&boxes[1].x>boxes[0].x&&Math.abs(boxes[0].y-boxes[1].y)<6,'consent checkbox and accessible label stay on one row')
   if(width===1440&&process.env.FEOK_UPLOAD_SCREEN_FILE){
    await page.setViewportSize({width,height:1100});await dlg.evaluate(e=>e.scrollTop=0)
    await page.screenshot({path:process.env.FEOK_UPLOAD_SCREEN_FILE,animations:'disabled'})
   }
   if(width===320){await dlg.getByRole('checkbox').check();await page.keyboard.press('Escape')}
   else await btn(dlg,'取消安装').click()
   await dlg.waitFor({state:'hidden'});assert(!await installedReview())
  }
  await page.setViewportSize({width:390,height:844})
  await btn(page,'上传插件').click();await dlg.locator('input[name=file]').setInputFiles(join(dir,'risk-plugin.wasm'))
  await btn(dlg,'开发者清单').click()
  for(const [k,f] of [['manifest','manifest.json'],['admin_schema','config.schema.json'],['user_schema','user-config.schema.json']])await dlg.locator('[name='+k+']').setInputFiles(join(dir,'risk-'+f))
  await btn(dlg,'安装插件').click();await dlg.getByRole('heading',{name:'核对插件权限'}).waitFor()
  await dlg.getByText(fileDigest,{exact:true}).waitFor();assert(!await installedReview())
  await dlg.getByRole('checkbox').check();await btn(dlg,'确认安装').click();await card('Notify review').waitFor()
  const reviewed=await installedReview();assert.equal(reviewed.digest,fileDigest);assert.equal(reviewed.enabled,false);assert.equal(reviewed.user_enabled,false);assert(!reviewed.host_admin_granted && !reviewed.host_user_granted)
  const riskCard=card('Notify review'), riskPath=registry+'/review-browser'
  await btn(riskCard,'配置插件').click();await btn(dlg,'保存配置').click();await dlg.waitFor({state:'hidden'})
  await riskCard.getByRole('switch').click();await btn(page.getByRole('alertdialog'),'确认').click()
  await page.waitForFunction(()=>document.querySelector('article[aria-label="Notify review"] [role="switch"]')?.getAttribute('aria-checked')==='true')
  assert(await btn(riskCard,'运行任务').isDisabled())
  await riskCard.getByRole('button',{name:/审核站点权限/}).click();await dlg.getByText('https://notify.example.net/v1/check',{exact:true}).waitFor()
  await dlg.getByRole('checkbox').check();await btn(dlg,'批准所列全部权限').click();await dlg.waitFor({state:'hidden'})
  assert.equal((await page.request.post(riskPath+'/run',{headers:header,data:{digest:fileDigest}})).status(),403)
  await btn(riskCard,'运行任务').click()
  const once=page.waitForRequest(req=>req.url()===riskPath+'/run'&&req.method()==='POST')
  await btn(dlg,'确认运行外部写入任务').click();assert.equal((await once).postDataJSON().confirm_external_write,true)
  await dlg.getByText('First check completed. A private marker was saved.',{exact:true}).waitFor();await btn(dlg,'关闭').last().click()
  // The demo guest stores one private marker and does not itself contact a provider.
  console.log('Import risk review verified on 320 and 1440: exact URLs, methods, fields, digest, no writes on cancellation; raw WASM confirmed independently at 390 and installed paused.')

  await btn(page,'上传插件').click()
  const pick=dlg.locator('input[name=file]')
  await pick.setInputFiles(join(dir,'too-big.wasm'))
  assert(await btn(dlg,'安装插件').isDisabled());await dlg.getByRole('alert').getByText(/16 MiB/).waitFor()
  assert(statSync(join(dir,'big-module.wasm')).size>10*1024*1024)
  await pick.setInputFiles(join(dir,'big-module.wasm'));assert(await btn(dlg,'安装插件').isDisabled())
  await dlg.locator('#module-ability').click();await page.getByRole('option',{name:'计算 NS'}).click()
  await btn(dlg,'安装插件').click();const big=card('big-module');await big.waitFor()
  assert(!(await big.getByRole('switch').getAttribute('aria-checked')==='true'))
  await btn(big,'配置插件').click();await btn(dlg,'保存配置').click();await dlg.waitFor({state:'hidden'})
  await btn(big,'试运行').click();await dlg.getByLabel('测试域名').fill('demo.site.test');await btn(dlg,'计算 NS').click()
  await dlg.locator('.plugin-servers').getByText('blue1.example.net').waitFor();await btn(dlg,'关闭').last().click()

  await btn(page,'上传插件').click();await pick.setInputFiles(join(dir,'large.ldplugin'))
  await btn(dlg,'安装插件').click();await card('Nameserver Pool Policy').waitFor()
  await btn(page,'上传插件').click();await pick.setInputFiles(join(dir,'plugin.wasm'));await btn(dlg,'开发者清单').click()
  assert(await btn(dlg,'安装插件').isDisabled())
  for(const [k,f] of [['manifest','manifest.json'],['admin_schema','config.schema.json'],['user_schema','user-config.schema.json']])
   await dlg.locator('[name='+k+']').setInputFiles(join(dir,f))
  await btn(dlg,'安装插件').click();await card('Advanced NS').waitFor()

  await btn(page,'上传插件').click()
  const native={schema_version:1,id:'padded-json',name:'Padded manifest',version:'1.0.0',driver:'nameservers-v1',description:'Synthetic manifest'}
  await pick.setInputFiles({name:'padded.json',mimeType:'application/json',buffer:Buffer.from(JSON.stringify(native)+' '.repeat(32000))})
  await btn(dlg,'安装插件').click();await dlg.getByRole('heading',{name:'Padded manifest'}).waitFor();await btn(dlg,'取消').click()

  async function icon(label,preset,expected){
   const c=card(label);await btn(c,'设置图标').click()
   if(preset){await btn(dlg,preset).click()}else await dlg.locator('input[type=file]').setInputFiles(join(__dirname,'../public/favicon-32x32.png'))
   await btn(dlg,'保存图标').click();await dlg.waitFor({state:'hidden'});await c.locator('[data-plugin-icon="'+expected+'"]').waitFor()
  }
  await icon('Team ID',null,'custom-png');await icon('Team NS','NodeLoc','nodeloc');await icon('Advanced NS','GitHub','github')
  const fresh=await (await page.request.get(registry,{headers:header})).json(),a=fresh.plugins.find(p=>p.manifest.id==='advanced')
  assert.equal(a.enabled,false);assert.equal(a.user_enabled,false);assert.equal(a.icon_override,'github');assert.equal(a.manifest.icon,'network')
  assert.deepEqual(Object.keys(a).filter(k=>k.endsWith('granted')&&a[k]),[])
  await go('/login');const png=page.locator('a[href="/api/auth/plugins/team-login"] img[data-plugin-icon=custom-png]');await png.waitFor()
  assert(await png.evaluate(async i=>{await i.decode();return i.naturalWidth>0&&i.naturalWidth<=64}))
  await go('/plugins');await card('Team NS').locator('[data-plugin-icon=nodeloc]').waitFor()
  assert.equal(await page.getByRole('button',{name:'设置图标',exact:true}).count(),0)
  await go('/domains?d=3');await page.locator('.y-seg button[aria-pressed=false]').first().click()
  await btn(page,'使用插件设置 NS').click();await dlg.locator('#ns-source').click()
  const option=page.getByRole('option',{name:'Team NS · 站点'});await option.locator('[data-plugin-icon=nodeloc]').waitFor()
  await option.click();await dlg.locator('#ns-source [data-plugin-icon=nodeloc]').waitFor();await btn(dlg,'取消').click()
  await page.setViewportSize({width:320,height:760});await go('/admin/plugins');await btn(card('Team NS'),'设置图标').click()
  assert(await dlg.evaluate(n=>n.scrollWidth<=n.clientWidth+1))
  await btn(dlg,'默认').click();await btn(dlg,'保存图标').click();await dlg.waitFor({state:'hidden'})
  await card('Team NS').locator('[data-plugin-icon=nameservers-v1]').waitFor()
  assert.deepEqual(errors,[]);assert.deepEqual(external,[])
  console.log('PASS: 11+ MiB raw module & package through actual Next upload and Go; raw manifest+schemas; native JSON >16 KiB; real TinyGo execution; login PNG / member NS icons, reset and authority readback; 320/390 px; zero external requests or DNS writes.')
 }finally{await browser.close()}
}
main().catch(e=>{console.error(e);process.exitCode=1})
