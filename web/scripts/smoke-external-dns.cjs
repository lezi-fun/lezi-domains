// Run against a local production "npm run start"; intercept every API request.
// Never targets a live admin, DNS resolver, authority, registrar or authenticated account.
const { chromium } = require(process.env.FEOK_PLAYWRIGHT_MODULE || 'playwright')
const assert = require('node:assert/strict')
const origin = new URL(process.env.FEOK_PREVIEW_ORIGIN || 'http://127.0.0.1:3001')
if (origin.protocol !== 'http:' || !['127.0.0.1','localhost'].includes(origin.hostname)) throw Error('localhost HTTP preview only')
;(async()=>{
  const browser=await chromium.launch({executablePath:process.env.BROWSER_BIN || undefined,headless:true,args:['--no-sandbox']})
  try {
    for (const width of [1280,320]) {
      const ctx=await browser.newContext({viewport:{width,height:850},reducedMotion:width===320?'reduce':'no-preference',serviceWorkers:'block'})
      await ctx.addInitScript(()=>{localStorage.setItem('token','synthetic');localStorage.setItem('locale','zh-CN')})
      const page=await ctx.newPage()
      const errors=[]
      page.on('pageerror',e=>errors.push(e.message))
      let enabled=false,has=false,confirmCount=0,adminWrites=0,claimExists=false,writeCount=0
      const claim={id:2,name:'domain-fixture.net',txt_name:'_lezi-verify.domain-fixture.net',txt_value:'lezi-domain=fixture',expires_at:new Date(Date.now()+1800000).toISOString()}
      const zone={id:11,name:claim.name,state:'ready'}, ns=['ns1.provider.net','ns2.provider.net']
      const seen=[{name:'@',type:'A',ttl:300,values:['192.0.2.10'],revision:'a'.repeat(64)}]
      let records=[]
      const member={id:2,is_admin:true,username:'fixture',domain_quota:2,user_level:'normal'}
      await page.route('**/*',async route=>{
        const req=route.request(),u=new URL(req.url()),p=u.pathname,m=req.method()
        if(u.origin!==origin.origin)return route.abort()
        if(!p.startsWith('/api/'))return route.continue()
        const json=(body,code=200)=>route.fulfill({status:code,contentType:'application/json',body:JSON.stringify(body)})
        if(p==='/api/public/site-config')return json({site_name:'Fixture',allow_external_domains:enabled})
        if(p==='/api/user/profile')return json(member)
        if(p==='/api/admin/settings')return json({settings:[{setting_key:'allow_external_domains',setting_value:String(enabled)}]})
        if(p==='/api/admin/settings/allow_external_domains'&&m==='PUT'){assert.equal(req.postDataJSON().value,'true');enabled=true;adminWrites++;return json({setting:{setting_value:'true'}})}
        if(p==='/api/domains')return json({domains:[]})
        if(p.endsWith('/delegation-health')&&m==='GET')return json({state:'unknown',reason:'parent_unconfirmed',next_check_at:new Date(Date.now()+60000).toISOString()})
        if(p==='/api/external-domains/status')return json({has_zones:has})
        if(p==='/api/external-domains')return json({enabled,claims:claimExists&&!has?[claim]:[],domains:has?[zone]:[],nameservers:ns})
        if(p==='/api/external-domains/claims'&&m==='POST'){assert.deepEqual(req.postDataJSON(),{name:claim.name});claimExists=true;return json(claim,201)}
        if(p==='/api/external-domains/claims/2/preview'&&m==='POST')return json({name:claim.name,records:seen,revision:'r'.repeat(64),ds:'present',warnings:['wildcard'],expires_at:claim.expires_at})
        if(p==='/api/external-domains/claims/2/confirm'&&m==='POST'){assert.deepEqual(req.postDataJSON(),{confirm_name:claim.name,revision:'r'.repeat(64),selected:[seen[0].revision]});confirmCount++;has=true;records=[...seen];return json({domain:zone,nameservers:ns,delegation_changed:false})}
        if(p==='/api/external-domains/11/records'){
          if(m==='GET')return json({domain:zone,records,nameservers:ns,protected_sets:0})
          const body=req.postDataJSON();assert.equal(body.name,'web');assert.equal(body.type,'A')
          if(m==='POST'){assert.deepEqual(body.values,['192.0.2.11']);records.push({...body,revision:'b'.repeat(64)})}
          else if(m==='PUT'){assert.equal(body.revision,'b'.repeat(64));assert.deepEqual(body.values,['192.0.2.12']);records=[...seen,{...body,revision:'c'.repeat(64)}]}
          else if(m==='DELETE'){assert.equal(body.revision,'c'.repeat(64));records=[...seen]} else throw Error('unhandled record method')
          writeCount++;return route.fulfill({status:204,body:''})
        }
        if(m!=='GET')throw Error('unexpected fixture mutation '+m+' '+p)
        return json({})
      })
      const btn=(name)=>page.getByRole('button',{name})
      const chk=page.locator('label').filter({hasText:'外部域名'}).getByRole('checkbox')
      await page.goto(origin.origin+'/admin/settings');await chk.waitFor()
      assert.equal(await chk.isChecked(),false);await chk.click()
      await page.waitForFunction(()=>[...document.querySelectorAll('label')].some(x=>x.textContent.includes('外部域名')&&x.querySelector('input')?.checked))
      assert.equal(adminWrites,1);await page.goto(origin.origin+'/dashboard')
      await page.getByRole('link',{name:'接入外部域名'}).click()
      await page.getByRole('textbox',{name:'域名或子域名',exact:true}).fill(claim.name);await btn('获取验证记录').click()
      await page.getByText(claim.txt_name).waitFor();assert.equal(confirmCount,0)
      await btn('验证并扫描 DNS').click()
      await page.getByText(/检测到 DS/).waitFor();await page.getByText(/检测到通配符/).waitFor();assert.equal(await btn(/确认导入/).isDisabled(),true)
      await page.getByRole('checkbox',{name:/我已核对/}).check();await btn(/确认导入/).click()
      await page.getByText(ns[0],{exact:false}).first().waitFor();assert.equal(confirmCount,1)
      await btn('添加记录').click();await page.getByLabel(/主机名/).fill('web');await page.getByLabel('记录值',{exact:true}).fill('192.0.2.11');await btn('保存记录').click()
      const row=()=>page.locator('.hosted-record').filter({hasText:'web'})
      await row().getByText('192.0.2.11').waitFor();await row().getByRole('button',{name:'编辑'}).click()
      await page.getByLabel('记录值',{exact:true}).fill('192.0.2.12');await btn('保存记录').click()
      await row().getByText('192.0.2.12').waitFor();await row().getByRole('button',{name:'删除'}).click()
      assert.equal(writeCount,2);await btn('确认删除').click();await row().waitFor({state:'detached'});await btn('添加记录').waitFor();assert.equal(writeCount,3)
      assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth+1),true)
      enabled=false;await page.goto(origin.origin+'/dashboard');await page.getByRole('link',{name:'管理外部域名'}).click()
      await btn('添加记录').waitFor();assert.match(page.url(),/\/domains\?d=hosted-11/);assert.equal(await page.getByRole('link',{name:'接入外部域名'}).count(),0)
      assert.deepEqual(errors,[]);await ctx.close();console.log('external DNS admin/member/verified import/record CRUD/disabled gate, viewport '+width+': PASS')
    }
  } finally {await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
