'use client'

import {useEffect,useRef,useState} from 'react'
import {Globe2,Plug,LoaderCircle,Check,AlertTriangle} from 'lucide-react'
import {ChoiceSelect} from '@/components/choice-select'
import {PluginIcon} from '@/components/plugin-icon'
import {ResourcePending} from '@/components/resource-pending'
import {useUi} from '@/components/providers'
import axios from '../utils/axios'
import {dnsPickerEligible,permissionsFor} from './wasmPermissions'
import WasmPluginFields,{configFromForm,schemaFields} from './WasmPluginFields'
import './plugins.css'
import './checkout-ns.css'

// Only side-effect-free adapters can calculate an NS list for a candidate name.
// Registration (including DNS delegation) remains the authenticated host's job.
export default function CheckoutNameservers({root,domain,label,busy,onChoice}){
  const {t}=useUi()
  const [plugins,setPlugins]=useState(null),[choice,setChoice]=useState(''),[error,setError]=useState('')
  const [preview,setPreview]=useState(null),[wait,setWait]=useState(false),[failed,setFailed]=useState(false)
  const generation=useRef(0),form=useRef(null)
  const supported=root?.use_default_nameservers&&!root?.parent_plugin_id&&!root?.dns_plugin_id&&(!root?.provider||root.provider==='local')
  useEffect(()=>{
    if(!supported)return
    const ctrl=new AbortController()
    axios.get('/api/user/wasm-plugins',{signal:ctrl.signal}).then(({data})=>{
      if(!ctrl.signal.aborted)setPlugins((data.plugins||[]).filter(p=>{
        const caps=permissionsFor(p.manifest)
        return dnsPickerEligible(p)&&!caps.host&&!caps.task&&(!p.manifest.domain_input||schemaFields(p.manifest.domain_input))
      }))
    }).catch(()=>{if(!ctrl.signal.aborted){setFailed(true);setPlugins([])}})
    return ()=>ctrl.abort()
  },[supported])
  function invalidate(next=false){generation.current++;setPreview(null);setWait(false);setError('');onChoice(next?{ready:false}: {ready:true,selection:null})}
  const chosen=plugins?.find(p=>p.manifest.id===choice)
  const schema=chosen?.manifest.domain_input
  async function calculate(e){
    e.preventDefault()
    if(!chosen||busy||wait)return
    const values=schema?configFromForm(schema,new FormData(form.current)):undefined
    if(schema&&!values){setError(t('请填写有效的必填参数。','Complete the required fields.'));return}
    const id=++generation.current
    setWait(true);setError('');setPreview(null);onChoice({ready:false})
    const selection={id:chosen.manifest.id,digest:chosen.digest,...(schema?{input:values}:{})}
    try{
      const {data}=await axios.post('/api/orders/nameserver-preview',{root_domain_id:root.id,subdomain:label,initial_ns:selection})
      if(id!==generation.current)return
      const ns=data.nameservers
      if(data.domain!==domain || !Array.isArray(ns)||ns.length<2||ns.length>8||new Set(ns).size!==ns.length||ns.some(v=>typeof v!=='string'||v.length>253||!/^[a-z0-9.-]+$/.test(v)))throw Error('bad preview')
      setPreview(ns)
      onChoice({ready:true,selection:{...selection,nameservers:ns}})
    }catch{
      if(id===generation.current)setError(t('无法计算此域名的 NS。请检查参数、插件配置或可注册状态。','Could not preview NS. Check input, plugin settings or availability.'))
    }finally{if(id===generation.current)setWait(false)}
  }
  return <section className="y-panel checkout-ns">
    <div className="y-panel-header"><h2 className="y-h3 flex items-center gap-2"><Plug size={17}/>{t('域名服务器','Nameservers')}</h2></div>
    <div className="space-y-4 px-5 py-5">
      {!supported?<p className="text-sm text-y-muted">{t('由此后缀的服务商处理初始 DNS 设置。','Initial DNS is managed by this suffix’s provider.')}</p>:<>
        {plugins===null?<ResourcePending kind="context" label={t('读取可用插件…','Loading DNS connections…')}/>:<>
          <div className="checkout-ns-controls"><label htmlFor="checkout-ns" className="y-field-label">{t('选择 NS 服务','NS service')}</label>
          <ChoiceSelect id="checkout-ns" value={choice} disabled={busy} options={[{value:'',label:t('站点默认域名服务器','Site default nameservers'),icon:<Globe2 size={17}/>},...(plugins||[]).map(p=>({value:p.manifest.id,label:p.manifest.name,icon:<PluginIcon driver="wasm" symbol={p.icon_override||p.manifest.icon} size={17}/>}))]} onValueChange={v=>{if(v!==choice){setChoice(v);invalidate(!!v)}}}/></div>
          {failed?<p className="text-xs text-y-muted">{t('暂时无法获取插件，可使用站点默认 NS 后继续。','Connections unavailable. Site default NS remains available.')}</p>:null}
          {chosen?<form ref={form} key={choice} onSubmit={calculate} onInput={()=>invalidate(true)} className="space-y-4">
            <p className="text-sm text-y-muted">{t('以下设置只用于当前域名的 NS 计算，不会安装或调用第三方服务。请勿输入密码或 API 密钥。','These fields are only for computing NS for this domain. No external service is called. Do not enter passwords or API keys.')}</p>
            {schema?<WasmPluginFields schema={schema} busy={busy} onEdit={()=>invalidate(true)}/>:null}
            <button type="submit" className="button button-quiet" disabled={wait||busy}>{wait?<LoaderCircle className="animate-spin" size={16}/>:<Globe2 size={16}/>} {t('预览 NS','Preview nameservers')}</button>
            {error?<p role="alert" className="text-sm text-y-muted">{error}</p>:null}
            {preview?<div className="plugin-servers" role="status"><strong><Check size={16}/>{domain}</strong>{preview.map(ns=><code key={ns}>{ns}</code>)}<p className="text-xs flex gap-2"><AlertTriangle size={16} className="shrink-0"/>{t('下单即确认此 NS 配置；请先确保指定服务已准备好接收解析。此步骤不自动创建解析记录。','Placing the order confirms this NS configuration. Ensure the service can serve the domain. This does not create DNS records.')}</p></div>:null}
          </form>:null}
        </>}
      </>}
    </div>
  </section>
}
