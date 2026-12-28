'use client'

import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Globe2, LoaderCircle, Plug, X } from 'lucide-react'
import { PluginIcon } from '@/components/plugin-icon'
import { ChoiceSelect } from '@/components/choice-select'
import { useUi } from '@/components/providers'
import Link from '@/components/route-link'
import axios from '../utils/axios'
import { useToast } from '../hooks'
import './plugins.css'
import {dnsPickerEligible,permissionsFor} from './wasmPermissions'
import WasmPluginFields,{configFromForm} from './WasmPluginFields'

// The domain editor supplies a fixed domain. My plugins supplies a fixed
// connection instead. Both paths preview and submit exactly the same NS set.
export default function PluginConnection({ domain, plugin, wasm = false, onApplied }) {
  const { t, config } = useUi()
  const toast = useToast()
  // Keep the dialog outside the moving glass and its card action styles.
  const [host, setHost] = useState(null)
  return <>
    <button type="button" className="button button-quiet" onClick={e => setHost(e.currentTarget.closest('.portal') || document.body)}>
      <Plug size={16} />{domain ? t('使用插件设置 NS', 'Use a DNS plugin') : t('应用到域名', 'Apply to domain')}
    </button>
    {host && createPortal(<Picker domain={domain} plugin={plugin} wasm={wasm} presets={config?.nameserver_plugins || []}
      close={() => setHost(null)} reconcile={() => {setHost(null); onApplied?.()}} done={() => {
        setHost(null)
        toast.success(t('已提交域名服务器变更', 'Nameserver change submitted'))
        onApplied?.()
      }} />, host)}
  </>
}

function Picker({ domain, plugin, wasm, presets, close, reconcile, done }) {
  const { t } = useUi()
  const ref = useRef(null)
  const [options, setOptions] = useState(null)
  const [choice, setChoice] = useState('')
  const [ns, setNS] = useState(null)
  const [input,setInput]=useState(null)
  const [waiting,setWaiting]=useState(false)
  const form=useRef(null)
  const revision=useRef(0)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const submitting = useRef(false)
  const [partial,setPartial] = useState(false)
  const [uncertain,setUncertain] = useState(false)
  const dismiss = () => uncertain ? reconcile() : close()
  const selected = options?.find(item => item.value === choice)
  const target = domain || selected?.domain
  const personal = plugin?.manifest.id || selected?.personal
  const executable = wasm || !!selected?.wasm
  const schema=(plugin?.manifest || selected?.manifest)?.domain_input
  function resetInput(){revision.current++;setInput(null);setNS(null);setWaiting(false);setError('')}

  useEffect(() => {
    const el = ref.current
    el.showModal()
    const request = new AbortController()
    const get = path => axios.get(path, {signal:request.signal})
    async function choices() {
      if (!domain) {
        const {data}=await get('/api/domains')
        if (!request.signal.aborted) setOptions((data.domains || []).filter(d => d.status === 'active').map(d =>
          ({label:d.full_domain,value:String(d.id),domain:d})))
        return
      }
      // Keep old providers available when a site deploys the two layers at
      // different times. Never treat a failed read as authorization.
      const [native,wasmList]=await Promise.allSettled([get('/api/user/plugins'),get('/api/user/wasm-plugins')])
      if (request.signal.aborted) return
      const list = [
        ...presets.map(p => ({value:'site/'+p.id,label:p.name+t(' · 站点',' · Site'),preset:p,icon:<PluginIcon symbol={p.icon} driver="nameservers-v1" size={17}/>})),
        ...(native.status === 'fulfilled' ? native.value.data.plugins || [] : []).filter(p=>p.enabled).map(p=>({
          value:'me/'+p.manifest.id,label:p.manifest.name+t(' · 个人',' · Personal'),personal:p.manifest.id,icon:<PluginIcon symbol={p.icon_override||p.manifest.icon} driver={p.manifest.driver} size={17}/>})),
        ...(wasmList.status === 'fulfilled' ? wasmList.value.data.plugins || [] : []).filter(dnsPickerEligible).map(p=>({
          value:'wasm/'+p.manifest.id,label:p.manifest.name+' · WASM',personal:p.manifest.id,icon:<PluginIcon symbol={p.icon_override||p.manifest.icon} driver="wasm" size={17}/>,wasm:true,manifest:p.manifest,host:permissionsFor(p.manifest)?.host})),
      ]
      setPartial(native.status === 'rejected' || wasmList.status === 'rejected')
      setOptions(list)
    }
    choices().catch(()=>{if(!request.signal.aborted)setError(t('加载失败，请重试。','Could not load connections.'))})
    return () => { request.abort(); el.close() }
  }, [])

  useEffect(() => {
    if (!selected || schema) return
    if (selected.preset) { setNS(selected.preset.nameservers); return }
    const request = new AbortController()
    axios.get((executable ? '/api/user/wasm-plugins/' : '/api/user/plugins/') + encodeURIComponent(personal) + '/domains/' + encodeURIComponent(target.id) + '/nameservers', { signal: request.signal })
      .then(({data})=>{
        if (request.signal.aborted) return
        if (executable && (data?.domain !== target.full_domain || !Array.isArray(data.nameservers) || data.nameservers.length < 2 ||
          data.nameservers.length > 8 || new Set(data.nameservers).size !== data.nameservers.length ||
          data.nameservers.some(ns=>typeof ns!=='string' || ns.length>253 || !ns.includes('.') || !/^[a-z0-9.-]+$/i.test(ns)))) {
          setError(t('未获得此域名的有效 NS 预览。','No valid nameserver preview for this domain.'));return
        }
        setNS(data.nameservers)
      })
      .catch(e => {
        if (request.signal.aborted) return
        if (executable && [429,503].includes(e.response?.status)) {setError(t('计算服务繁忙，请稍候重新选择。','The runtime is busy. Try selecting again in a moment.'));setChoice('');return}
        setError(executable ? t('插件未能计算此域名的 NS，请检查配置或权限。','Could not calculate NS for this domain. Check configuration and access.') : t('读取 NS 失败，请确认服务商中已添加该完整域名，且密钥有读取权限。', 'Add this exact domain with the provider and check read permissions.'))
      })
    return () => request.abort()
  }, [selected, personal, target?.id, executable])

  async function previewInput(){
    const values=configFromForm(schema,new FormData(form.current))
    if(!values){setError(t('请填写有效参数。','Complete the required fields.'));return}
    const n=++revision.current; setWaiting(true);setError('');setNS(null);setInput(null)
    try{
      const {data}=await axios.post('/api/user/wasm-plugins/'+encodeURIComponent(personal)+'/domains/'+encodeURIComponent(target.id)+'/nameservers',{domain_input:values})
      if(n!==revision.current)return
      if(data.domain!==target.full_domain||!Array.isArray(data.nameservers)||data.nameservers.length<2||data.nameservers.length>8||new Set(data.nameservers).size!==data.nameservers.length)throw Error()
      setNS(data.nameservers);setInput(values)
    }catch{if(n===revision.current)setError(t('插件参数无效或权限不可用。','Invalid inputs or unavailable plugin.'))}
    finally{if(n===revision.current)setWaiting(false)}
  }
  async function apply() {
    if (!ns?.length || !target || busy || uncertain || submitting.current) return
    submitting.current = true
    setBusy(true)
    try {
      await axios.put('/api/domains/' + target.id + '/nameservers', {
        nameservers: ns, ...(executable ? { wasm_user_plugin_id: personal,...(schema?{domain_input:input}:{}) } : personal ? { user_plugin_id: personal } : { plugin_id: selected.preset.id }),
      }, { timeout: 60000 })
      done()
    } catch (e) {
      const status = e.response?.status
      if (!status || status >= 500) {
        setUncertain(true)
        setError(t('委派结果尚未确认，可能已有部分变更。请关闭后核对域名状态和父区 NS，不要重复提交。','The delegation result is unconfirmed and may be partial. Close and check domain status and the parent NS before another attempt.'))
      } else setError(status === 409 ? t('配置已变化，请重新读取 NS 后确认。','Configuration changed. Read a fresh preview before confirming.')
        : t('请求被拒绝，请核对权限和域名状态。','Request rejected. Check access and domain status.'))
      setNS(null)
      setChoice('')
    } finally { submitting.current = false; setBusy(false) }
  }
  const label = domain ? t('插件来源', 'Connection') : t('选择域名', 'Select a domain')
  return <dialog ref={ref} className="plugin-modal" aria-labelledby="connect-title"
    onCancel={e => { e.preventDefault(); if (!busy) dismiss() }}>
    <form ref={form} onSubmit={e => { e.preventDefault(); if(schema&&!ns)void previewInput();else apply() }}>
      <header><h2 id="connect-title">{domain?.full_domain || plugin?.manifest.name}</h2>
        <button type="button" className="icon-button" disabled={busy} onClick={dismiss} aria-label={t('关闭', 'Close')}><X size={18} /></button>
      </header>
      {options?.length === 0 ? <p>{domain ? t('还没有可用的插件。', 'No connections yet.') : t('暂无可用的域名。', 'No active domains.')}{' '}
        <Link href={domain ? '/plugins' : '/'}>{domain ? t('管理插件', 'Manage plugins') : t('查找域名', 'Find a domain')}</Link></p>
        : options ? <div className="y-field"><label htmlFor="ns-source">{label}</label>
          <ChoiceSelect id="ns-source" value={choice} disabled={busy || uncertain} options={options} placeholder={label}
            onValueChange={id => { if (id !== choice) { resetInput(); setChoice(id) } }} />
        </div> : !error && <LoaderCircle className="animate-spin" />}
      {partial && <p className="plugin-note">{t('部分插件来源未能读取，当前仅列出已确认可用的连接。','Some sources are unavailable. Only verified connections are listed.')}</p>}
      {schema&&selected&&<div className="space-y-4" onInput={resetInput}><WasmPluginFields key={choice} schema={schema} busy={busy} onEdit={resetInput}/><button type="button" className="button button-quiet" disabled={busy||waiting} onClick={previewInput}>{waiting?<LoaderCircle className="animate-spin" size={16}/>:<Globe2 size={16}/>} {t('预览 NS','Preview nameservers')}</button></div>}
      {selected && !schema && !ns && !error && <p>{t('正在读取域名服务器…', 'Reading nameservers…')}</p>}
      {ns && <><div className="plugin-servers"><strong><Globe2 size={16} />{target.full_domain}</strong>
        {ns.map(host => <code key={host}>{host}</code>)}</div>
        <p className="plugin-warning">{t('确认后将替换当前 NS 并移除本站托管的子区。记录不会自动迁移；请先备份原记录，在新服务商配置解析并核对父区 DS。', 'This replaces the current NS and removes the local child zone. Records are not copied. Back up the old records, set up the new provider and check the parent DS first.')}</p></>}
      {error && <p role="alert">{error}</p>}
      <footer><button type="button" className="button" onClick={dismiss} disabled={busy}>{t('取消', 'Cancel')}</button>
        <button type="submit" className="button button-primary" disabled={!ns?.length || busy || uncertain}>{busy ? <><LoaderCircle size={16} className="animate-spin" />{t('正在更换…', 'Applying…')}</> : t('确认更换 NS', 'Confirm NS change')}</button>
      </footer>
    </form>
  </dialog>
}
