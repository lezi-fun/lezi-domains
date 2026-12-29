'use client'

import { useId, useState } from 'react'
import { ChoiceSelect } from '@/components/choice-select'
import { useUi } from '@/components/providers'

const object = v => v !== null && typeof v === 'object' && !Array.isArray(v)
const length = s => Array.from(s).length
const textOK = (v,max) => v === undefined || (typeof v === 'string' && !!v.length && length(v)<=max && !/[<>\p{Cc}\p{Cf}]/u.test(v))
const textInfo = s => textOK(s.title,100) && textOK(s.description,500)
const bounds=(s,lower,upper,lo,hi) => {
  const a=s[lower] === undefined ? lo:s[lower], b=s[upper] === undefined ? hi:s[upper]
  return Number.isSafeInteger(a) && Number.isSafeInteger(b) && a>=lo && b<=hi && a<=b
}
const common = ['type','title','description']
const hasOnly = (o, keys) => Object.keys(o).every(k => keys.includes(k))
const secretKey = /password|secret|token|apikey|privatekey|credential/i

const matches = (v, type) => type === 'integer' ? Number.isSafeInteger(v) : typeof v === type
function scalar(s) {
  if (!object(s) || !textInfo(s)) return false
  let keys=[...common,'enum']
  if (s.type==='string') {
    keys.push('minLength','maxLength','format')
    if(s.format!==undefined&&!['ipv4','ipv6','hostname'].includes(s.format))return false
    if (!bounds(s,'minLength','maxLength',0,1024)) return false
  } else if (s.type==='integer') {
    keys.push('minimum','maximum')
    if (!bounds(s,'minimum','maximum',Number.MIN_SAFE_INTEGER,Number.MAX_SAFE_INTEGER)) return false
  } else if (s.type!=='boolean') return false
  return hasOnly(s,keys) && (s.enum === undefined || (Array.isArray(s.enum) && s.enum.length>=1 && s.enum.length<=40 &&
    new Set(s.enum).size===s.enum.length && s.enum.every(v=>validItem(s,v))))
}
function allowed(s) {
  if (!object(s) || !textInfo(s)) return false
  if (s.type === 'array') return hasOnly(s,[...common,'items','minItems','maxItems']) && bounds(s,'minItems','maxItems',0,32) &&
    s.items?.type === 'string' && scalar(s.items)
  return scalar(s)
}

// Only the settings dialog may opt in. Per-domain input stays non-secret.
export function schemaFields(schema, allowSecrets=false) {
  if (!object(schema) || !textInfo(schema) || schema.type !== 'object' || schema.additionalProperties !== false || !object(schema.properties) ||
      !hasOnly(schema,[...common,'properties','required','additionalProperties'])) return null
  const required = schema.required === undefined ? [] : schema.required
  const entries = Object.entries(schema.properties)
  if (entries.length > 32 || !Array.isArray(required) || new Set(required).size!==required.length || required.some(k => typeof k !== 'string' || !Object.hasOwn(schema.properties,k))) return null
  const fields = []
  for (const [key, field] of entries) {
    if (!/^[A-Za-z][A-Za-z0-9_-]{0,47}$/.test(key) || Object.hasOwn(Object.prototype,key) || key === 'prototype') return null
    if (field?.writeOnly===true) {
      if (!allowSecrets || field.type!=='string' || !textInfo(field) || !bounds(field,'minLength','maxLength',1,2048) ||
        !hasOnly(field,[...common,'writeOnly','minLength','maxLength'])) return null
    } else if (secretKey.test(key.replace(/[_-]/g,'')) || !allowed(field)) return null
    fields.push({key, field, required:required.includes(key)})
  }
  return fields
}
const choicesFor = s => s.enum || (s.type === 'boolean' ? [true,false] : null)
function validItem(s, val) {
  if (!matches(val,s.type) || (s.enum && !s.enum.includes(val))) return false
  if (s.type === 'integer') return val >= (s.minimum ?? Number.MIN_SAFE_INTEGER) && val <= (s.maximum ?? Number.MAX_SAFE_INTEGER)
  return s.type !== 'string' || (length(val) >= (s.minLength ?? 0) && length(val) <= (s.maxLength ?? 1024))
}

export function configFromForm(schema, form, allowSecrets=false) {
  const fields = schemaFields(schema,allowSecrets)
  if (!fields) return null
  const out = Object.create(null)
  for (const {key, field, required} of fields) {
    const raw = form.get(key)
    if (typeof raw !== 'string') return null
    if (raw === '' && !required) continue
    if (field.writeOnly) {
      const n=length(raw)
      if (!raw.trim() || /[\p{Cc}\p{Cf}]/u.test(raw) || n<(field.minLength??1) || n>(field.maxLength??2048) ||
        new TextEncoder().encode(raw).byteLength>2048) return null
      out[key]=raw
      continue
    }
    const choices = choicesFor(field)
    let value
    if (choices) {
      if (!/^(0|[1-9]\d*)$/.test(raw) || Number(raw) >= choices.length) return null
      value = choices[Number(raw)]
    } else if (field.type === 'array') {
      if (form.get('list-mode/'+key)==='json') {
        try { value=JSON.parse(raw) } catch { return null }
        if (!Array.isArray(value)) return null
      } else {
        value = raw === '' ? [] : raw.replace(/\r\n/g,'\n').split('\n')
        if (value.at(-1) === '') value.pop()
      }
      if (value.length < (field.minItems ?? 0) || value.length > (field.maxItems ?? 32) || !value.every(v => validItem(field.items,v))) return null
    } else if (field.type === 'integer') {
      if (!/^-?(0|[1-9]\d*)$/.test(raw)) return null
      value = Number(raw)
    } else value = raw
    if (field.type !== 'array' && !validItem(field,value)) return null
    out[key] = value
  }
  return new TextEncoder().encode(JSON.stringify(out)).byteLength <= 32768 ? out : null
}

function EnumField({id, name, title, field, required, busy,onEdit,descriptionId,invalid,checkout}) {
  const {t} = useUi()
  const [value,setValue] = useState('')
  const options = choicesFor(field).map((choice,i) => ({value:String(i),label:typeof choice === 'boolean'
    ? choice ? t('是','Yes') : t('否','No') : String(choice)}))
  if (!required) options.unshift({value:'',label:t('未设置','Not set')})
  return <>
    <ChoiceSelect id={id} aria-label={title} value={value} options={options} onValueChange={v=>{setValue(v);onEdit?.()}}
      disabled={busy} required={required} aria-invalid={invalid} aria-describedby={descriptionId} className={checkout?'provider-control':undefined} placeholder={t('请选择','Select')} />
    <input type="hidden" name={name} value={value}/>
  </>
}

function ListField({id,name,field,required,busy,descriptionId,onEdit,invalid,checkout}) {
  const {t}=useUi()
  const [mode,setMode]=useState('lines'),[raw,setRaw]=useState(''),[explain,setExplain]=useState(false)
  const opts=field.items.enum
  function switchMode() {
    onEdit?.()
    setExplain(false)
    if (mode==='json') {
      let list
      try {list=JSON.parse(raw || '[]')} catch {setExplain(true);return}
      // Multiline or empty entries cannot round-trip through one-item-per-line.
      if(!Array.isArray(list)||!list.every(v=>typeof v==='string' && !!v && !/[\r\n]/.test(v))){setExplain(true);return}
      setRaw(list.join('\n'));setMode('lines')
    } else {
      const list=raw.split('\n');if(list.at(-1)==='')list.pop()
      setRaw(JSON.stringify(list,null,2));setMode('json')
    }
  }
  return <>
    <textarea id={id} name={name} rows={4} value={raw} onChange={e=>{setRaw(e.target.value);setExplain(false)}} disabled={busy}
      required={required && field.minItems>0} aria-required={required} aria-invalid={invalid} aria-describedby={descriptionId} className={checkout?'textarea textarea-bordered provider-control':undefined}
      spellCheck={false} maxLength={32768} placeholder={mode==='json'?'["a", "b"]':t('每行一项','One item per line')}/>
    <input type="hidden" name={'list-mode/'+name} value={mode}/>
    {explain && <small role="status">{t('请保留 JSON 模式，或将每一项改成不含换行的非空字符串。','Stay in JSON mode, or use non-empty strings without line breaks to convert.')}</small>}
    {opts && <small>{t('可选值：','Allowed values: ')}{opts.join(' · ')}</small>}
    <button type="button" className="text-button" disabled={busy} onClick={switchMode}>{mode==='lines'?t('用 JSON 编辑列表','Edit list as JSON'):t('转回逐行输入','Convert to lines')}</button>
  </>
}

export default function WasmPluginFields({schema, busy,onEdit,allowSecrets=false,checkout=false,presentation={},errors={}}) {
  const {t} = useUi()
  const prefix = useId()
  const fields = schemaFields(schema,allowSecrets)
  if (!fields) return <p role="alert">{t('该配置包含不支持或敏感的字段，无法安全显示。','Cannot render this unsupported or sensitive configuration.')}</p>
  return <>
    {!fields.length && <p>{t('不需要额外参数。','No additional settings required.')}</p>}
    {fields.map(({key,field,required},i) => {
      const id = prefix + '-field-' + i
      const meta = presentation[key] || {}
      const title = meta.title || field.title || key
      const error = errors[key]
      const descriptionId = field.description || meta.description || meta.hint ? id + '-desc' : undefined
      const errorId = error ? id+'-error' : undefined
      const describedBy = [descriptionId,errorId].filter(Boolean).join(' ') || undefined
      const invalid=Boolean(error)||undefined
      const control=checkout?'input input-bordered provider-control':undefined
      const kind=meta.type || (choicesFor(field)?t('选项','Select'):field.format==='ipv4'?'IPv4':field.format==='ipv6'?'IPv6':field.format==='hostname'?t('主机名','Hostname'):field.type==='array'?t('列表','List'):field.type==='integer'?t('整数','Number'):t('文本','Text'))
      return <div className={'y-field wasm-field'+(checkout?' provider-field':'')} data-field={key} data-invalid={invalid} key={key}>
        {checkout ? <div className="provider-field-top">
          <div className="provider-field-title">
            <span className="provider-kind" data-record={meta.record||undefined}>{meta.record ? <><strong>{meta.record}</strong><span className="provider-host">@</span></> : kind}</span>
            <label htmlFor={id}>{title}</label>
          </div>
          <span className={'provider-requirement'+(required||meta.oneOf?' required':'')}>{required?t('必填','Required'):meta.oneOf?t('至少一项','One of group'):t('可选','Optional')}</span>
        </div>:<label htmlFor={id}>{title}{required && <span aria-hidden="true"> *</span>}</label>}
        {field.writeOnly ? <input id={id} name={key} type="password" required={required} disabled={busy}
            autoComplete="new-password" autoCapitalize="none" spellCheck={false} maxLength={2048} aria-describedby={describedBy}
            aria-invalid={invalid} className={control} placeholder={t('密钥 · 加密保存，不回显','Secret · encrypted, never prefilled')}/>
          : choicesFor(field) ? <EnumField id={id} name={key} title={title} field={field} required={required} busy={busy} onEdit={onEdit} descriptionId={describedBy} invalid={invalid} checkout={checkout}/>
          : field.type === 'array' ? <ListField id={id} name={key} field={field} required={required} busy={busy} descriptionId={describedBy} onEdit={onEdit} invalid={invalid} checkout={checkout}/>
          : field.type === 'integer' ? <input id={id} name={key} type="number" required={required} disabled={busy}
            step="1" min={field.minimum} max={field.maximum} aria-describedby={describedBy} aria-invalid={invalid} className={control} inputMode="numeric" autoComplete="off" placeholder={meta.placeholder || (checkout?t('输入数值','Enter a number'):undefined)}/>
          : <input id={id} name={key} type="text" disabled={busy} required={required && field.minLength > 0}
            aria-required={required} aria-describedby={describedBy} aria-invalid={invalid} className={control} autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder={meta.placeholder ?? (field.format==='ipv4'?'192.0.2.1':field.format==='ipv6'?'2001:db8::1':field.format==='hostname'?'example.net':checkout?t('输入内容','Enter a value'):undefined)} maxLength={32768}/>}
        {descriptionId && <small id={descriptionId} className="wasm-field-description">{meta.description||field.description}{meta.hint&&<> {meta.hint}</>}</small>}
        {error && <small id={errorId} className="provider-field-error">{error}</small>}
      </div>
    })}
  </>
}
