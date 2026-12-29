'use client'

import { useEffect, useId, useRef, useState } from 'react'
import { Globe2, TriangleAlert, HardDrive, ShieldCheck, LockKeyhole, Play, LoaderCircle, Check, Eye, X } from 'lucide-react'
import { ChoiceSelect } from '@/components/choice-select'
import { ResourcePending } from '@/components/resource-pending'
import { useUi } from '@/components/providers'
import axios from '../utils/axios'
import { permissionsFor } from './wasmPermissions'

function secretKeys(p,scope) {
  const reviewed=p[scope+'_secrets']
  if (Array.isArray(reviewed)) return reviewed.filter(k=>typeof k==='string')
  return Object.entries(p[scope+'_schema']?.properties || {}).filter(([,f])=>f?.writeOnly===true).map(([k])=>k)
}

export function HostPermissions({p,personal=false,scope}) {
  const {t}=useUi(), permissions=permissionsFor(p.manifest)
  if (!permissions) return <p role="alert">{t('此版本无法识别模块的权限声明，暂不能授权或运行。','This version cannot understand the permissions. Approval and execution are unavailable.')}</p>
  if (permissions.backend) return <section className="review-details"><strong>{t('业务适配器 · 固定上游接口','Backend adapter · exact upstream endpoints')}</strong>
    <p>{permissions.freeDNS?t('FreeDNS 使用下方固定接口：GET 核对委派与解析记录，POST 提交创建域名和设置 NS。创建时会发送已确认的根记录。宿主携带此注册商的专属 API 密钥，不支持从上游释放域名。','FreeDNS uses this single endpoint: GET checks delegation and records; POST creates domains and sets nameservers. Creation includes the confirmed apex records. The host supplies this registrar’s scoped API key. Upstream release is not supported.'):permissions.backend==='backend.oauth'?t('浏览器访问授权地址；仅令牌地址接收授权码、PKCE 和客户端密钥，用户信息地址只接收访问令牌。站点验证账号和邮箱。','The browser visits authorize. Only token receives the code, PKCE verifier and client secret; userinfo receives the access token. The site verifies local ownership.'):permissions.backend==='backend.registrar'?t('确认注册、修改 NS 或释放域名时，宿主使用此服务商专属 API 密钥调用以下地址。注册字段仅在创建时发送。','The host uses this provider’s API key for the listed endpoints. Registration fields are sent only on confirmed creation.'):t('宿主使用此商户专属凭据创建并核对付款。插件不能直接更改订单或余额。','The host uses this merchant’s scoped credentials to create and verify payments. The plugin cannot update balances or orders.')}</p>
    {permissions.backend==='backend.payment' && p.manifest.backend?.callback_verification==='guest' && <p className="host-write-warning" role="note">{t('可读取此次回调正文及指定签名并自行验签；不能读取商户密钥或决定发货。','May verify the callback body and designated signature; cannot read merchant keys or authorize fulfillment.')}</p>}
    <ul className="host-write-rules">{permissions.operations.map(o=><li key={o.key}><b>{o.key} · {o.method}</b> <code dir="ltr">{o.url}</code></li>)}</ul></section>
  if (!permissions.host) return <p className="wasm-no-host"><ShieldCheck size={16}/>{t('无宿主权限请求','No host permissions requested')}</p>
  const groups=(personal?['user']:scope?[scope]:['admin','user']).map(s=>[s,secretKeys(p,s)]).filter(([,keys])=>keys.length)
  return <ul className="host-permission-list">
    {permissions.secrets && <li className="host-write-warning"><TriangleAlert aria-hidden="true" size={18}/><div>
      <strong>{t('读取本插件的密钥明文','Read this plugin’s secrets in plaintext')}</strong>
      <p>{t('授权后，插件可读取当前空间内为它配置的密钥，也可能处理并外发这些值。仅授权给可信插件。','The plugin can read its own secrets in this scope and may transform or transmit them. Only approve trusted plugins.')}</p>
    </div></li>}
    {permissions.authorization && <li><LockKeyhole aria-hidden="true" size={18}/><div>
      <strong>{t('发送 Authorization 请求头','Send the Authorization header')}</strong>
      <p>{t('仅限下列 HTTPS 目标。目标服务可收到凭据。','Only the HTTPS destinations below are allowed. They may receive credentials.')}{!permissions.secrets && groups.length>0 && t(' 宿主可代填密钥，插件没有读取明文的权限。',' The host can insert a secret without granting the plugin plaintext access.')}</p>
    </div></li>}
    {groups.map(([s,keys])=><li key={s}><LockKeyhole aria-hidden="true" size={18}/><div>
      <strong>{s==='admin'?t('站点密钥字段','Site secret fields'):t('个人密钥字段','Personal secret fields')}</strong>
      <ul className="host-list">{keys.map(k=><li key={k}><code dir="ltr">{k}</code></li>)}</ul>
    </div></li>)}
    {!!permissions.network.length && <li><Globe2 aria-hidden="true" size={18}/><div><strong>{t('指定 HTTPS 主机','Selected HTTPS hosts')}</strong><p>{t('允许模块向所列主机发起 HTTPS 读取请求。模块读取的数据可能随请求发送给这些主机。','The module may issue HTTPS read requests to these hosts. Data visible to the module may be sent to them.')}</p><ul className="host-list">{permissions.network.map(h=><li key={h}><code>{h}</code></li>)}</ul></div></li>}
    {!!permissions.writes.length && <li className="host-write-warning"><TriangleAlert aria-hidden="true" size={18}/><div><strong>{t('向外部服务发送写请求','Send write requests to external services')}</strong><p>{t('点击运行后，模块可向下列确切地址发送不超过 2 KiB 的 JSON，或发出删除请求。实际内容取决于插件代码。外部数据可能被新增、修改或删除，无法由本站撤回。','On Run, the module can send up to 2 KiB of JSON or request deletion at the exact endpoints below. Its code chooses the data. External changes cannot be undone here.')}</p><ul className="host-write-rules">{permissions.writes.map(rule=><li key={rule.url}><span>{rule.methods.map(m=><b key={m}>{m}</b>)}</span><code dir="ltr">{rule.url}</code></li>)}</ul></div></li>}
    {permissions.storage && <li><HardDrive aria-hidden="true" size={18}/><div><strong>{t('独立持久化存储','Isolated persistent storage')}</strong><p>{personal?t('只有本账号的插件空间；任务可读写，DNS 预览及试运行不写入。','Your account’s plugin space only; tasks may read and write. DNS previews and test runs cannot write.'):t('按插件及站点 / 用户空间隔离。任务可读写，DNS 预览及试运行不写入。','Isolated by plugin and site / personal scope. Tasks may read and write. DNS previews and test runs cannot write.')}</p></div></li>}
    {permissions.domain && <li><Eye aria-hidden="true" size={18}/><div><strong>{t('读取选定域名','Read selected domain')}</strong><p>{t('仅运行时选定且属于当前账号的有效域名；仅名称、类型及有效状态。不读取 DNS 记录或授权修改。','Only the active domain selected for this run and owned by your account, only its name, kind and active status. No record access or DNS writes.')}</p></div></li>}
  </ul>
}

function HostPanel({title,close,busy,children,footer,onSubmit}) {
  const {t}=useUi(), ref=useRef(null), id=useId()
  useEffect(()=>{const el=ref.current;el.showModal();return()=>el.close()},[])
  return <dialog ref={ref} className="plugin-modal wasm-modal host-modal" aria-labelledby={id}
    onCancel={e=>{e.preventDefault();if(!busy)close()}}>
    <form onSubmit={onSubmit}>
      <header><h2 id={id}>{title}</h2><button className="icon-button" type="button" aria-label={t('关闭','Close')} disabled={busy} onClick={close}><X size={19}/></button></header>
      {children}
      <footer><button type="button" className="button button-quiet" disabled={busy} onClick={close}>{t('关闭','Close')}</button>{footer}</footer>
    </form>
  </dialog>
}

export function HostApproval({p,personal,scope,path,busy,close,change}) {
  const {t}=useUi(), [accepted,setAccepted]=useState(false), [error,setError]=useState('')
  const permissions=permissionsFor(p.manifest)
  const granted=personal?p.host_consented===true:scope==='admin'?p.host_admin_granted===true:p.host_user_granted===true
  const allowed=granted || !personal || (p.user_enabled===true && p.host_user_granted===true)
  const valid=!!permissions?.requested && /^[a-f0-9]{64}$/.test(p.digest) && allowed
  const scopeName=personal?t('我的个人空间','My personal space'):scope==='admin'?t('站点空间','Site scope'):t('所有已单独同意的个人空间','Individually consenting personal spaces')
  const endpoint=path+'/'+encodeURIComponent(p.manifest.id)+(personal?'/host-consent':'/host-grants')
  async function submit(e){
    e.preventDefault()
    if (!valid || busy || !accepted) return
    setError('')
    await change(()=>axios.put(endpoint,personal?{digest:p.digest,consented:!granted}:{digest:p.digest,scope,approved:!granted}),setError)
  }
  return <HostPanel title={(granted?t('撤销宿主授权','Revoke host approval'):t('批准宿主权限','Approve host permissions'))+' · '+p.manifest.name}
    close={close} busy={busy} onSubmit={submit} footer={<button type="submit" className={'button '+(granted?'button-quiet':'button-primary')} disabled={!valid || busy || !accepted}>
      {busy?<LoaderCircle className="animate-spin" size={16}/>:granted?<LockKeyhole size={16}/>:<Check size={16}/>}
      {granted?t('确认撤销','Confirm revocation'):personal?t('同意所列权限','Consent to listed permissions'):t('批准所列全部权限','Approve all listed permissions')}</button>}>
    <div className="host-scope"><strong>{scopeName}</strong><small>WASM · v{p.manifest.version}</small><span>SHA-256</span><code>{p.digest}</code></div>
    <HostPermissions p={p} personal={personal} scope={scope}/>
    <p>{granted ? t('撤销会阻止将来使用这些宿主权限；不会恢复已有域名委派。已有独立存储保留。','Revocation blocks future use of these host permissions; existing delegations are not reverted. Isolated storage remains.')
      :t('授权仅针对当前插件文件摘要和所列范围。安装、配置或启用本身不会获得权限。','Approval applies only to this package digest and the listed scope. Installation, settings and enablement alone grant nothing.')}</p>
    {!personal && scope==='user' && <p className="plugin-warning">{granted?t('撤销后，所有用户必须重新明确同意，才能再次使用。','After revocation, every user must explicitly consent again before using it.'):t('仍需每个用户在个人空间内明确同意，不会自动替他们授权。','Each user must still consent in their own space. This does not consent on their behalf.')}</p>}
    {!valid && <p role="alert">{t('当前声明或授权状态不可用，请刷新核对。','Permission or approval status is unavailable. Refresh to check.')}</p>}
    <label className="host-check"><input type="checkbox" checked={accepted} disabled={busy || !valid} onChange={e=>setAccepted(e.target.checked)}/><span>{granted?t('我确认撤销上述范围的授权。','I confirm revocation of this approval.'):t('我已核对文件摘要，并理解上述权限与数据范围。','I checked the package digest and understand these permissions and data scope.')}</span></label>
    {error && <p role="alert">{error}</p>}
  </HostPanel>
}

const zoneOption=(d,kind,name)=>({id:d.id,kind,label:name,value:kind+':'+d.id})
export function HostTask({p,personal,path,close,wasmFailure}) {
  const {t,session}=useUi(), permissions=permissionsFor(p.manifest)
  const [choices,setChoices]=useState(null), [selection,setSelection]=useState('none'), [zoneFailure,setZoneFailure]=useState(false)
  const [busy,setBusy]=useState(false), [error,setError]=useState(''), [result,setResult]=useState(null), [uncertain,setUncertain]=useState(false)
  const guard=useRef(false), request=useRef(null)
  const selected=choices?.find(z=>z.value===selection)
  const digestOK=/^[a-f0-9]{64}$/.test(p.digest)
  const valid=!!permissions?.task && digestOK
  useEffect(()=>{
    const ctrl=new AbortController()
    if (!permissions?.domain) {setChoices([]);return}
    setChoices(null);setSelection('none');setZoneFailure(false);setResult(null);setError('')
    Promise.allSettled([axios.get('/api/domains',{signal:ctrl.signal}),axios.get('/api/external-domains',{signal:ctrl.signal})]).then(([registered,external])=>{
      if(ctrl.signal.aborted)return
      const reg=registered.status==='fulfilled' && Array.isArray(registered.value.data?.domains)
      const ext=external.status==='fulfilled' && Array.isArray(external.value.data?.domains)
      const valid=(d,name,state)=>state && Number.isSafeInteger(d?.id) && d.id>0 && typeof name==='string' && name.length>0 && name.length<=253
      setChoices([
        ...(reg?registered.value.data.domains:[]).filter(d=>valid(d,d.full_domain,d.status==='active')).map(d=>zoneOption(d,'registered',d.full_domain)),
        ...(ext?external.value.data.domains:[]).filter(d=>valid(d,d.name,d.state==='ready')).map(d=>zoneOption(d,'external',d.name)),
      ])
      setZoneFailure(!reg || !ext)
    })
    return ()=>ctrl.abort()
  },[p.manifest.id,p.digest,session?.user?.id])
  useEffect(()=>()=>request.current?.abort(),[])
  async function run(e) {
    e.preventDefault()
    if (!valid || busy || guard.current || uncertain || (selection!=='none' && !selected)) return
    guard.current=true;setBusy(true);setError('');setResult(null)
    const ctrl=new AbortController();request.current=ctrl
    try {
      const {data}=await axios.post(path+'/'+encodeURIComponent(p.manifest.id)+'/run',{
        digest:p.digest,...(permissions.writes.length?{confirm_external_write:true}:{}),...(selected?{domain_kind:selected.kind,domain_id:selected.id}:{})},{signal:ctrl.signal,timeout:60000})
      if (ctrl.signal.aborted) return
      if(typeof data?.message!=='string' || Array.from(data.message).length>512)throw Error('invalid result')
      setResult(data.message)
    }catch(e){
      if(ctrl.signal.aborted)return
      const status=e.response?.status
       if(!status || e.response?.data?.code==='external_write_unconfirmed' || (status>=500 && status!==503)){
        setUncertain(true);setError(t('运行结果未确认。若任务使用存储或网络，可能已经产生影响；请关闭并核对后再运行。','Execution result is unknown. A task with storage or network permissions may have had effects. Close and check before running again.'))
      } else {
        if(status===403 || status===409){setUncertain(true);setError(t('权限或插件文件已变化，请关闭并刷新插件列表。','Permissions or the plugin package changed. Close and refresh the plugin list.'))}
        else setError(wasmFailure(e,t))
      }
    }finally{guard.current=false;if(!ctrl.signal.aborted)setBusy(false)}
  }
  const options=[{value:'none',label:t('不提供域名上下文','No domain context')},...(choices||[]).map(z=>({...z,label:z.label+(z.kind==='external'?t(' · 外部域名',' · External'):t(' · 注册域名',' · Registered'))}))]
  const change=id=>{setSelection(id);setResult(null);setError('')}
  return <HostPanel title={t('运行任务','Run task')+' · '+p.manifest.name} close={close} busy={busy} onSubmit={run}
    footer={<button type="submit" className="button button-primary" disabled={!valid || busy || uncertain || (permissions?.domain && choices===null) || (selection!=='none' && !selected)}>{busy?<LoaderCircle className="animate-spin" size={16}/>:<Play size={16}/>} {permissions?.writes.length?t('确认运行外部写入任务','Run with external writes'):t('运行任务','Run task')}</button>}>
    <p>{t('仅点击运行按钮才执行任务。任务使用已保存的配置和获准权限，不会向页面注入代码。','A task executes only when you click Run. It uses saved configuration and approved permissions and cannot inject code into the page.')}</p>
    <HostPermissions p={p} personal={personal} scope={personal?'user':'admin'}/>
    {permissions?.domain && <div className="y-field">
      <label htmlFor="host-domain-choice">{t('域名上下文（可选）','Domain context (optional)')}</label>
      {choices===null?<ResourcePending kind="context" label={t('正在读取可用域名','Loading eligible domains')}/>:<ChoiceSelect id="host-domain-choice" value={selection} options={options} onValueChange={change} disabled={busy||uncertain}/>}
      <small>{t('不选择时模块无法读取域名。只有你拥有的有效域名可作为此次输入，即使是管理员。','Without a selection, the module cannot read a domain. Only active domains you own can be passed, even for an administrator.')}</small>
      {zoneFailure&&<p role="status">{t('部分域名列表未能读取；未确认的域名不会显示。','Some domain lists were unavailable; unverified domains are omitted.')}</p>}
    </div>}
    {result!==null&&<div className="host-result" role="status"><strong><Check size={16}/>{t('执行结果','Execution result')}</strong><pre>{result||t('无输出','No output')}</pre></div>}
    {error&&<p role="alert">{error}</p>}
  </HostPanel>
}
