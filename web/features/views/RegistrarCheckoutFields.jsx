'use client'
import {useEffect,useId,useRef,useState} from 'react'
import {Check,ChevronRight,ClipboardList,Globe2,Info,ShieldCheck} from 'lucide-react'
import {useUi} from '@/components/providers'
import WasmPluginFields,{configFromForm,schemaFields} from './WasmPluginFields'
import CheckoutRecordTemplate from './CheckoutRecordTemplate'
import {recordProblems, validSchemaFormat} from './provider-checkout-validation'
import './registrar-checkout.css'

const invalidEvent='feok-provider-checkout-invalid'
const isRecordProfile=root=>root?.registrar_protocol==='freedns-v1'
const fieldFormatValid=(field,value)=>field.type==='array' ? value.every(v=>validSchemaFormat(v,field.items.format)):validSchemaFormat(value,field.format)

function inspect(root,form) {
  const schema=root?.registrar_schema
  const definitions=schema?schemaFields(schema):[]
  const errors=Object.create(null)
  if(!definitions||isRecordProfile(root)&&!definitions.some(d=>['apex_ipv4','apex_ipv6'].includes(d.key)))return {errors,ready:false,completed:0,total:0,problem:'schema',fields:null}
  const input=form?new FormData(form):new FormData()
  if(!form)for(const {key} of definitions)input.set(key,'')
  const typed=Object.create(null)
  for(const {key,field,required} of definitions){
    const narrow={type:'object',properties:{[key]:field},additionalProperties:false,required:required?[key]:[]}
    const parsed=configFromForm(narrow,input)
    if(!parsed)errors[key]=!input.get(key)&&required?'required':'invalid'
    else if(Object.hasOwn(parsed,key)){
      if(!fieldFormatValid(field,parsed[key]))errors[key]='format'
      typed[key]=parsed[key]
    }
  }
  let groupReady=true
  if(isRecordProfile(root)){
    const group=recordProblems(typed,definitions.map(f=>f.key))
    Object.assign(errors,group.errors)
    groupReady=group.validAddress
  }
  const required=definitions.filter(d=>d.required)
  const total=required.length+Number(isRecordProfile(root))
  const completed=required.filter(d=>Object.hasOwn(typed,d.key)&&!errors[d.key]).length+Number(isRecordProfile(root)&&groupReady)
  const fields=schema?configFromForm(schema,input):{}
  const ready=Boolean(fields)&&!Object.keys(errors).length&&groupReady
  return {errors,groupReady,completed,total,ready,problem:!fields&&!Object.keys(errors).length?'size':undefined,fields:ready?fields:null}
}

export function registrarSelection(root,form) {
  if (!root?.registrar_digest) return undefined
  if(root.registrar_schema&&!form)return null
  const check=inspect(root,form)
  if(!check.ready||!check.fields){
    form?.dispatchEvent(new Event(invalidEvent))
    return null
  }
  return {digest:root.registrar_digest,fields:check.fields}
}

export default function RegistrarCheckoutFields({root,formRef,busy}) {
  const {t}=useUi(),id=useId()
  const [draft,setDraft]=useState(()=>inspect(root,null)),[touched,setTouched]=useState({}),[attempted,setAttempted]=useState(false)
  const frame=useRef(0)
  const schema=root?.registrar_schema
  const definitions=schema&&schemaFields(schema)
  const records=isRecordProfile(root)
  const addressKeys=(definitions||[]).filter(d=>['apex_ipv4','apex_ipv6'].includes(d.key)).map(d=>d.key)
  const addressLabel=addressKeys.length===1?(addressKeys[0]==='apex_ipv4'?'IPv4 (A)':'IPv6 (AAAA)'):t('IPv4 或 IPv6','IPv4 or IPv6')
  const addressRequirement=t('至少提供一个公网 ','Provide at least one public ')+addressLabel+t(' 地址。',' address.')
  const templateNote=addressKeys.length===1?t('此服务商仅支持此地址类型；@ 指根域。示例地址仅展示格式。','This provider supports this address type only. @ is the root. Examples show the format only.'):t('A 与 AAAA 可任选或同时填写；@ 指根域。示例地址仅用于展示格式。','Use A, AAAA or both; @ is the root. Example addresses show the format only.')
  const sync=()=>{if(formRef.current&&!busy)setDraft(inspect(root,formRef.current))}
  const onEdit=()=>{cancelAnimationFrame(frame.current);frame.current=requestAnimationFrame(sync)}
  useEffect(()=>{
    const form=formRef.current
    if(!form)return
    const invalid=()=>{
      const result=inspect(root,form)
      setDraft(result);setAttempted(true)
      requestAnimationFrame(()=>{
        const key=Object.keys(result.errors)[0]
        const target=key?(form.querySelector('[data-field="'+key+'"] [aria-invalid=true]')||form.querySelector('[data-field="'+key+'"] :is(input:not([type=hidden]),textarea,[role=combobox])')):form.querySelector('.provider-field :is(input:not([type=hidden]),textarea,[role=combobox])')
        if(target){
          target.focus({preventScroll:true})
          target.scrollIntoView({block:'nearest',behavior:matchMedia('(prefers-reduced-motion: reduce)').matches?'instant':'smooth'})
        }else form.scrollIntoView({block:'center'})
      })
    }
    form.addEventListener(invalidEvent,invalid)
    setDraft(inspect(root,form))
    return()=>{form.removeEventListener(invalidEvent,invalid);cancelAnimationFrame(frame.current)}
  },[root?.registrar_digest,schema,formRef])
  if (!root?.registrar_digest) return null
  const errorMessage=code=>({
    required:t('请完成此必填项目。','Complete this required field.'),
    invalid:t('请核对格式、允许值或长度。','Check the format, permitted values or length.'),
    format:t('请按所要求的 IP 地址或主机名格式填写。','Use the required IP address or hostname format.'),
    ipv4_public:t('请输入有效的公网 IPv4 地址，不能使用内网、保留或示例地址。','Enter a valid public IPv4 address, not a private, reserved or example address.'),
    ipv6_public:t('请输入有效的公网 IPv6 地址，不能使用内网、保留或示例地址。','Enter a valid public IPv6 address, not a private, reserved or example address.'),
    txt_invalid:t('TXT 不超过 255 字节，不能含首尾空白或控制字符。','TXT must be at most 255 bytes, without surrounding whitespace or control characters.'),
  })[code]||t('请核对此字段。','Review this field.')
  const shownErrors=Object.fromEntries(Object.entries(draft.errors).filter(([key])=>attempted||touched[key]).map(([key,code])=>[key,errorMessage(code)]))
  const progress=draft.total?Math.min(100,100*draft.completed/draft.total):draft.ready?100:0
  const presentation=records?{
    apex_ipv4:{record:'A',oneOf:true,placeholder:'203.0.113.10',description:t('指向网站或服务器的公网 IPv4 地址。','Public IPv4 address of your site or server.')},
    apex_ipv6:{record:'AAAA',oneOf:true,placeholder:'2001:db8::10',description:t('支持 IPv6 的服务器公网地址。','Public IPv6 address of your server.')},
    apex_txt:{record:'TXT',placeholder:t('输入文本或验证内容','Enter text or verification value'),description:t('用于域名验证等用途，按需填写。','Use for verification or other text records as needed.')},
  }:{}
  return <section className="y-panel provider-checkout" aria-labelledby={id}>
    <div className="provider-checkout-header">
      <span className="provider-header-icon" aria-hidden><ClipboardList size={22} strokeWidth={1.6}/></span>
      <div className="provider-header-main"><h2 id={id} className="y-h3">{t('服务商注册资料','Provider registration details')}</h2>
        <p>{root.provider_name||root.provider} · {t('仅在确认注册时提交给服务商。','Sent to the provider when registration is fulfilled.')}</p>
      </div>
      {definitions&&<span className={'provider-ready'+(draft.ready?' ready':'')} role="status">{draft.ready?<><Check size={14} aria-hidden/>{t('资料就绪','Ready')}</>:t('待完成','To complete')}</span>}
    </div>
    {(schema||records)?<form className="provider-checkout-form" ref={formRef} onSubmit={e=>e.preventDefault()}
      onInput={onEdit} onChange={onEdit} onBlur={e=>{const key=e.target.closest?.('[data-field]')?.dataset.field;if(key)setTouched(v=>({...v,[key]:true}));onEdit()}} noValidate>
      {definitions ? <>
        <div className="provider-requirements" aria-label={records?t('初始解析记录要求','Initial DNS record requirements'):t('资料填写要求','Registration requirements')}>
          <div className="provider-requirements-top">
            <span className="provider-requirements-icon" aria-hidden>{records?<Globe2 size={19} strokeWidth={1.6}/>:<ShieldCheck size={19} strokeWidth={1.6}/>}</span>
            <div className="provider-requirements-text">
              <h3>{records?t('初始解析记录','Initial DNS records'):t('填写注册资料','Registration information')}</h3>
              <p>{records?addressRequirement+t('确认后将用这些记录注册并配置本站 DNS。',' Your confirmed records will be used to register and configure DNS.'):t('按服务商声明填写需要的字段，可选内容不填写也可以。','Complete the provider’s declared requirements. Optional fields may be left blank.')}</p>
            </div>
          </div>
          {draft.total>0&&<div className="provider-progress-row"><span>{t('必填项目','Required items')}</span><b>{draft.completed}/{draft.total}</b><div className="provider-progress" role="progressbar" aria-valuemin={0} aria-valuemax={draft.total} aria-valuenow={draft.completed} aria-label={t('已完成必填项目','Completed required items')}><i style={{width:progress+'%'}}/></div></div>}
          {records&&<p className={'provider-template-note'+(attempted&&!draft.groupReady?' error':'')} role={attempted&&!draft.groupReady?'alert':undefined}><Info size={15} aria-hidden/> {attempted&&!draft.groupReady?t('至少填写一项有效的公网 ','Enter at least one valid public ')+addressLabel+t(' 地址。',' address.'):templateNote}</p>}
        </div>
        <div className={'provider-fields'+(records?' provider-record-fields':'')}>
          {records?<CheckoutRecordTemplate definitions={definitions} presentation={presentation} errors={shownErrors} busy={busy} onEdit={onEdit}/>:<WasmPluginFields schema={schema} busy={busy} checkout errors={shownErrors} onEdit={onEdit}/>}
        </div>
        {attempted&&draft.problem==='size'&&<p className="provider-error-message" role="alert">{t('提交的资料超出允许大小，请精简后重试。','The submitted information is too large. Shorten it and try again.')}</p>}
        <div className="provider-footer-note"><ShieldCheck size={16} aria-hidden/><span>{t('填写不会立即发起注册；请核对订单后再确认。','Entering details does not register a domain. Review the order before confirming.')}</span><ChevronRight size={15} aria-hidden/></div>
      </>:<p className="provider-error-message" role="alert">{t('无法读取服务商表单，请刷新后重试。','The provider form could not be read. Refresh and try again.')}</p>}
    </form>:<p className="provider-no-fields">{t('此服务商不需要额外资料。','This provider needs no additional fields.')}</p>}
  </section>
}
