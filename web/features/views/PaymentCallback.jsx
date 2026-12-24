'use client'

import { observer } from 'mobx-react-lite'
import { useBox, useMount, useRoute, useRouter, useI18n, useCurrency } from '@/features/hooks'
import { ArrowRight, CircleX } from 'lucide-react'
import axios from '../utils/axios'
import YLoader from '../components/brand/YLoader'
import StatusDot from '../components/ui/StatusDot'
export default observer(function PaymentCallback(props) {
  const { t } = useI18n()
  const route = useRoute()
  const router = useRouter()
  const { formatPrice } = useCurrency()
  const processing = useBox(true)
  const success = useBox(false)
  const errorMessage = useBox('')
  const orderInfo = useBox(null)
  const retryCount = useBox(0)
  const maxRetries = 5
  useMount(async () => {
    // 检查路由参数
    const orderId = route.query.order_id
    if (!orderId) {
      errorMessage.value = 'Invalid payment callback'
      processing.value = false
      return
    }

    // 延迟一下，给后端回调处理时间
    await new Promise((resolve) => setTimeout(resolve, 2000))

    // 查询订单状态
    await checkOrderStatus(orderId)
  })
  const checkOrderStatus = async (orderId) => {
    try {
      const response = await axios.get(`/api/orders/${orderId}`)
      orderInfo.value = response.data
      if (orderInfo.value.status === 'paid') {
        success.value = true
      } else if (orderInfo.value.status === 'pending' && retryCount.value < maxRetries) {
        // 订单还在处理中，等待一下再查询
        retryCount.value++
        await new Promise((resolve) => setTimeout(resolve, 2000))
        await checkOrderStatus(orderId)
        return
      } else if (orderInfo.value.status === 'pending' && retryCount.value >= maxRetries) {
        // 重试次数超限
        success.value = false
        errorMessage.value = 'Payment is still processing. Please check your order status later.'
      } else {
        success.value = false
        errorMessage.value = `Payment was ${orderInfo.value.status}`
      }
    } catch (error) {
      console.error('Failed to check order status:', error)
      success.value = false
      errorMessage.value = error.response?.data?.error || 'Failed to verify payment status'
    } finally {
      processing.value = false
    }
  }
  const goToDomains = () => {
    router.push('/domains')
  }
  const goToOrders = () => {
    router.push('/orders')
  }
  const goToHome = () => {
    router.push('/')
  }
  return (
    <>
      <section className="y-container flex min-h-[calc(100vh-4rem)] items-center justify-center py-14 sm:py-16">
        <div className="w-full max-w-lg">
          {processing.value ? (
            <div className="y-panel px-6 py-12 text-center sm:px-10">
              <YLoader size={44} className="!py-0" />
              <p className="y-eyebrow mt-6">{t('uiPublic.payment.eyebrow')}</p>
              <h1 className="y-h2 mt-3">{t('uiPublic.payment.processingTitle')}</h1>
              <p className="mt-2 text-[15px] leading-6 text-y-muted">
                {t('uiPublic.payment.processingDesc')}
              </p>
            </div>
          ) : success.value ? (
            <div className="y-panel p-6 sm:p-8">
              <StatusDot tone="ok" label={t('uiPublic.payment.successStatus')} />
              <h1 className="y-h2 mt-4">{t('uiPublic.payment.successTitle')}</h1>
              <p className="mt-2 text-[15px] leading-6 text-y-muted">
                {t('uiPublic.payment.successDesc')}
              </p>
              <div className="y-mint-soft mt-6 rounded-lg border px-5 py-4">
                <p className="y-label">{t('uiPublic.payment.domain')}</p>
                <p className="y-domain mt-1.5 text-lg">{orderInfo.value?.full_domain}</p>
              </div>
              <dl
                className={
                  'mt-4 grid grid-cols-1 divide-y divide-y-line rounded-lg border border-y-line sm:grid-cols-2 sm:divide-x sm:divide-y-0'
                }
              >
                <div className="px-5 py-4">
                  <dt className="y-label">{t('uiPublic.payment.orderNumber')}</dt>
                  <dd className="mt-1.5 break-all font-mono text-sm text-y-text">
                    {orderInfo.value?.order_number}
                  </dd>
                </div>
                <div className="px-5 py-4">
                  <dt className="y-label">{t('uiPublic.payment.amountPaid')}</dt>
                  <dd className="mt-1.5 font-mono text-sm text-y-text">
                    {formatPrice(orderInfo.value?.final_price || 0)}
                  </dd>
                </div>
              </dl>
              <div className="mt-8 flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
                <button
                  type="button"
                  onClick={goToOrders}
                  className="btn btn-outline"
                >
                  {t('uiPublic.payment.viewOrders')}
                </button>
                <button
                  type="button"
                  onClick={goToDomains}
                  className="btn btn-primary gap-1.5"
                >
                  {t('uiPublic.payment.viewDomains')} <ArrowRight size={16} strokeWidth={1.5} />
                </button>
              </div>
            </div>
          ) : (
            <div className="y-panel p-6 sm:p-8">
              <StatusDot tone="danger" label={t('uiPublic.payment.failedStatus')} />
              <h1 className="y-h2 mt-4">{t('uiPublic.payment.failedTitle')}</h1>
              <div className="y-danger-soft mt-6 flex items-start gap-3 rounded-lg border px-5 py-4">
                <CircleX size={18} strokeWidth={1.5} className="mt-0.5 shrink-0 text-y-danger-text" />
                <p className="text-sm leading-6 text-y-danger-text">
                  {errorMessage.value || t('uiPublic.payment.failedDesc')}
                </p>
              </div>
              {orderInfo.value ? (
                <div className="mt-4 rounded-lg border border-y-line px-5 py-4">
                  <p className="y-label">{t('uiPublic.payment.orderNumber')}</p>
                  <p className="mt-1.5 break-all font-mono text-sm text-y-text">
                    {orderInfo.value.order_number}
                  </p>
                  {orderInfo.value.full_domain ? (
                    <p className="y-domain mt-1 text-sm text-y-muted">{orderInfo.value.full_domain}</p>
                  ) : null}
                  <p className="mt-3 text-sm text-y-muted">{t('uiPublic.payment.retryHint')}</p>
                </div>
              ) : null}
              <div className="mt-8 flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
                <button
                  type="button"
                  onClick={goToHome}
                  className="btn btn-ghost"
                >
                  {t('uiPublic.backHome')}
                </button>
                <button
                  type="button"
                  onClick={goToOrders}
                  className="btn btn-primary gap-1.5"
                >
                  {t('uiPublic.payment.viewOrders')} <ArrowRight size={16} strokeWidth={1.5} />
                </button>
              </div>
            </div>
          )}
        </div>
      </section>
    </>
  )
})
