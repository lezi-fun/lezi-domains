'use client'

import { useRef, useState, type FormEvent } from 'react'
import { Check, ClipboardCopy, Code2, Eye, EyeOff, KeyRound, Lock, Plus, RotateCw, ShieldCheck, X, type LucideIcon, AppWindow, Globe2, Mail } from 'lucide-react'
import { api, ApiError } from '@/lib/api'
import { useJson } from '@/lib/client'
import { useUi } from './providers'
import './admin-oauth-applications.css'

const icons: Record<string, LucideIcon> = { app: AppWindow, mail: Mail, shield: ShieldCheck, key: KeyRound, globe: Globe2 }
const route = '/admin/oauth-applications'
const scopes = ['openid','profile','email'] as const

interface Config {
  client_id: string; name: string; icon: string; redirect_uris: string[]; scopes: string[];
  enabled: boolean; revision: number; managed_by: 'environment' | 'database'
}
interface Registry { applications: Config[]; endpoints: Record<'authorize'|'token'|'userinfo',string> }
interface Draft { name:string; icon:string; redirects:string; scopes:string[]; enabled:boolean }
interface Receipt { application: Config; client_secret?: string }
type Dialog = { mode:'create'|'edit'; app?:Config; draft:Draft } | { mode:'rotate'; app:Config } | { mode:'credential'; receipt:Receipt }

const newDraft = (): Draft => ({name:'',icon:'app',redirects:'',scopes:['openid','profile'],enabled:true})
const fromApp = (app:Config):Draft=>({name:app.name,icon:app.icon,redirects:app.redirect_uris.join('\n'),scopes:app.scopes.slice(),enabled:app.enabled})

function CopyValue({ value, label }: { value:string; label:string }) {
  const {t}=useUi()
  const [copied,setCopied]=useState(false)
  const [failed,setFailed]=useState(false)
  return <div className="oauth-copy">
    <code>{value}</code><button type="button" className="button button-quiet" aria-label={t('复制 ','Copy ')+label} onClick={async()=>{
      try { await navigator.clipboard.writeText(value);setCopied(true);setFailed(false);setTimeout(()=>setCopied(false),1400) }
      catch {setFailed(true)}
    }}>{copied?<Check size={15}/>:<ClipboardCopy size={15}/>}</button>
    {failed&&<small role="status">{t('无法自动复制，请手动选择文字。','Copy unavailable. Select the text manually.')}</small>}
  </div>
}

export function AdminOAuthApplications() {
  const {t}=useUi()
  const registry=useJson<Registry>(route,true)
  const [dialog,setDialog]=useState<Dialog|null>(null)
  const [busy,setBusy]=useState(false)
  const [error,setError]=useState('')
  const [message,setMessage]=useState('')
  const [showSecret,setShowSecret]=useState(false)
  const locked=useRef(false)
  const dialogRef=useRef<HTMLDialogElement>(null)

  function open(next:Dialog) {
    setError('');setShowSecret(false);setDialog(next)
    requestAnimationFrame(()=>{if(dialogRef.current && !dialogRef.current.open) dialogRef.current.showModal()})
  }
  function close() {
    if(locked.current)return
    dialogRef.current?.close();setDialog(null);setError('');setShowSecret(false)
  }
  function patch(part:Partial<Draft>) {
    setDialog(current=>current && (current.mode==='create'||current.mode==='edit')?{...current,draft:{...current.draft,...part}}:current)
  }
  async function save(e:FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if(locked.current || !dialog || dialog.mode==='credential')return
    locked.current=true;setBusy(true);setError('');setMessage('')
    try {
      let receipt:Receipt
      if(dialog.mode==='rotate')receipt=await api<Receipt>(route+'/'+encodeURIComponent(dialog.app.client_id)+'/rotate',{method:'POST',authenticated:true,body:{revision:dialog.app.revision,confirm:true}})
      else {
        const d=dialog.draft
        const body={name:d.name,icon:d.icon,scopes:d.scopes,enabled:d.enabled,redirect_uris:d.redirects.split(/\r?\n/).map(v=>v.trim()).filter(Boolean),revision:dialog.app?.revision||0}
        receipt=await api<Receipt>(route+(dialog.app?'/'+encodeURIComponent(dialog.app.client_id):''),{method:dialog.app?'PUT':'POST',authenticated:true,body})
      }
      registry.reload()
      if(receipt.client_secret){setShowSecret(false);setDialog({mode:'credential',receipt})}
      else {dialogRef.current?.close();setDialog(null);setMessage(t('应用配置已保存。','Application configuration saved.'))}
    } catch(err) {
      if(err instanceof ApiError && err.status===409) {
        registry.reload();setError(t('配置已变化。关闭窗口并重新打开后再操作。','The configuration changed. Close and reopen this dialog before trying again.'))
      } else if(err instanceof ApiError && err.status===400) setError(t('请检查名称、权限范围及回调地址。必须是完整 HTTPS 地址，允许本地 HTTP 测试。','Check the name, scopes and callback URLs. HTTPS is required except for local HTTP testing.'))
      else setError(t('操作结果未确认。关闭窗口并刷新列表核对；如需获取新密钥，请在核对后轮换。','The result is unconfirmed. Close and refresh to check before retrying. Rotate after checking if a secret is needed.'))
    } finally {locked.current=false;setBusy(false)}
  }

  const apps=registry.data?.applications||[]
  const managed=apps.filter(a=>a.managed_by==='database')
  const enabled=apps.filter(a=>a.enabled)
  const editing=dialog&&(dialog.mode==='edit'||dialog.mode==='create')?dialog:null
  return <section className="container oauth-admin">
    <header className="oauth-admin-header">
      <div><p className="oauth-kicker"><ShieldCheck size={17}/>{t('身份与访问','Identity and access')}</p>
        <h1>{t('OAuth 应用','OAuth applications')}</h1>
        <p>{t('管理使用本站账户登录的外部应用。','Manage external apps that use this site as an identity provider.')}</p></div>
      <button type="button" className="button button-primary" onClick={()=>open({mode:'create',draft:newDraft()})}><Plus size={18}/>{t('创建应用','Create application')}</button>
    </header>
    {message&&<p role="status" className="oauth-admin-success"><Check size={16}/>{message}<button aria-label={t('关闭','Dismiss')} className="button button-quiet" onClick={()=>setMessage('')}><X size={16}/></button></p>}
    <div className="oauth-admin-summary">
      <div className="panel"><strong>{registry.data?apps.length:'—'}</strong><span>{t('注册应用','Registered apps')}</span><AppWindow/></div>
      <div className="panel"><strong>{registry.data?enabled.length:'—'}</strong><span>{t('已启用','Enabled')}</span><ShieldCheck/></div>
      <div className="panel"><strong>{registry.data?managed.length:'—'}</strong><span>{t('后台管理','Managed here')}</span><KeyRound/></div>
    </div>
    <div className="panel oauth-admin-list">
      <div className="oauth-admin-section-title"><div><h2>{t('应用列表','Applications')}</h2><p>{t('回调地址严格匹配。密钥只在创建或轮换时显示一次。','Callbacks match exactly. Secrets are shown once on creation or rotation.')}</p></div>
        <button className="button button-quiet" onClick={registry.reload} aria-label={t('刷新','Refresh')}><RotateCw size={17}/></button></div>
      {!!registry.error&&<p role="alert">{t('无法读取完整应用列表，请刷新后重试。','Could not load the complete registry. Refresh to try again.')}</p>}
      {registry.loading&&<p role="status">{t('正在读取应用…','Loading applications…')}</p>}
      {apps.map(app=>{const Icon=icons[app.icon]||AppWindow;const env=app.managed_by==='environment';return <article className="oauth-app-row" key={app.client_id}>
        <span className="oauth-app-icon"><Icon size={22}/></span><div className="oauth-app-main">
          <div className="oauth-app-name"><strong><bdi>{app.name}</bdi></strong><span className="oauth-badge" data-enabled={app.enabled}>{app.enabled?t('正常','Enabled'):t('已停用','Disabled')}</span>{env&&<span className="oauth-badge">{t('环境配置','Environment')}</span>}</div>
          <CopyValue value={app.client_id} label="Client ID"/>
          <details><summary>{app.redirect_uris.length} {t('个回调地址',app.redirect_uris.length===1?'callback':'callbacks')} · {app.scopes.join(' · ')}</summary>{app.redirect_uris.map(v=><code key={v}>{v}</code>)}{env&&<p>{t('此应用由服务端环境变量管理，不能在后台覆盖。','This app is managed by the server environment and cannot be overridden here.')}</p>}</details>
        </div>{!env&&<div className="oauth-app-actions">
          <button className="button button-quiet" onClick={()=>open({mode:'rotate',app})}><RotateCw size={15}/>{t('轮换密钥','Rotate secret')}</button>
          <button className="button" onClick={()=>open({mode:'edit',app,draft:fromApp(app)})}>{t('管理','Manage')}</button>
        </div>}</article>})}
    </div>
    {registry.data&&<div className="panel oauth-endpoints"><h2><Code2 size={17}/>{t('接入端点','Integration endpoints')}</h2>{Object.entries(registry.data.endpoints).map(([name,value])=><div key={name}><strong>{name}</strong><CopyValue value={value} label={name}/></div>)}
      <p>{t('使用 Authorization Code + PKCE (S256)。本站提供 OAuth 2.0 userinfo，不提供 OIDC ID token。','Use Authorization Code + PKCE (S256). This is an OAuth 2.0 userinfo service, not an OIDC ID-token issuer.')}</p></div>}
    <dialog ref={dialogRef} className="oauth-admin-dialog" aria-labelledby="oauth-dialog-title" onCancel={e=>{e.preventDefault();if(dialog?.mode!=='credential')close()}} onClose={()=>{setDialog(null);setShowSecret(false)}}>
      {dialog&&<form onSubmit={save}>
        <div className="oauth-dialog-heading"><span className="oauth-app-icon"><KeyRound size={23}/></span><div><h2 id="oauth-dialog-title">{dialog.mode==='credential'?t('保存新的客户端密钥','Save your new client secret'):dialog.mode==='rotate'?t('轮换客户端密钥','Rotate client secret'):dialog.mode==='edit'?t('管理 OAuth 应用','Manage OAuth application'):t('创建 OAuth 应用','Create OAuth application')}</h2><p>{dialog.mode==='credential'?t('此密钥不会再次显示。','This secret will not be shown again.'):dialog.mode==='rotate'?t('需要更新外部应用的密钥配置。','Update the integration to use the new secret.'):t('配置身份提供方的接入信息。','Configure access to the identity provider.')}</p></div>{dialog.mode!=='credential'&&<button type="button" className="button button-quiet" disabled={busy} onClick={close} aria-label={t('关闭','Close')}><X size={17}/></button>}</div>
        {editing&&<div className="oauth-form">
          <label>{t('应用名称','Application name')}<input required maxLength={100} value={editing.draft.name} onChange={e=>patch({name:e.target.value})}/></label>
          <fieldset><legend>{t('应用图标','Application icon')}</legend><div className="oauth-icon-choices">{Object.entries(icons).map(([id,Icon])=><button key={id} type="button" aria-pressed={id===editing.draft.icon} aria-label={id} className="button" onClick={()=>patch({icon:id})}><Icon size={20}/></button>)}</div></fieldset>
          <label>{t('回调地址（每行一个）','Callback URLs (one per line)')}<textarea required rows={3} value={editing.draft.redirects} placeholder="https://app.example.com/oauth/callback" onChange={e=>patch({redirects:e.target.value})}/></label>
          <fieldset><legend>{t('允许的权限范围','Allowed scopes')}</legend><div className="oauth-scopes">{scopes.map(scope=><label key={scope}><input type="checkbox" checked={editing.draft.scopes.includes(scope)} onChange={e=>patch({scopes:e.target.checked?[...editing.draft.scopes,scope]:editing.draft.scopes.filter(s=>s!==scope)})}/><div><strong>{scope}</strong><small>{scope==='openid'?t('唯一账户 ID（始终提供）','Unique account ID (always provided)'):scope==='profile'?t('用户名、头像、等级、配额及已关联的 NodeLoc','Username, avatar, tier, quotas and linked NodeLoc account'):t('邮箱及验证状态','Email and verification state')}</small></div></label>)}</div></fieldset>
          <label className="oauth-enable"><input type="checkbox" checked={editing.draft.enabled} onChange={e=>patch({enabled:e.target.checked})}/>{t('启用应用','Enable application')}</label>
          {editing.app&&<p className="oauth-warning"><Lock size={17}/>{t('修改回调、权限或启用状态将使旧授权码和令牌失效；仅名称和图标修改不会。','Changing callbacks, scopes or enabled status revokes old grants; name and icon edits do not.')}</p>}
        </div>}
        {dialog.mode==='rotate'&&<p className="oauth-warning"><Lock size={19}/>{t('轮换会立即替换现有密钥并使已发放的授权码与访问令牌失效。请确保可同步更新外部应用。','Rotation immediately replaces the current secret and revokes existing codes and tokens. Ensure you can update the integration.')}</p>}
        {dialog.mode==='credential'&&<div className="oauth-form"><label>Client ID<CopyValue value={dialog.receipt.application.client_id} label="Client ID"/></label>
          <label>Client Secret<div className="oauth-copy"><input readOnly type={showSecret?'text':'password'} value={dialog.receipt.client_secret||''}/><button type="button" className="button button-quiet" aria-label={showSecret?t('隐藏密钥','Hide secret'):t('显示密钥','Show secret')} onClick={()=>setShowSecret(v=>!v)}>{showSecret?<EyeOff size={17}/>:<Eye size={17}/>}</button></div></label>
          {showSecret&&<CopyValue value={dialog.receipt.client_secret||''} label="Client Secret"/>}
          <p className="oauth-warning">{t('将密钥保存在服务端。关闭此窗口后，无法找回原密钥。','Store this secret on the server. It cannot be retrieved after closing this dialog.')}</p></div>}
        {error&&<p className="oauth-error" role="alert">{error}</p>}
        <div className="oauth-dialog-actions">{dialog.mode==='credential'?<button type="button" className="button button-primary" onClick={close}>{t('已保存，关闭','Saved, close')}</button>:<>
          <button type="button" className="button button-quiet" disabled={busy} onClick={close}>{t('取消','Cancel')}</button>
          <button type="submit" className="button button-primary" disabled={busy||!!(editing&&!editing.draft.scopes.length)}>{busy?t('提交中…','Submitting…'):dialog.mode==='rotate'?t('确认轮换','Confirm rotation'):dialog.mode==='create'?t('创建并生成密钥','Create and generate secret'):t('保存配置','Save settings')}</button></>}</div>
      </form>}
    </dialog>
  </section>
}
