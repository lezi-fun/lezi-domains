'use client'
import {useId} from 'react'
import {useUi} from '@/components/providers'
import WasmPluginFields,{configFromForm,schemaFields} from './WasmPluginFields'

export function registrarSelection(root,form) {
  if (!root?.registrar_digest) return undefined
  const fields=root.registrar_schema ? (form && configFromForm(root.registrar_schema,new FormData(form))) : {}
  if(root.registrar_protocol==="freedns-v1" && !fields?.apex_ipv4 && !fields?.apex_ipv6)return null
  return fields ? {digest:root.registrar_digest,fields} : null
}

export default function RegistrarCheckoutFields({root,formRef,busy}) {
  const {t}=useUi(),id=useId()
  if (!root?.registrar_digest) return null
  const schema=root.registrar_schema
  return <section className="y-panel" aria-labelledby={id}>
    <div className="y-panel-header"><div><h2 id={id} className="y-h3">{t('服务商注册资料','Provider registration details')}</h2>
      <p className="text-sm text-y-muted">{root.provider_name||root.provider} · {(root.registrar_protocol==='freedns-v1' ? t('至少填写一个公网 IPv4 或 IPv6 地址；TXT 可选。确认后将用这些记录注册并配置本站 DNS。','Enter at least one public IPv4 or IPv6 address, with optional TXT. These records will be used at registration and on the hosted zone.') : t('仅在确认注册时交给服务商。','Sent to the provider only when registration is fulfilled.'))}</p>
    </div></div>
    {schema?<form className="plugin-form space-y-3 p-5" ref={formRef} onSubmit={e=>e.preventDefault()}>
      {schemaFields(schema)?<WasmPluginFields schema={schema} busy={busy}/>:<p role="alert">{t('无法读取服务商表单，请刷新后重试。','The provider form could not be read. Refresh and try again.')}</p>}
    </form>:<p className="px-5 pb-4 text-sm text-y-muted">{t('此服务商不需要额外资料。','This provider needs no additional fields.')}</p>}
  </section>
}
