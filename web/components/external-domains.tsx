'use client'

import { useEffect, useRef, useState, type FormEvent } from 'react'
import Link from '@/components/route-link'
import { useRouter } from 'next/navigation'
import { hostedHref, type HostedZone as Zone } from '@/lib/hosted-domains'
import { ChoiceSelect } from './choice-select'
import { AlertCircle, Check, Globe2, Layers3, LoaderCircle, Plus, Radio, RefreshCw, ShieldCheck } from 'lucide-react'
import { api, ApiError, dashboardHref, errorText } from '@/lib/api'
import { useUi } from './providers'
import { ResourcePending } from './resource-pending'
import { WorkspaceDirection } from './workspace-direction'
import './external-domains.css'

type Delegation = 'parent_dns' | 'registrar'
type Claim = { id: number; name: string; txt_name: string; txt_value: string; expires_at: string; delegation_target?: Delegation }
type RRset = {name: string; type: string; ttl: number; values: string[]; revision: string}
type List = { enabled: boolean; domains: Zone[]; claims: Claim[]; nameservers: string[] }
type Preview = { name: string; records: RRset[]; warnings: string[]; ds: string; revision: string; expires_at: string }
type Translate = (cn:string,en:string)=>string
const request = <T,>(path: string, method = 'GET', body?: unknown, signal?: AbortSignal) =>
  api<T>('/external-domains' + path, { authenticated: true, method, body, signal })
const failure = (e:unknown,t:Translate) => errorText(e,t('请求结果未能确认，请稍后重试。','The request could not be confirmed. Try again shortly.'))
const scanWarnings: Record<string,[string,string]> = {
  partial_query: ['部分查询未完成，请手动核对缺失的记录。','Some DNS queries failed; check missing records manually.'],
  omitted_format: ['已略过暂不支持的记录格式。','An unsupported record format was omitted.'],
  omitted_limit: ['已略过无效或超过限制的记录集。','An invalid or oversized RRset was omitted.'],
  wildcard: ['检测到通配符或其状态不确定，已略过可能由它生成的同类型子域名记录。','Wildcard answers or uncertain wildcard checks: matching non-apex record types were omitted.'],
  conflict: ['扫描时发现同名数据冲突，未自动导入。','Conflicting answers were omitted.'],
  child_alias: ['此子域当前是 CNAME，不能直接继承为新区的根记录。先规划替代记录，再在父区设置 NS 委派。','This subdomain is a CNAME. It cannot be imported as the apex of a zone; plan replacement records before delegating it in the parent zone.'],
  resume: ['正在恢复上次导入，请重新确认上次选择的全部记录。','Resuming the original import: confirm all previously selected sets again.'],
}
const Busy = () => <LoaderCircle size={16} className="ext-busy" aria-hidden />
function ZonesBack({disabled,back,t}:{disabled?:boolean;back:()=>void;t:Translate}) {
  return <button className="ws-back" type="button" onClick={back} disabled={disabled}><WorkspaceDirection back/><span>{t('区域列表','Zones')}</span></button>
}
function Phase({step,t}:{step:1|2|3;t:Translate}) {
  const labels=[t('验证','Verify'),t('预览','Review'),t('托管','Host')]
  return <ol className="ext-phase" aria-label={t('接入步骤','Connection steps')}>{labels.map((label,i)=><li key={i} aria-current={i+1===step?'step':undefined} data-done={i+1<step||undefined}><span aria-hidden="true">{i+1<step?<Check size={11}/>:i+1}</span>{label}</li>)}</ol>
}
export default function ExternalDomains() {
  const { t, session } = useUi()
  return <ZoneWorkspace key={session?.user?.id ?? 'guest'} t={t}/>
}
function ZoneWorkspace({t}:{t:Translate}) {
  const [data,setData]=useState<List>(),[name,setName]=useState(''),[claim,setClaim]=useState<Claim>()
  const router=useRouter(),resumed=useRef(false)
  const [busy,setBusy]=useState(false),[loadError,setLoadError]=useState(''),[refetch,setRefetch]=useState(0)
  const [issue,setIssue]=useState<{text:string;field:boolean}>()
  const startLock=useRef(false)
  useEffect(()=>{
    const abort=new AbortController()
    request<List>('','GET',undefined,abort.signal).then(x=>{if(!abort.signal.aborted){setData(x);setLoadError('')}})
      .catch(e=>{if(!abort.signal.aborted)setLoadError(failure(e,t))})
    return ()=>abort.abort()
  },[refetch,t])
  useEffect(()=>{
    if(!data||resumed.current)return
    resumed.current=true
    const target=new URLSearchParams(window.location.search).get('resume')
    const pending=data.domains.find(z=>z.state==='preparing'&&String(z.id)===target)
    if(!pending||!data.enabled)return
    const existing=data.claims.find(c=>c.name===pending.name)
    if(existing)setClaim(existing);else setName(pending.name)
  },[data])
  async function start(e:FormEvent) {
    e.preventDefault()
    if(startLock.current||!name.trim())return
    startLock.current=true;setBusy(true);setIssue(undefined)
    try {
      const c=await request<Claim>('/claims','POST',{name:name.trim()})
      setClaim(c);setRefetch(x=>x+1)
    } catch(e) {
      const invalid=e instanceof ApiError && e.data.code==='invalid_dns_zone'
      setIssue({field:invalid||(e instanceof ApiError&&e.status===409),text:invalid?t('请输入可公开解析的域名或子域名，不含网址、路径或通配符。','Enter a public domain or subdomain, without a URL, path or wildcard.'):failure(e,t)})
    } finally {startLock.current=false;setBusy(false)}
  }
  return <section className="ext-work stack">
    <header className="ext-header">
      <Link href={dashboardHref} prefetch={false} className="ws-back"><WorkspaceDirection back/><span>{t('工作台','Dashboard')}</span></Link>
      <h1>{t('外部域名托管','External DNS hosting')}</h1>
      <p>{t('在这里管理自己的域名或子域名。无需转移注册商，注册和续费方式不变。','Manage DNS for your domain or subdomain. Your registrar and renewal arrangements stay the same.')}</p>
    </header>
    {loadError&&<div className="ext-message" role="alert"><AlertCircle size={17} aria-hidden/><span>{loadError}</span><button className="ext-retry" onClick={()=>{setLoadError('');setRefetch(x=>x+1)}}><RefreshCw size={14} aria-hidden/>{t('重试','Retry')}</button></div>}
    {!data&&!loadError&&<ResourcePending kind="zones" label={t('正在读取托管区域','Loading hosted zones')} hint={t('正在获取域名列表与待验证申请。','Fetching your zones and pending requests.')}/>}
    {data&&!claim&&<>
      {data.enabled ? <form className="panel ext-card ext-connect" onSubmit={start}>
        <div className="ext-section-heading"><span className="ext-symbol" aria-hidden><Globe2 size={19}/></span><h2>{t('接入一个域名','Connect a domain')}</h2></div>
        <label className="ext-label" htmlFor="ext-domain">{t('域名或子域名','Domain or subdomain')}</label>
        <input id="ext-domain" className="ext-domain-input" value={name} onChange={e=>{setName(e.target.value);setIssue(undefined)}}
          placeholder="lab.your-domain.com" dir="ltr" autoCapitalize="none" autoCorrect="off" autoComplete="off" inputMode="url" spellCheck={false} required maxLength={440}
          aria-invalid={issue?.field||undefined} aria-describedby={issue?'ext-issue ext-hint':'ext-hint'} disabled={busy}/>
        {issue&&<p id="ext-issue" className="ext-inline-error" role="alert"><AlertCircle size={15} aria-hidden/>{issue.text}</p>}
        <p id="ext-hint" className="ext-hint">{t('先用 TXT 记录验证所有权，再预览可导入的 DNS 记录。此步骤不会更改解析。','Verify ownership with a TXT record, then review the DNS records you can import. Nothing changes at this step.')}</p>
        <button className="button button-primary ext-start" disabled={busy||!name.trim()}>{busy?<Busy/>:<ShieldCheck size={16} aria-hidden/>}{busy?t('正在生成验证记录…','Preparing verification…'):t('获取验证记录','Get verification record')}</button>
      </form> : <p className="ext-message">{t('新域名接入已关闭。已有区域仍可管理。','New connections are disabled. You can still manage existing zones.')}</p>}
      {data.enabled&&data.claims.length>0&&<section className="panel ext-card"><h2>{t('待验证或待确认','Pending connections')}</h2>
        <div className="ext-items">{data.claims.map(c=><button type="button" className="ext-row" key={c.id} onClick={()=>{setClaim(c);setIssue(undefined)}}><span>{c.name}</span><WorkspaceDirection/></button>)}</div></section>}
      <section className="panel ext-card"><div className="ext-section-heading"><span className="ext-symbol" aria-hidden><Layers3 size={18}/></span><h2>{t('我的托管区域','My hosted zones')}</h2></div>
        {!data.domains.length ? <p className="ext-empty">{t('验证并完成导入后，你的域名会出现在这里。','Your domains appear here once verification and import are complete.')}</p> :
          <div className="ext-items">{data.domains.map(z=><div className="ext-line" key={z.id}><strong>{z.name}</strong>{z.state==='ready'?<Link href={hostedHref(z.id)} className="button button-quiet">{t('管理解析','Manage records')}</Link>:<span className="ext-hint">{t('导入待确认，请用原域名继续验证。','Import pending. Resume with the same name.')}</span>}</div>)}</div>}
      </section></>}
    {data&&claim&&<ClaimWizard key={claim.id} claim={claim} t={t} enabled={data.enabled} back={()=>setClaim(undefined)} done={z=>router.replace(hostedHref(z.id)+'&setup=1')}/>}
  </section>
}

function ClaimWizard({claim,t,enabled,back,done}:{claim:Claim;t:Translate;enabled:boolean;back:()=>void;done:(z:Zone)=>void}) {
  const [view,setView]=useState<Preview>(),[selected,choose]=useState<string[]>([]),[confirm,setConfirm]=useState(false)
  const [pending,setPending]=useState<'scan'|'import'|null>(null),[error,setError]=useState('')
  const lock=useRef(false),busy=pending!==null
  async function scan() {
    if(lock.current)return
    lock.current=true;setPending('scan');setError('');setView(undefined);setConfirm(false)
    try {const p=await request<Preview>('/claims/'+claim.id+'/preview','POST');setView(p);choose(p.records.map(r=>r.revision))}
    catch(e){setError(failure(e,t))}finally{lock.current=false;setPending(null)}
  }
  async function commit() {
    if(!view||!confirm||lock.current)return
    lock.current=true;setPending('import');setError('')
    try {const x=await request<{domain:Zone}>('/claims/'+claim.id+'/confirm','POST',{confirm_name:claim.name,revision:view.revision,selected});done(x.domain)}
    catch(e){setError(failure(e,t));setConfirm(false)}finally{lock.current=false;setPending(null)}
  }
  return <div className="panel ext-card">
    <div className="ext-wizard-nav"><ZonesBack disabled={busy} back={back} t={t}/><Phase step={view?2:1} t={t}/></div>
    <h2 className="ext-zone-name">{claim.name}</h2>
    {!view&&<>
      <p>{t('在当前 DNS 服务商添加以下 TXT。只有验证和确认后才会创建托管区。','Publish this TXT record with the current DNS provider. A zone is created only after verification and your confirmation.')}</p>
      <dl className="ext-proof"><dt>{t('完整记录名','Full record name')}</dt><dd><code>{claim.txt_name}</code></dd><dt>TXT</dt><dd><code>{claim.txt_value}</code></dd></dl>
      <p className="ext-hint">{t('有效期至','Valid until')} {new Date(claim.expires_at).toLocaleString()} · {t('验证与扫描查询 Cloudflare 公共 DNS，不读取注册商账户。','Verification and discovery query Cloudflare public DNS, not your registrar account.')}</p>
      {pending==='scan'&&<ResourcePending kind="scan" label={t('正在验证并扫描 DNS','Verifying and scanning DNS')} hint={t('核对 TXT 后将查询此区域的常用记录，不会修改现有解析。','After checking the TXT record, common names in this zone are queried. Existing DNS is unchanged.')}/>}
      <button className="button button-primary" disabled={busy||!enabled} onClick={scan}>{busy?<Busy/>:<Radio size={16} aria-hidden/>}{pending==='scan'?t('正在扫描…','Scanning…'):t('验证并扫描 DNS','Verify and discover records')}</button></>}
    {view&&<>
      <p>{t('公开 DNS 不能列出整区。扫描仅覆盖此区域及常见主机名；自定义记录、通配符和 DKIM 等可能缺失。TTL 来自递归缓存。','Public DNS cannot enumerate a zone. Only this zone and common names are checked; custom records, wildcards and DKIM may be missing. TTLs reflect the recursive cache.')}</p>
      {view.warnings.map(w=><p className="ext-message" key={w}>{scanWarnings[w]?t(...scanWarnings[w]):w}</p>)}
      {!view.records.length&&<p className="ext-empty">{t('没有发现可导入记录。可创建空区后手动添加，请勿过早切换 NS。','No importable records found. Add missing records before changing NS.')}</p>}
      <div className="ext-list">{view.records.map(r=><label className="ext-choice" key={r.revision}><input type="checkbox" disabled={busy} checked={selected.includes(r.revision)} onChange={e=>{choose(e.target.checked?[...selected,r.revision]:selected.filter(x=>x!==r.revision));setConfirm(false)}}/><span><strong>{r.name} · {r.type}</strong><code>{r.values.join('\n')}</code><small>TTL {r.ttl}</small></span></label>)}</div>
      <p className="ext-message">{view.ds==='present'?t('检测到 DS。委派前须先核对 DNSSEC 信任链，避免解析中断。','A DS record exists. Check the DNSSEC chain before changing delegation to avoid an outage.'):view.ds==='unknown'?t('未能确认 DS 状态，请核对上级区域的 DNSSEC 设置。','DS status is unknown. Check DNSSEC at the parent zone.'):t('未观察到 DS；切换前仍应核对 DNSSEC 设置。','No DS observed. Recheck DNSSEC before cutover.')}</p>
      <label className="ext-choice ext-confirm"><input type="checkbox" checked={confirm} disabled={busy} onChange={e=>setConfirm(e.target.checked)}/><span>{t('我已核对所选记录。仅创建并导入本站托管区，不自动更改任何 NS 委派。','I reviewed these records. Create and populate this zone without changing nameserver delegation.')}</span></label>
      <div className="ext-actions"><button className="button button-primary" onClick={commit} disabled={!enabled||!confirm||busy}>{busy?<Busy/>:<Check size={16} aria-hidden/>}{pending==='import'?t('正在导入…','Importing…'):t('确认导入','Confirm import')+' ('+selected.length+')'}</button><button className="button button-quiet" onClick={scan} disabled={busy}>{t('重新扫描','Rescan')}</button></div></>}
    {error&&<p className="ext-inline-error" role="alert"><AlertCircle size={15} aria-hidden/>{error}</p>}
  </div>
}

export function HostedDomainDetails({zone,enabled}:{zone:Zone;enabled:boolean}) {
  const {t} = useUi()
  return <div className="ext-work ext-managed stack">
    <header className="domain-heading"><div><h2 className="y-domain break-anywhere text-2xl">{zone.name}</h2>
      <p className="ext-hint">{t('外部 DNS 托管 · 注册与续费由原注册商管理','Hosted DNS · Registration and renewal stay with your registrar')}</p></div></header>
    {zone.state === 'ready' ? <ZoneRecords key={zone.id} zone={zone} t={t}/> :
      <section className="panel ext-card" role="status"><h3>{t('导入尚未确认','Import not yet confirmed')}</h3>
        <p>{t('尚未开放记录编辑，请勿切换 NS。','Record editing is not available yet. Do not change nameservers.')}</p>
        {enabled ? <Link className="button button-quiet" href={'/external-domains?resume='+zone.id}>{t('继续验证与导入','Resume verification and import')}</Link> :
          <p className="ext-hint">{t('新域名接入已关闭；请联系管理员继续。','New connections are closed. Contact your administrator to continue.')}</p>}
      </section>}
  </div>
}

const emptyForm={name:'@',type:'A',ttl:3600,text:'',revision:''}
function ZoneRecords({zone,t}:{zone:Zone;t:Translate}){
  const [records,sets]=useState<RRset[]>([]),[form,setForm]=useState(emptyForm),[editing,edit]=useState(false)
  const [ask,setAsk]=useState<RRset>(),[busy,setBusy]=useState(false),[error,err]=useState(''),[notice,setNotice]=useState(''),[refresh,load]=useState(0),[loading,setLoading]=useState(true)
  const [ns,setNS]=useState<string[]>([]), [protectedSets,setProtected]=useState(0),[readError,setReadError]=useState(''),[delegation,setDelegation]=useState(zone.delegation_target)
  const [query,setQuery]=useState(''),[showDelegation,setShowDelegation]=useState(false)
  const formRef=useRef<HTMLFormElement>(null), writeLock=useRef(false)
  const path='/'+zone.id+'/records'
  useEffect(()=>setShowDelegation(new URLSearchParams(window.location.search).get('setup')==='1'),[zone.id])
  useEffect(()=>{const ctrl=new AbortController();setLoading(true);setReadError('');setAsk(undefined);request<{domain?:Zone;records:RRset[];nameservers:string[];protected_sets:number}>(path,'GET',undefined,ctrl.signal).then(x=>{if(!ctrl.signal.aborted){sets(x.records);setNS(x.nameservers??[]);setProtected(x.protected_sets??0);setDelegation(x.domain?.delegation_target??zone.delegation_target);setReadError('')}}).catch(e=>{if(!ctrl.signal.aborted){setReadError(failure(e,t));sets([]);setNS([]);setProtected(0)}}).finally(()=>{if(!ctrl.signal.aborted)setLoading(false)});return()=>ctrl.abort()},[refresh,path,t,zone.delegation_target])
  function open(r?:RRset){setForm(r?{...r,text:r.values.join('\n')}:{...emptyForm});edit(true);setAsk(undefined);err('');setNotice('')
    requestAnimationFrame(()=>{formRef.current?.querySelector<HTMLElement>('input:not(:disabled),textarea:not(:disabled)')?.focus()})}
  function reload(){load(n=>n+1)}
  async function save(e:FormEvent){e.preventDefault();if(writeLock.current||loading||readError)return;writeLock.current=true;setBusy(true);err('');setNotice('')
    try{const values=form.text.split('\n').map(s=>s.trim()).filter(Boolean).map(v=>form.type==='TXT'&&!v.startsWith('"')?'"'+v.replaceAll('\\','\\\\').replaceAll('"','\\"')+'"':v)
      await request(path,form.revision?'PUT':'POST',{name:form.name.trim()||'@',type:form.type,ttl:Number(form.ttl),values,revision:form.revision});setForm(emptyForm);edit(false);reload();setNotice(t('已核对权威记录。','Authoritative record confirmed.'))}
    catch(e){err(failure(e,t))}finally{writeLock.current=false;setBusy(false)}
  }
  async function remove(){if(!ask||writeLock.current||loading||readError)return;writeLock.current=true;setBusy(true);err('');setNotice('');try{await request(path,'DELETE',{name:ask.name,type:ask.type,revision:ask.revision});setAsk(undefined);edit(false);setForm(emptyForm);reload();setNotice(t('已核对记录已删除。','Removal confirmed.'))}catch(e){err(failure(e,t));setAsk(undefined)}finally{writeLock.current=false;setBusy(false)}}
  const q=query.trim().toLowerCase(), shown=records.filter(r=>[r.type,r.name,...r.values].some(v=>v.toLowerCase().includes(q)))
  return <>
    <section className="panel stack">
      <div className="section-heading"><div><h2>{t('解析记录','DNS records')}</h2><p className="muted">{t('直接管理此区域的权威解析。','Manage this zone’s authoritative records here.')}</p></div>
        <div className="row"><button type="button" className="button button-quiet" onClick={reload} disabled={busy||loading}><RefreshCw size={15} aria-hidden/>{t('刷新','Refresh')}</button>
          <button type="button" className="button button-primary" onClick={()=>open()} disabled={busy||loading||!!readError}><Plus size={16} aria-hidden/>{t('添加记录','Add record')}</button></div></div>
      {notice&&<p role="status" className="feedback positive">{notice}</p>}{error&&<p role="alert" className="feedback error">{error}</p>}
      {editing&&<form ref={formRef} className="form-stack record-form" onSubmit={save}><h3>{form.revision?t('编辑记录','Edit record'):t('新建记录','New record')}</h3>
        <div className="ext-grid"><label className="ext-label">{t('主机名（@ 为根域）','Name (@ = apex)')}<input value={form.name} disabled={busy||!!form.revision} placeholder="@" autoCapitalize="none" spellCheck={false} onChange={e=>setForm({...form,name:e.target.value})}/></label>
          <label className="ext-label">{t('类型','Type')}<ChoiceSelect aria-label={t('记录类型','Record type')} value={form.type} disabled={busy||!!form.revision} onValueChange={type=>setForm({...form,type})} options={['A','AAAA','CNAME','MX','TXT','CAA','SRV'].map(value=>({value,label:value}))}/></label>
          <label className="ext-label">TTL<input type="number" min={1} max={2147483647} value={form.ttl} disabled={busy} required onChange={e=>setForm({...form,ttl:Number(e.target.value)})}/></label></div>
        <label className="ext-label">{t('记录值（每行一个）','Values (one per line)')}<textarea value={form.text} rows={3} disabled={busy} required maxLength={64000} spellCheck={false} onChange={e=>setForm({...form,text:e.target.value})}/></label>
        {form.type==='TXT'&&<small>{t('普通文本会自动加引号；已加引号的分段值会原样保留。','Plain text is quoted automatically. Existing quoted chunks are preserved.')}</small>}
        <div className="ext-actions"><button className="button button-primary" disabled={busy||loading||!!readError||!form.text.trim()}>{busy?<Busy/>:<Check size={15}/>} {t('保存记录','Save record')}</button><button type="button" className="button button-quiet" onClick={()=>{edit(false);err('')}} disabled={busy}>{t('取消','Cancel')}</button></div></form>}
      {ask&&<div className="feedback stack" role="alert"><p>{t('删除整个记录集？','Delete this entire RRset?')} <strong>{ask.name} {ask.type}</strong>{ask.values.length>1?' ('+ask.values.length+')':''}</p><div className="ext-actions"><button className="button button-danger" onClick={remove} disabled={busy||loading||!!readError}>{t('确认删除','Confirm removal')}</button><button className="button button-quiet" onClick={()=>setAsk(undefined)} disabled={busy}>{t('保留','Keep')}</button></div></div>}
      {!!records.length&&<input type="search" className="field record-filter" aria-label={t('筛选记录','Filter records')} placeholder={t('按名称、类型或内容筛选','Filter by name, type or value')} value={query} onChange={e=>setQuery(e.target.value)}/>}
      {loading?<ResourcePending kind="records" label={t('正在读取权威记录','Loading authoritative records')}/>:readError?<p className="ext-inline-error" role="alert"><AlertCircle size={15} aria-hidden/>{readError}</p>:!shown.length?<p className="muted">{records.length?t('没有符合的记录。','No matching records.'):t('尚无可编辑记录。','No editable records yet.')}</p>:
        <div className="record-table"><table><thead><tr><th scope="col">{t('类型 / 名称','Type / name')}</th><th scope="col">{t('记录值','Value')}</th><th scope="col">TTL</th><th scope="col">{t('操作','Actions')}</th></tr></thead>
          <tbody>{shown.map(r=><tr className="hosted-record" key={r.name+'_'+r.type}><td><span className="record-type mono">{r.type}</span><span className="mono break-word">{r.name}</span></td>
            <td className="mono break-word">{r.values.map(v=><code key={v}>{v}</code>)}</td><td className="mono">{r.ttl}</td>
            <td><div className="row"><button className="text-button" type="button" disabled={busy} onClick={()=>open(r)}>{t('编辑','Edit')}</button>
              <button className="text-button error" type="button" disabled={busy} onClick={()=>{edit(false);setAsk(r);err('');setNotice('')}}>{t('删除','Delete')}</button></div></td></tr>)}</tbody></table></div>}
      {protectedSets>0&&<p className="muted">{t('另有不可编辑的记录集，已保留：','Additional protected RRsets preserved: ')}{protectedSets}</p>}
    </section>
    <details className="panel hosted-delegation" open={showDelegation} onToggle={e=>setShowDelegation(e.currentTarget.open)}><summary>{t('委派与权威服务器','Delegation and nameservers')}</summary>
      {loading&&!ns.length ? <p className="ext-hint">{t('正在核对此区域的权威 NS…','Checking authoritative nameservers for this zone…')}</p> :
        ns.length ? <><p>{delegation==='parent_dns'
          ? t('托管区已就绪。核对解析和 DNSSEC 后，在管理父域的 DNS 服务商，为以下子域名添加 NS 记录。不要更改整个主域名在注册商的 NS。','Your zone is ready. Check the records and DNSSEC, then delegate this subdomain with NS records in its parent DNS zone. Do not change the registered domain’s nameservers.')
          : delegation==='registrar'
          ? t('托管区已就绪。核对解析和 DNSSEC 后，可在注册商将本域名的 NS 改为下列服务器。','Your zone is ready. After checking records and DNSSEC, set these authoritative nameservers at your registrar.')
          : t('核对解析和 DNSSEC 后再手动委派：子域名在父区添加 NS，注册域名在注册商设置 NS。','Check DNS and DNSSEC before manual delegation. Delegate a subdomain in its parent DNS zone; for a registered domain use the registrar.')}</p>
          {delegation==='parent_dns'&&<p className="ext-hint">{t('委派名称：','Delegation owner: ')}<strong>{zone.name}.</strong></p>}
          <div className="ext-ns">{ns.map(n=><code key={n}>{n}</code>)}</div>
        </>:<p className="ext-hint">{t('尚未确认本区的权威 NS。请勿更改现有委派。','Authoritative nameservers are not confirmed. Do not change the existing delegation.')}</p>}</details></>
}
