'use client'

import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, useMount, useI18n, useToast } from '@/features/hooks'
import axios from '../utils/axios'
import { Ticket, Check, Info } from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function Coupons(props) {
  const { t, locale } = useI18n()
  const toast = useToast()
  const couponCode = useBox('')
  const applying = useBox(false)
  const loadingHistory = useBox(true)
  const usageHistory = useBox([])
  useMount(async () => {
    await fetchUsageHistory()
  })
  const applyCoupon = async () => {
    applying.value = true
    try {
      const response = await axios.post('/api/coupons/apply', {
        code: couponCode.value.trim().toUpperCase(),
      })
      toast.success(response.data.message + '\n' + response.data.benefit_applied, 4000)
      couponCode.value = ''
      await fetchUsageHistory()
    } catch (error) {
      const errorData = error.response?.data
      let errorMessage = errorData?.error || 'Failed to apply coupon'

      // 处理时间相关的错误，显示本地时间
      if (errorData?.reason === 'coupon_not_yet_valid' && errorData?.valid_from) {
        const validFrom = new Date(errorData.valid_from)
        errorMessage += `\nThis coupon will be available after ${validFrom.toLocaleString(locale.value)}`
      } else if (errorData?.reason === 'coupon_expired' && errorData?.valid_until) {
        const validUntil = new Date(errorData.valid_until)
        errorMessage += `\nThis coupon expired on ${validUntil.toLocaleString(locale.value)}`
      } else if (errorData?.reason) {
        errorMessage += `\n${errorData.reason}`
      }
      toast.error(errorMessage)
    } finally {
      applying.value = false
    }
  }
  const fetchUsageHistory = async () => {
    loadingHistory.value = true
    try {
      const response = await axios.get('/api/coupons/my-usage')
      usageHistory.value = response.data.usages ?? []
    } catch (error) {
      console.error('Failed to fetch usage history:', error)
    } finally {
      loadingHistory.value = false
    }
  }
  const formatType = (type) => {
    const types = {
      quota_increase: t('coupon.quotaIncrease'),
      percentage: t('coupon.percentageOff'),
      fixed: t('coupon.fixedDiscount'),
    }
    return types[type] || type
  }
  const formatDate = (dateString) => {
    return new Date(dateString).toLocaleString(locale.value, {
      year: 'numeric',
      month: 'short',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
    })
  }
  const getBadgeClass = (type) => {
    const classes = {
      quota_increase: 'y-chip-mint',
      percentage: 'y-chip-info',
      fixed: 'y-chip-info',
    }
    return classes[type] || 'y-chip'
  }
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('uiUser.coupons.eyebrow')}
          title={t('uiUser.coupons.title')}
          description={t('uiUser.coupons.description')}
        />
        <section className="y-panel">
          <div className="y-panel-header">
            <h2 className="y-h3">{t('uiUser.coupons.redeemTitle')}</h2>
          </div>
          <form
            onSubmit={($event) => {
              $event.preventDefault()
              applyCoupon($event)
            }}
            className="space-y-4 px-5 py-5"
          >
            <div className="y-field">
              <label htmlFor="coupon-code" className="y-field-label">
                {t('uiUser.coupons.codeLabel')}
              </label>
              <div className="flex flex-col gap-2 sm:flex-row">
                <label className="input input-bordered flex min-w-0 items-center gap-3 sm:flex-1">
                  <Ticket size={18} strokeWidth={1.5} className="shrink-0 text-y-faint" />
                  <input
                    id="coupon-code"
                    type="text"
                    placeholder={t('coupon.placeholder')}
                    autoComplete="off"
                    autoCapitalize="characters"
                    spellCheck="false"
                    disabled={applying.value}
                    value={couponCode.value ?? ''}
                    onChange={($event) => {
                      couponCode.value = $event.currentTarget.value
                    }}
                    className={
                      'min-w-0 grow bg-transparent font-mono uppercase tracking-wide outline-none placeholder:normal-case placeholder:tracking-normal focus-visible:outline-none'
                    }
                  />
                </label>
                <button
                  type="submit"
                  disabled={!couponCode.value || applying.value}
                  className="btn btn-primary gap-1.5 px-6"
                >
                  {applying.value ? (
                    <span className="loading loading-spinner loading-sm" />
                  ) : (
                    <Check size={16} strokeWidth={1.5} />
                  )}{' '}
                  {t('uiUser.coupons.redeem')}
                </button>
              </div>
              <span className="y-field-hint">{t('uiUser.coupons.caseHint')}</span>
            </div>
            <div className="y-inset flex items-start gap-3 px-4 py-3 text-sm text-y-muted">
              <Info size={16} strokeWidth={1.5} className="mt-0.5 shrink-0 text-y-info" />
              <span>{t('coupon.infoText')}</span>
            </div>
          </form>
        </section>
        <section className="y-panel">
          <div className="y-panel-header">
            <h2 className="y-h3">{t('uiUser.coupons.historyTitle')}</h2>
            {usageHistory.value.length > 0 ? (
              <span className="y-chip font-mono">
                {t('uiUser.coupons.usedCount', usageHistory.value.length)}
              </span>
            ) : null}
          </div>
          {loadingHistory.value ? (
            <YLoader label={t('uiUser.common.loading')} />
          ) : usageHistory.value.length === 0 ? (
            <EmptyState
              title={t('uiUser.coupons.emptyTitle')}
              description={t('uiUser.coupons.emptyDesc')}
            />
          ) : (
            <div className="overflow-x-auto">
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>{t('coupon.code')}</th>
                    <th>{t('coupon.type')}</th>
                    <th>{t('coupon.benefit')}</th>
                    <th>{t('coupon.usedAt')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(usageHistory.value ?? []).map((usage) => (
                    <tr key={usage.id}>
                      <td data-label={t('coupon.code')} className="whitespace-nowrap font-mono text-[13px] font-medium">
                        {usage.coupon?.code}
                      </td>
                      <td data-label={t('coupon.type')} className="whitespace-nowrap">
                        <span className={clsx(getBadgeClass(usage.coupon?.discount_type))}>
                          {formatType(usage.coupon?.discount_type)}
                        </span>
                      </td>
                      <td data-label={t('coupon.benefit')} className="text-y-text">{usage.benefit_applied}</td>
                      <td data-label={t('coupon.usedAt')} className="whitespace-nowrap font-mono text-[13px] text-y-muted">
                        {formatDate(usage.used_at)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      </div>
    </>
  )
})
