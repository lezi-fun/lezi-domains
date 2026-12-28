'use client'

import { useEffect, useState, type FormEvent } from 'react'
import Link from '@/components/route-link'
import { ChoiceSelect } from './choice-select'
import { ArrowLeft, Check, ChevronRight, Globe2, LoaderCircle, Plus, Radio, ShieldCheck } from 'lucide-react'
import { api, errorText } from '@/lib/api'
import { useUi } from './providers'
import './external-domains.css'

type Zone = { id: number; name: string; state: string }
type Claim = { id: number; name: string; txt_name: string; txt_value: string; expires_at: string }
type Set = {name: string; type: string; ttl: number; values: string[]; revision: string}
type List = { enabled: boolean; domains: Zone[]; claims: Claim[]; nameservers: string[] }
type Preview = { name: string; records: Set[]; warnings: string[]; ds: string; revision: string; expires_at: string }
const request = <T,>(path: string, method = 'GET', body?: unknown, signal?: AbortSignal) =>
  api<T>('/external-domains' + path, { authenticated: true, method, body, signal })
const fallback = (e: unknown) => errorText(e, '请求未完成 / Request could not be confirmed.')
const scanWarnings:Record<string,[string,string]> = {
  partial_query: ['部分查询未完成，请手动核对缺失的记录。','Some DNS queries failed; missing records must be checked manually.'],
  omitted_format: ['已略过暂不支持的记录格式。','An unsupported answer was omitted.'],
  omitted_limit: ['已略过无效或超过限制的记录集。','An invalid or oversized RRset was omitted.'],
  wildcard: ['检测到通配符或其状态不确定，已略过可能由它生成的同类型子域名记录。','Wildcard answers or uncertain wildcard checks: matching non-apex record types were omitted.'],
  conflict: ['扫描时发现同名数据冲突，未自动导入。','Conflicting answers were omitted.'],
  resume: ['正在恢复上次导入，请重新确认上次选择的全部记录。','Resuming the original confirmed import: all previously selected sets must be confirmed again.'],
 }
const Busy = () => <LoaderCircle size={16} className="animate-spin" aria-hidden />
export default function ExternalDomains() {
  const { t, session } = useUi()
  return <div key={session?.user?.id ?? 'guest'}><ZoneWorkspace t={t}/></div>
}
type Translate=(cn:string,en:string)=>string
function ZoneWorkspace({t}:{t:Translate}) {
  const [data, setData] = useState<List>(), [name,setName] = useState(''), [claim,setClaim]=useState<Claim>(),
    [zone,setZone]=useState<Zone>(), [busy,setBusy]=useState(false), [error,setError]=useState(''), [refetch,setRefetch]=useState(0)
  useEffect(()=>{ const abort=new AbortController()
    request<List>('','GET',undefined,abort.signal).then(x=>{if (!abort.signal.aborted) {setData(x);setError('')}})
      .catch(e=>{if (!abort.signal.aborted) setError(fallback(e))})
    return ()=>abort.abort()
  },[refetch])
  async function start(e:FormEvent){e.preventDefault();if(busy)return;setBusy(true);setError('')
    try { const c=await request<Claim>('/claims','POST',{name});setClaim(c);setZone(undefined);setRefetch(x=>x+1)}
    catch(e){setError(fallback(e))}finally{setBusy(false)}
  }
  function open(z:Zone){setZone(z);setClaim(undefined);setError('')}
  return <section className="ext-work stack">
    <div className="page-title"><div><Link href="/dashboard" className="text-button"><ArrowLeft size={15}/> {t('工作台','Dashboard')}</Link>
      <h1>{t('外部域名托管','External DNS hosting')}</h1><p className="muted">{t('免费管理你已拥有的域名。域名注册及续费仍由原注册商负责。','Manage DNS for a domain you already own. Your registrar still handles registration and renewal.')}</p></div><Globe2 className="accent" size={30}/></div>
    {error && <div className="feedback error" role="alert">{error} <button className="text-button" onClick={()=>setRefetch(x=>x+1)}>{t('刷新','Refresh')}</button></div>}
    {!data && !error && <p role="status"><Busy/> {t('读取托管区域…','Loading zones…')}</p>}
    {data && !claim && !zone && <>
      {data.enabled ? <form className="panel stack" onSubmit={start}><h2>{t('接入一个域名','Connect a domain')}</h2>
        <label className="ext-label">{t('可注册根域名（国际域名使用 Punycode）','Registrable apex domain (use Punycode for IDNs)')}
          <input value={name} onChange={e=>setName(e.target.value)} placeholder="example.net" spellCheck={false} autoComplete="off" required maxLength={220}/></label>
        <p className="muted">{t('先通过公开 TXT 记录验证所有权，再扫描和预览。此步骤不更改 DNS。','First publish a TXT proof, then scan and review. This step does not change DNS.')}</p>
        <button className="button button-primary" disabled={busy || !name.trim()}>{busy?<Busy/>:<ShieldCheck size={16}/>} {t('获取验证记录','Get verification record')}</button>
      </form> : <p className="feedback">{t('新域名接入已关闭。已有区域仍可管理。','New connections are disabled. Existing zones remain manageable.')}</p>}
      {data.enabled && data.claims.length>0 && <section className="panel stack"><h2>{t('待验证或待确认','Pending connections')}</h2>{data.claims.map(c=><button className="ext-row" key={c.id} onClick={()=>{setClaim(c);setError('')}}><span>{c.name}</span><ChevronRight size={16}/></button>)}</section>}
      <section className="panel stack"><h2>{t('我的托管区域','My hosted zones')}</h2>{!data.domains.length && <p className="muted">{t('暂无外部域名。','No external zones yet.')}</p>}
        {data.domains.map(z=><div className="ext-line" key={z.id}><strong>{z.name}</strong>{z.state==='ready'?<button className="button button-quiet" onClick={()=>open(z)}>{t('管理解析','Manage records')}</button>:<span className="muted">{t('导入待确认；请用原域名继续验证','Import pending; resume with the same name')}</span>}</div>)}</section></>}
    {data && claim && <ClaimWizard key={claim.id} claim={claim} t={t} enabled={data.enabled} back={()=>setClaim(undefined)} done={z=>{open(z);setRefetch(i=>i+1)}}/>}
    {data && zone && <ZoneRecords key={zone.id} zone={zone} t={t} back={()=>setZone(undefined)}/>}
  </section>
}

function ClaimWizard({claim,t,enabled,back,done}:{claim:Claim;t:Translate;enabled:boolean;back:()=>void;done:(z:Zone)=>void}){
  const [view,setView]=useState<Preview>(), [selected,choose]=useState<string[]>([]),[confirm,setConfirm]=useState(false),[busy,setBusy]=useState(false),[error,setError]=useState('')
  async function scan(){if(busy)return;setBusy(true);setError('');setView(undefined);setConfirm(false)
    try{const p=await request<Preview>('/claims/'+claim.id+'/preview','POST');setView(p);choose(p.records.map(r=>r.revision))}
    catch(e){setError(fallback(e))}finally{setBusy(false)}
  }
  async function commit(){if(!view||!confirm||busy)return;setBusy(true);setError('')
    try{const x=await request<{domain:Zone}>('/claims/'+claim.id+'/confirm','POST',{confirm_name:claim.name,revision:view.revision,selected});done(x.domain)}
    catch(e){setError(fallback(e));setConfirm(false)}finally{setBusy(false)}
  }
  return <div className="panel stack"><button type="button" className="text-button" onClick={back} disabled={busy}><ArrowLeft size={15}/> {t('区域列表','Zones')}</button>
    <span className="status muted">{view?t('2 / 3 · 预览导入','2 / 3 · Review import'):t('1 / 3 · 验证所有权','1 / 3 · Prove ownership')}</span><h2>{claim.name}</h2>
    {!view && <><p>{t('在当前 DNS 服务商添加以下 TXT。验证前不会创建区域。','Publish this TXT record at your current DNS provider; no zone is created until proof succeeds.')}</p>
      <dl className="ext-proof"><dt>{t('完整记录名','Full record name')}</dt><dd><code>{claim.txt_name}</code></dd><dt>TXT</dt><dd><code>{claim.txt_value}</code></dd></dl>
      <p className="muted">{t('有效期至','Valid until')} {new Date(claim.expires_at).toLocaleString()}. {t('验证与扫描会向 Cloudflare 公共 DNS 查询，不读取注册商账户。','Verification and discovery query Cloudflare public DNS; no registrar account is accessed.')}</p>
      <button className="button button-primary" disabled={busy||!enabled} onClick={scan}>{busy?<Busy/>:<Radio size={16}/>} {t('验证并扫描 DNS','Verify and discover records')}</button></>}
    {view && <><p>{t('公开 DNS 不能列出整区。仅扫描根域及常见主机名；自定义子域、通配符、DKIM 等可能缺失，TTL 是递归缓存观察值。','Public DNS cannot enumerate a zone. We check the apex and common names only; custom labels, wildcards and DKIM may be missing. TTLs reflect the recursive cache.')}</p>
      {view.warnings.map(w=><p className="feedback" key={w}>{scanWarnings[w] ? t(...scanWarnings[w]) : w}</p>)}
      {!view.records.length && <p className="feedback">{t('没有发现可导入记录。可创建空区后手动添加，请勿过早切换 NS。','No importable records found. You can add records manually before changing NS.')}</p>}
      <div className="ext-list">{view.records.map(r=><label className="ext-choice" key={r.revision}><input type="checkbox" disabled={busy} checked={selected.includes(r.revision)} onChange={e=>{choose(e.target.checked?[...selected,r.revision]:selected.filter(x=>x!==r.revision));setConfirm(false)}}/><span><strong>{r.name} · {r.type}</strong><code>{r.values.join('\n')}</code><small>TTL {r.ttl}</small></span></label>)}</div>
      <p className="feedback">{view.ds==='present'?t('检测到 DS。先和注册商协调 DNSSEC 信任链，否则切换后可能无法解析。','A DS record exists. Coordinate DNSSEC with the registrar before changing NS.'):view.ds==='unknown'?t('未能确认 DS 状态。请在注册商核实 DNSSEC。','DS status is unknown. Check DNSSEC at your registrar.'):t('未观察到 DS；切换前仍应核对注册商设置。','No DS observed. Recheck the registrar before cutover.')}</p>
      <label className="ext-choice"><input type="checkbox" checked={confirm} disabled={busy} onChange={e=>setConfirm(e.target.checked)}/><span>{t('我已核对所选记录。只创建本站权威区并导入，不自动修改注册商 NS。','I reviewed these records. Create this hosted zone and import them, without changing registrar nameservers.')}</span></label>
      <div className="ext-actions"><button className="button button-primary" onClick={commit} disabled={!enabled||!confirm||busy}>{busy?<Busy/>:<Check size={16}/>} {t('确认导入','Confirm import')} ({selected.length})</button><button className="button" onClick={scan} disabled={busy}>{t('重新扫描','Rescan')}</button></div></>}
    {error&&<p className="feedback error" role="alert">{error}</p>}
  </div>
}

const emptyForm={name:'@',type:'A',ttl:3600,text:'',revision:''}
function ZoneRecords({zone,t,back}:{zone:Zone;t:Translate;back:()=>void}){
  const [records,sets]=useState<Set[]>([]),[form,setForm]=useState(emptyForm),[ask,setAsk]=useState<Set>(),[busy,setBusy]=useState(false),[error,err]=useState(''),[notice,setNotice]=useState(''),[refresh,load]=useState(0),[loading,setLoading]=useState(true)
  const [ns,setNS]=useState<string[]>([]), [protectedSets,setProtected]=useState(0)
  const path='/'+zone.id+'/records'
  useEffect(()=>{const ctrl=new AbortController();setLoading(true);setNS([]);request<{records:Set[];nameservers:string[];protected_sets:number}>(path,'GET',undefined,ctrl.signal).then(x=>{if(!ctrl.signal.aborted){sets(x.records);setNS(x.nameservers??[]);setProtected(x.protected_sets??0);err('')}}).catch(e=>{if(!ctrl.signal.aborted){err(fallback(e));sets([])}}).finally(()=>{if(!ctrl.signal.aborted)setLoading(false)});return()=>ctrl.abort()},[refresh,path])
  async function save(e:FormEvent){e.preventDefault();if(busy)return;setBusy(true);err('');setNotice('')
    try{await request(path, form.revision?'PUT':'POST',{name:form.name,type:form.type,ttl:Number(form.ttl),values:form.text.split('\n').map(s=>s.trim()).filter(Boolean),revision:form.revision});setForm(emptyForm);load(n=>n+1);setNotice(t('已核对权威记录。','Authoritative record confirmed.'))}
    catch(e){err(fallback(e))}finally{setBusy(false)}
  }
  async function remove(){if(!ask||busy)return;setBusy(true);err('');setNotice('');try{await request(path,'DELETE',{name:ask.name,type:ask.type,revision:ask.revision});setAsk(undefined);setForm(emptyForm);load(n=>n+1);setNotice(t('已核对记录已删除。','Removal confirmed.'))}catch(e){err(fallback(e));setAsk(undefined)}finally{setBusy(false)}}
  return <div className="stack"><button className="text-button" disabled={busy} onClick={back}><ArrowLeft size={15}/> {t('区域列表','Zones')}</button>
    <section className="panel stack"><span className="status muted">{t('3 / 3 · 手动切换 NS','3 / 3 · Manual nameserver cutover')}</span><h2>{zone.name}</h2>
      {ns.length>0 ? <><p>{t('托管区已就绪，未更改原站委派。补齐遗漏记录并核对 DNSSEC 后，在注册商将 NS 改为：','The hosted zone is ready; delegation is unchanged. Complete missing records and verify DNSSEC, then set these nameservers at the registrar:')}</p>
      <div className="ext-actions">{ns.map(n=><code key={n}>{n}</code>)}</div></>:<p className="muted">{t('尚未确认本区的权威 NS。请勿切换注册商设置。','Authoritative nameservers for this zone are not confirmed. Do not change registrar settings.')}</p>}</section>
    <section className="panel stack"><div className="section-heading"><h2>{t('解析记录','DNS records')}</h2><button className="text-button" onClick={()=>load(n=>n+1)} disabled={busy}>{t('刷新','Refresh')}</button></div>
      {loading?<span role="status"><Busy/></span>:!records.length?<p className="muted">{t('尚无可编辑记录。','No editable records yet.')}</p>:records.map(r=><div className="ext-record" key={r.name+'_'+r.type}>
        <div><strong>{r.name} · {r.type}</strong><code>{r.values.join('\n')}</code><small>TTL {r.ttl}</small></div><div className="ext-actions"><button className="text-button" disabled={busy} onClick={()=>{setAsk(undefined);setForm({...r,text:r.values.join('\n')})}}>{t('编辑','Edit')}</button>
        <button className="text-button" disabled={busy} onClick={()=>setAsk(r)}>{t('删除','Delete')}</button></div></div>)}
      {protectedSets>0&&<p className="muted">{t('另有不可编辑的记录集，已保留：','Additional protected RRsets preserved: ')}{protectedSets}</p>}
      {ask&&<div className="feedback" role="alert"><p>{t('删除整个记录集？','Delete this entire RRset?')} <strong>{ask.name} {ask.type}</strong></p><div className="ext-actions"><button className="button" onClick={()=>setAsk(undefined)} disabled={busy}>{t('保留','Keep')}</button><button className="button" onClick={remove} disabled={busy}>{t('确认删除','Confirm removal')}</button></div></div>}
    </section>
    <form className="panel stack" onSubmit={save}><h2>{form.revision?t('更新记录集','Edit RRset'):t('添加记录集','Add RRset')}</h2>
      <div className="ext-grid"><label className="ext-label">{t('相对名称（@ 为根域）','Relative name (@ = apex)')}<input value={form.name} disabled={busy||!!form.revision} required onChange={e=>setForm({...form,name:e.target.value})}/></label>
      <label className="ext-label">{t('类型','Type')}<ChoiceSelect aria-label={t('记录类型','Record type')} value={form.type} disabled={busy||!!form.revision} onValueChange={type=>setForm({...form,type})} options={['A','AAAA','CNAME','MX','TXT','CAA','SRV'].map(value=>({value,label:value}))}/></label>
      <label className="ext-label">TTL<input type="number" min={1} max={2147483647} value={form.ttl} required onChange={e=>setForm({...form,ttl:Number(e.target.value)})}/></label></div>
      <label className="ext-label">{t('每行一个值；TXT 保留双引号','One value per line; quote TXT strings')}<textarea value={form.text} rows={3} required maxLength={64000} onChange={e=>setForm({...form,text:e.target.value})}/></label>
      <div className="ext-actions"><button className="button button-primary" disabled={busy||loading}>{busy?<Busy/>:<Plus size={15}/>} {t('保存记录集','Save RRset')}</button>{form.revision&&<button type="button" className="button" onClick={()=>setForm(emptyForm)}>{t('取消编辑','Cancel edit')}</button>}</div>
      {notice&&<div role="status">{notice}</div>}{error&&<div role="alert" className="feedback error">{error}</div>}</form></div>
}
