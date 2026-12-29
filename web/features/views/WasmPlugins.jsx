'use client'

import { useCallback, useEffect, useId, useRef, useState } from 'react'
import { Braces, FlaskConical, Globe2, LoaderCircle, LockKeyhole, Play, Settings2, ShieldCheck, Trash2, UserRound, X } from 'lucide-react'
import { ResourcePending } from '@/components/resource-pending'
import { useUi } from '@/components/providers'
import { PluginIcon } from '@/components/plugin-icon'
import { confirmDialog } from '../confirm'
import { useToast } from '../hooks'
import axios from '../utils/axios'
import PluginConnection from './PluginConnection'
import WasmPluginFields, {configFromForm, schemaFields} from './WasmPluginFields'
import {HostPermissions, HostApproval, HostTask} from './WasmHost'
import {permissionsFor, approvedFor, dnsPickerEligible} from './wasmPermissions'

import PluginIconEditor from './PluginIconEditor'
export function wasmFailure(err,t,write=false) {
  if(err.response?.data?.code==='wasm_abi') return t('该 WASM 不符合 Lezi 插件 ABI 或沙箱限制。请核对编译目标、导入和导出。','This module does not match the Lezi plugin ABI or sandbox limits. Check the target, imports and exports.')
  switch (err.response?.status) {
    case 400: case 415: case 422: return t('插件包、配置或参数未通过验证。','The package, settings or request did not pass validation.')
    case 401: return t('登录已失效，请重新登录。','Your session expired. Sign in again.')
    case 403: return t('没有权限，或管理员已暂停此功能。','Access denied or disabled by the administrator.')
    case 404: return t('插件或域名不存在，或此 API 尚未上线。','Plugin, domain or API not available.')
    case 409: return t('状态已改变或存在使用中的配置，请刷新后核对。','State changed or a configuration is still in use. Refresh and check.')
    case 413: return t('插件包或配置超过大小限制。','The package or configuration is too large.')
    case 429: case 503: return t('运行繁忙，请稍候再试。','The runtime is busy. Try again later.')
    default: return write ? t('未确认结果，请刷新核对后再操作。','Result unknown. Refresh and check before trying again.')
      : t('无法读取，请稍后重试。','Could not read the result. Try again.')
  }
}

export function useWasmPlugins(path, identity) {
  const scope=path+':'+String(identity??'anonymous')
  const [state,setState] = useState({data:null,failed:false,scope})
  const generation = useRef(0)
  const request = useRef(null)
  const load = useCallback(async () => {
    const current = ++generation.current
    request.current?.abort()
    const controller = new AbortController()
    request.current = controller
    try {
      const {data} = await axios.get(path,{signal:controller.signal})
      if (!data || !Array.isArray(data.plugins)) throw Error('invalid list')
      if (current !== generation.current) return null
      setState({data,failed:false,scope})
      return data
    } catch {
      if (current === generation.current && !controller.signal.aborted) setState({data:null,failed:true,scope})
      return null
    }
  },[path,scope])
  useEffect(() => {
    setState({data:null,failed:false,scope}); void load()
    return () => { ++generation.current; request.current?.abort() }
  },[load,identity])
  return {...(state.scope===scope?state:{data:null,failed:false}),load}
}

function Panel({title,close,busy,children,onSubmit,footer}) {
  const {t} = useUi()
  const ref = useRef(null)
  const id = useId()
  useEffect(() => {const el=ref.current;el.showModal();return () => el.close()},[])
  return <dialog ref={ref} className="plugin-modal wasm-modal" aria-labelledby={id}
    onCancel={e=>{e.preventDefault();if (!busy) close()}}>
    <form onSubmit={onSubmit}>
      <header><h2 id={id}>{title}</h2><button className="icon-button" type="button" aria-label={t('关闭','Close')} disabled={busy} onClick={close}><X size={18}/></button></header>
      {children}
      <footer><button className="button button-quiet" type="button" disabled={busy} onClick={close}>{t('关闭','Close')}</button>{footer}</footer>
    </form>
  </dialog>
}

function Settings({p,personal,path,busy,close,change}) {
  const {t} = useUi()
  const schema=personal?p.user_schema:p.admin_schema
  const request=permissionsFor(p.manifest)
  const [error,setError]=useState('')
  const id=encodeURIComponent(p.manifest.id)
  const allowSecrets=!!(request?.secrets || request?.authorization)
  const fields=schemaFields(schema,allowSecrets)
  const hasSecrets=fields?.some(({field})=>field.writeOnly)
  const valid=!!fields && (!hasSecrets || /^[a-f0-9]{64}$/.test(p.digest))
  async function submit(e) {
    e.preventDefault()
    if (busy || !valid) return
    const config=configFromForm(schema,new FormData(e.currentTarget),allowSecrets)
    if (!config) return setError(t('请核对必填字段、选项和数值范围。','Check the required fields, choices and limits.'))
    setError('')
    await change(() => axios.put(path+'/'+id+'/config',hasSecrets?{config,digest:p.digest}:{config}),setError)
  }
  return <Panel title={p.manifest.name} close={close} busy={busy} onSubmit={submit} footer={<button className="button button-primary" type="submit" disabled={!valid || busy}>
    {busy ? <LoaderCircle className="animate-spin" size={16}/> : <Settings2 size={16}/>} {p.configured?t('替换配置','Replace settings'):t('保存配置','Save settings')}
  </button>}>
    <p className="wasm-eyebrow">{personal?t('个人参数','Personal settings'):t('站点参数','Site settings')} · {p.manifest.id}</p>
    {p.configured && <p className="plugin-warning">{t('保存会替换整份配置。原值不会回显；请重新填写需要保留的参数。','Saving replaces all settings. Existing values are not displayed; re-enter any values to keep.')}</p>}
    {hasSecrets ? <>
      <p>{t('仅在标记为密钥的输入框中填写凭据。保存后不会回显，留空的可选密钥会被清除。','Only enter credentials in secret fields. Saved values are never prefilled. Leaving an optional secret blank clears it.')}</p>
      <HostPermissions p={p} personal={personal} scope={personal?'user':'admin'}/>
    </> : <>
      <p>{t('插件能读取这些参数，计算出的域名服务器可能公开。不要输入密码、密钥或其他敏感信息。','The module can read these settings and may return public nameservers. Never enter passwords, tokens or private data.')}</p>
      {(request?.network.length>0 || request?.writes.length>0) && <p className="plugin-warning">{t('这些参数可能由模块发送至已批准的 HTTPS 主机。','The module may send these settings to approved HTTPS hosts.')}</p>}
    </>}
    <WasmPluginFields schema={schema} busy={busy} allowSecrets={allowSecrets}/>
    {error && <p role="alert">{error}</p>}
  </Panel>
}

function TestRun({p,path,close}) {
  const {t} = useUi()
  const permission=permissionsFor(p.manifest)
  const [domain,setDomain]=useState('')
  const [output,setOutput]=useState(null)
  const [error,setError]=useState('')
  const [busy,setBusy]=useState(false)
  const guard=useRef(false)
  const request=useRef(null)
  useEffect(()=>()=>request.current?.abort(),[])
  async function run(e) {
    e.preventDefault()
    if (guard.current) return
    guard.current=true;setBusy(true);setOutput(null);setError('')
    const controller=new AbortController()
    request.current=controller
    try {
      const schema=p.manifest.domain_input
      const fields=schema?configFromForm(schema,new FormData(e.currentTarget)):undefined
      if(schema&&!fields){setError(t('请填写有效参数','Complete the required fields'));return}
      const {data}=await axios.post(path+'/'+encodeURIComponent(p.manifest.id)+'/test',{domain:domain.trim(),...(schema?{domain_input:fields}:{})},{signal:controller.signal})
      if (!Array.isArray(data?.nameservers) || data.nameservers.length<2 || data.nameservers.length>8 ||
          data.nameservers.some(n=>typeof n!=='string') || typeof data.domain!=='string') throw Error('unexpected response')
      if (!controller.signal.aborted) setOutput(data)
    } catch (e) {if(!controller.signal.aborted)setError(wasmFailure(e,t))}
    finally{guard.current=false;if (!controller.signal.aborted)setBusy(false)}
  }
  return <Panel title={t('试运行','Test run')+' · '+p.manifest.name} close={close} busy={busy} onSubmit={run}
    footer={<button className="button button-primary" disabled={busy || !domain.trim()}>{busy?<LoaderCircle size={16} className="animate-spin"/>:<FlaskConical size={16}/>} {t('计算 NS','Calculate NS')}</button>}>
    <p>{permission?.host?t('使用已保存的站点参数及获准的只读能力计算 NS；不会写入存储、修改域名或读取任意域名资料。','Calculate NS using saved site settings and approved read-only abilities. No storage writes, domain changes or arbitrary domain data access.'):t('使用已保存的站点参数在沙箱内计算结果，不连接 DNS 服务商，也不会更改域名。','Calculate in the sandbox using saved site settings. No provider is contacted and no domain is changed.')}</p>
    {permission?.network.length>0&&<p className="plugin-warning">{t('会允许访问此次模块已获批准的 HTTPS 主机。','This allows access to this module’s approved HTTPS hosts.')}</p>}
    <label>{t('测试域名','Test domain')}<input required maxLength={253} spellCheck={false} autoCapitalize="none" autoComplete="off" placeholder="demo.example.org" disabled={busy}
      value={domain} onChange={e=>{setDomain(e.target.value);setOutput(null);setError('')}}/></label>
    {p.manifest.domain_input&&<WasmPluginFields schema={p.manifest.domain_input} busy={busy} onEdit={()=>setOutput(null)}/>}
    {output && <div className="plugin-servers" role="status"><strong><Globe2 size={16}/>{output.domain}</strong>{output.nameservers.map(ns=><code key={ns}>{ns}</code>)}</div>}
    {error && <p role="alert">{error}</p>}
  </Panel>
}

export default function WasmPlugins(props) {
  const {session}=useUi()
  return <WasmWorkspace key={session?.user?.id??'loading'} {...props}/>
}
function WasmWorkspace({personal,path,model}) {
  const {t} = useUi()
  const toast=useToast()
  const [modal,setModal]=useState(null)
  const [busy,setBusy]=useState(false)
  const guard=useRef(false)
  const title=useId()
  const {data,failed,load}=model
  async function change(action,showError) {
    if (guard.current) return
    guard.current=true;setBusy(true)
    try {
      await action()
      setModal(null)
      const fresh=await load()
      if (fresh) toast.success(t('已保存','Saved'))
      else toast.error(t('服务已接受操作，但列表未能刷新。','The server accepted the change, but the list could not refresh.'))
    } catch(e) {(showError || toast.error)(wasmFailure(e,t,true))}
    finally{guard.current=false;setBusy(false)}
  }
  async function toggle(p,users) {
    const next=users?!p.user_enabled:!p.enabled
    const permission=permissionsFor(p.manifest)
    const text = users ? next ? permission?.requested?t('允许用户打开个人模块配置。宿主权限仍需管理员授权及用户同意。','Allow personal module settings? Host permissions still require administrator approval and user consent.'):t('允许用户保存个人参数并计算 NS。每次应用到域名仍需另行确认。','Allow personal configuration and NS calculation? Applying to a domain still requires confirmation.')
      : t('暂停个人使用不会撤销已经提交的 NS 委派。','Pausing personal use does not revert existing delegations.')
      : next ? permission?.requested?t('启用站点模块。启用开关不会授予宿主权限。','Enable the site module? This switch does not grant host permissions.'):t('启用此沙箱模块的站点配置。它只计算结果，没有网络或 DNS 写入权限。','Enable the site module? It computes results only, without network or DNS write permissions.')
      : t('暂停站点使用，个人开关和现有委派保持不变。','Pause site access? The personal switch and existing delegations stay unchanged.')
    if (await confirmDialog(text,{title:p.manifest.name})) await change(()=>axios.put(path+'/'+encodeURIComponent(p.manifest.id)+'/state',users?{user_enabled:next}:{enabled:next}))
  }
  async function remove(p) {
    if (await confirmDialog(personal?permissionsFor(p.manifest)?.requested?t('删除你的配置、撤销个人同意并永久清除这个模块的个人存储；不撤销已有委派。','Delete your settings, revoke your consent and permanently clear your personal module storage? Existing delegations remain.'):t('删除你的配置，不会撤销已有委派。','Delete your settings? Existing delegations remain.')
        :t('卸载此暂停的模块及站点参数。若仍有个人配置，系统会拒绝卸载。','Remove the paused module and site settings? The server will refuse while personal configurations exist.'),{title:p.manifest.name})) {
      await change(()=>axios.delete(path+'/'+encodeURIComponent(p.manifest.id)+(personal?'/config':'')))
    }
  }
  return <section aria-labelledby={title} className="wasm-section">
    <header className="wasm-section-title"><span className="wasm-emblem"><Braces size={20}/></span><div><h2 id={title}>{t('沙箱扩展','Sandbox extensions')}</h2>
      <p>{t('独立安装的 WebAssembly 模块，与内置驱动分开管理。','Independently installed WebAssembly modules, separate from built-in drivers.')}</p></div></header>
    {failed ? <div className="plugin-notice" role="alert">{t('暂时无法读取沙箱模块。内置插件不受影响。','Sandbox modules are unavailable. Built-in plugins are unaffected.')} <button className="text-button" onClick={()=>load()}>{t('重试','Retry')}</button></div>
      : !data ? <ResourcePending kind="modules" label={t('正在读取沙箱扩展','Loading sandbox extensions')}/>
      : !data.plugins.length ? <p className="wasm-empty">{personal?t('暂无开放的个人沙箱扩展。','No personal sandbox extensions available.'):t('还没有模块。用「上传插件」选择插件包或 WASM 文件，安装后默认暂停。','No modules yet. Choose a package or WASM module in Upload plugin. New modules start paused.')}</p>
      : <div className="plugin-grid">{data.plugins.map(p=>{
        const m=p.manifest
        const permission=permissionsFor(m), approved=approvedFor(p,personal)
        const schema=personal?p.user_schema:p.admin_schema
        if(permission?.backend)return <article className="y-panel plugin-card" key={m.id}><header><h2>{m.name}</h2><span>WASM · {m.version}</span></header><p>{t('后端适配器。请在对应的服务商或支付设置中启用、配置凭据。','Backend adapter. Enable it and configure its credentials in the provider or payment settings.')}</p><details><summary>{t('接口与权限','Endpoints and permissions')}</summary><HostPermissions p={p}/><code>{p.digest}</code></details><footer><button type="button" className="button button-quiet" disabled={busy} onClick={()=>remove(p)}>{t('卸载','Uninstall')}</button></footer></article>
        return <article className="y-panel plugin-card wasm-card" data-kind="wasm" data-driver="wasm" key={m.id} aria-label={m.name}>
          <header><span className="plugin-logo" aria-hidden><PluginIcon symbol={p.icon_override || m.icon} driver="wasm" size={23}/></span>
            <div><h2>{m.name}</h2><span className="plugin-version">WASM · v{m.version}</span></div>
            {!personal && <button type="button" role="switch" aria-label={m.name+' '+t('站点接入','site access')} aria-checked={!!p.enabled}
              disabled={busy || (!p.enabled && (!p.configured || !data.can_encrypt))} onClick={()=>toggle(p,false)}><span>{p.enabled?t('已启用','Enabled'):t('已暂停','Paused')}</span><i/></button>}
          </header>
          <p className="wasm-capability"><ShieldCheck size={16}/>{!permission?t('未识别的能力或宿主权限','Unsupported capabilities or host permissions'):permission.task?t('可手动执行独立任务；权限单独审批。','Manually run independent tasks with separately approved permissions.'):permission.host?t('计算候选 NS；可用只读权限，不能直接写 DNS。','Computes candidate NS with approved read-only permissions; no direct DNS writes.'):t('仅计算域名服务器，不联网、不直接修改 DNS。','Computes nameservers only. No network or direct DNS writes.')}</p>
          <div className="plugin-meta"><span>{p.configured?t('已配置','Configured'):t('未配置','Not configured')}</span><code>{m.id}</code></div>
          <details className="wasm-info"><summary>{t('模块信息与权限','Module details & permissions')}</summary><dl>
            <dt>Host API</dt><dd>{m.host_api}</dd><dt>{t('能力','Capabilities')}</dt><dd>{m.capabilities?.join(', ')}</dd>
            <dt>SHA-256</dt><dd><code>{p.digest}</code></dd>
          </dl>{permission?.requested && <HostPermissions p={p} personal={personal}/>}</details>
          {permission?.requested&&<div className="host-controls">
            <span className="host-kicker"><LockKeyhole size={15}/>{t('独立宿主授权','Separate host approval')}</span>
            {personal ? <>
              <div className="host-status"><span>{t('站点允许此权限','Approved for personal use')}</span><strong data-approved={p.host_user_granted===true}>{p.host_user_granted===true?t('已批准','Approved'):t('未批准','Not approved')}</strong></div>
              <button type="button" className="host-action" disabled={busy||(!p.host_consented && (!p.host_user_granted||!p.user_enabled))} onClick={()=>setModal({p,op:'grant',scope:'user'})}>
                <span>{p.host_consented?t('撤销个人同意','Revoke my consent'):t('审核并同意权限','Review and consent')}</span><strong data-approved={!!p.host_consented}>{p.host_consented?t('已同意','Consented'):t('未同意','Not consented')}</strong></button>
            </>:<>
              <button type="button" className="host-action" disabled={busy} onClick={()=>setModal({p,op:'grant',scope:'admin'})}><span>{t('审核站点权限','Review site permissions')}</span><strong data-approved={!!p.host_admin_granted}>{p.host_admin_granted?t('已批准','Approved'):t('未批准','Not approved')}</strong></button>
              {p.user_schema&&<button type="button" className="host-action" disabled={busy} onClick={()=>setModal({p,op:'grant',scope:'user'})}><span>{t('审核个人权限','Review personal permissions')}</span><strong data-approved={!!p.host_user_granted}>{p.host_user_granted?t('已批准','Approved'):t('未批准','Not approved')}</strong></button>}
            </>}
          </div>}
          {!personal && p.user_schema && <button type="button" className="plugin-personal" disabled={busy} aria-pressed={!!p.user_enabled} onClick={()=>toggle(p,true)}>
            <UserRound size={16}/>{t('允许用户自行配置','Allow personal connections')}<strong>{p.user_enabled?t('已开放','On'):t('未开放','Off')}</strong></button>}
          {personal && !p.user_enabled && <p>{t('个人使用已暂停，仍可移除自己的配置。','Personal access is paused. You may still remove your settings.')}</p>}
          {!data.can_encrypt && <p>{t('服务器配置密钥不可用，暂时不能保存参数。','Server encryption is unavailable; settings cannot be saved.')}</p>}
          <footer>
            {!personal && permission?.dns && <PluginIconEditor plugin={p} path={path} reload={load} wasm/>}
            {schema && (!personal || p.user_enabled) && <button className="button button-quiet" disabled={busy || !data.can_encrypt} onClick={()=>setModal({p,op:'config'})}><Settings2 size={16}/>{t('配置插件','Configure')}</button>}
            {!personal && p.configured && permission?.dns && <button className="button button-quiet" disabled={busy || !data.can_encrypt || !approved} onClick={()=>setModal({p,op:'test'})}><FlaskConical size={16}/>{t('试运行','Test run')}</button>}
            {personal && dnsPickerEligible(p) && <PluginConnection plugin={p} wasm/>}
            {permission?.task && <button type="button" className="button button-quiet" disabled={busy || !approved || !p.configured || !p.enabled || !data.can_encrypt || (personal&&!p.user_enabled)} onClick={()=>setModal({p,op:'task'})}><Play size={16}/>{t('运行任务','Run task')}</button>}
            {(personal?(p.configured || p.host_consented):!p.enabled && !p.user_enabled) && <button type="button" className="icon-button" disabled={busy}
              aria-label={(personal?t('删除配置','Remove settings'):t('卸载','Uninstall'))+' '+m.name} onClick={()=>remove(p)}><Trash2 size={17}/></button>}
          </footer>
        </article>
      })}</div>}
    {modal?.op==='config' && <Settings path={path} personal={personal} p={modal.p} busy={busy} close={()=>setModal(null)} change={change}/>}
    {modal?.op==='test' && <TestRun path={path} p={modal.p} close={()=>setModal(null)}/>}
    {modal?.op==='grant' && <HostApproval p={modal.p} path={path} personal={personal} scope={modal.scope} busy={busy} close={()=>setModal(null)} change={change}/>}
    {modal?.op==='task' && <HostTask p={modal.p} path={path} personal={personal} close={()=>setModal(null)} wasmFailure={wasmFailure}/>}
  </section>
}
