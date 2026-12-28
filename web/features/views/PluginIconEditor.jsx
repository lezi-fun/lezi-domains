'use client'
import {useEffect,useRef,useState} from 'react'
import {Check,ImagePlus,LoaderCircle,X} from 'lucide-react'
import {PluginIcon} from '@/components/plugin-icon'
import {useUi} from '@/components/providers'
import {useToast} from '../hooks'
import axios from '../utils/axios'

const presets=[
  ['','默认','Default'],['github','GitHub','GitHub'],['nodeloc','NodeLoc','NodeLoc'],
  ['cloudflare','Cloudflare','Cloudflare'],['dnspod','DNSPod','DNSPod'],
  ['fingerprint','指纹','Fingerprint'],['key','钥匙','Key'],['shield','盾牌','Shield'],
  ['globe','地球','Globe'],['network','网络','Network'],['server','服务器','Server'],['cloud','云','Cloud'],
  ['layers','图层','Layers'],['orbit','轨道','Orbit'],['puzzle','拼图','Puzzle'],['code','代码','Code'],['workflow','流程','Workflow'],
]
export default function PluginIconEditor(props) {
  const {t}=useUi(),[open,setOpen]=useState(false)
  return <><button type="button" className="button button-quiet" onClick={()=>setOpen(true)}><ImagePlus size={16}/>{t('设置图标','Edit icon')}</button>
    {open&&<IconPanel {...props} close={()=>setOpen(false)}/>}</>
}
function IconPanel({plugin,path,reload,wasm,close}) {
  const {t}=useUi(),toast=useToast(),ref=useRef(null),seq=useRef(0),guard=useRef(false)
  const [choice,setChoice]=useState(plugin.icon_override||''),[file,setFile]=useState(null),[preview,setPreview]=useState('')
  const [busy,setBusy]=useState(false),[reading,setReading]=useState(false),[error,setError]=useState('')
  const driver=wasm?'wasm':plugin.manifest.driver
  useEffect(()=>{const el=ref.current;el.showModal();return()=>{seq.current++;el.close()}},[])
  useEffect(()=>{if(!file){setPreview('');return}const url=URL.createObjectURL(new Blob([file],{type:'image/png'}));setPreview(url);return()=>URL.revokeObjectURL(url)},[file])
  function preset(v){seq.current++;setReading(false);setChoice(v);setFile(null);setError('')}
  async function png(f){
    if(!f)return
    const n=++seq.current;setReading(true);setFile(null);setError('')
    try{
      if(!f.size||f.size>65536)throw Error()
      const b=new Uint8Array(await f.slice(0,24).arrayBuffer()),dv=new DataView(b.buffer)
      if(b.length!==24||dv.getUint32(0)!==0x89504e47||dv.getUint32(4)!==0x0d0a1a0a||dv.getUint32(12)!==0x49484452||
        !dv.getUint32(16)||!dv.getUint32(20)||dv.getUint32(16)>256||dv.getUint32(20)>256)throw Error()
      if(seq.current===n){setFile(f);setChoice('')}
    }catch{if(seq.current===n)setError(t('请选择不超过 64 KiB、256 × 256 像素的有效 PNG。','Choose a valid PNG up to 64 KiB and 256 × 256 pixels.'))}
    finally{if(seq.current===n)setReading(false)}
  }
  async function save(e){
    e.preventDefault();if(guard.current||reading)return
    guard.current=true;setBusy(true);setError('')
    try{
      const headers=wasm?{'X-Plugin-Digest':plugin.digest}:{}
      if(file)headers['Content-Type']='image/png'
      const {data}=await axios.put(path+'/'+encodeURIComponent(plugin.manifest.id)+'/icon',file||{icon:choice},{headers})
      const fresh=await reload()
      const row=(wasm?fresh?.plugins:fresh)?.find(p=>p.manifest.id===plugin.manifest.id&&(!wasm||p.digest===plugin.digest))
      if(!row||data.id!==row.manifest.id||typeof data.icon_override!=='string'||data.icon_override!==(row.icon_override||'')){
        setError(t('已提交，但尚未核对到新图标。请关闭后刷新。','Submitted, but the new icon could not be verified. Close and refresh.'));return
      }
      toast.success(t('图标已更新','Icon updated'));close()
    }catch(err){const status=err.response?.status
      setError(status===400||status===413||status===415?t('此图标未通过格式或大小校验。','This icon did not pass format or size validation.'):status===409?t('插件版本已变化。关闭并刷新后再试。','Plugin version changed. Close and refresh.'):status===401||status===403?t('需要管理员权限。','Administrator access required.'):t('未确认保存结果，请刷新核对。','Save not confirmed. Refresh to check.'))
    }finally{guard.current=false;setBusy(false)}
  }
  return <dialog className="plugin-modal" ref={ref} aria-label={t('设置图标','Edit icon')} onCancel={e=>{e.preventDefault();if(!busy)close()}}>
    <form onSubmit={save}><header><h2>{t('设置图标','Edit icon')}</h2><button type="button" disabled={busy} className="icon-button" aria-label={t('关闭','Close')} onClick={close}><X size={18}/></button></header>
    <div className="icon-preview"><span className="plugin-logo">{file&&preview?<img src={preview} alt="" width={30} height={30}/>:<PluginIcon symbol={choice||plugin.manifest.icon} driver={driver} size={30}/>}</span><div><strong>{plugin.manifest.name}</strong><small>{t('用户界面预览','User-facing preview')}</small></div></div>
    <div className="symbol-palette" role="group" aria-label={t('内置图标','Bundled icons')}>{presets.map(([v,zh,en])=><button key={v} disabled={busy} type="button" aria-pressed={!file&&choice===v} onClick={()=>preset(v)}>
      <PluginIcon symbol={v||plugin.manifest.icon} driver={driver} size={20}/><small>{t(zh,en)}</small></button>)}</div>
    <label>{t('自定义 PNG 图标','Custom PNG icon')}<input type="file" accept=".png,image/png" disabled={busy} onChange={e=>{const f=e.target.files[0];e.target.value='';void png(f)}}/></label>
    <small>{t('最多 64 KiB，宽高不超过 256 像素；会缩至 64 像素并移除原始元数据。请选择可公开展示的品牌素材。','Up to 64 KiB and 256 × 256 pixels. Saved at up to 64 pixels without original metadata. Use artwork intended for public display.')}</small>
    {error&&<p role="alert">{error}</p>}
    <footer><button type="button" disabled={busy} className="button button-quiet" onClick={close}>{t('取消','Cancel')}</button>
    <button disabled={busy||reading||(!file&&choice===(plugin.icon_override||''))} className="button button-primary">{busy?<LoaderCircle size={16} className="animate-spin"/>:<Check size={16}/>} {t('保存图标','Save icon')}</button></footer></form>
  </dialog>
}
