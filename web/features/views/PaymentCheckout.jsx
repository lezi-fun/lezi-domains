'use client'

import { useCallback, useEffect, useRef, useState } from 'react'
import { ArrowLeft, ArrowUpRight, CheckCircle2, CreditCard, LoaderCircle, RefreshCw, ShieldCheck } from 'lucide-react'
import { useSearchParams } from 'next/navigation'
import { useUi } from '@/components/providers'
import Link from '@/components/route-link'
import PageHeader from '../components/ui/PageHeader'
import YLoader from '../components/brand/YLoader'
import { confirmDialog } from '../confirm'
import axios from '../utils/axios'
import './payment-checkout.css'
import PaymentQRCode from './PaymentQRCode'

const validOrder = value => /^\d{1,19}$/.test(value || '') && value !== '0'
const validMethod = m => Number.isSafeInteger(m?.id) && m.id > 0 && Number.isSafeInteger(m.amount_minor) && m.amount_minor > 0 && ['CNY', 'USD'].includes(m.currency)
const formatMinor = (minor, currency, language) => Number.isSafeInteger(minor) && ['CNY', 'USD'].includes(currency) ? new Intl.NumberFormat(language, { style: 'currency', currency, currencyDisplay: 'code' }).format(minor / 100) : '—'
// Adapter URLs are independently checked against the server-side approved destination.
// The browser additionally refuses URL schemes which could execute content.
function safeHTTPS(value) {
  try { const u = new URL(value); return u.protocol === 'https:' && !u.username && !u.password ? u.href : null } catch { return null }
}

function PaymentState({ attempt, data, orderId, busy, onQuery, onRefresh }) {
  const { t, language } = useUi()
  const state = attempt.state
  const funds = attempt.funds_received === true || state === 'paid'
  const dns = attempt.dns_synced === true
  const resume = state === 'pending' ? safeHTTPS(attempt.checkout_url) : null
  const label = state === 'paid' ? t('付款已确认', 'Payment confirmed')
    : state === 'closed' ? t('付款已关闭', 'Payment closed')
    : state === 'review' ? t('需要核对', 'Review required') : t('正在确认付款', 'Payment awaiting confirmation')
  return <section className="y-panel payment-state" aria-live="polite">
    <span className="payment-icon" data-state={state}><ShieldCheck size={24} strokeWidth={1.6}/></span>
    <p className="y-eyebrow">{t('服务端支付状态', 'Verified payment status')}</p>
    <h2>{label}</h2>
    <dl>
      <dt>{t('订单', 'Order')}</dt><dd>{data.order_number}</dd>
      <dt>{t('应付金额', 'Amount due')}</dt><dd>{formatMinor(attempt.amount_minor, attempt.currency, language)}</dd>
      <dt>{t('款项', 'Funds')}</dt><dd>{funds ? t('已确认到账', 'Receipt verified') : t('尚未确认', 'Not confirmed')}</dd>
      <dt>{t('域名配置', 'Domain configuration')}</dt><dd>{state === 'paid' && dns ? t('已同步', 'Synchronized') : funds ? t('等待配置或核对', 'Awaiting configuration or review') : t('等待付款', 'Awaiting payment')}</dd>
    </dl>
    <p className="text-sm text-y-muted leading-relaxed">
      {state === 'review' ? t('请联系管理员核对付款，不要重新支付。', 'Contact the administrator to review this payment. Do not pay again.')
        : state === 'closed' ? t('关闭不等于退款，也不会重新发起支付。如曾付款，可核对是否到账；若已到账，请联系管理员处理。', 'Closing is not a refund and does not reopen payment. You can query whether funds have arrived; if confirmed, contact the administrator.')
        : state === 'paid' && dns ? t('可前往域名列表查看服务。', 'Your service is available in the domains list.')
        : t('付款与域名配置是不同步骤。请勿重复创建支付；可以查询现有付款结果。', 'Payment and domain configuration are separate steps. Query the existing payment rather than starting another one.')}
    </p>
    {resume && <PaymentQRCode key={orderId + ":" + resume} orderId={orderId}/>}
    <div className="payment-actions">
      {resume && <a href={resume} referrerPolicy="no-referrer" rel="noreferrer" className="btn btn-primary">{t('继续现有付款', 'Continue existing payment')} <ArrowUpRight size={16}/></a>}
      {['creating','pending','closed'].includes(state) && <button type="button" className="btn btn-outline" disabled={busy} onClick={onQuery}><RefreshCw size={16} className={busy ? 'animate-spin' : ''}/>{t('核对支付结果', 'Query payment')}</button>}
      {state === 'paid' && <Link className="btn btn-primary" href="/domains">{t('我的域名', 'My domains')}</Link>}
      <button type="button" className="btn btn-ghost" onClick={onRefresh} disabled={busy}><RefreshCw size={16}/>{t('刷新订单', 'Refresh order')}</button>
      <Link href="/orders" className="btn btn-ghost">{t('返回订单', 'Back to orders')}</Link>
    </div>
  </section>
}

export default function PaymentCheckout({ processing = false }) {
  const { t, session } = useUi()
  const orderId = useSearchParams().get('order_id')
  if (session?.signedIn === false) {
    const next = `/payment/${processing ? 'processing' : 'checkout'}?order_id=${encodeURIComponent(orderId || '')}`
    return <div className="y-page payment-checkout"><section className="y-panel p-6 space-y-4"><h1 className="y-h2">{t('请先登录','Sign in to continue')}</h1><p className="text-sm text-y-muted">{t('登录后核对自己的订单。','Sign in to review your own order.')}</p><Link className="btn btn-primary" href={'/login?next='+encodeURIComponent(next)}>{t('登录','Sign in')}</Link></section></div>
  }
  if (!session?.signedIn || !session.user?.id) return <YLoader label={t('正在确认登录状态','Checking session')}/>
  // A different account or order must never inherit a previous payment's
  // selection, outstanding result, or checkout URL.
  return <PaymentSession key={`${session.user.id}:${orderId}`} orderId={orderId} processing={processing}/>
}

function PaymentSession({ orderId, processing }) {
  const { t, language } = useUi()
  const [data,setData] = useState(null)
  const [failed,setFailed] = useState(false)
  const [error,setError] = useState('')
  const [selected,setSelected] = useState('')
  const [busy,setBusy] = useState(false)
  const [uncertain,setUncertain] = useState(false)
  const request = useRef(null)
  const action = useRef(false)
  const mounted = useRef(false)
  const load = useCallback(async () => {
    if (!validOrder(orderId)) return null
    request.current?.abort()
    const controller = new AbortController()
    request.current = controller
    setFailed(false)
    try {
      const { data: response } = await axios.get(`/api/payments/${orderId}/methods`, { signal: controller.signal })
      if (controller.signal.aborted) return null
      if (!response || !Array.isArray(response.methods)) throw new Error('Malformed payment response')
      setData(response)
      setSelected(old => response.methods.some(m => validMethod(m) && String(m.id) === old) || (old === 'native' && response.nodeloc) ? old : '')
      return response
    } catch {
      if (!controller.signal.aborted) setFailed(true)
      return null
    }
  }, [orderId])
  useEffect(() => {
    mounted.current = true
    setData(null); setSelected(''); setError(''); setUncertain(false)
    void load()
    return () => { mounted.current = false; request.current?.abort() }
  }, [load])
  // A processing page only refreshes local order state automatically; it is not
  // authorization to create another payment or to poll the merchant indefinitely.
  const attempt = data?.attempt
  useEffect(() => {
    if (!attempt || !['creating','pending'].includes(attempt.state)) return
    const timer = setInterval(() => { if (!action.current && !document.hidden) void load() }, 7000)
    return () => clearInterval(timer)
  }, [attempt?.state, load])

  async function initiate() {
    if (!data || action.current || !selected || data.attempt || uncertain) return
    action.current = true; setBusy(true); setError('')
    try {
      if (selected === 'native' && data.nodeloc) {
        const response = await axios.post(`/api/payments/${orderId}/initiate`)
        if (!mounted.current) return
        const url = safeHTTPS(response.data.redirect_url)
        if (!url) throw new Error('Invalid payment destination')
        window.location.assign(url)
        return
      }
      const method = data.methods.find(m => validMethod(m) && String(m.id) === selected)
      if (!method) return
      const price = formatMinor(method.amount_minor, method.currency, language)
      if (!await confirmDialog(t(`向 ${method.title} 发起 ${price} 的付款？订单金额由服务器锁定。`, `Start payment of ${price} through ${method.title}? The server locks the order amount.`), {title:t('确认支付方式','Confirm payment method')})) return
      if (!mounted.current) return
      const response = await axios.post(`/api/payments/${orderId}/adapter`, {method_id:method.id, amount_minor:method.amount_minor, currency:method.currency})
      if (!mounted.current) return
      if (!response.data?.attempt) throw new Error('Missing attempt')
      // Present the server's recorded checkout URL; don't automatically open a
      // different website after an ambiguous response.
      setData(current => ({...current, attempt: response.data.attempt}))
      const result = await load()
      if (!result?.attempt) setUncertain(true)
    } catch {
      if (!mounted.current) return
      setError(t('未能确认付款请求，请刷新订单核对，避免重复付款。','Unable to confirm the payment request. Refresh this order before trying again.'))
      const result = await load()
      setUncertain(!result)
    } finally { action.current=false; if (mounted.current) setBusy(false) }
  }
  async function query() {
    if (action.current || !data?.attempt) return
    action.current = true; setBusy(true); setError('')
    try {
      const response = await axios.post(`/api/payments/${orderId}/adapter/query`)
      if (mounted.current && response.data?.attempt) setData(current => ({ ...current, attempt:response.data.attempt }))
      if (!await load()) setError(t('未能刷新订单，请稍后重试。', 'Could not refresh the order. Try again later.'))
    } catch { if (mounted.current) { setError(t('支付结果尚未确认，请稍后再核对。','Payment is not yet confirmed. Query again later.')); await load() } }
    finally { action.current=false; if (mounted.current) setBusy(false) }
  }
  async function refresh() {
    if (action.current) return
    if (await load()) { setError(''); setUncertain(false) }
  }
  const options = data?.methods.filter(validMethod) || []
  const terminal = data?.order_status && data.order_status !== 'pending'
  return <div className="y-page payment-checkout">
    <Link href="/orders" className="payment-back"><ArrowLeft size={16}/>{t('返回订单','Back to orders')}</Link>
    <PageHeader eyebrow={t('结账','Checkout')} title={processing ? t('付款进度','Payment progress') : t('选择支付方式','Choose a payment method')} description={t('仅根据服务器记录确认订单及实际应付金额。','Your order and amount are confirmed from server records.')}/>
    {!validOrder(orderId) ? <p role="alert" className="y-panel p-5">{t('订单信息无效。','Invalid order information.')}</p>
      : !data && !failed ? <YLoader label={t('正在读取订单','Loading order')}/>
        : failed ? <div role="alert" className="y-panel p-5 space-y-3"><p>{t('无法读取订单。可能没有访问权限，或服务暂时不可用。','Unable to load this order. Access may be restricted or the service unavailable.')}</p><button className="btn btn-outline" onClick={refresh}>{t('重新读取','Retry')}</button></div>
          : attempt ? <PaymentState orderId={orderId} data={data} attempt={attempt} onQuery={query} onRefresh={refresh} busy={busy}/>
          : processing || terminal ? <div className="y-panel p-5 space-y-3"><p>{t('此页面没有可确认的新支付结果。请查看订单状态。','No new payment receipt is confirmed on this page. Review your order status.')}</p><Link href="/orders" className="btn btn-outline">{t('查看订单','View orders')}</Link></div>
            : <div className="payment-grid">
              <section className="y-panel payment-methods">
                <fieldset disabled={busy || uncertain}>
                  <legend>{t('可用支付方式','Available methods')}</legend>
                  {data.nodeloc_requires_whole && <p className="text-y-muted text-sm">{t('NodeLoc 仅接受整数能量，本单不向下取整。请选择其他支付方式，或取消待付款订单后重新选券。','NodeLoc accepts whole energy only. Choose another method, or cancel the unpaid order and change your coupons.')}</p>}
                  {!data.nodeloc && !options.length && <p className="text-y-muted text-sm">{t('暂时没有可用的支付方式。订单仍保留。','No payment method is available. Your order is retained.')}</p>}
                  {data.nodeloc && <label className="payment-method" data-selected={selected === 'native'}>
                    <input type="radio" name="payment-method" checked={selected === 'native'} onChange={()=>setSelected('native')}/>
                    <CreditCard size={21} strokeWidth={1.6}/><span><strong>NodeLoc</strong><small>{t('使用现有支付通道','Existing payment channel')}</small></span><span>{Number(data.energy).toFixed(2)} {t('能量','energy')}</span>
                  </label>}
                  {options.map(m => <label key={m.id} className="payment-method" data-selected={selected === String(m.id)}>
                    <input type="radio" name="payment-method" checked={selected === String(m.id)} onChange={()=>setSelected(String(m.id))}/>
                    <CreditCard size={21} strokeWidth={1.6}/><span><strong>{m.title}</strong><small>{m.currency}</small></span><span>{formatMinor(m.amount_minor,m.currency,language)}</span>
                  </label>)}
                </fieldset>
                <button type="button" className="btn btn-primary w-full mt-3" disabled={!selected || busy || uncertain} onClick={initiate}>
                  {busy ? <LoaderCircle size={18} className="animate-spin"/> : <ShieldCheck size={18}/>}
                  {t('确认支付方式','Confirm payment method')}
                </button>
                {uncertain && <button type="button" className="btn btn-outline mt-2 w-full" onClick={refresh}>{t('核对订单后继续','Refresh before proceeding')}</button>}
              </section>
              <aside className="y-panel payment-summary"><CheckCircle2 size={22} className="text-y-muted"/><h2>{t('订单摘要','Order summary')}</h2><p className="y-label">{t('订单编号','Order number')}</p><p className="font-mono break-all">{data.order_number}</p><p className="y-label">{t('原订单金额','Original order amount')}</p><p className="text-2xl font-medium tabular-nums">{Number(data.energy).toFixed(2)} <small className="text-sm text-y-muted">{t('能量','energy')}</small></p><p className="text-sm text-y-muted">{t('货币金额按所选通道的服务器报价冻结。','The selected method’s server quote is locked when payment starts.')}</p></aside>
            </div>}
    {error && <div role="alert" className="payment-error">{error}</div>}
  </div>
}
