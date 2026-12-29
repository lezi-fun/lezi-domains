// Test the actual Next domain details with purely synthetic authority checks.
// Advance the page clock rather than poll the public DNS or wait ten minutes.
const assert=require('node:assert/strict')
const {chromium}=require(process.env.FEOK_PLAYWRIGHT_MODULE||'playwright')
const origin=new URL(process.env.FEOK_PREVIEW_ORIGIN||'http://127.0.0.1:3001')
assert.equal(origin.hostname,'127.0.0.1')
;(async()=>{
const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN||undefined,args:['--no-sandbox','--disable-dev-shm-usage']})
try{for(const width of [1280,320]){
 const context=await browser.newContext({viewport:{width,height:850},reducedMotion:'reduce',serviceWorkers:'block'})
 await context.addInitScript(()=>{
  localStorage.setItem('token','synthetic');localStorage.setItem('locale','zh-CN')
  let visibility='visible'
  Object.defineProperty(document,'visibilityState',{get:()=>visibility,configurable:true})
  window.fixtureVisibility=value=>{visibility=value;document.dispatchEvent(new Event('visibilitychange'))}
 })
 const page=await context.newPage();page.setDefaultTimeout(15000)
 const start=Date.now()
 await page.clock.install({time:new Date(start)})
 const zone={id:7,name:'test.fixture.net',state:'ready',delegation_target:'parent_dns'}
 let expected=['alpha.fixture.net','bravo.fixture.net','charlie.fixture.net','delta.fixture.net'],calls=0,offline=false
 const errors=[],writes=[]
 page.on('pageerror',e=>errors.push(String(e)))
 await page.route('**/*',async route=>{
  const req=route.request(),url=new URL(req.url()),p=url.pathname
  if(url.origin!==origin.origin)return route.abort()
  if(!p.startsWith('/api/'))return route.continue()
  const json=(v,k=200)=>route.fulfill({status:k,contentType:'application/json',body:JSON.stringify(v)})
  if(req.method()!=='GET'){writes.push([req.method(),p]);throw Error('Unexpected DNS write')}
  if(p==='/api/public/site-config')return json({site_name:'Fixture',allow_external_domains:true})
  if(p==='/api/user/profile')return json({id:1,username:'fixture',domain_quota:10})
  if(p==='/api/domains')return json({domains:[]})
  if(p==='/api/external-domains')return json({enabled:true,domains:[zone],claims:[]})
  if(p==='/api/external-domains/7/records')return json({domain:zone,records:[],nameservers:expected,protected_sets:0})
  if(p==='/api/external-domains/7/delegation-health'){
   calls++
   if(offline)return json({error:'unavailable'},503)
   const browserNow=await page.evaluate(()=>Date.now());const checked_at=new Date(browserNow).toISOString(),next_check_at=new Date(browserNow+15000).toISOString()
   if(calls===1)return json({state:'needs_attention',reason:'parent_mismatch',observed_nameservers:['old.example.net'],expected_nameservers:expected,checked_at,next_check_at})
   if(calls===3)return json({state:'needs_attention',reason:'parent_ds',expected_nameservers:expected,checked_at,next_check_at})
   // On the fourth request simulate a stale "healthy" result for an old
   // nameserver set. It must never hide the action banner.
   return json({state:'healthy',expected_nameservers:calls===4?['old.example.net']:expected,checked_at,next_check_at})
  }
  return json({})
 })
 const advance=ms=>page.clock.fastForward(ms)
 await page.goto(origin.origin+'/domains?d=hosted-7&setup=1')
 const details=page.locator('.hosted-delegation'),summary=details.locator('summary')
 const badge=details.locator('.delegation-pill')
 await badge.getByText('尚需配置',{exact:true}).waitFor()
 assert(await details.evaluate(el=>el.open));await details.getByText('old.example.net',{exact:true}).waitFor()
 await advance(18000)
 await badge.getByText('委派正常',{exact:true}).waitFor()
 await details.locator('.delegation-action').waitFor({state:'detached'})
 assert(!await details.evaluate(el=>el.open),'healthy notice should collapse')
 await summary.click();await details.locator('.ext-ns').getByText(expected[3],{exact:true}).waitFor()
 assert.equal(await details.locator('.delegation-action').count(),0)
 await details.locator('time').waitFor()
 await summary.click()
 await page.evaluate(()=>window.fixtureVisibility('hidden'))
 const before=calls;await advance(60000);assert.equal(calls,before,'hidden page must not poll')
 await page.evaluate(()=>window.fixtureVisibility('visible'))
 await badge.getByText('尚需配置',{exact:true}).waitFor()
 assert(await details.evaluate(el=>el.open),'attention should reappear')
 await details.getByText(/仍发布 DS 记录/).waitFor()
 await advance(16000);await badge.getByText('未能确认',{exact:true}).waitFor()
 assert.equal(await details.getAttribute('data-healthy'),null)
 await advance(31000);await badge.getByText('委派正常',{exact:true}).waitFor()
 assert(!await details.evaluate(el=>el.open))
 offline=true
 await advance(16000);await badge.getByText('未能确认',{exact:true}).waitFor()
 assert(await details.evaluate(el=>el.open))
 assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1))
 assert.deepEqual(writes,[]);assert.deepEqual(errors,[])
 console.log('PASS hosted delegation auto-check',width,'parent mismatch → verified collapse → hidden pause → DS notice returns → stale/failed check never healthy')
 await context.close()
}}finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
