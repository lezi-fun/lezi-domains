// Supply Playwright (and optionally BROWSER_BIN). Start the built app first.
// FEOK_PREVIEW_ORIGIN=http://127.0.0.1:3001 node scripts/smoke-solar-motion.cjs
const assert = require('node:assert/strict')
const { chromium } = require('playwright')
const origin = new URL(process.env.FEOK_PREVIEW_ORIGIN || 'http://127.0.0.1:3001')
assert(['localhost','127.0.0.1','[::1]'].includes(origin.hostname))

async function fixture(context) {
  await context.route('**/*', route => {
    const url = new URL(route.request().url())
    if (url.origin !== origin.origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    assert.equal(route.request().method(),'GET')
    const json = url.pathname.endsWith('/root-domains') ? {root_domains:[{id:1,domain:'feok.test',is_free:true,min_length:2,max_length:63}]} :
      url.pathname.endsWith('/stats') ? {total_domains:32,total_users:24} : {}
    return route.fulfill({json})
  })
}
async function home(page) {
  await page.goto(origin.href)
  await page.waitForSelector('.hero-visual button:not([disabled])')
  await page.evaluate(()=>document.fonts.ready)
  await page.waitForFunction(()=>document.querySelector('#feok-sky')?.style.getPropertyValue('--home-scale'))
  await page.waitForTimeout(780)
}
async function aligned(page) {
  // Both the desktop rail and the camera can be interpolating after a viewport
  // resize; measure final geometry, not an arbitrary frame in that travel.
  await page.waitForFunction(() => {
    const marker = document.querySelector('.home-solar-anchor'), sun = document.querySelector('.solar-sun')
    if (!marker || !sun) return false
    const a = marker.getBoundingClientRect(), b = sun.getBoundingClientRect()
    return Math.abs(a.x+a.width/2-b.x-b.width/2)<2 && Math.abs(a.y-b.y-b.height/2)<2
  }, null, {timeout:3000}).catch(() => {})
  const a = await page.evaluate(()=>{
    const rect=s=>document.querySelector(s).getBoundingClientRect(), a=rect('.home-solar-anchor'), b=rect('.solar-sun')
    return [Math.abs(a.x+a.width/2-b.x-b.width/2),Math.abs(a.y-b.y-b.height/2),
      document.documentElement.scrollWidth-document.documentElement.clientWidth,document.querySelectorAll('.solar-system').length]
  })
  assert(a[0]<3 && a[1]<3 && a[2]<=1 && a[3]===1, JSON.stringify(a))
}
async function sample(page) {
  return page.evaluate(()=>{
    const p=window.solarTest,r=p.orbit.firstChild.getBoundingClientRect()
    const frame=el=>[getComputedStyle(el,'::before').transform,getComputedStyle(el,'::after').opacity].join('/')
    return {x:r.x+r.width/2,y:r.y+r.height/2,spin:frame(p.surface),light:frame(p.orbit.querySelector('.sunlight'))}
  })
}
// A moving orbit alone can hide a frozen terminator. Seek between adjacent
// samples, including the seam and retrograde spins, without wall-clock sleeps.
async function checkBlends(page) {
  const failures = await page.evaluate(() => {
    const failures = []
    for (const layer of document.querySelectorAll('#feok-sky .planet-surface, #feok-sky .sunlight')) {
      const animations = layer.getAnimations({subtree:true})
      const style = getComputedStyle(layer)
      const period = parseFloat(style.getPropertyValue('--period')) * 1000
      const offset = parseFloat(style.getPropertyValue('--offset')) * 1000
      const reverse = style.getPropertyValue('--direction').trim() === 'reverse'
      const isLight = layer.classList.contains('sunlight')
      for (const a of animations) a.pause()
      for (const pos of [0.25, 0.5, 0.75, 1.25, 35.5, 71.75, 72.25]) {
        for (const a of animations) a.currentTime = offset + period * (2 + pos / 72)
        const even = getComputedStyle(layer, '::before'), odd = getComputedStyle(layer, '::after')
        const index = s => Math.round(-72 * new DOMMatrixReadOnly(s.transform).m41 / parseFloat(s.width))
        const phase = ((reverse ? -pos : pos) + 144) % 72
        const i = Math.floor(phase), f = phase - i
        const first = i % 2 ? odd : even, second = i % 2 ? even : odd
        const weight = i % 2 ? 1 - f : f
        if (index(first) !== i || index(second) !== (i + 1) % 72 ||
            Math.abs(Number(odd.opacity) - weight) > .002 ||
            (isLight && Math.abs(Number(even.opacity) + Number(odd.opacity) - 1) > .002)) {
          failures.push([layer.closest('.solar-body, .solar-sun').className,layer.className,pos,
            index(first),index(second),even.opacity,odd.opacity])
        }
      }
    }
    return failures
  })
  assert.deepEqual(failures, [])
}
async function run() {
  const browser=await chromium.launch({headless:true,executablePath:process.env.BROWSER_BIN,args:['--disable-dev-shm-usage']})
  try {
    for(const [label,width,height,reduced] of [['desktop',1360,820,false],['mobile',393,852,false],['reduced',390,844,true]]){
      const context=await browser.newContext({viewport:{width,height},locale:'zh-CN',isMobile:width<500,hasTouch:width<500,
        reducedMotion:reduced?'reduce':'no-preference',colorScheme:'dark'})
      try {
        await fixture(context); const page=await context.newPage(),errors=[]
        page.on('pageerror',e=>errors.push(e.message))
        await home(page); await aligned(page)
        await page.evaluate(async()=>{
          await Promise.all(['mercury','venus','earth','mars','jupiter','saturn','uranus','neptune','sun','daylight'].map(n=>{
            const i=new Image(); i.src='/brand/solar/'+n+'.webp'; return i.decode()
          }))
          const sky=document.querySelector('#feok-sky'), orbit=sky.querySelector('.planet-jupiter').parentElement, animation=orbit.getAnimations()[0]
          window.solarTest={sky,orbit,surface:orbit.querySelector('.planet-surface'),animation,time:animation?.currentTime}
        })
        const a=await sample(page); await page.waitForTimeout(1500); const b=await sample(page), px=Math.hypot(b.x-a.x,b.y-a.y)
        if(reduced) assert.deepEqual(a,b); else {assert(px>3);assert.notEqual(a.spin,b.spin);assert.notEqual(a.light,b.light)}
        await page.evaluate(()=>{
          window.solarLog=[]
          const until=performance.now()+2200
          function add(){const s=getComputedStyle(document.querySelector('.solar-camera'));window.solarLog.push([Number(s.opacity),s.transform,s.display]);if(performance.now()<until)requestAnimationFrame(add)}
          requestAnimationFrame(add)
        })
        await page.locator('a[href="/login"]:visible').first().click(); await page.waitForURL('**/login'); await page.waitForSelector('.account-shell')
        for(const step of ['in','back']){
          if(step==='back'){await page.goBack();await page.waitForSelector('.home-solar-anchor',{state:'attached'})}
          await page.waitForTimeout(800)
          const s=await page.evaluate(()=>{
            const p=window.solarTest, sky=document.querySelector('#feok-sky'), orbit=sky.querySelector('.planet-jupiter').parentElement
            return {same:sky===p.sky&&orbit===p.orbit&&orbit.querySelector('.planet-surface')===p.surface&&orbit.getAnimations()[0]===p.animation,
              count:document.querySelectorAll('.solar-system').length,animations:sky.getAnimations({subtree:true}).length,dt:(p.animation?.currentTime??0)-(p.time??0)}
          })
          assert(s.same && s.count===1,JSON.stringify(s)); if(reduced) assert.equal(s.animations,0); else assert(s.dt>0)
        }
        const log=await page.evaluate(()=>window.solarLog)
        assert(log.every(v=>v[0]>.1&&v[2]!=='none')); if(!reduced)assert(new Set(log.map(v=>v[1])).size>3)
        await aligned(page)
        if(label==='desktop'){
          await page.locator('.desktop-sidebar .theme-button').click()
          await page.waitForFunction(()=>document.documentElement.dataset.theme==='light'&&!document.documentElement.hasAttribute('data-theme-shift'))
          for(const [w,h] of [[540,850],[820,1180],[1180,820],[1024,768],[1366,1024]]){
            await page.setViewportSize({width:w,height:h}); await page.waitForTimeout(880); await aligned(page)
          }
          await page.locator('.hero-visual button').click(); assert.equal(await page.locator('#home-domain').inputValue(),'hello-world')
        }
        if (!reduced) await checkBlends(page)
        assert.deepEqual(errors,[]); console.log(label+': home → login → back; Jupiter '+px.toFixed(1)+'px / 1.5s; OK')
      } finally {await context.close()}
    }
  } finally {await browser.close()}
}
if(require.main===module)run().catch(e=>{console.error(e);process.exitCode=1})
module.exports={fixture,home}
