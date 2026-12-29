'use client'

import { SharedText, usePreview } from '@/components/shared-element'
import { Fragment,useRef } from 'react'
import RegistrarCheckoutFields,{registrarSelection} from './RegistrarCheckoutFields'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import {
  useBox,
  derived,
  useMount,
  useRoute,
  useRouter,
  useI18n,
  useCurrency,
  useToast,
  useSiteConfigStore,
} from '@/features/hooks'
import axios from '../utils/axios'
import { ArrowLeft, Globe, CheckCircle2, XCircle } from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import YLoader from '../components/brand/YLoader'
export default observer(function DomainCheckout(props) {
  const registrarForm=useRef(null)
  const route = useRoute()
  const search = usePreview('search')
  const preview = search && search.label === route.query.subdomain && search.rootId === Number(route.query.root_domain_id)
    ? search.fullDomain : undefined
  const router = useRouter()
  const toast = useToast()
  const { t, locale } = useI18n()
  const { formatPrice } = useCurrency()
  const siteConfigStore = useSiteConfigStore()
  const loading = useBox(true)
  const calculating = useBox(false)
  const creating = useBox(false)
  const subdomain = useBox('')
  const rootDomainId = useBox(null)
  const rootDomain = useBox(null)
  const years = useBox(1)
  const isLifetime = useBox(false)
  const couponCode = useBox('')
  const priceInfo = useBox(null)
  const couponError = useBox('')

  // 支付通道未开通且订单需付款时禁用支付（优惠码抵到 0 的订单仍可完成）
  const paymentUnavailable = derived(
    () =>
      siteConfigStore.loaded && !siteConfigStore.paymentConfigured && (priceInfo.value?.final_price || 0) >= 0.01,
  )
  const fullDomain = derived(() => {
    return rootDomain.value ? `${subdomain.value}.${rootDomain.value.domain}` : ''
  })
  useMount(async () => {
    // 从路由获取参数
    subdomain.value = route.query.subdomain || ''
    rootDomainId.value = parseInt(route.query.root_domain_id || '0')
    if (!subdomain.value || !rootDomainId.value) {
      toast.error('Invalid domain information')
      router.push('/')
      return
    }
    await fetchRootDomain()
    await calculatePrice()
    loading.value = false
  })
  const fetchRootDomain = async () => {
    try {
      const response = await axios.get('/api/public/root-domains')
      const domains = response.data.root_domains || []
      rootDomain.value = domains.find((d) => d.id === rootDomainId.value)
      if (!rootDomain.value) {
        throw new Error('Root domain not found')
      }
    } catch (error) {
      console.error('Failed to fetch root domain:', error)
      toast.error('Failed to load domain information')
      router.push('/')
    }
  }

  // 辅助函数：将错误消息中的 RFC3339 时间转换为本地时间
  const convertTimeInErrorMessage = (message) => {
    if (!message) return message

    // 匹配 RFC3339 格式的时间字符串，如 "2026-02-17T00:00:00Z" 或 "2026-02-17T00:00:00+08:00"
    const rfc3339Pattern = /(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2}))/g
    return message.replace(rfc3339Pattern, (match) => {
      try {
        const date = new Date(match)
        return date.toLocaleString(locale.value)
      } catch (e) {
        return match
      }
    })
  }
  const calculatePrice = async () => {
    calculating.value = true
    couponError.value = ''
    try {
      const payload = {
        root_domain_id: rootDomainId.value,
        years: isLifetime.value ? 0 : years.value,
        is_lifetime: isLifetime.value,
      }
      if (couponCode.value && couponCode.value.trim() !== '') {
        payload.coupon_code = couponCode.value.trim()
      }
      const response = await axios.post('/api/orders/calculate', payload)
      priceInfo.value = response.data

      // 显示优惠券错误信息（如果有）
      if (response.data.coupon_error) {
        couponError.value = convertTimeInErrorMessage(response.data.coupon_error)
      } else if (couponCode.value && !response.data.coupon_applied) {
        couponError.value = 'Coupon could not be applied'
      }
    } catch (error) {
      console.error('Failed to calculate price:', error)
      let errorMsg = error.response?.data?.error || 'Failed to calculate price'

      // 尝试从错误信息中提取时间并转换为本地时间
      errorMsg = convertTimeInErrorMessage(errorMsg)
      couponError.value = errorMsg

      // 如果有优惠券错误，重新计算不带优惠券的价格
      if (couponCode.value) {
        couponCode.value = ''
        await calculatePrice()
      }
    } finally {
      calculating.value = false
    }
  }
  const applyCoupon = async () => {
    if (!couponCode.value || couponCode.value.trim() === '') {
      couponError.value = 'Please enter a coupon code'
      return
    }
    await calculatePrice()
  }
  const createOrderAndPay = async () => {
    if (creating.value) return
    creating.value = true
    try {
      // 创建订单
      const orderPayload = {
        subdomain: subdomain.value,
        root_domain_id: rootDomainId.value,
        years: isLifetime.value ? 0 : years.value,
        is_lifetime: isLifetime.value,
      }
      if (couponCode.value?.trim() && (rootDomain.value?.is_free || priceInfo.value?.coupon_applied)) {
        orderPayload.coupon_code = couponCode.value.trim()
      }
      const registrar=registrarSelection(rootDomain.value,registrarForm.current)
      if(registrar===null){registrarForm.current?.reportValidity();toast.error(locale.value==='zh-CN'?'请填写并核对服务商要求的资料。':'Review the required provider fields.');return}
      if(registrar)orderPayload.registrar=registrar
      if(rootDomain.value?.is_free){
        await axios.post('/api/domains',{subdomain:subdomain.value,root_domain_id:rootDomainId.value,...(registrar?{registrar}:{}),...(orderPayload.coupon_code?{coupon_code:orderPayload.coupon_code}:{})})
        router.push('/domains');return
      }
      const orderResponse = await axios.post('/api/orders', orderPayload)
      const order = orderResponse.data.order

      // 如果总价接近 0（< 0.01），直接标记为免费订单
      // 使用 < 0.01 而不是 === 0 来处理浮点精度问题和小额折扣
      if (order.final_price < 0.01) {
        // 直接标记订单为已支付
        await axios.post(`/api/payments/${order.id}/complete-free`)
        // 跳转到支付成功页面
        router.push(`/payment/success?order_id=${order.id}`)
        return
      }

      // 发起支付
      const paymentResponse = await axios.post(`/api/payments/${order.id}/initiate`)
      const redirectURL = paymentResponse.data.redirect_url

      // 跳转到支付页面
      window.location.href = redirectURL
    } catch (error) {
      console.error('Failed to create order:', error)
      const errorData = error.response?.data
      if (errorData?.code === 'email_not_verified') {
        toast.error(t('authEmail.claim.notVerified'), 6000)
      } else if (error.response?.status === 403 && errorData?.required_level) {
        toast.error(`${errorData.error} (required: ${errorData.required_level}, yours: ${errorData.your_level})`)
      } else {
        toast.error(errorData?.error || 'Failed to create order')
      }
    } finally {
      creating.value = false
    }
  }
  const goBack = () => {
    router.push('/')
  }
  return (
    <>
      <div className="y-page">
        {loading.value && !preview ? (
          <YLoader label={t('uiUser.common.loading')} />
        ) : (
          <Fragment>
            <div className="space-y-4">
              <button
                type="button"
                onClick={goBack}
                className={
                  'inline-flex items-center gap-1.5 text-sm text-y-muted transition-colors hover:text-y-text'
                }
              >
                <ArrowLeft size={16} strokeWidth={1.5} /> {t('uiUser.checkout.back')}
              </button>
              <PageHeader
                eyebrow={t('uiUser.checkout.eyebrow')}
                title={t('uiUser.checkout.title')}
                description={t('uiUser.checkout.description')}
              />
            </div>
            <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_360px] lg:items-start">
              <div className="space-y-6">
                <section className="y-panel flex items-center gap-4 px-5 py-5">
                  <span className="y-icon-tile">
                    <Globe size={20} strokeWidth={1.5} />
                  </span>
                  <div className="min-w-0">
                    <p className="y-domain text-xl">
                      <SharedText name="search-domain">{fullDomain.value || preview}</SharedText>
                    </p>
                    <p className="mt-1 min-h-5 text-sm text-y-muted">
                      {!loading.value && (rootDomain.value?.description || t('uiUser.checkout.premium'))}
                    </p>
                  </div>
                </section>
                <RegistrarCheckoutFields key={rootDomain.value?.registrar_digest || rootDomainId.value} root={rootDomain.value} formRef={registrarForm} busy={creating.value}/>
                {loading.value ? <YLoader label={t('uiUser.common.loading')} /> : <>
                {!rootDomain.value?.is_free && <section className="y-panel">
                  <div className="y-panel-header">
                    <h2 className="y-h3">{t('uiUser.checkout.termTitle')}</h2>
                    <span className="font-mono text-sm text-y-muted">
                      {isLifetime.value
                        ? t('uiUser.checkout.lifetime')
                        : t('uiUser.checkout.yearsCount', years.value)}
                    </span>
                  </div>
                  <div className="space-y-5 px-5 py-5">
                    <div className="y-field">
                      <span className="y-field-label">{t('uiUser.checkout.yearsLabel')}</span>
                      <div
                        role="radiogroup"
                        aria-label={t('uiUser.checkout.yearsLabel')}
                        className="grid grid-cols-5 gap-2 sm:grid-cols-10"
                      >
                        {(
                          Array.from(
                            {
                              length: 10,
                            },
                            (_, i) => i + 1,
                          ) ?? []
                        ).map((n) => (
                          <button
                            key={n}
                            type="button"
                            role="radio"
                            aria-checked={!isLifetime.value && years.value === n}
                            disabled={isLifetime.value || calculating.value}
                            onClick={($event) => {
                              years.value = n
                              calculatePrice()
                            }}
                            className={clsx(
                              'h-10 rounded-sm border font-mono text-sm transition-colors disabled:cursor-not-allowed disabled:opacity-40',
                              !isLifetime.value && years.value === n
                                ? 'y-mint-soft text-y-mint-text'
                                : 'border-y-line bg-y-bg text-y-muted hover:border-y-line-strong hover:text-y-text',
                            )}
                          >
                            {n}
                          </button>
                        ))}
                      </div>
                      <span className="y-field-hint">{t('uiUser.checkout.yearsHint')}</span>
                    </div>
                    {rootDomain.value?.lifetime_price ? (
                      <label className="y-inset flex cursor-pointer items-start gap-3 px-4 py-3">
                        <input
                          type="checkbox"
                          checked={Boolean(isLifetime.value)}
                          onChange={($event) => {
                            isLifetime.value = $event.currentTarget.checked
                            calculatePrice($event)
                          }}
                          className="checkbox checkbox-sm mt-0.5"
                        />
                        <span>
                          <span className="block text-sm font-medium text-y-text">
                            {t('uiUser.checkout.lifetimeTitle')}
                          </span>
                          <span className="block text-xs text-y-muted">
                            {t('uiUser.checkout.lifetimeHint')}
                          </span>
                        </span>
                      </label>
                    ) : null}
                  </div>
                </section>}
                <section className="y-panel">
                  <div className="y-panel-header">
                    <h2 className="y-h3">{t('uiUser.checkout.couponTitle')}</h2>
                    <span className="text-xs text-y-faint">{t('uiUser.checkout.optional')}</span>
                  </div>
                  <div className="space-y-3 px-5 py-5">
                    <div className="flex flex-col gap-2 sm:flex-row">
                      <input
                        type="text"
                        placeholder={t('uiUser.checkout.couponPlaceholder')}
                        autoComplete="off"
                        autoCapitalize="characters"
                        spellCheck="false"
                        aria-label={t('uiUser.checkout.couponTitle')}
                        value={couponCode.value ?? ''}
                        onKeyUp={($event) => {
                          if ($event.key !== 'Enter') return
                          applyCoupon($event)
                        }}
                        onChange={($event) => {
                          couponCode.value = $event.currentTarget.value
                        }}
                        className={
                          'input input-bordered w-full min-w-0 font-mono sm:flex-1 uppercase placeholder:normal-case'
                        }
                      />
                      <button
                        type="button"
                        disabled={calculating.value}
                        onClick={applyCoupon}
                        className="btn btn-outline px-6"
                      >
                        {calculating.value ? (
                          <span className="loading loading-spinner loading-sm" />
                        ) : (
                          <span>{t('uiUser.checkout.apply')}</span>
                        )}
                      </button>
                    </div>
                    {priceInfo.value?.coupon_applied ? (
                      <div className="alert alert-success text-sm">
                        <CheckCircle2 size={18} strokeWidth={1.5} className="text-y-mint-text" />
                        <span>
                          {t('uiUser.checkout.couponApplied', {
                            amount: formatPrice(priceInfo.value.discount_amount),
                          })}
                        </span>
                      </div>
                    ) : null}
                    {couponError.value ? (
                      <div className="alert alert-error text-sm">
                        <XCircle size={18} strokeWidth={1.5} />
                        <span>{couponError.value}</span>
                      </div>
                    ) : null}
                  </div>
                </section>
                </>}
              </div>
              {!loading.value && <aside className="y-panel lg:sticky lg:top-20">
                <div className="y-panel-header">
                  <h2 className="y-h3">{t('uiUser.checkout.summary')}</h2>
                  {calculating.value ? <span className="loading loading-spinner loading-xs" /> : null}
                </div>
                <div className="space-y-3 px-5 py-5 text-sm">
                  <div className="flex justify-between gap-4">
                    <span className="text-y-muted">{t('uiUser.checkout.name')}</span>
                    <span title={fullDomain.value} className="min-w-0 truncate text-right font-mono text-y-text">
                      {fullDomain.value}
                    </span>
                  </div>
                  <div className="flex justify-between gap-4">
                    <span className="text-y-muted">{t('uiUser.checkout.term')}</span>
                    <span className="font-mono text-y-text">
                      {isLifetime.value
                        ? t('uiUser.checkout.lifetime')
                        : t('uiUser.checkout.yearsCount', years.value)}
                    </span>
                  </div>
                  <div className="flex justify-between gap-4">
                    <span className="text-y-muted">{t('uiUser.checkout.basePrice')}</span>
                    <span className="font-mono text-y-text">
                      {formatPrice(priceInfo.value?.base_price || 0)}
                    </span>
                  </div>
                  {priceInfo.value?.discount_amount > 0 ? (
                    <div className="flex justify-between gap-4">
                      <span className="text-y-muted">{t('uiUser.checkout.discount')}</span>
                      <span className="font-mono text-y-mint-text">
                        −{formatPrice(priceInfo.value.discount_amount)}
                      </span>
                    </div>
                  ) : null}
                  <div className="y-divider !my-4" />
                  <div className="flex items-baseline justify-between gap-4">
                    <span className="font-medium text-y-text">{t('uiUser.checkout.total')}</span>
                    <span className="font-mono text-3xl font-medium tracking-tight text-y-text">
                      {formatPrice(priceInfo.value?.final_price || 0)}
                    </span>
                  </div>
                  <p className="text-right text-xs text-y-faint">
                    {isLifetime.value ? (
                      <Fragment>{t('uiUser.checkout.oneTime')}</Fragment>
                    ) : (
                      <Fragment>
                        {t('uiUser.checkout.perYear', {
                          price: formatPrice((priceInfo.value?.final_price || 0) / years.value),
                        })}
                      </Fragment>
                    )}
                  </p>
                </div>
                <div className="space-y-2 border-t border-y-line px-5 py-5">
                  {paymentUnavailable.value ? (
                    <div className="alert alert-warning text-sm">
                      <span>{t('uiUser.checkout.paymentNotConfigured')}</span>
                    </div>
                  ) : null}
                  <button
                    type="button"
                    disabled={creating.value || !priceInfo.value || paymentUnavailable.value}
                    onClick={createOrderAndPay}
                    className="btn btn-primary w-full"
                  >
                    {creating.value ? (
                      <span className="loading loading-spinner loading-sm" />
                    ) : (
                      <span>{rootDomain.value?.is_free ? (locale.value?.startsWith('zh')?'确认领取':'Confirm claim') : t('uiUser.checkout.pay')}</span>
                    )}
                  </button>
                  <button
                    type="button"
                    onClick={goBack}
                    className="btn btn-ghost w-full"
                  >
                    {t('common.cancel')}
                  </button>
                </div>
              </aside>}
            </div>
          </Fragment>
        )}
      </div>
    </>
  )
})
