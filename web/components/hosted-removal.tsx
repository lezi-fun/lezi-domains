'use client'

import { useEffect, useRef, useState, type FormEvent } from 'react'
import { AlertCircle, Download, LoaderCircle, RefreshCw, Trash2, X } from 'lucide-react'
import { api, errorText } from '@/lib/api'
import type { HostedZone } from '@/lib/hosted-domains'
import { useUi } from './providers'

type Snapshot = {
  name: string; state: string; revision: string; nameservers: string[]; zone_present: boolean
  rrsets?: {name:string;type:string;ttl:number;records?:{content:string;disabled:boolean}[]}[]
  managed_apex_alias?: {name:string;type:string;ttl:number;values:string[]}
  removed?: boolean
}

export function HostedRemovalDialog({zone,cancel,onRemoved,onRefresh}:{zone:HostedZone;cancel:()=>void;onRemoved:()=>void;onRefresh:()=>void}) {
  const {t}=useUi()
  const ref=useRef<HTMLDialogElement>(null),lock=useRef(false),controller=useRef<AbortController|null>(null)
  const latest=useRef({onRemoved,onRefresh});latest.current={onRemoved,onRefresh}
  const [snapshot,setSnapshot]=useState<Snapshot>(),[name,setName]=useState(''),[waited,setWaited]=useState(false)
  const [loading,setLoading]=useState(true),[submitting,setSubmitting]=useState(false),[error,setError]=useState('')
  const endpoint='/external-domains/'+zone.id
  async function refresh() {
    controller.current?.abort()
    const abort=new AbortController();controller.current=abort
    setLoading(true);setError('');setSnapshot(undefined);setName('');setWaited(false)
    try {
      const s=await api<Snapshot>(endpoint+'/removal-info',{authenticated:true,signal:abort.signal})
      if(abort.signal.aborted)return
      if(s?.removed===true&&s.name===zone.name){latest.current.onRemoved();return}
      if(s?.name!==zone.name||!s.revision||!Array.isArray(s.nameservers))throw Error('Unexpected removal data')
      setSnapshot(s)
    } catch(e) {
      if(!abort.signal.aborted)setError(errorText(e,t('暂时无法读取删除确认资料，请重试。','Unable to load removal details. Try again.')))
    } finally {if(!abort.signal.aborted)setLoading(false)}
  }
  useEffect(()=>{
    const el=ref.current!,trigger=document.activeElement
    el.showModal();void refresh()
    return ()=>{
      controller.current?.abort()
      el.close()
      if(trigger instanceof HTMLElement&&trigger.isConnected)trigger.focus({preventScroll:true})
    }
  // Mount per zone; do not reset confirmation on an inventory refresh.
  },[zone.id])
  function dismiss(){
    if(lock.current)return
    const el=ref.current
    if(!el||el.inert)return
    el.inert=true;el.dataset.closing=''
    void Promise.allSettled(el.getAnimations().map(a=>a.finished)).then(cancel)
  }
  function backup(){
    if(!snapshot?.zone_present)return
    const url=URL.createObjectURL(new Blob([JSON.stringify({domain:zone.name,exported_at:new Date().toISOString(),nameservers:snapshot.nameservers,rrsets:snapshot.rrsets??[], ...(snapshot.managed_apex_alias?{managed_apex_alias:snapshot.managed_apex_alias}: {})},null,2)],{type:'application/json'}))
    const a=document.createElement('a');a.href=url;a.download=zone.name+'-dns.json';a.click()
    setTimeout(()=>URL.revokeObjectURL(url),30000)
  }
  async function remove(e:FormEvent){
    e.preventDefault()
    if(lock.current||!snapshot||name!==zone.name||!waited||loading)return
    lock.current=true;setSubmitting(true);setError('')
    const abort=new AbortController();controller.current=abort
    try {
      const r=await api<{removed:boolean;name:string}>(endpoint,{authenticated:true,method:'DELETE',body:{confirm_name:name,revision:snapshot.revision,waited_for_ttl:true},signal:abort.signal})
      if(abort.signal.aborted)return
      if(r?.removed!==true||r.name!==zone.name)throw Error('Unconfirmed removal')
      latest.current.onRemoved()
    } catch(e){
      if(abort.signal.aborted)return
      setError(errorText(e,t('删除结果尚未确认，请重新读取状态后再操作。','Removal is unconfirmed. Reload the status before retrying.')))
      setWaited(false);setName('');setSnapshot(undefined)
      latest.current.onRefresh()
    } finally {if(!abort.signal.aborted){lock.current=false;setSubmitting(false)}}
  }
  return <dialog ref={ref} className="create-domain hosted-removal-dialog" aria-labelledby="hosted-removal-title"
    onCancel={e=>{e.preventDefault();dismiss()}} onClick={e=>{if(e.target===e.currentTarget)dismiss()}}>
    <form onSubmit={remove}>
      <header><span className="create-icon removal-icon"><Trash2 size={20} aria-hidden/></span><h2 id="hosted-removal-title">{t('删除外部域名','Remove hosted domain')}</h2>
        <button className="icon-button" type="button" onClick={dismiss} disabled={submitting} aria-label={t('关闭','Close')}><X size={19}/></button></header>
      <fieldset className="create-fields" disabled={submitting}>
        <div className="removal-name"><strong className="mono">{zone.name}</strong><p>{t('仅删除本站托管区及解析记录，不会注销域名或更改注册商。','This removes the hosted zone and records here. It does not cancel registration or change your registrar.')}</p></div>
        <p className="removal-warning"><AlertCircle size={18} aria-hidden/><span>{zone.delegation_target==='parent_dns'
          ?t('先在父域 DNS 服务商移除指向本站的子域 NS 和 DS，或将子域委派给新服务商。不要变更整个主域名。','Remove the subdomain’s NS and DS pointing here in its parent zone, or delegate it to another provider. Do not change the registered domain.')
          :t('先在原注册商将域名 NS 切换到其他服务商（或解除委派），并移除旧 DS。','At your registrar, switch to another nameserver provider or remove delegation, and remove the old DS.')}
          {' '}{t('等待原 NS 和 DS 的缓存 TTL 过期后再提交。本站会直接向父区权威服务器进行新的核对。','Wait until the old NS and DS cache TTLs expire. We will run a fresh authoritative parent check upon submission.')}</span></p>
        {loading&&<div className="removal-status" role="status"><LoaderCircle size={17} className="ext-busy"/>{t('读取确认资料…','Loading removal details…')}</div>}
        {snapshot&&<>
          <div className="removal-ns"><span>{t('本站当前权威 NS','Current hosted nameservers')}</span><div className="ext-ns">{snapshot.nameservers.map(ns=><code key={ns}>{ns}</code>)}</div></div>
          {snapshot.zone_present?<button type="button" className="button button-quiet removal-backup" onClick={backup}><Download size={16}/>{t('下载 DNS 记录备份 (JSON)','Download DNS record backup (JSON)')}</button>:<p className="ext-hint">{t('本地权威区已不存在；仍需核对父区后才能解除托管归属。','The local zone is absent. Verify the parent before removing its ownership reservation.')}</p>}
          {snapshot.managed_apex_alias&&<p className="ext-hint">{t('备份包括根域别名的目标及当前地址快照；解除托管后自动刷新也会停止。','The backup includes the apex alias target and its current addresses. Refreshing stops when hosting is removed.')}</p>}
          <div className="create-field"><label htmlFor="hosted-removal-name">{t('输入完整域名确认','Type the full domain to confirm')}</label>
            <input id="hosted-removal-name" className="removal-input mono" value={name} onChange={e=>setName(e.target.value)} placeholder={zone.name} autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false} dir="ltr" /></div>
          <label className="removal-check"><input type="checkbox" checked={waited} onChange={e=>setWaited(e.target.checked)}/><span>{t('我已完成上述 NS/DS 设置，并等待旧记录的缓存 TTL 过期。','I changed NS/DS as required and waited for the old records’ cache TTLs to expire.')}</span></label>
        </>}
        {error&&<div className="ext-inline-error removal-error" role="alert"><AlertCircle size={16}/><span>{error}</span></div>}
        {!loading&&!snapshot&&<button type="button" className="button button-quiet" onClick={refresh}><RefreshCw size={16}/>{t('重新读取确认资料','Reload removal details')}</button>}
        {submitting&&<p className="removal-status" role="status"><LoaderCircle className="ext-busy" size={17}/>{t('核对父区委派及删除结果，请勿切换 NS…','Checking delegation and removal, please leave nameservers unchanged…')}</p>}
      </fieldset>
      <footer><button type="button" className="button button-quiet" disabled={submitting} onClick={dismiss}>{t('取消','Cancel')}</button>
        <button type="submit" className="button removal-confirm" disabled={!snapshot||loading||submitting||name!==zone.name||!waited}>{submitting?<LoaderCircle size={16} className="ext-busy"/>:<Trash2 size={16}/>} {t('确认删除托管区','Confirm removal')}</button></footer>
    </form>
  </dialog>
}
