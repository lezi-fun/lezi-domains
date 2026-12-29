'use client'

import { useEffect, useRef, useState } from 'react'
import { LoaderCircle, QrCode, X } from 'lucide-react'
import { useUi } from '@/components/providers'
import axios from '../utils/axios'

export default function PaymentQRCode({ orderId }) {
  const { t } = useUi()
  const [open, setOpen] = useState(false)
  const [image, setImage] = useState(null)
  const [error, setError] = useState(false)
  const generation = useRef(0)
  useEffect(() => {
    if (!open || !/^\d{1,19}$/.test(orderId) || orderId === '0') return
    const serial = ++generation.current
    const controller = new AbortController()
    let objectURL
    let timer
    async function show() {
      setError(false)
      try {
        const {data,headers} = await axios.get(`/api/payments/${encodeURIComponent(orderId)}/adapter/qr`, {
          signal: controller.signal, responseType: 'blob',
        })
        if (controller.signal.aborted || generation.current !== serial) return
        if (!(data instanceof Blob) || data.type !== 'image/png' || !headers['cache-control']?.includes('no-store') || data.size > 1024 * 1024) throw Error('Invalid QR response')
        objectURL = URL.createObjectURL(data)
        const expiresAt = Number(headers['x-payment-qr-expiry'])
        if (!Number.isSafeInteger(expiresAt) || expiresAt <= Date.now()) throw Error('QR expired')
        setImage(objectURL)
        timer = setTimeout(() => { setImage(null); setError(true); URL.revokeObjectURL(objectURL) }, Math.min(2147483647, expiresAt - Date.now()))
      } catch {
        if (!controller.signal.aborted && generation.current === serial) setError(true)
      }
    }
    setImage(null)
    void show()
    return () => {
      controller.abort()
      clearTimeout(timer)
      if (objectURL) URL.revokeObjectURL(objectURL)
    }
  }, [open, orderId])

  return <section className="w-full min-w-0">
    <button type="button" className="btn btn-outline w-full sm:w-auto" aria-expanded={open} onClick={()=>setOpen(!open)}>
      {open ? <X size={18}/> : <QrCode size={18}/>}
      {open ? t('关闭二维码','Close QR code') : t('扫码支付','Scan to pay')}
    </button>
    {open && <div className="mt-3 space-y-3 rounded-xl border border-[rgb(var(--y-line))] p-4 text-center" aria-live="polite">
      <p className="text-sm text-y-muted">{t('请使用手机相机扫描，打开相同的支付页面。请勿分享此二维码。','Scan with your phone camera to open the same checkout page. Do not share this code.')}</p>
      {error ? <p role="alert" className="text-sm">{t('二维码不可用，请刷新订单。','QR code unavailable. Refresh this order.')}</p>
        : image ? <img src={image} alt={t('当前订单的付款二维码','QR code for this order')} referrerPolicy="no-referrer" className="mx-auto block bg-white" style={{ width:'min(420px, 100%)',height:'auto', imageRendering:'pixelated'}}/>
        : <LoaderCircle className="mx-auto animate-spin text-y-muted" role="status" aria-label={t('生成二维码','Generating QR code')} />}
      <p className="text-xs text-y-muted">{t('扫码或打开支付页面只需选择一种，付款后请核对现有订单。','Use either the QR or the checkout link, not both. Check this existing order after payment.')}</p>
    </div>}
  </section>
}
