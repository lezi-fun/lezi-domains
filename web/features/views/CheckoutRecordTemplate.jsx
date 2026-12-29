'use client'
import {useId,useRef,useState} from 'react'
import {Plus,Trash2} from 'lucide-react'
import {ChoiceSelect} from '@/components/choice-select'
import {useUi} from '@/components/providers'

const types={apex_ipv4:'A',apex_ipv6:'AAAA',apex_txt:'TXT'}
const sequence=Object.keys(types)
const ordered=definitions=>sequence.map(key=>definitions.find(d=>d.key===key)).filter(Boolean)

// The protocol declares singleton values, not an unrestricted DNS editor.
// Offer only the actual manifest's record fields; map rows to its existing
// field names with hidden form controls (empty unselected fields are omitted).
export default function CheckoutRecordTemplate({definitions,presentation,errors,busy,onEdit}){
  const {t}=useUi(),prefix=useId()
  const fields=ordered(definitions),nextId=useRef(0),stash=useRef(Object.create(null))
  const [rows,setRows]=useState(()=>{
    const initial=fields.filter(d=>d.required)
    if(!initial.some(d=>d.key==='apex_ipv4'||d.key==='apex_ipv6')){
      const address=fields.find(d=>d.key==='apex_ipv4'||d.key==='apex_ipv6')
      if(address)initial.unshift(address)
    }
    return initial.map(d=>({id:nextId.current++,key:d.key,value:''}))
  })
  const selection=new Set(rows.map(r=>r.key)),available=fields.filter(d=>!selection.has(d.key))
  const update=fn=>{setRows(fn);onEdit?.()}
  const focusValue=id=>requestAnimationFrame(()=>document.getElementById(prefix+'-value-'+id)?.focus({preventScroll:true}))
  function add(){
    if(busy||!available.length)return
    const field=available[0],id=nextId.current++
    update(old=>[...old,{id,key:field.key,value:stash.current[field.key]||''}])
    focusValue(id)
  }
  function remove(row){
    if(busy||rows.length<=1||fields.find(d=>d.key===row.key)?.required)return
    stash.current[row.key]=row.value
    update(old=>old.filter(r=>r.id!==row.id))
  }
  function changeType(row,key){
    if(busy||key===row.key||selection.has(key)||!fields.some(d=>d.key===key))return
    if(fields.find(d=>d.key===row.key)?.required)return
    stash.current[row.key]=row.value
    update(old=>old.map(r=>r.id===row.id?{...r,key,value:stash.current[key]||''}:r))
  }
  function changeValue(row,value){update(old=>old.map(r=>r.id===row.id?{...r,value}:r))}
  return <div className="checkout-record-template">
    {fields.map(({key})=><input key={key} type="hidden" name={key} value={rows.find(row=>row.key===key)?.value??''}/>)}
    {rows.map((row,index)=>{
      const def=fields.find(d=>d.key===row.key)
      if(!def)return null
      const {field,required}=def,meta=presentation[row.key]||{},type=types[row.key]
      const typeId=prefix+'-type-'+row.id,valueId=prefix+'-value-'+row.id,descId=prefix+'-description-'+row.id,errorId=prefix+'-error-'+row.id
      const error=errors[row.key],description=[descId,error?errorId:undefined].filter(Boolean).join(' ')
      const title=field.title || meta.title || type
      return <div key={row.id} className="provider-field checkout-record" data-field={row.key} data-invalid={Boolean(error)||undefined}>
        <div className="checkout-record-top">
          <span className="checkout-record-index">{t('记录','Record')} {String(index+1).padStart(2,'0')}</span>
          <span className={'provider-requirement'+(required||type!=='TXT'?' required':'')}>{required?t('必填','Required'):type==='TXT'?t('可选','Optional'):t('地址组 · 至少一项','Address group · one required')}</span>
          <button type="button" className="checkout-record-remove" aria-label={t('移除记录','Remove record')+' '+type} title={t('移除记录','Remove record')} onClick={()=>remove(row)} disabled={busy||required||rows.length===1}><Trash2 size={16} strokeWidth={1.7} aria-hidden/></button>
        </div>
        <div className="checkout-record-controls">
          <label htmlFor={typeId} className="checkout-record-type"><span>{t('类型','Type')}</span>
            <ChoiceSelect id={typeId} aria-label={t('记录类型','Record type')+' '+(index+1)} value={row.key}
              options={fields.filter(d=>d.key===row.key||!selection.has(d.key)).map(d=>({value:d.key,label:types[d.key]}))}
              onValueChange={key=>changeType(row,key)} disabled={busy||required} className="provider-control"/></label>
          <div className="checkout-record-host"><span>{t('主机名','Name')}</span><span className="checkout-record-apex" title={t('根域名','Root domain')}>@</span></div>
          <label htmlFor={valueId} className="checkout-record-content"><span>{t('记录值','Value')} <small>{type==='A'?'IPv4':type==='AAAA'?'IPv6':'TXT'}</small></span>
            {field.enum ? <ChoiceSelect id={valueId} aria-label={title} value={row.value} options={[
              ...(!required?[{value:'',label:t('未设置','Not set')}]:[]),
              ...field.enum.map((value,index)=>({value:String(index),label:value}))
            ]} onValueChange={value=>changeValue(row,value)} disabled={busy} className="provider-control"
              aria-invalid={Boolean(error)||undefined} aria-describedby={description}/>
              : <input id={valueId} aria-label={title} className="input input-bordered provider-control" value={row.value} onChange={e=>changeValue(row,e.target.value)}
                placeholder={meta.placeholder} autoComplete="off" autoCapitalize="none" spellCheck={false} disabled={busy}
                aria-describedby={description} aria-invalid={Boolean(error)||undefined} aria-required={required} maxLength={32768}/>}
          </label>
        </div>
        <small className="wasm-field-description" id={descId}>{field.description || meta.description}</small>
        {error&&<small className="provider-field-error" id={errorId}>{error}</small>}
      </div>
    })}
    <button type="button" disabled={busy||!available.length} onClick={add} className="checkout-record-add"><Plus size={18} strokeWidth={1.6} aria-hidden/>{t('添加记录','Add record')} <small>{available.length?t('可选类型：','Available: ')+available.map(d=>types[d.key]).join(' / '):t('已添加全部可用类型','All available types added')}</small></button>
  </div>
}
