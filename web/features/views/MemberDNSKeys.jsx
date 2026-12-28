'use client'

import { useCallback, useEffect, useRef, useState } from 'react'
import { Check, Code2, Copy, EyeOff, Globe2, KeyRound, Loader2, Plus, RefreshCw, ShieldCheck, Trash2 } from 'lucide-react'
import { ResourcePending } from '@/components/resource-pending'
import { ChoiceSelect } from '@/components/choice-select'
import { useUi } from '@/components/providers'
import api from '../utils/axios'
import './member-dns-keys.css'

const root = '/api/user/dns-keys'
const scopeNames = { 'records:read':['读取','Read'], 'records:create':['新增','Create'], 'records:update':['修改','Update'], 'records:delete':['删除','Delete'] }
const zoneKey = z => z.kind + ':' + z.id
const zonePath = z => '/api/member/v1/' + (z.kind === 'external' ? 'external-domains' : 'domains') + '/' + z.id + '/records'
const safeError = (e, fallback) => typeof e.response?.data?.error === 'string' ? e.response.data.error : fallback

export default function MemberDNSKeys() {
  const { session } = useUi()
  // Clear the one-time secret and pending requests on account switches, including signing out.
  return session?.signedIn && session.user?.id ? <Panel key={session.user.id} /> : null
}
function Panel() {
  const { t } = useUi()
  const [data,setData] = useState(null), [error,setError] = useState(''), [notice,setNotice] = useState('')
  const [form,setForm] = useState(false), [name,setName] = useState(''), [target,setTarget] = useState(''), [days,setDays] = useState('30')
  const [scopes,setScopes] = useState(['records:read']), [once,setOnce] = useState(''), [copied,setCopied] = useState(false)
  const [busy,setBusy] = useState(false), [revoking,setRevoking] = useState(null)
  const lock = useRef(false), alive=useRef(false), req=useRef(null), secretEl=useRef(null)
  const reload=useCallback(async()=>{
    req.current?.abort();const controller=new AbortController();req.current=controller
    try {const r=await api.get(root,{signal:controller.signal});if(!alive.current || controller.signal.aborted)return
      if(!Array.isArray(r.data?.keys)||!Array.isArray(r.data?.zones))throw Error()
      setData(r.data);setTarget(old=>r.data.zones.some(z=>zoneKey(z)===old)?old:r.data.zones[0]?zoneKey(r.data.zones[0]):'')
    }catch(e){if(alive.current&&!controller.signal.aborted){setError(safeError(e,t('读取密钥列表失败','Could not load API keys')))}}
  },[t])
  useEffect(()=>{alive.current=true;void reload();function hide(){setOnce('');setCopied(false)}
    window.addEventListener('pagehide',hide);return()=>{alive.current=false;req.current?.abort();window.removeEventListener('pagehide',hide)}},[reload])
  const selected=data?.zones.find(z=>zoneKey(z)===target)
  async function issue(e){
    e.preventDefault();if(lock.current||!selected||!scopes.length||!name.trim())return
    lock.current=true;setBusy(true);setError('');setNotice('');setOnce('');setCopied(false)
    try{const r=await api.post(root,{name:name.trim(),zone_kind:selected.kind,zone_id:selected.id,scopes,expires_days:Number(days)})
      if(!alive.current)return
      if(typeof r.data.token!=='string'||!r.data.token.startsWith('ldns_'))throw Error()
      setOnce(r.data.token);setForm(false);setName('');setScopes(['records:read']);await reload()
    }catch(e){if(alive.current)setError(safeError(e,t('结果未确认，请先刷新列表再尝试。','Result unconfirmed. Refresh the list before trying again.')))}
    finally{lock.current=false;if(alive.current)setBusy(false)}
  }
  async function revoke(k){
    if(lock.current)return;lock.current=true;setBusy(true);setError('');setNotice('');setOnce('')
    try{await api.delete(root+'/'+k.id);if(!alive.current)return;setRevoking(null);setNotice(t('密钥已撤销。','Key revoked.'));await reload()}
    catch(e){if(alive.current)setError(safeError(e,t('撤销结果未确认，请刷新核对。','Revocation unconfirmed. Refresh to check.')))}
    finally{lock.current=false;if(alive.current)setBusy(false)}
  }
  function toggle(s){setScopes(old=>old.includes(s)?old.filter(v=>v!==s):[...old,s])}
  const fmt=d=>d?new Date(d).toLocaleDateString():'—'
  return <section className="member-keys">
    <header className="keys-head"><div><span className="keys-kicker"><ShieldCheck size={15}/>{t('开发者工具','Developer tools')}</span>
      <h1>{t('DNS API 密钥','DNS API keys')}</h1><p>{t('给脚本授权一个域名，不必交出账号密码。','Grant a script access to one domain without sharing your account.')}</p></div>
      <button className="button button-primary" disabled={busy||!data?.zones.length} onClick={()=>{setForm(!form);setOnce('');setError('');setRevoking(null)}}><Plus size={16}/>{form?t('收起','Close'):t('创建密钥','Create key')}</button></header>
    {error&&<div role="alert" className="keys-infobox">{error} <button type="button" className="button button-quiet" onClick={()=>{setError('');void reload()}}><RefreshCw size={14}/>{t('刷新列表','Refresh list')}</button></div>}
    {notice&&<p role="status">{notice}</p>}
    {once&&<div className="keys-card keys-secret" aria-live="polite"><h2><KeyRound size={18}/>{t('现在保存密钥','Save your key now')}</h2><p>{t('完整密钥只显示这一次。请存入密码管理器或服务器的密钥存储，不要放进 URL、网页代码或聊天。','This is the only time the full key is shown. Keep it in a secret store, never in a URL, browser code or chat.')}</p>
      <textarea ref={secretEl} readOnly value={once} autoComplete="off" spellCheck={false} aria-label={t('一次性显示的密钥','One-time key')}/>
      <div className="keys-actions"><button className="button" onClick={async()=>{try{await navigator.clipboard.writeText(once);if(alive.current)setCopied(true)}catch{secretEl.current?.select();setNotice(t('请手动复制已选中的密钥。','Copy the selected key manually.'))}}}>{copied?<Check size={15}/>:<Copy size={15}/>} {copied?t('已复制','Copied'):t('复制','Copy')}</button>
      <button className="button button-quiet" onClick={()=>{setOnce('');setCopied(false)}}><EyeOff size={15}/>{t('已保存，隐藏','Saved, hide key')}</button></div></div>}
    {form&&<form className="keys-card keys-form" onSubmit={issue}><h2>{t('授权范围','Access settings')}</h2>
      <label>{t('密钥名称','Key name')}<input required maxLength={64} value={name} disabled={busy} onChange={e=>setName(e.target.value)} placeholder={t('例如：家庭 DDNS','e.g. Home DDNS')} /></label>
      <label htmlFor="key-zone">{t('仅限域名','Allowed domain')}</label><ChoiceSelect id="key-zone" value={target} options={(data?.zones||[]).map(z=>({value:zoneKey(z),label:z.name+' · '+(z.kind==='external'?t('外部','External'):t('站内','Registered'))}))} onValueChange={setTarget} disabled={busy}/>
      <fieldset disabled={busy}><legend>{t('允许的操作','Allowed actions')}</legend><div className="key-scopes">{Object.entries(scopeNames).map(([s,labels])=><label key={s}><input type="checkbox" checked={scopes.includes(s)} onChange={()=>toggle(s)} />{t(...labels)}</label>)}</div></fieldset>
      {scopes.includes('records:delete')&&<p className="keys-infobox">{t('已勾选删除权限：持有此密钥的脚本可以删除上述域名的可管理记录。','Delete is enabled. This key may remove supported records in the selected domain.')}</p>}
      <label htmlFor="key-expiry">{t('有效期','Expires after')}</label><ChoiceSelect id="key-expiry" value={days} options={[7,30,90,365].map(n=>({value:String(n),label:n+t(' 天',' days')}))} onValueChange={setDays} disabled={busy}/>
      <button className="button button-primary" disabled={busy||!name.trim()||!selected||!scopes.length}>{busy?<Loader2 className="animate-spin" size={16}/>:<KeyRound size={16}/>} {t('生成一次性显示的密钥','Generate one-time key')}</button></form>}
    {!data&&!error&&<ResourcePending kind="keys" label={t('正在读取密钥','Loading API keys')} hint={t('正在获取可授权的域名和已有密钥列表。','Fetching eligible domains and your existing keys.')}/>}
    {data&&!data.zones.length&&<p className="keys-infobox"><Globe2 size={17}/>{t('暂无可授权的托管域名。需要本人名下、有效且由本站负责解析的域名。','No eligible hosted domains. An active domain using this site’s DNS is required.')}</p>}
    {data&&<div className="keys-card"><h2>{t('我的密钥','My keys')}</h2>{!data.keys.length&&<p>{t('还没有个人密钥。创建时只勾选脚本需要的权限。','No personal keys yet. Select only the actions your script needs.')}</p>}
      {data.keys.map(k=>{const inactive=!!k.revoked_at||new Date(k.expires_at).valueOf()<=Date.now();return <article key={k.id} className="key-row"><div><h3>{k.name}</h3><p><code>{k.display}</code></p><p>{k.zone.name} · {k.scopes.map(s=>scopeNames[s]?t(...scopeNames[s]):s).join(' / ')}</p>
        <small>{k.revoked_at?t('已撤销','Revoked'):inactive?t('已过期','Expired'):t('到期','Expires')+' '+fmt(k.expires_at)} · {t('上次使用','Last used')} {fmt(k.last_used_at)}</small></div>
        {!inactive&&(revoking===k.id?<div className="keys-actions"><button disabled={busy} className="button" onClick={()=>revoke(k)}>{t('确认撤销','Confirm revoke')}</button><button className="button button-quiet" disabled={busy} onClick={()=>setRevoking(null)}>{t('取消','Cancel')}</button></div>:<button className="button button-quiet" disabled={busy} onClick={()=>setRevoking(k.id)}><Trash2 size={15}/>{t('撤销','Revoke')}</button>)}</article>})}</div>}
    <details className="keys-card"><summary><Code2 size={16}/> {t('如何调用 API','Using the API')}</summary><p>{t('仅通过 HTTPS Authorization: Bearer 发送密钥。以下示例需要读取权限。','Send the key only as an HTTPS Authorization: Bearer header. This example needs read permission.')}</p><pre>{'curl --header "Authorization: Bearer $LEZI_DNS_KEY" \\\n  "$LEZI_ORIGIN'+(selected?zonePath(selected):'/api/member/v1/domains/ID/records')+'"'}</pre></details>
  </section>
}
