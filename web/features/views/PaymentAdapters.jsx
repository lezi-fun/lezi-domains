'use client'

import { useCallback, useEffect, useRef, useState } from 'react'
import { CreditCard, LoaderCircle, LockKeyhole, Plus, ShieldCheck, X } from 'lucide-react'
import { useUi } from '@/components/providers'
import { useToast } from '../hooks'
import { confirmDialog } from '../confirm'
import axios from '../utils/axios'
import { wasmFailure } from './WasmPlugins'
import './payment-checkout.css'

const path = '/api/admin/payment-adapters'
const positiveInteger = value => /^\d{1,7}$/.test(String(value)) && Number(value) > 0 && Number(value) <= 1000000

export default function PaymentAdapters({ wasm }) {
  const { t, session } = useUi()
  const toast = useToast()
  const [data,setData] = useState(null)
  const [failed,setFailed] = useState(false)
  const [editing,setEditing] = useState(null)
  const [busy,setBusy] = useState(false)
  const [error,setError] = useState('')
  const guard = useRef(false)
  const [confirm,setConfirm] = useState(false)
  const dialog = useRef(null)
  const load = useCallback(async (signal) => {
    setFailed(false)
    try {
      const { data } = await axios.get(path,{signal})
      if (!signal?.aborted) {
        if (!Array.isArray(data.methods)) throw Error('invalid payment adapters')
        setData(data.methods)
      }
      return true
    } catch {
      if (!signal?.aborted) setFailed(true)
      return false
    }
  }, [])
  useEffect(()=>{
    const controller = new AbortController()
    setData(null); void load(controller.signal)
    return ()=>controller.abort()
  }, [load,session?.user?.id])
  useEffect(()=>{
    if (!editing || !dialog.current) return
    const el = dialog.current
    el.showModal()
    return ()=>el.close()
  },[editing])
  const packages = (wasm?.data?.plugins || []).filter(p=>p.manifest?.capabilities?.includes('backend.payment'))
  function open(pkg,existing=null) {
    setError(''); setConfirm(false); setEditing({pkg,existing})
  }
  async function save(event) {
    event.preventDefault()
    if (guard.current || !editing || !confirm) return
    const f = new FormData(event.currentTarget)
    const {pkg} = editing
    if (!positiveInteger(f.get('rate_num')) || !positiveInteger(f.get('rate_den'))) {setError(t('请输入有效正整数比例。','Enter a valid positive integer rate.'));return}
    const secret = String(f.get('secret') || '')
    if (!secret) return
    const payload = { plugin_id:pkg.manifest.id, digest:pkg.digest, title:String(f.get('title')).trim(),
      merchant:String(f.get('merchant')).trim(), currency:String(f.get('currency')),
      rate_num:Number(f.get('rate_num')), rate_den:Number(f.get('rate_den')), secret }
    guard.current=true; setBusy(true); setError('')
    try {
      await axios.post(path,payload)
      setEditing(null)
      if(await load()) toast.success(t('支付配置已保存','Payment configuration saved'))
      else toast.error(t('服务已接受请求，但配置列表未能刷新。','The service accepted the request, but the configuration list could not refresh.'))
    } catch(e) { setError(wasmFailure(e,t,true)); await load() }
    finally { guard.current=false; setBusy(false) }
  }
  async function disable(method) {
    if (guard.current) return
    guard.current=true; setBusy(true)
    try {
      if(!await confirmDialog(t('暂停后不再向新订单提供此通道；历史订单仍按原配置版本核对。此操作不退款。','Pause this method for new orders. Existing orders retain their original configuration for verification. This does not refund payments.'), {title:method.title}))return
      await axios.post(path+'/'+method.id+'/disable')
      if(await load()) toast.success(t('已暂停新付款','New payments paused'))
    } catch(e) { toast.error(wasmFailure(e,t,true)); await load() }
    finally { guard.current=false; setBusy(false) }
  }

  return <section className="wasm-section" aria-labelledby="payment-adapters-heading">
    <header className="wasm-section-title"><span className="wasm-emblem"><CreditCard size={20}/></span><div>
      <h2 id="payment-adapters-heading">{t('支付适配器','Payment adapters')}</h2>
      <p>{t('由本站创建订单、冻结报价、核对到账，再开通域名。插件通过已授权的上游接口处理支付。','The host creates orders, locks quotes, verifies funds and provisions domains. The plugin connects to approved payment endpoints.')}</p>
    </div></header>
    {failed ? <div role="alert" className="plugin-notice">{t('暂时无法读取支付配置。','Unable to load payment configurations.')} <button onClick={()=>load()} className="text-button">{t('重试','Retry')}</button></div>
      : !data ? <div role="status" className="plugin-notice">{t('正在读取支付配置…','Loading payment configurations…')}</div>
        : <div className="plugin-grid">
          {data.map(m=>{
            const pkg = packages.find(p=>p.manifest.id===m.plugin_id && p.digest===m.digest)
            return <article key={m.id} className="y-panel plugin-card" aria-label={m.title}>
              <header><span className="plugin-logo"><CreditCard size={22}/></span><div className="min-w-0"><h2>{m.title}</h2><span className="plugin-version">{m.currency} · #{m.id}</span></div></header>
              <div className="plugin-meta"><span>{m.enabled?t('已启用','Enabled'):t('已暂停','Paused')}</span><code>{m.plugin_id}</code></div>
              <p>{t('商户','Merchant')}: {m.merchant}</p>
              <p>{t('每能量折合最小货币单位：','Minor currency units per energy: ')}{m.rate_num}/{m.rate_den}</p>
              <p className="flex items-center gap-2 text-sm text-y-muted"><LockKeyhole size={14}/>{t('凭据仅可写入','Write-only credentials')}</p>
              <details className="wasm-info"><summary>{t('版本绑定','Package version')}</summary><code className="break-all">{m.digest}</code></details>
              <footer>
                {pkg && <button type="button" className="button button-quiet" onClick={()=>open(pkg,m)} disabled={busy}>{t('新建配置版本','New configuration version')}</button>}
                {m.enabled && <button type="button" className="button button-quiet" onClick={()=>disable(m)} disabled={busy}>{t('暂停','Pause')}</button>}
              </footer>
            </article>
          })}
          {packages.filter(p=>!data.some(m=>m.enabled && m.plugin_id===p.manifest.id && m.digest===p.digest)).map(pkg=><article key={pkg.manifest.id} className="y-panel plugin-card">
            <header><span className="plugin-logo"><CreditCard size={22}/></span><div><h2>{pkg.manifest.name}</h2><span className="plugin-version">WASM · {pkg.manifest.version}</span></div></header>
            <p>{t('配置商户凭据及报价比例，在付款页面提供此通道。','Configure merchant credentials and a quote rate to offer this checkout method.')}</p>
            <footer><button type="button" className="button button-quiet" onClick={()=>open(pkg)} disabled={busy || !wasm?.data?.can_encrypt}><Plus size={16}/>{t('配置支付','Configure payment')}</button></footer>
          </article>)}
          {!data.length && !packages.length && <div className="plugin-notice">{t('暂无支付插件。请先上传支持 backend.payment 的 WASM 插件包。','No payment plugin installed. Upload a WASM package with backend.payment first.')}</div>}
        </div>}
    {editing && <dialog ref={dialog} className="plugin-modal payment-adapter-dialog" aria-labelledby="payment-adapter-title" onCancel={e=>{e.preventDefault();if(!busy)setEditing(null)}}>
      <form onSubmit={save}>
        <header><h2 id="payment-adapter-title">{t('配置支付适配器','Configure payment adapter')}</h2><button className="icon-button" type="button" disabled={busy} onClick={()=>setEditing(null)} aria-label={t('关闭','Close')}><X size={20}/></button></header>
        <p className="plugin-summary"><ShieldCheck size={16}/>{editing.pkg.manifest.name} · WASM {editing.pkg.manifest.version}</p>
        <p className="text-sm text-y-muted">{t('新版本将取代此插件现有的活动配置；旧订单仍保留原有配置版本。','The new version replaces the plugin’s current active method. Existing orders retain their original version.')}</p>
        <div className="payment-adapter-fields">
          <label>{t('显示名称','Display name')}<input className="input input-bordered" name="title" maxLength={64} required defaultValue={editing.existing?.title || editing.pkg.manifest.name}/></label>
          <label>{t('商户标识','Merchant identifier')}<input className="input input-bordered" name="merchant" required maxLength={96} defaultValue={editing.existing?.merchant || ''} spellCheck={false}/></label>
          <label>{t('币种','Currency')}<select className="select select-bordered" name="currency" defaultValue={editing.existing?.currency || 'CNY'}><option value="CNY">CNY · {t('人民币','Chinese yuan')}</option><option value="USD">USD · {t('美元','US dollar')}</option></select></label>
          <label>{t('换算比例：分子（最小货币单位）','Rate numerator (minor currency units)')}<input className="input input-bordered" type="number" min="1" max="1000000" step="1" name="rate_num" required defaultValue={editing.existing?.rate_num ?? 100}/></label>
          <label>{t('换算比例：分母（能量）','Rate denominator (energy)')}<input className="input input-bordered" type="number" min="1" max="1000000" step="1" name="rate_den" required defaultValue={editing.existing?.rate_den ?? 1}/></label>
          <p className="text-xs text-y-muted">{t('例如 25 / 2：2 能量折合 25 分（0.25 元）。最终付款金额由服务端计算。','Example 25 / 2: 2 energy corresponds to 25 minor units (0.25 currency units). The server computes the final amount.')}</p>
          <label>{t('商户密钥（仅写入）','Merchant secret (write only)')}<input className="input input-bordered" type="password" name="secret" autoComplete="new-password" required minLength={32} maxLength={2048} spellCheck={false}/></label>
        </div>
        <div className="plugin-warning payment-permission-review">
          <h3>{t('审查支付接口及权限','Review payment endpoints and permissions')}</h3>
          <p>{t('此配置允许创建支付并对上游查询结果验签。密钥应由宿主加密保存。请核对插件包摘要和上游地址。','This authorizes payment creation and verification of upstream payment results. The merchant secret is encrypted by the host. Verify the package digest and destinations.')}</p>
          {editing.pkg.manifest.backend?.callback_verification==='guest' && <p className="text-sm">{t('可读取此次回调正文及指定签名并自行验签；不能读取商户密钥或决定发货。','May verify the callback body and designated signature; cannot read merchant keys or authorize fulfillment.')}</p>}
          <dl className="payment-adapter-endpoints">{Object.entries(editing.pkg.manifest.backend?.endpoints || {}).map(([k,v])=><div key={k}><dt>{k}</dt><dd>{String(v)}</dd></div>)}</dl>
          <code className="break-all">{editing.pkg.digest}</code>
          <label className="payment-permission-agree"><input type="checkbox" className="checkbox checkbox-sm" checked={confirm} onChange={e=>setConfirm(e.target.checked)} required/>{t('我已核对并授权此插件版本及付款通道。','I reviewed and authorize this package version and payment method.')}</label>
        </div>
        {error && <p role="alert" className="payment-error">{error}</p>}
        <footer><button type="button" className="button button-quiet" disabled={busy} onClick={()=>setEditing(null)}>{t('取消','Cancel')}</button><button type="submit" className="button button-primary" disabled={busy || !confirm}>{busy?<LoaderCircle size={16} className="animate-spin"/>:<LockKeyhole size={16}/>} {t('保存并启用新版本','Save and enable new version')}</button></footer>
      </form>
    </dialog>}
  </section>
}
