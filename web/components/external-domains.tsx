'use client'

import { useEffect, useRef, useState, type FormEvent } from 'react'
import Link from '@/components/route-link'
import { useRouter } from 'next/navigation'
import { hostedHref, type HostedZone as Zone } from '@/lib/hosted-domains'
import { canonicalNS,useHostedDelegation } from '@/lib/hosted-delegation'
import { DnsEditor, type HostedAuthority } from './dns-editor'
import { HostedRemovalDialog } from './hosted-removal'
import { AlertCircle, Check, Globe2, Layers3, LoaderCircle, Radio, RefreshCw, ShieldCheck, Trash2 } from 'lucide-react'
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
  return <section className="ext-work workspace-stack">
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
          <div className="ext-items">{data.domains.map(z=><div className="ext-line" key={z.id}><strong>{z.name}</strong>{z.state==='ready'||z.state==='deleting'?<Link href={hostedHref(z.id)} className="button button-quiet">{z.state==='deleting'?t('核对删除','Check removal'):t('管理解析','Manage records')}</Link>:<span className="ext-hint">{t('导入待确认，请用原域名继续验证。','Import pending. Resume with the same name.')}</span>}</div>)}</div>}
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

export function HostedDomainDetails({zone,enabled,onRemoved,onRefresh}:{zone:Zone;enabled:boolean;onRemoved:(id:number)=>void;onRefresh:()=>void}) {
  const {t} = useUi()
  const [remove,setRemove]=useState(false)
  return <div className="workspace-stack hosted-details">
    <header className="domain-heading"><div><h2 className="y-domain break-anywhere text-2xl">{zone.name}</h2>
      <p className="ext-hint">{t('外部 DNS 托管 · 注册与续费由原注册商管理','Hosted DNS · Registration and renewal stay with your registrar')}</p></div>
      {(zone.state==='ready'||zone.state==='deleting')&&<button className="button button-quiet hosted-remove-button" type="button" onClick={()=>setRemove(true)}><Trash2 size={16}/>{zone.state==='deleting'?t('核对删除','Check removal'):t('删除外部域名','Remove hosted domain')}</button>}</header>
    {zone.state === 'ready' ? <ZoneRecords key={zone.id} zone={zone} t={t}/> : zone.state==='deleting'?
      <section className="panel ext-card" role="status"><h3>{t('删除结果待确认','Removal pending confirmation')}</h3><p className="ext-hint">{t('已记录删除请求，权威区结果尚待核对。归属仍保留，暂停解析编辑和重新接入。请不要恢复旧 NS。','Removal intent is recorded. Ownership remains reserved and record edits and re-connection are paused until the result is confirmed. Do not restore the old nameservers.')}</p></section> :
      <section className="panel ext-card" role="status"><h3>{t('导入尚未确认','Import not yet confirmed')}</h3>
        <p>{t('尚未开放记录编辑，请勿切换 NS。','Record editing is not available yet. Do not change nameservers.')}</p>
        {enabled ? <Link className="button button-quiet" href={'/external-domains?resume='+zone.id}>{t('继续验证与导入','Resume verification and import')}</Link> :
          <p className="ext-hint">{t('新域名接入已关闭；请联系管理员继续。','New connections are closed. Contact your administrator to continue.')}</p>}
      </section>}
    {remove&&<HostedRemovalDialog zone={zone} cancel={()=>setRemove(false)} onRemoved={()=>onRemoved(zone.id)} onRefresh={onRefresh}/>}
  </div>
}

function ZoneRecords({zone,t}:{zone:Zone;t:Translate}){
  return <DnsEditor domainId={zone.id} hosted renderAuthority={state => <HostedDelegation zone={zone} t={t} {...state}/>}/>
}

function HostedDelegation({zone,t,authority,loading,failed}:{zone:Zone;t:Translate;authority?:HostedAuthority;loading:boolean;failed:boolean}){
  const [showDelegation,setShowDelegation]=useState(false)
  const previousHealthy=useRef(false)
  useEffect(()=>setShowDelegation(new URLSearchParams(window.location.search).get('setup')==='1'),[zone.id])
  const ns = failed ? [] : authority?.nameservers ?? []
  const delegation = authority?.domain?.delegation_target ?? zone.delegation_target
  const {health,healthy,requesting,recheck}=useHostedDelegation(zone.id,ns)
  useEffect(()=>{
    if(healthy&&!previousHealthy.current){setShowDelegation(false);previousHealthy.current=true}
    else if(!healthy&&previousHealthy.current&&!loading&&!requesting&&health&&health.state!=='checking'&&health.state!=='healthy'){
      setShowDelegation(true);previousHealthy.current=false
    }
  },[healthy,loading,requesting,health])
  const matches = !health?.expected_nameservers || canonicalNS(health.expected_nameservers)===canonicalNS(ns)
  const state=healthy?'healthy':loading||requesting||health?.state==='checking'||!matches?'checking':!ns.length||!health||health.state==='healthy'?'unknown':health.state
  const stateLabel=state==='healthy'?t('委派正常','Delegation verified'):state==='checking'?t('正在核对','Checking'):state==='needs_attention'?t('尚需配置','Needs attention'):t('未能确认','Unconfirmed')
  const reasonText=({
    parent_missing:t('父区尚未发布本域名的 NS 委派。','The parent has not published a delegation for this domain.'),
    parent_mismatch:t('父区发布的 NS 与本站权威 NS 不完全一致。','The NS set published by the parent differs from the expected set.'),
    parent_ds:t('父区仍发布 DS 记录。本站无法确认该信任链，请先核对 DNSSEC 配置。','The parent still publishes DS records. Review DNSSEC before proceeding; this trust chain is not confirmed.'),
    parent_unconfirmed:t('暂未取得父区的明确委派响应，不能确认已经生效。','The parent delegation could not be confirmed from an authoritative response.'),
    parent_unreachable:t('部分父区权威服务器暂时无法核对。','Some parent nameservers could not be checked.'),
    child_unreachable:t('部分本站权威服务器暂未返回确认的 SOA/NS。','Some target nameservers did not return confirmed SOA/NS answers.'),
    child_mismatch:t('本站权威服务器公布的 NS 尚不一致。','The target authoritative NS sets are not yet consistent.'),
    child_serial_mismatch:t('本站权威服务器的 SOA 序号尚不一致，等待同步后可手动复查。','The target SOA serials differ. Recheck manually after synchronization.'),
    local_zone_unconfirmed:t('尚未核对本站权威区域的配置。','The hosted authoritative zone could not be confirmed.'),
    network:t('暂时无法取得委派检查结果。','The check result is temporarily unavailable.'),
    busy:t('检查服务暂时繁忙，稍后手动复查。','The check service is busy; recheck manually in a moment.'),
  } as Record<string,string>)[health?.reason||'']
  const checked=health?.checked_at&&!Number.isNaN(Date.parse(health.checked_at))?new Date(health.checked_at):undefined
  const nextCheck=health?.next_check_at&&!Number.isNaN(Date.parse(health.next_check_at))?new Date(health.next_check_at):undefined
  return <details className="panel hosted-delegation" data-healthy={healthy||undefined} open={showDelegation} onToggle={e=>setShowDelegation(e.currentTarget.open)}>
    <summary>
      <span className="hosted-delegation-title">{t('委派与权威服务器','Delegation and nameservers')}</span>
      <span className={'delegation-pill '+state} role="status">{state==='healthy'?<Check size={15} aria-hidden/>:state==='checking'?<Busy/>:<AlertCircle size={15} aria-hidden/>}{stateLabel}</span>
    </summary>
    {healthy ? <p className="ext-hint delegation-verified-note">{t('父区的 NS 委派和本站权威服务器的响应已核对一致。此检查不代表每条业务记录均正确。','The parent delegation and authoritative nameserver responses match. This does not validate every DNS record.')}</p> :
    <div className="delegation-action">
      {reasonText&&matches&&state!=='checking'&&<p className="ext-message" role="status">{reasonText}</p>}
      {loading&&!ns.length ? <p className="ext-hint">{t('正在核对此区域的权威 NS…','Checking authoritative nameservers for this zone…')}</p> :
      ns.length ? <p>{delegation==='parent_dns'
          ? t('核对解析和 DNSSEC 后，在管理父域的 DNS 服务商，为以下子域名添加 NS 记录。不要更改整个主域名在注册商的 NS。','After checking records and DNSSEC, delegate this subdomain with NS records in its parent DNS zone. Do not change the registered domain’s nameservers.')
          : delegation==='registrar'
          ? t('核对解析和 DNSSEC 后，可在注册商将本域名的 NS 改为下列服务器。','After checking records and DNSSEC, set these authoritative nameservers at your registrar.')
          : t('核对解析和 DNSSEC 后再手动委派：子域名在父区添加 NS，注册域名在注册商设置 NS。','Check DNS and DNSSEC before manual delegation. Delegate a subdomain in its parent DNS zone; for a registered domain use the registrar.')}</p> :
      <p className="ext-hint">{t('尚未确认本区的权威 NS。请勿更改现有委派。','Authoritative nameservers are not confirmed. Do not change the existing delegation.')}</p>}
      {health?.observed_nameservers?.length&&matches&&health.reason==='parent_mismatch'&&<p className="ext-hint">{t('父区当前发布：','Currently published by parent: ')}<code>{health.observed_nameservers.join(', ')}</code></p>}
    </div>}
    {!!ns.length&&<>
      {delegation==='parent_dns'&&<p className="ext-hint">{t('委派名称：','Delegation owner: ')}<strong>{zone.name}.</strong></p>}
      <div className="ext-ns">{ns.map(n=><code key={n}>{n}</code>)}</div>
    </>}
    <p className="delegation-last"><span>{t('核对结果保留一个月，期间打开页面不再重复核对；不会修改 DNS 记录。','The result is kept for one month; reopening this page does not recheck. DNS records are never changed.')}</span>
      {checked&&matches&&<time dateTime={checked.toISOString()}>{t('最近核对：','Last checked: ')}{checked.toLocaleString()}</time>}
      {checked&&nextCheck&&matches&&<time dateTime={nextCheck.toISOString()}>{t('下次核对：','Next check: ')}{nextCheck.toLocaleString()}</time>}
      <button className="button button-quiet delegation-recheck" type="button" disabled={requesting||loading} onClick={recheck}>{requesting?t('正在核对…','Checking…'):t('立即复查','Recheck now')}</button></p>
  </details>
}
