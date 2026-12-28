// Real Go/WASM/SQLite smoke invoked by TestWasmHostBrowserE2E only.
const assert=require('node:assert/strict')
const {chromium}=require('playwright')
const {readFileSync}=require('node:fs')
const {createHash}=require('node:crypto')
const [endpoint,sample]=process.argv.slice(2), origin=new URL(endpoint)
assert(origin.protocol==='http:'&&['127.0.0.1','[::1]'].includes(origin.hostname))
const digest=createHash('sha256').update(readFileSync(sample)).digest('hex')
async function main(){
 const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN,args:['--disable-dev-shm-usage']})
 try{
  const page=await browser.newPage({viewport:{width:390,height:850},isMobile:true,hasTouch:true})
  page.setDefaultTimeout(10000)
  const role=value=>page.context().addCookies([{name:'e2e-role',value,url:origin.origin,httpOnly:true,sameSite:'Strict'}])
  const go=path=>page.goto(origin.origin+path,{waitUntil:'domcontentloaded'})
  await page.addInitScript(()=>localStorage.setItem('token','host-test'))
  await page.route('**/*',r=>new URL(r.request().url()).origin===origin.origin?r.continue():r.abort())
  const card=page.getByRole('article',{name:'Workspace Check',exact:true})
  const dlg=page.locator('dialog.plugin-modal[open]')
  const button=(root,name)=>root.getByRole('button',{name,exact:typeof name==='string'})
  const close=()=>button(dlg,'关闭').last().click()
  const count=async()=> (await (await page.request.get(origin.origin+'/fixture-count')).json()).stored
  const review=async(label,action)=>{await button(card,label).click();await dlg.getByText(digest,{exact:true}).waitFor();await dlg.getByRole('checkbox').check();await button(dlg,action).click();await dlg.waitFor({state:'hidden'})}
  const configure=async()=>{await button(card,'配置插件').click();await button(dlg,'保存配置').click();await dlg.waitFor({state:'hidden'})}
  const run=async(message,select=false)=>{
   await button(card,'运行任务').click();await dlg.getByRole('combobox').waitFor()
   if(select){await dlg.getByRole('combobox').click();await page.getByRole('option',{name:/owned.example.test/}).click()}
   await button(dlg,'运行任务').click();await dlg.getByText(message,{exact:true}).waitFor();await close()
  }
  await role('operator');await go('/admin/plugins')
  await button(page,'上传插件').click();await dlg.locator('input[type=file]').setInputFiles(sample)
  await button(dlg,'安装插件').click();await dlg.getByRole('heading',{name:'核对插件权限'}).waitFor();await dlg.getByRole('checkbox').check();await button(dlg,'确认安装').click();await card.waitFor();assert.equal(await count(),0)
  await configure();await card.getByRole('switch').click();await page.getByRole('alertdialog').getByRole('button',{name:'确认',exact:true}).click()
  await page.waitForFunction(()=>document.querySelector('.wasm-card [role=switch]').getAttribute('aria-checked')==='true')
  assert(await button(card,'运行任务').isDisabled());assert.equal(await count(),0)
  await review(/审核站点权限/,'批准所列全部权限')
  await run('First check completed. A private marker was saved.');assert.equal(await count(),1)
  await run('Check completed. Your previous private marker was found.');assert.equal(await count(),1)
  await review(/审核个人权限/,'批准所列全部权限')
  await button(card,/允许用户自行配置/).click();await page.getByRole('alertdialog').getByRole('button',{name:'确认',exact:true}).click()
  await page.waitForFunction(()=>document.querySelector('.wasm-card .plugin-personal').getAttribute('aria-pressed')==='true')
  await role('member');await go('/plugins')
  await configure();assert(await button(card,'运行任务').isDisabled());assert.equal(await count(),1)
  await review(/审核并同意权限/,'同意所列权限')
  await run('First check completed. A private marker was saved.');assert.equal(await count(),2)
  await run('Selected domain verified; private workspace marker updated.',true);assert.equal(await count(),2)
  await review(/撤销个人同意/,'确认撤销')
  assert(await button(card,'运行任务').isDisabled());assert.equal(await count(),2)
  await button(card,'删除配置 Workspace Check').click();await page.getByRole('alertdialog').getByRole('button',{name:'确认',exact:true}).click()
  await page.waitForFunction(()=>!document.querySelector('[aria-label="删除配置 Workspace Check"]'))
  assert.equal(await count(),1)
  console.log('Real installed task / scoped grants / independent storage / selected external domain / revoke and erase verified.')
 }finally{await browser.close()}
}
main().catch(e=>{console.error(e);process.exitCode=1})
