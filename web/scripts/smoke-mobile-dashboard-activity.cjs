// Real Next routes, synthetic member data and an inert widget occupying Cloudflare's
// documented dimensions. No challenge tokens, check-ins or external requests.
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const { chromium } = require(process.env.FEOK_PLAYWRIGHT_MODULE || 'playwright')
const origin = new URL(process.env.FEOK_PREVIEW_ORIGIN || 'http://127.0.0.1:3001')
if (origin.protocol !== 'http:' || !['127.0.0.1','localhost'].includes(origin.hostname)) throw Error('Loopback only')
const output = process.env.FEOK_MOBILE_SCREENSHOTS
const measureOnly = process.argv.includes('--measure')
const widget = `let sequence = 0; const boxes = new Map();
window.turnstile = {
  render(node, o) {
    if (!['compact','flexible'].includes(o.size) || o.sitekey!=='layout-only' || o.action!=='daily_checkin') throw Error('Unexpected widget options');
    const box=document.createElement('div'), frame=document.createElement('iframe');
    const id=String(++sequence);
    box.dataset.size=o.size; box.dataset.widgetId=id; box.style.width=o.size==='compact'?'150px':'100%';
    frame.title='Offline verification layout sample'; frame.style.cssText='display:block;border:0;width:100%;min-width:'+(o.size==='compact'?150:300)+'px;height:'+(o.size==='compact'?140:65)+'px';
    frame.srcdoc='<meta charset=utf-8><style>*{box-sizing:border-box}body{margin:0;height:100vh;background:#26292e;color:#e9eef2;border:1px solid #5d6370;border-radius:5px;display:grid;align-content:center;padding:12px;font:14px system-ui}small{color:#afbac4}</style><div>安全验证</div><small>布局预览 · Offline sample</small>';
    box.append(frame);node.append(box);boxes.set(id,box);return id;
  },
  remove(id){boxes.get(id)?.remove();boxes.delete(id)}
}`
const widths = measureOnly ? [[360,'zh-CN','dark',true],[390,'zh-CN','dark',true],[320,'zh-CN','light',true],[1280,'en-US','light',true]] :
  [[320,'zh-CN','light',true],[360,'zh-CN','dark',true],[390,'zh-CN','dark',true],[412,'en-US','dark',true],[430,'zh-CN','light',false],[768,'en-US','light',true],[1280,'en-US','dark',true]]
async function run() {
  const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN || undefined,headless:true,args:['--no-sandbox','--disable-dev-shm-usage']})
  try {
    for (const [width,locale,theme,external] of widths) {
      const mobile=width<600, user=width===412?'StudentWithALongDisplayNameForLayout':'小林', seenWrites=[], errors=[]
      const ctx=await browser.newContext({viewport:{width,height:850},isMobile:mobile,hasTouch:mobile,deviceScaleFactor:1,reducedMotion:'reduce',serviceWorkers:'block',colorScheme:theme,
        ...(mobile?{userAgent:'Mozilla/5.0 (Linux; Android 15; Mobile) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/144.0.0.0 Mobile Safari/537.36 EdgA/144.0.0.0'}:{})})
      try {
        await ctx.addInitScript(({locale,theme})=>{localStorage.setItem('token','offline-layout');localStorage.setItem('locale',locale);localStorage.setItem('theme',theme)},{locale,theme})
        const page=await ctx.newPage();page.setDefaultTimeout(25000);page.setDefaultNavigationTimeout(90000)
        page.on('pageerror',e=>errors.push(e.message))
        await page.route('**/*',route=>{
          const req=route.request(), u=new URL(req.url()),p=u.pathname
          if (u.origin==='https://challenges.cloudflare.com' && p==='/turnstile/v0/api.js')return route.fulfill({contentType:'application/javascript',body:widget})
          if (u.origin!==origin.origin) return route.abort()
          if (!p.startsWith('/api/')) return route.continue()
          if (req.method()!=='GET') {seenWrites.push(req.method()+' '+p);return route.abort()}
          const fixture={
            '/api/public/site-config':{site_name:'FEOK',allow_external_domains:external},
            '/api/user/profile':{id:1,username:user,email_verified:true,is_admin:false,domain_quota:6},
            '/api/domains':{domains:[{id:1,full_domain:'studio.example.test',status:'active',registered_at:'2026-12-20T00:00:00Z',expires_at:'2030-01-01T00:00:00Z'}]},
            '/api/external-domains':{enabled:external,domains:external?[{id:2,name:'garden.example.test',state:'ready',created_at:'2026-12-22T00:00:00Z'}]:[]},
            '/api/activity':{today:'2026-12-31',timezone:'Asia/Shanghai',enabled:true,available:true,checked_in:false,sitekey:'layout-only',days:[],total:0,streak:0,rewards:[],rules:['daily','streak','total'].map((kind,i)=>({kind,threshold:1+i*7,amount:5+i*10,uses:1,expiry_days:7,scene:'both',stackable:false}))},
            '/api/activity/github':{enabled:false}
          }
          return route.fulfill({json:fixture[p]||{}})
        })
        const shot=async tag=>{if(output){fs.mkdirSync(output,{recursive:true});await page.screenshot({path:path.join(output,tag+'-'+width+'-'+theme+'.png'),animations:'disabled'})}}
        const fits=()=>page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)
        await page.goto(origin.origin+'/dashboard',{waitUntil:'domcontentloaded'})
        const head=page.locator('.dashboard-welcome')
        await head.locator('h1').filter({hasText:user}).waitFor({state:measureOnly?'attached':'visible'})
        await page.locator('.recent-domain').first().waitFor()
        const measures=await head.evaluate(el=>({width:el.clientWidth,h1:el.querySelector('h1').getBoundingClientRect().width,height:el.querySelector('h1').clientHeight,
          actions:[...el.querySelectorAll('a')].map(a=>({w:a.clientWidth,h:a.getBoundingClientRect().height})),section:Math.round(document.querySelector('.stat-grid').getBoundingClientRect().top)}))
        console.log('dashboard',width,locale,JSON.stringify(measures))
        if(!measureOnly){assert.equal(measures.actions.length,external?3:2);if(mobile){
          assert(measures.h1>0.9*measures.width,'mobile greeting must have its own line')
          assert(measures.height<(user.length<5?65:125),'greeting should not be vertical')
          assert(measures.actions.every(b=>b.h>=44),'mobile actions need usable touch targets')
        }assert(await fits(),'dashboard overflows')}
        const recent = page.locator('.recent-domains')
        const boxes = await recent.locator(':scope > *').evaluateAll(rows=>rows.map(el=>{const b=el.getBoundingClientRect();return [b.top,b.bottom]}))
        const separate = boxes.every((box,i)=>i===0 || box[0] >= boxes[i-1][1]-.5)
        console.log('recent-domains',width,'separate rows:',separate)
        if (!measureOnly) {
          assert(separate,'recent domain rows or heading overlap')
          for (const row of await recent.locator('a.recent-domain').all()) {
            const hit = await row.evaluate(el=>{const b=el.getBoundingClientRect();return el.contains(document.elementFromPoint(b.x+b.width/2,b.y+b.height/2))})
            assert(hit,'overlaid domain link is not the hit target')
          }
        }
        if(width===360||width===390)await shot('dashboard')
        await head.locator('a[href="/activity"]').click();await page.waitForURL(/\/activity$/)
        const frame=page.locator('[data-testid="activity-turnstile"] iframe')
        await frame.waitFor()
        const w=await frame.evaluate(el=>{
          const box=el.getBoundingClientRect(), host=el.closest('[data-testid="activity-turnstile"]'), card=el.closest('section')
          function content(n) {
            const r=n.getBoundingClientRect(),css=getComputedStyle(n)
            return {left:r.left+parseFloat(css.borderLeftWidth)+parseFloat(css.paddingLeft),right:r.right-parseFloat(css.borderRightWidth)-parseFloat(css.paddingRight),
              top:r.top+parseFloat(css.borderTopWidth)+parseFloat(css.paddingTop),bottom:r.bottom-parseFloat(css.borderBottomWidth)-parseFloat(css.paddingBottom)}
          }
          const h=content(host), c=content(card)
          const contains=b=>box.left>=b.left-.5 && box.right<=b.right+.5 && box.top>=b.top-.5 && box.bottom<=b.bottom+.5
          return {size:el.parentElement.dataset.size,space:h.right-h.left,width:box.width,frame:box.height,x:box.left,insideHost:contains(h),insideCard:contains(c)}
        })
        console.log('activity',width,locale,JSON.stringify(w))
        if(!measureOnly){assert.equal(w.size,w.space>=300?'flexible':'compact')
          if(width>=360)assert.equal(w.size,'flexible','normal phones should get horizontal verification')
          assert(w.x>=0 && w.x+w.width<=width+1 && Math.abs(w.frame-(w.size==='compact'?140:65))<1,'widget must fit at native dimensions')
          assert(w.insideHost && w.insideCard,'widget must fit the content boxes of both its host and the check-in card, including all four edges')
          assert(w.size==='flexible' ? w.width>=300 && Math.abs(w.width-w.space)<1 : Math.abs(w.width-150)<1,'widget must retain native inline size')
          assert(await fits(),'activity overflows')
          assert(await page.getByTestId('activity-checkin').isDisabled(),'a size-only widget must not authorize a check-in')
          const rowWidths=await page.locator('[aria-label="最近七天签到"]>div,[aria-label="Check-ins in the last seven days"]>div').evaluateAll(days=>days.map(d=>({w:d.clientWidth,sw:d.scrollWidth})))
          assert.equal(rowWidths.length,7);assert(rowWidths.every(d=>d.sw<=d.w+1),'clipped calendar day')
        }
        if(width===360)await shot('activity')
        if(width===390){await shot('activity')
          if(!measureOnly){
            const id=await frame.evaluate(el=>el.parentElement.dataset.widgetId)
            await page.setViewportSize({width:393,height:825});await page.waitForTimeout(150)
            assert.equal(await frame.evaluate(el=>el.parentElement.dataset.widgetId),id,'same size class should preserve the widget')
            await page.setViewportSize({width:320,height:700});await page.waitForFunction(()=>document.querySelector('[data-testid="activity-turnstile"] [data-size]')?.dataset.size==='compact')
            await page.setViewportSize({width:600,height:800});await page.waitForFunction(()=>document.querySelector('[data-testid="activity-turnstile"] [data-size]')?.dataset.size==='flexible')
            assert.equal(await frame.count(),1);assert(await page.getByTestId('activity-checkin').isDisabled())
          }
        }
        assert.deepEqual(seenWrites,[]);assert.deepEqual(errors,[])
      } finally {await ctx.close()}
    }
  } finally {await browser.close()}
}
run().catch(e=>{console.error(e);process.exitCode=1})
