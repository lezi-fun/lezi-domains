'use client'

import {useEffect,useRef,useState} from 'react'
import {FileUp,LoaderCircle,ShieldCheck,Upload,X} from 'lucide-react'
import {useUi} from '@/components/providers'
import {ChoiceSelect} from '@/components/choice-select'
import axios from '../utils/axios'

const KiB=1024, MiB=KiB*KiB
const cap=(n,upper,legacy)=>Number.isSafeInteger(n)&&n>0?Math.min(n,upper):legacy
const displaySize=n=>n>=MiB?Number((n/MiB).toFixed(2))+' MiB':n>=KiB?Number((n/KiB).toFixed(1))+' KiB':n+' B'
const emptySchema={type:'object',properties:{},additionalProperties:false}
export default function PluginUpload({path,wasmPath,wasm,nativeLimit,busy,error,onClose,onSave}) {
  const {t}=useUi()
  const ref=useRef(null)
  const [file,setFile]=useState(null),[advanced,setAdvanced]=useState(false)
  const [id,setId]=useState(''),[name,setName]=useState(''),[version,setVersion]=useState('1.0.0'),[ability,setAbility]=useState('')
  const [side,setSide]=useState({}),[pct,setPct]=useState(null)
  const limits=wasm?.upload_limits
  const max={json:cap(nativeLimit,64*KiB,16*KiB),ldplugin:cap(limits?.package_bytes,32*MiB,4*MiB),wasm:cap(limits?.wasm_bytes,16*MiB,0)}
  const ext=file?.name.split('.').at(-1)?.toLowerCase()
  const raw=ext==='wasm',binary=ext==='ldplugin'||raw
  const sideMax={manifest:cap(limits?.manifest_bytes,16*KiB,16*KiB),admin_schema:cap(limits?.schema_bytes,32*KiB,32*KiB),user_schema:cap(limits?.schema_bytes,32*KiB,32*KiB)}
  let issue=''
  if(file && (!Object.hasOwn(max,ext)||!file.size)) issue=t('请选择非空的 .json、.ldplugin 或 .wasm 文件。','Choose a non-empty .json, .ldplugin or .wasm file.')
  else if(binary && (!wasm || (raw&&!limits?.raw_wasm))) issue=t('当前 API 尚未支持此上传方式。请先更新插件后端。','This upload format is not supported by the active API. Update the backend first.')
  else if(file?.size>max[ext]) issue=t('此格式的大小上限是 ','Size limit for this format: ')+displaySize(max[ext])
  else if(raw&&advanced&&Object.entries(side).some(([k,f])=>f&&(!f.name.toLowerCase().endsWith('.json')||!f.size||f.size>sideMax[k]))) issue=t('附加文件必须是下列大小范围内的非空 JSON。','Sidecar files must be non-empty JSON within the indicated limits.')
  const ready=!!file&&!issue&&(!raw||(advanced?!!(side.manifest&&side.admin_schema):/^[a-z][a-z0-9-]{0,19}$/.test(id)&&id!=='local'&&!!name.trim()&&/^\d{1,5}\.\d{1,5}\.\d{1,5}$/.test(version)&&!!ability))
  useEffect(()=>{const el=ref.current;el.showModal();return()=>el.close()},[])
  function choose(f){
    setFile(f);setSide({});setPct(null);setAdvanced(false);setAbility('');setVersion('1.0.0')
    const stem=(f?.name||'').replace(/\.[^.]+$/,'')
    setName(stem.slice(0,80));setId(stem.toLowerCase().replace(/[^a-z0-9-]/g,'-').slice(0,20))
  }
  function submit(e){
    e.preventDefault();if(!ready||busy)return
    const data=new FormData();data.append('file',file)
    if(raw&&advanced) for(const [k,v] of Object.entries(side)) {if(v)data.append(k,v)}
    if(raw&&!advanced) {
      data.set('manifest',JSON.stringify({schema_version:2,id,name:name.trim(),version,runtime:'wasm',entrypoint:'plugin.wasm',host_api:'2.1.0',capabilities:[ability],permissions:{},config:{admin:'config.schema.json'}}))
      data.set('admin_schema',JSON.stringify(emptySchema))
    }
    setPct(0)
    onSave(()=>axios.post(binary?wasmPath:path,data,{timeout:135000,onUploadProgress:e=>{if(e.total)setPct(Math.min(100,Math.floor(e.loaded/e.total*100)))}}),binary)
  }
  const titles={manifest:'manifest.json',admin_schema:'config.schema.json',user_schema:'user-config.schema.json'}
  return <dialog ref={ref} className="plugin-modal upload-plugin" aria-labelledby="upload-title" onCancel={e=>{e.preventDefault();if(!busy)onClose()}}>
    <form onSubmit={submit}>
      <header><h2 id="upload-title">{t('上传插件','Upload plugin')}</h2><button type="button" disabled={busy} className="icon-button" onClick={onClose} aria-label={t('关闭','Close')}><X size={18}/></button></header>
      <p>{t('选择内置驱动清单、完整插件包，或单独编译的 WASM 模块。安装后默认暂停。','Choose a built-in driver manifest, packaged plugin or compiled WASM module. New installs start paused.')}</p>
      <label className="plugin-file"><FileUp size={28}/><strong>{file?.name||t('选择插件文件','Choose plugin file')}</strong>
        <span>{file?displaySize(file.size):'JSON · LDPLUGIN · WASM'}</span>
        <input type="file" name="file" accept=".json,.ldplugin,.wasm" required disabled={busy} onChange={e=>choose(e.target.files[0]||null)}/></label>
      <small className="upload-limits">JSON ≤ {displaySize(max.json)}{wasm&&' · LDPLUGIN ≤ '+displaySize(max.ldplugin)}{limits?.raw_wasm&&' · WASM ≤ '+displaySize(max.wasm)}</small>
      {raw && limits?.raw_wasm && <section className="raw-options"><h3>{t('模块说明','Module details')}</h3>
        <div className="upload-modes" role="group" aria-label={t('清单来源','Manifest source')}>{[false,true].map(v=><button key={String(v)} type="button" aria-pressed={advanced===v} disabled={busy} onClick={()=>setAdvanced(v)}>{v?t('开发者清单','Developer manifest'):t('简单模块','Simple module')}</button>)}</div>
        {advanced?<>{Object.keys(titles).map(k=><label key={k}>{titles[k]} · ≤ {displaySize(sideMax[k])}{k==='user_schema'?' ('+t('可选','optional')+')':''}
          <input disabled={busy} type="file" name={k} accept=".json" required={k!=='user_schema'} onChange={e=>setSide({...side,[k]:e.target.files[0]||null})}/></label>)}
          <small>{t('按作者提供的清单和结构安装；授权仍需另行审核。','Use the author’s manifest and schemas. Permissions require a separate approval.')}</small></>:<>
          <label>{t('插件名称','Plugin name')}<input required disabled={busy} maxLength={80} value={name} onChange={e=>setName(e.target.value)}/></label>
          <div className="raw-ids"><label>{t('插件 ID','Plugin ID')}<input required disabled={busy} maxLength={20} value={id} spellCheck={false} onChange={e=>setId(e.target.value)} placeholder="my-plugin"/></label>
          <label>{t('版本','Version')}<input required disabled={busy} maxLength={17} value={version} onChange={e=>setVersion(e.target.value)} placeholder="1.0.0"/></label></div>
          <label htmlFor="module-ability">{t('模块用途','Module capability')}</label><ChoiceSelect id="module-ability" required disabled={busy} value={ability} onValueChange={setAbility} options={[{value:'dns.nameservers',label:t('计算 NS','Calculate nameservers')},{value:'plugin.task',label:t('手动任务','Manual task')}]}/>
          <small>{t('仅适用于无参数、无宿主权限的 Lezi ABI 模块。需要配置字段、个人使用或宿主能力时，选择开发者清单。','For Lezi ABI modules without settings or host access. Choose Developer manifest for configuration fields, personal use or host capabilities.')}</small></>}
      </section>}
      {binary&&<p className="plugin-note"><ShieldCheck size={16}/>{t('安装只验证模块，不会运行或授予权限。','Installation validates the module without executing it or granting access.')}</p>}
      {(issue||error)&&<p role="alert">{issue||error}</p>}
      {busy&&<div className="upload-status" role="status"><progress max="100" value={pct??undefined}/><small>{pct===100?t('传输完成，正在等待服务端校验…','Transferred. Waiting for server validation…'):t('正在上传','Uploading')+(pct==null?'…':' '+pct+'%')}</small></div>}
      <footer><button type="button" disabled={busy} onClick={onClose} className="button button-quiet">{t('取消','Cancel')}</button><button disabled={!ready||busy} className="button button-primary">{busy?<LoaderCircle size={16} className="animate-spin"/>:<Upload size={16}/>} {t('安装插件','Install plugin')}</button></footer>
    </form>
  </dialog>
}
