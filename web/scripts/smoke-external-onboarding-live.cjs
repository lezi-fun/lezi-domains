/* Actual Gin handlers + production Next, same-origin loopback fixture only.
 * The Go harness installs synthetic member, DNS answers and authority. */
const assert = require('node:assert/strict')
const {chromium} = require(process.env.FEOK_PLAYWRIGHT_MODULE || 'playwright')
const fs = require('node:fs')
const path = require('node:path')
const origin = new URL(process.argv[2] || '')
if(origin.protocol!=='http:' || !['127.0.0.1','[::1]'].includes(origin.hostname))throw Error('loopback fixture only')
const outputs = process.env.FEOK_LOCAL_SCREENSHOTS
;(async()=>{
  const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN || undefined,args:['--no-sandbox'],headless:true})
  try {
    for(const [i,width,theme,locale,reduce] of [[0,390,'dark','zh-CN',false],[1,320,'light','zh-CN',true],[2,1280,'light','en-US',false],[3,768,'dark','en-US',true]]) {
      const zh=locale==='zh-CN', L=(cn,en)=>zh?cn:en, empty=i===1||i===3, resume=i===3
      const name=i===0?'test.lezi.chat':i===1?'domain-fixture.co.uk':'lab'+i+'.member-fixture.net'
      const ctx=await browser.newContext({viewport:{width,height:850},reducedMotion:reduce?'reduce':'no-preference',serviceWorkers:'block'})
      await ctx.addInitScript(({theme,locale})=>{
        localStorage.setItem('theme',theme);localStorage.setItem('locale',locale);localStorage.setItem('token','synthetic')
      },{theme,locale})
      const page=await ctx.newPage();page.setDefaultTimeout(8000)
      const errors=[];page.on('pageerror',e=>errors.push(String(e)))
      let submits=0,confirmations=0,hold=true,releaseList,holdScan=true,releaseScan
      const waitList=new Promise(r=>{releaseList=r}),waitScan=new Promise(r=>{releaseScan=r})
      await page.route('**/*',async route=>{
        const req=route.request(),u=new URL(req.url())
        if(u.origin!==origin.origin)return route.abort()
        if(u.pathname==='/api/external-domains'&&!u.searchParams.has('view')&&req.method()==='GET'&&hold)await waitList
        if(u.pathname.endsWith('/preview')&&req.method()==='POST'&&holdScan)await waitScan
        if(u.pathname==='/api/external-domains/claims'&&req.method()==='POST')submits++
        if(u.pathname.endsWith('/confirm')&&req.method()==='POST')confirmations++
        return route.continue()
      })
      const snap=async label=>{
        if(outputs&&i===0){fs.mkdirSync(outputs,{recursive:true});await page.screenshot({path:path.join(outputs,'external-'+label+'-'+width+'.png'),animations:'disabled'})}
      }
      await page.goto(origin.origin+'/dashboard')
      await page.getByRole('link',{name:L('接入外部域名','Connect an external domain')}).click()
      const loading=page.locator('.resource-pending--zones');await loading.waitFor()
      assert.equal(await loading.getAttribute('role'),'status')
      assert.equal(await loading.locator('.resource-signal').evaluate(el=>getComputedStyle(el,'::after').animationName==='none'),reduce)
      const back=page.locator('.ext-header .ws-back');await back.waitFor()
      const g=await back.evaluate(e=>{const a=e.querySelector('svg').getBoundingClientRect(), t=e.lastElementChild.getBoundingClientRect();return {dy:Math.abs((a.top+a.height/2)-(t.top+t.height/2)),height:e.getBoundingClientRect().height,text:getComputedStyle(e).textDecorationLine,aligned:a.right<=t.left+1}})
      assert(g.aligned&&g.dy<2&&g.height>=44&&g.text==='none',JSON.stringify(g))
      await snap('loading');hold=false;releaseList();await loading.waitFor({state:'detached'})
      const input=page.getByRole('textbox',{name:L('域名或子域名','Domain or subdomain')})
      const start=page.getByRole('button',{name:L('获取验证记录','Get verification record')})
      await input.fill('https://invalid.example/test');await start.click()
      await page.locator('#ext-issue[role=alert]').waitFor()
      assert.equal(await input.getAttribute('aria-invalid'),'true')
      assert.equal(await page.locator('.ext-work > [role=alert]').count(),0)
      await input.fill(name);await page.locator('#ext-issue').waitFor({state:'detached'});await snap('ready')
      await start.click();await page.getByText('_lezi-verify.'+name,{exact:true}).waitFor()
      assert.equal(submits,2);assert.equal(confirmations,0)
      await page.getByRole('button',{name:L('验证并扫描 DNS','Verify and discover records')}).click()
      await page.locator('.resource-pending--scan').waitFor();assert.equal(confirmations,0)
      holdScan=false;releaseScan();await page.locator('.resource-pending--scan').waitFor({state:'detached'})
      if(empty)await page.getByText(L(/没有发现可导入记录/,/No importable records/)).waitFor()
      if(resume)await page.getByText(L(/正在恢复上次导入/,/Resuming the original import/)).waitFor()
      const commit=page.getByRole('button',{name:L(/确认导入/,/Confirm import/)})
      await commit.waitFor();assert.match(await commit.textContent(),empty?/\(0\)/:/\(1\)/);assert(await commit.isDisabled());await page.getByRole('checkbox',{name:L(/我已核对/,/I reviewed/)}).check()
      await commit.click();await page.locator('.ext-ns').getByText('ns1.edge.net',{exact:true}).waitFor()
      if(i===1)await page.getByText(L(/可在注册商将本域名/,/set these authoritative nameservers at your registrar/)).waitFor()
      else await page.getByText(L(/不要更改整个主域名/,/Do not change the registered domain/)).waitFor()
      assert.equal(confirmations,1)
      if(empty)await page.getByText(L('尚无可编辑记录。','No editable records yet.')).waitFor()
      else await page.locator('.hosted-record').getByText('192.0.2.7').waitFor()
      assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1))
      assert.match(page.url(),/\/domains\?d=hosted-\d+&setup=1/)
      await page.reload();await page.locator('.ext-ns').getByText('ns1.edge.net',{exact:true}).waitFor()
      await page.goto(origin.origin+'/dashboard')
      await page.getByRole('link').filter({hasText:name}).first().click()
      await page.waitForURL(/\/domains\?d=hosted-\d+$/)
      await page.getByRole('button',{name:L('添加记录','Add record'),exact:true}).waitFor()
      assert.deepEqual(errors,[])
      console.log('PASS actual Go onboarding',width,theme,locale,reduce?'reduced':'motion',name,'inline field error, aligned arrow, real loading, TXT, preview, explicit import, NS readback and keyboard return')
      await ctx.close()
    }
  } finally {await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
