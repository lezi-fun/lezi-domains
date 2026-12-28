// Loopback Next build, synthetic session and fixtures; does not use a real key or contact DNS providers.
const assert=require('node:assert/strict')
const {chromium}=require('playwright')
const origin=new URL(process.env.FEOK_PREVIEW_ORIGIN||'http://127.0.0.1:3419')
assert(['127.0.0.1','localhost','[::1]'].includes(origin.hostname))
async function run(page,width){
  const fixture='ldns_fixture.one-time-ui-value',z={kind:'registered',id:7,name:'home.site.test'}
  let keys=[],posts=0,deletes=0
  await page.addInitScript(w=>{localStorage.setItem('token','mock-member');localStorage.setItem('theme',w<500?'dark':'light')},width)
  await page.route('**/*',r=>{
    const q=r.request(),u=new URL(q.url());if(u.origin!==origin.origin)return r.abort();if(!u.pathname.startsWith('/api/'))return r.continue()
    if(u.pathname==='/api/user/profile')return r.fulfill({json:{id:11,username:'tester',is_admin:false}})
    if(u.pathname==='/api/user/dns-keys'&&q.method()==='GET')return r.fulfill({json:{keys,zones:[z]}})
    if(u.pathname==='/api/user/dns-keys'&&q.method()==='POST'){
      const body=q.postDataJSON();posts++;assert.equal(body.name,'home');assert.equal(body.zone_id,7);assert.equal(body.zone_kind,'registered');assert.deepEqual(body.scopes,['records:read','records:create','records:update']);assert.equal(body.expires_days,30)
      keys=[{id:9,name:'home',zone:z,scopes:body.scopes,display:'ldns_fixture…alue',created_at:'2026-01-01T00:00:00Z',expires_at:'2099-01-31T00:00:00Z'}];return r.fulfill({status:201,json:{key:keys[0],token:fixture}})
    }
    if(u.pathname==='/api/user/dns-keys/9'&&q.method()==='DELETE'){
      deletes++;keys[0].revoked_at='2026-01-02T00:00:00Z';return r.fulfill({status:204})
    }
    return r.fulfill({json:{}})
  })
  await page.goto(origin.origin+'/dns-keys')
  await page.getByRole('button',{name:'创建密钥',exact:true}).click()
  await page.getByLabel('密钥名称').fill('home')
  await page.getByRole('checkbox',{name:'新增'}).check()
  await page.getByRole('checkbox',{name:'修改'}).check()
  await page.getByRole('button',{name:'生成一次性显示的密钥'}).click()
  assert.equal(await page.getByRole('textbox',{name:'一次性显示的密钥'}).inputValue(),fixture)
  assert.equal(await page.evaluate(secret=>[...Object.values(localStorage),...Object.values(sessionStorage)].some(v=>v.includes(secret)),fixture),false)
  await page.getByRole('button',{name:'已保存，隐藏'}).click()
  assert.equal(await page.getByRole('textbox',{name:'一次性显示的密钥'}).count(),0)
  await page.getByRole('button',{name:'撤销',exact:true}).click()
  assert.equal(deletes,0)
  await page.getByRole('button',{name:'取消',exact:true}).click()
  await page.getByRole('button',{name:'撤销',exact:true}).click()
  await page.getByRole('button',{name:'确认撤销',exact:true}).click()
  await page.getByRole('status').filter({hasText:'密钥已撤销'}).waitFor()
  assert.equal(posts,1);assert.equal(deletes,1);assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+2),true)
  console.log('PASS',width,'creation, scope payload, one-time secret, no storage, revoke/confirmation, no page overflow')
}
;(async()=>{const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN,args:['--no-sandbox']});try{for(const width of [1280,390,320]){const page=await browser.newPage({viewport:{width,height:860},reducedMotion:width===320?'reduce':'no-preference'});page.setDefaultTimeout(7000);await run(page,width);await page.close()}}finally{await browser.close()}})().catch(e=>{console.error(e);process.exitCode=1})
