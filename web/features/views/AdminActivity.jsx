'use client'

import { useEffect, useRef, useState } from 'react'
import { CalendarCheck, Check, CircleAlert, Copy, Github, Gift, Plus, RefreshCw, Save, ShieldCheck, Trash2 } from 'lucide-react'
import { ChoiceSelect } from '@/components/choice-select'
import { useUi } from '@/components/providers'
import axios from '../utils/axios'
import PageHeader from '../components/ui/PageHeader'
import { activityError, rewardName } from './Activities'
import styles from './activity.module.css'

function useConfig(endpoint){
  const [draft,setDraft]=useState(null),[loading,setLoading]=useState(true),[busy,setBusy]=useState(false),[error,setError]=useState(''),[saved,setSaved]=useState(false),[revision,setRevision]=useState(0)
  const locked=useRef(false)
  const {t}=useUi()
  useEffect(()=>{
    const ac=new AbortController()
    setLoading(true);setError('')
    axios.get(endpoint,{signal:ac.signal}).then(({data})=>{if(!ac.signal.aborted)setDraft(data)}).catch(()=>{if(!ac.signal.aborted){setDraft(null);setError('load')}}).finally(()=>{if(!ac.signal.aborted)setLoading(false)})
    return ()=>ac.abort()
  },[endpoint,revision])
  function edit(update){setSaved(false);setDraft(d=>typeof update==='function'?update(d):{...d,...update})}
  async function save(payload){
    if(locked.current||loading)return false
    locked.current=true;setBusy(true);setSaved(false);setError('')
    try{
      const {data}=await axios.put(endpoint,payload)
      setDraft(data);setSaved(true);return true
    }catch(e){
      setError(activityError(e,t));return false
    }finally{setBusy(false);locked.current=false}
  }
  return {draft,edit,loading,busy,saved,error,save,reload:()=>setRevision(v=>v+1)}
}

function Message({error,saved,t}){return <>
  {error&&<p className={styles.notice} data-alert="true" role="alert"><CircleAlert size={17}/>{error==='load'?t('配置加载失败。','Could not load configuration.'):error}</p>}
  {saved&&<p role="status" className={styles.done}><Check size={16}/>{t('配置已保存。','Configuration saved.')}</p>}
</>}

function Toggle({testid,checked,onChange,disabled,title,description}){
  return <label className={styles.switch}><input type="checkbox" data-testid={testid} checked={!!checked} disabled={disabled} onChange={e=>onChange(e.target.checked)}/><div><strong>{title}</strong><p className={styles.sub}>{description}</p></div></label>
}

function NumberField({label,name,value,change,min,max,step=1,disabled}){
  return <label className={styles.field}>{label}<input type="number" name={name} className="input input-bordered" required min={min} max={max} step={step} disabled={disabled} value={value??''} onChange={e=>change(e.target.value===''?'':Number(e.target.value))}/></label>
}
function DailyFields(){
  const {t}=useUi(),cfg=useConfig('/api/admin/activity')
  const {draft,edit,busy,loading}=cfg
  const [secret,setSecret]=useState('')
  const [invalid,setInvalid]=useState('')
  const reset=()=>{setSecret('');setInvalid('');cfg.reload()}
  const rules=draft?.rules||[]
  function updateRule(index,patch){edit(d=>({...d,rules:(d.rules||[]).map((r,i)=>i===index?{...r,...patch}:r)}))}
  function addRule(){
    setInvalid('')
    const kinds=['daily','first','streak','total']
    let kind=kinds.find(k=>!rules.some(r=>r.kind===k))||'total'
    let threshold=kind==='daily'||kind==='first'?1:kind==='streak'?7:30
    while(rules.some(r=>r.kind===kind&&r.threshold===threshold))threshold++
    edit({rules:[...rules,{kind,threshold,amount:kind==='first'?50:1,uses:1,expiry_days:30,stackable:false,scene:''}]})
  }
  async function submit(e){e.preventDefault();setInvalid('')
    if(draft.enabled&&(!draft.sitekey?.trim()||(!draft.secret_configured&&!secret.trim()))){
      setInvalid(t('开启签到前必须配置站点密钥和验证密钥。','Configure the site key and verification secret before enabling.'));return
    }
    if(new Set(rules.map(r=>r.kind+':'+r.threshold)).size!==rules.length){setInvalid(t('同一奖励类型及天数只能配置一次。','Each reward type and day threshold must be unique.'));return}
    if(rules.some(r=>![r.amount,r.uses,r.expiry_days,r.threshold].every(v=>typeof v==='number'&&Number.isFinite(v))||r.amount<0.01||r.uses<1||r.expiry_days<1||r.threshold<1)){
      setInvalid(t('奖励金额、次数、有效期和天数必须为有效值。','Enter valid reward values, uses, validity and day thresholds.'));return
    }
    const ok=await cfg.save({enabled:!!draft.enabled,sitekey:draft.sitekey?.trim()||'',timezone:draft.timezone,revision:draft.revision??0,rules:rules.map(r=>({...r,threshold:['daily','first'].includes(r.kind)?1:r.threshold})),...(secret.trim()?{secret:secret.trim()}: {})})
    // Secret material is never restored from a GET, persisted locally, or displayed after submission.
    setSecret('')
    if(ok)setInvalid('')
  }
  return <section className={styles.section}>
    <div className={styles.heading}><span className={styles.symbol}><CalendarCheck size={20}/></span><div><h2>{t('签到与奖励','Check-in & rewards')}</h2><p className={styles.sub}>{t('配置每天、首签、连续和累计签到奖励；默认不开放。','Configure daily, first, streak, and cumulative rewards. Disabled by default.')}</p></div></div>
    <Message error={cfg.error} saved={cfg.saved} t={t}/>
    {loading?<p role="status" className={styles.sub}>{t('正在读取配置…','Loading configuration…')}</p>:!draft?<button className="btn btn-ghost" onClick={reset}>{t('重新加载','Reload')}</button>:
      <form className={styles.root} onSubmit={submit}>
        <Toggle testid="activity-enabled" checked={draft.enabled} onChange={enabled=>edit({enabled})} disabled={busy} title={t('开放每日签到','Enable daily check-ins')} description={t('需要 Cloudflare Turnstile 服务器验证。用户每个站点自然日只能签到一次。','Requires server-verified Cloudflare Turnstile. One check-in per account per site calendar day.')}/>
        <div className={styles.board}>
          <label className={styles.field}>{t('站点时区','Site time zone')}<input className="input input-bordered" readOnly value={draft.timezone}/><small className={styles.sub}>{t('签到以服务器日期为准。','Check-ins use the server calendar date.')}</small></label>
          <label className={styles.field}>{t('Turnstile 站点密钥','Turnstile site key')}<input data-testid="activity-sitekey" className="input input-bordered" value={draft.sitekey||''} disabled={busy} maxLength={256} autoComplete="off" onChange={e=>edit({sitekey:e.target.value})}/></label>
          <label className={styles.field+' '+styles.full}>{t('Turnstile 验证密钥','Turnstile verification secret')}<input data-testid="activity-secret" type="password" className="input input-bordered" value={secret} disabled={busy} maxLength={2048} autoComplete="new-password" placeholder={draft.secret_configured?t('已设置，留空保持不变','Configured; leave blank to keep'):t('输入服务端密钥','Enter server secret')} onChange={e=>setSecret(e.target.value)}/><small className={styles.secret}>{draft.secret_configured?t('服务端已有加密密钥。','A server secret is configured.'):t('尚未设置密钥。','No server secret configured.')}</small></label>
          <p className={styles.sub+' '+styles.full}>{t('请在 Cloudflare 中为站点实际域名添加允许的主机名。','In Cloudflare, allow the actual public hostname of this site.')} <a className={styles.link} href="https://developers.cloudflare.com/turnstile/get-started/" target="_blank" rel="noreferrer noopener">{t('官方配置说明','Official setup guide')}</a></p>
        </div>
        <div className={styles.adminbuttons}><div><h3 className="y-h3">{t('奖励规则','Reward rules')} · {rules.length}/20</h3><p className={styles.sub}>{t('所有奖励都是 NL 折扣券，不直接增加余额。已发券不随规则变更。','Rewards are NL discount coupons, not account credit. Changing rules does not modify coupons already issued.')}</p></div><button type="button" data-testid="activity-add-rule" className="btn btn-outline btn-sm" disabled={busy||rules.length>=20} onClick={addRule}><Plus size={15}/>{t('添加规则','Add rule')}</button></div>
        <div className={styles.rules}>{rules.map((r,i)=><div className={styles.rule} key={i} data-testid="activity-rule">
          <div className={styles.rulehead}><strong><Gift size={15} style={{display:'inline',marginRight:6}}/>{rewardName(r,t)}</strong><button type="button" className="btn btn-ghost btn-sm" disabled={busy} aria-label={t('删除规则 ','Remove rule ')+(i+1)} onClick={()=>edit({rules:rules.filter((_,j)=>i!==j)})}><Trash2 size={15}/></button></div>
          <div className={styles.board}>
            <div className={styles.field}><span>{t('奖励类型','Reward type')}</span><ChoiceSelect aria-label={t('奖励类型','Reward type')} value={r.kind} disabled={busy} options={[{value:'daily',label:t('每日签到','Daily')},{value:'first',label:t('首次签到','First check-in')},{value:'streak',label:t('连续签到','Streak')},{value:'total',label:t('累计签到','Cumulative')}]} onValueChange={kind=>updateRule(i,{kind,threshold:kind==='daily'||kind==='first'?1:kind==='streak'?7:30})}/></div>
            <NumberField label={t('达标天数','Day threshold')} name="threshold" min={1} max={3650} value={r.threshold} change={v=>updateRule(i,{threshold:v})} disabled={busy||['daily','first'].includes(r.kind)}/>
            <NumberField label={t('抵扣金额 (NL)','Discount (NL)')} name="amount" min={.01} max={99999999.99} step={.01} value={r.amount} change={v=>updateRule(i,{amount:v})} disabled={busy}/>
            <NumberField label={t('可用次数','Uses')} name="uses" min={1} max={100} value={r.uses} change={v=>updateRule(i,{uses:v})} disabled={busy}/>
            <NumberField label={t('有效天数','Days valid')} name="expiry_days" min={1} max={3650} value={r.expiry_days} change={v=>updateRule(i,{expiry_days:v})} disabled={busy}/>
            <div className={styles.field}><span>{t('适用场景','Eligible orders')}</span><ChoiceSelect aria-label={t('适用场景','Eligible orders')} value={r.scene||''} disabled={busy} options={[{value:'',label:t('注册及续费','Registration & renewal')},{value:'registration',label:t('仅注册','Registration only')},{value:'renewal',label:t('仅续费','Renewal only')}]} onValueChange={scene=>updateRule(i,{scene})}/></div>
          </div>
          <label className={styles.switch}><input name="stackable" type="checkbox" checked={!!r.stackable} disabled={busy} onChange={e=>updateRule(i,{stackable:e.target.checked})}/><div><strong>{t('允许叠加使用','Allow stacking')}</strong><p className={styles.sub}>{t('仅与其他允许叠加的优惠券同用。','Combine with other stackable coupons only.')}</p></div></label>
        </div>)}</div>
        {!rules.length&&<p className={styles.notice}>{t('没有奖励规则。开启签到后只记录签到数据，不会发放优惠券。','No reward rules. If enabled, check-ins will be recorded but no coupons will be awarded.')}</p>}
        {invalid&&<p role="alert" className={styles.notice} data-alert="true">{invalid}</p>}
        <div className={styles.adminbuttons}><button type="button" className="btn btn-ghost" onClick={reset} disabled={busy}><RefreshCw size={15}/>{t('重新读取配置','Reload settings')}</button><button data-testid="activity-save" className="btn btn-primary" type="submit" disabled={busy}>{busy?<RefreshCw size={16} className="animate-spin"/>:<Save size={16}/>} {t('保存签到配置','Save check-in settings')}</button></div>
      </form>}
  </section>
}

function GitHubFields(){
  const {t}=useUi(),cfg=useConfig('/api/admin/activity/github')
  const {draft,edit,busy,loading}=cfg
  const [secret,setSecret]=useState(''),[approved,setApproved]=useState(false),[invalid,setInvalid]=useState(''),[copied,setCopied]=useState(false)
  function reset(){setSecret('');setApproved(false);setInvalid('');cfg.reload()}
  async function save(e){
    e.preventDefault();setInvalid('')
    if(draft.enabled&&(!approved||!draft.client_id?.trim()||!draft.owner?.trim()||!draft.repo?.trim()||(!draft.has_secret&&!secret.trim()))){setInvalid(t('请完成 GitHub App、指定公开仓库和政策确认。','Configure the GitHub App, public repository, and policy acknowledgment.'));return}
    await cfg.save({enabled:!!draft.enabled,owner:draft.owner?.trim()||'',repo:draft.repo?.trim()||'',client_id:draft.client_id?.trim()||'',expires_days:Number(draft.expires_days||30),revision:draft.revision,acknowledge_policy:approved,...(secret.trim()?{client_secret:secret.trim()}: {})})
    setSecret('');setApproved(false)
  }
  return <section className={styles.section}>
    <div className={styles.heading}><span className={styles.symbol}><Github size={20}/></span><div><h2>{t('GitHub 项目活动','GitHub project activity')}</h2><p className={styles.sub}>{t('用户绑定 GitHub 后进行只读核验；每个身份限领一张 50 NL 折扣券。','Read-only verification after linking an account; one 50 NL coupon per eligible identity.')}</p></div></div>
    <Message error={cfg.error} saved={cfg.saved} t={t}/>
    {loading?<p role="status" className={styles.sub}>{t('正在读取配置…','Loading configuration…')}</p>:!draft?<button className="btn btn-ghost" onClick={reset}>{t('重新加载','Reload')}</button>:
      <form className={styles.root} onSubmit={save}>
        <Toggle testid="github-enabled" checked={draft.enabled} disabled={busy} onChange={enabled=>{setApproved(false);edit({enabled})}} title={t('开放 GitHub 项目活动','Enable GitHub project activity')} description={t('默认关闭。活动与每日签到及首次签到奖励独立。','Off by default. Independent from daily and first check-in rewards.')}/>
        <div className={styles.board}>
          <label className={styles.field}>{t('仓库所有者','Repository owner')}<input data-testid="github-owner" className="input input-bordered" autoComplete="off" maxLength={100} value={draft.owner||''} disabled={busy} onChange={e=>edit({owner:e.target.value})}/></label>
          <label className={styles.field}>{t('公开仓库名称','Public repository name')}<input data-testid="github-repo" className="input input-bordered" autoComplete="off" maxLength={100} value={draft.repo||''} disabled={busy} onChange={e=>edit({repo:e.target.value})}/></label>
          <label className={styles.field}>{t('GitHub App Client ID','GitHub App Client ID')}<input data-testid="github-client-id" className="input input-bordered" autoComplete="off" maxLength={200} value={draft.client_id||''} disabled={busy} onChange={e=>edit({client_id:e.target.value})}/></label>
          <label className={styles.field}>{t('优惠券有效天数','Coupon validity (days)')}<input data-testid="github-expiry-days" type="number" className="input input-bordered" required min={1} max={365} value={draft.expires_days??30} disabled={busy} onChange={e=>edit({expires_days:e.target.value})}/></label>
          <label className={styles.field+' '+styles.full}>{t('GitHub App Client Secret','GitHub App Client Secret')}<input data-testid="github-client-secret" type="password" className="input input-bordered" autoComplete="new-password" maxLength={2048} disabled={busy} placeholder={draft.has_secret?t('已设置，留空保持不变','Configured; leave blank to keep'):t('输入 Client Secret','Enter the client secret')} value={secret} onChange={e=>setSecret(e.target.value)}/></label>
          <div className={styles.field+' '+styles.full}><label htmlFor="github-callback">{t('固定回调地址','Exact callback URL')}</label><div className={styles.actions}><input id="github-callback" className="input input-bordered" readOnly value={draft.callback_url||''} style={{flex:'1 1 10rem',minWidth:0}}/><button type="button" className="btn btn-outline btn-sm" disabled={!draft.callback_url} onClick={async()=>{try{await navigator.clipboard.writeText(draft.callback_url);setCopied(true)}catch{const field=document.getElementById('github-callback');field?.focus();field?.select()}}}>{copied?<Check size={15}/>:<Copy size={15}/>} {copied?t('已复制','Copied'):t('复制回调','Copy callback')}</button></div><small className={styles.sub}>{t('请在 GitHub App 中登记此完整回调地址，仅授予 Metadata 与 Starring 只读权限，不授予写权限。','Register this complete callback URL in the GitHub App. Grant only read access to Metadata and Starring, no write permissions.')}</small></div>
        </div>
        <div className={styles.notice} data-alert="true"><ShieldCheck size={18}/><div><strong>{t('GitHub 平台政策风险','GitHub platform policy risk')}</strong><p>{t('GitHub 限制以奖励驱动的非真实互动；以优惠券激励收藏可能违反政策。请在开启前确认合规性，建议改用与收藏无关的首次签到奖励。系统不会代用户收藏。','GitHub restricts inauthentic incentivized engagement; rewarding stars with coupons may violate its policy. Review compliance before enabling. A first check-in reward independent of stars is recommended. The system never stars on behalf of users.')}</p><a className={styles.link} href="https://docs.github.com/en/site-policy/acceptable-use-policies/github-acceptable-use-policies" rel="noopener noreferrer" target="_blank">{t('GitHub 可接受使用政策','GitHub Acceptable Use Policies')}</a></div></div>
        {draft.enabled&&<Toggle testid="github-ack-policy" checked={approved} disabled={busy} onChange={setApproved} title={t('已阅读并确认政策风险','Acknowledge and review policy risk')} description={t('每次保存启用状态前都必须主动确认。','Explicit acknowledgment is required each time the enabled configuration is saved.')}/>}
        {invalid&&<p role="alert" className={styles.notice} data-alert="true">{invalid}</p>}
        <div className={styles.adminbuttons}><button type="button" className="btn btn-ghost" onClick={reset} disabled={busy}><RefreshCw size={15}/>{t('重新读取配置','Reload settings')}</button><button type="submit" data-testid="github-save" className="btn btn-primary" disabled={busy}>{busy?<RefreshCw className="animate-spin" size={16}/>:<Save size={16}/>} {t('保存 GitHub 活动','Save GitHub activity')}</button></div>
      </form>}
  </section>
}

export default function AdminActivity(){
  const {t}=useUi()
  return <main className={'y-page '+styles.root}><PageHeader eyebrow={t('用户增长与权益','MEMBER BENEFITS')} title={t('活动管理','Activity management')} description={t('管理用户活动、签到计划及优惠券奖励，所有活动由服务端验证后发券。','Configure member activities, check-ins and rewards. Coupons are issued only after server verification.')}/><DailyFields/><GitHubFields/></main>
}
