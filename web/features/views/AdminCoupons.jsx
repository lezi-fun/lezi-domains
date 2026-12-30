'use client'

import { CampaignFields,payloadRules } from './CouponWallet'
import { confirmDialog } from '@/features/confirm'

import { ChoiceSelect } from '@/components/choice-select'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, useMount, toNumber, useI18n, useToast, Dynamic } from '@/features/hooks'
import axios from '../utils/axios'
import { Plus, Pencil, Trash2, X, Repeat, ArrowUp, Percent, Coins, Ticket } from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import StatusDot from '../components/ui/StatusDot'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function AdminCoupons(props) {
  const { t, locale } = useI18n()
  const toast = useToast()
  const coupons = useBox([])
  const loading = useBox(true)
  const showCreateModal = useBox(false)
  const showEditModal = useBox(false)
  const submitting = useBox(false)
  const editingCoupon = useBox(null)

  // 时区转换辅助函数：将UTC时间字符串转换为本地时间字符串（用于datetime-local输入）
  const toLocalDatetimeString = (utcDateString) => {
    if (!utcDateString) return null
    const date = new Date(utcDateString)
    // 获取本地时间的各个部分
    const year = date.getFullYear()
    const month = String(date.getMonth() + 1).padStart(2, '0')
    const day = String(date.getDate()).padStart(2, '0')
    const hours = String(date.getHours()).padStart(2, '0')
    const minutes = String(date.getMinutes()).padStart(2, '0')
    return `${year}-${month}-${day}T${hours}:${minutes}`
  }

  // 时区转换辅助函数：将本地时间字符串（来自datetime-local输入）转换为UTC ISO字符串
  const toUTCString = (localDatetimeString) => {
    if (!localDatetimeString) return null
    // datetime-local 返回的格式类似 "2024-01-01T12:00"
    // 创建Date对象时，它会被当作本地时间
    const date = new Date(localDatetimeString)
    return date.toISOString()
  }
  const form = useBox({
    code: '',
    description: '',
    discount_type: 'quota_increase',
    discount_value: null,
    quota_increase: 1,
    max_uses: 0,
    valid_from: null,
    valid_until: null,
    is_active: true,
    is_reusable: false,
  })
  useMount(async () => {
    await fetchCoupons()
  })
  const fetchCoupons = async () => {
    loading.value = true
    try {
      const response = await axios.get('/api/admin/coupons')
      coupons.value = response.data.coupons
    } catch (error) {
      console.error('Failed to fetch coupons:', error)
    } finally {
      loading.value = false
    }
  }
  const handleSubmit = async () => {
    submitting.value = true
    try {
      const payload = {
        ...form.value, rules:payloadRules(form.value),
        code: form.value.code.toUpperCase(),
        // 将本地时间转换为UTC时间
        valid_from: toUTCString(form.value.valid_from),
        valid_until: toUTCString(form.value.valid_until),
      }
      if (showEditModal.value) {
        await axios.put(`/api/admin/coupons/${editingCoupon.value.id}`, payload)
        toast.success(t('coupon.updateSuccess'))
      } else {
        await axios.post('/api/admin/coupons', payload)
        toast.success(t('coupon.createSuccess'))
      }
      closeModal()
      await fetchCoupons()
    } catch (error) {
      toast.error(error.response?.data?.error || t('admin.operationFailed'))
    } finally {
      submitting.value = false
    }
  }
  const editCoupon = (coupon) => {
    editingCoupon.value = coupon
    form.value = {
      rules:coupon.rules||{},
      code: coupon.code,
      description: coupon.description || '',
      discount_type: coupon.discount_type,
      discount_value: coupon.discount_value,
      quota_increase: coupon.quota_increase || 1,
      max_uses: coupon.max_uses || 0,
      // 将UTC时间转换为本地时间填充表单
      valid_from: toLocalDatetimeString(coupon.valid_from),
      valid_until: toLocalDatetimeString(coupon.valid_until),
      is_active: coupon.is_active,
      is_reusable: coupon.is_reusable || false,
    }
    showEditModal.value = true
  }
  const confirmDelete = async (coupon) => {
    if (await confirmDialog(t('coupon.deleteConfirm'))) {
      try {
        await axios.delete(`/api/admin/coupons/${coupon.id}`)
        toast.success(t('coupon.deleteSuccess'))
        await fetchCoupons()
      } catch (error) {
        toast.error(error.response?.data?.error || t('admin.operationFailed'))
      }
    }
  }
  const closeModal = () => {
    showCreateModal.value = false
    showEditModal.value = false
    editingCoupon.value = null
    form.value = {
      code: '',
      description: '',
      discount_type: 'quota_increase',
      discount_value: null,
      quota_increase: 1,
      max_uses: 0,
      valid_from: null,
      valid_until: null,
      is_active: true,
      is_reusable: false,
    }
  }
  const formatType = (type) => {
    const types = {
      quota_increase: 'admin.quotaIncrease',
      percentage: 'admin.percentage',
      fixed: 'admin.fixed',
    }
    return types[type] ? t(types[type]) : type
  }
  const couponTypeIcon = (type) =>
    ({
      quota_increase: ArrowUp,
      percentage: Percent,
      fixed: Coins,
    })[type] || Ticket
  const formatValue = (coupon) => {
    switch (coupon.discount_type) {
      case 'quota_increase':
        return t('admin.valueDomains', {
          n: coupon.quota_increase,
        })
      case 'percentage':
        return `${coupon.discount_value}%`
      case 'fixed':
        return `${coupon.discount_value} ${locale.value?.startsWith('zh')?'能量':'energy'}`
      default:
        return '-'
    }
  }
  const formatDate = (dateString) => {
    return new Date(dateString).toLocaleString(locale.value, {
      year: 'numeric',
      month: 'short',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
    })
  }
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('uiAdmin2.eyebrow')}
          title={t('uiAdmin2.coupons.title')}
          description={t('uiAdmin2.coupons.description')}
          actions={
            <>
              <button
                type="button"
                onClick={($event) => {
                  showCreateModal.value = true
                }}
                className="btn btn-primary gap-1.5"
              >
                <Plus size={16} strokeWidth={1.5} /> {t('uiAdmin2.coupons.create')}
              </button>
            </>
          }
        />
        <section className="y-panel">
          {loading.value ? (
            <YLoader label={t('uiAdmin2.loading')} />
          ) : coupons.value.length === 0 ? (
            <EmptyState
              title={t('uiAdmin2.coupons.emptyTitle')}
              description={t('uiAdmin2.coupons.emptyDescription')}
            >
              <button
                type="button"
                onClick={($event) => {
                  showCreateModal.value = true
                }}
                className="btn btn-outline btn-sm gap-1.5"
              >
                <Plus size={14} strokeWidth={1.5} /> {t('uiAdmin2.coupons.create')}
              </button>
            </EmptyState>
          ) : (
            <div className="overflow-x-auto">
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>{t('admin.code')}</th>
                    <th>{t('admin.type')}</th>
                    <th>{t('admin.value')}</th>
                    <th>{t('admin.uses')}</th>
                    <th>{t('admin.validFrom')}</th>
                    <th>{t('admin.validUntil')}</th>
                    <th>{t('admin.status')}</th>
                    <th>{t('admin.reusable')}</th>
                    <th className="text-right">{t('admin.actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(coupons.value ?? []).map((coupon) => (
                    <tr key={coupon.id}>
                      <td data-label={t('admin.code')}>
                        <p className="whitespace-nowrap font-mono font-medium text-y-text">{coupon.code}</p>
                        {coupon.description ? (
                          <p className="max-w-[16rem] truncate text-xs text-y-faint">{coupon.description}</p>
                        ) : null}
                      </td>
                      <td data-label={t('admin.type')}>
                        <span className="y-chip whitespace-nowrap">
                          <Dynamic
                            as={couponTypeIcon(coupon.discount_type)}
                            size={12}
                            strokeWidth={2}
                            className="text-y-mint-text"
                          />{' '}
                          {formatType(coupon.discount_type)}
                        </span>
                      </td>
                      <td data-label={t('admin.value')} className="whitespace-nowrap font-mono">{formatValue(coupon)}</td>
                      <td data-label={t('admin.uses')} className="whitespace-nowrap font-mono text-y-muted">
                        <span className="text-y-text">{coupon.used_count}</span> / {coupon.max_uses || '∞'}
                      </td>
                      <td data-label={t('admin.validFrom')} className="min-w-[8.5rem] text-xs leading-5 text-y-muted">
                        {formatDate(coupon.valid_from)}
                      </td>
                      <td data-label={t('admin.validUntil')} className="min-w-[8.5rem] text-xs leading-5 text-y-muted">
                        {coupon.valid_until ? formatDate(coupon.valid_until) : t('admin.noExpiry')}
                      </td>
                      <td data-label={t('admin.status')} className="whitespace-nowrap">
                        <StatusDot
                          tone={coupon.is_active ? 'ok' : 'muted'}
                          label={coupon.is_active ? t('admin.active') : t('admin.inactive')}
                        />
                      </td>
                      <td data-label={t('admin.reusable')} className="whitespace-nowrap">
                        {coupon.is_reusable ? (
                          <span className="y-chip-info">
                            <Repeat size={12} strokeWidth={2} /> {t('uiAdmin2.coupons.reusable')}
                          </span>
                        ) : (
                          <span className="text-sm text-y-faint">{t('uiAdmin2.coupons.singleUse')}</span>
                        )}
                      </td>
                      <td data-label={t('admin.actions')}>
                        <div className="flex justify-end gap-1">
                          <button
                            type="button"
                            title={t('uiAdmin2.edit')}
                            aria-label={t('uiAdmin2.edit')}
                            onClick={($event) => {
                              editCoupon(coupon)
                            }}
                            className="btn btn-ghost btn-sm btn-square"
                          >
                            <Pencil size={16} strokeWidth={1.5} />
                          </button>
                          <button
                            type="button"
                            title={t('uiAdmin2.delete')}
                            aria-label={t('uiAdmin2.delete')}
                            onClick={($event) => {
                              confirmDelete(coupon)
                            }}
                            className="btn btn-ghost btn-sm btn-square text-y-danger-text"
                          >
                            <Trash2 size={16} strokeWidth={1.5} />
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
        <dialog
          className={clsx('modal', {
            'modal-open': showCreateModal.value || showEditModal.value,
          })}
        >
          <div className="modal-box relative w-11/12 max-w-2xl">
            <button
              type="button"
              aria-label={t('uiAdmin2.close')}
              onClick={closeModal}
              className="btn btn-ghost btn-sm btn-square absolute right-3 top-3"
            >
              <X size={16} strokeWidth={1.5} />
            </button>
            <h3 className="text-lg font-semibold text-y-text">
              {showEditModal.value ? t('uiAdmin2.coupons.editTitle') : t('uiAdmin2.coupons.createTitle')}
            </h3>
            <p className="mt-1 text-sm text-y-muted">{t('uiAdmin2.coupons.modalDescription')}</p>
            <form
              onSubmit={($event) => {
                $event.preventDefault()
                handleSubmit($event)
              }}
              className="mt-6 space-y-4"
            >
              <label className="y-field">
                <span className="y-field-label">{t('uiAdmin2.coupons.fields.code')}</span>
                <input
                  type="text"
                  placeholder="SAVE20"
                  disabled={showEditModal.value}
                  autoComplete="off"
                  spellCheck="false"
                  required={true}
                  value={form.value.code ?? ''}
                  onChange={($event) => {
                    form.value.code = $event.currentTarget.value
                  }}
                  className="input input-bordered w-full font-mono uppercase"
                />
              </label>
              <label className="y-field">
                <span className="y-field-label">{t('uiAdmin2.coupons.fields.description')}</span>
                <textarea
                  rows="2"
                  placeholder={t('uiAdmin2.coupons.fields.descriptionPlaceholder')}
                  value={form.value.description ?? ''}
                  onChange={($event) => {
                    form.value.description = $event.currentTarget.value
                  }}
                  className="textarea textarea-bordered w-full"
                />
              </label>
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <label className="y-field">
                  <span className="y-field-label">{t('uiAdmin2.coupons.fields.type')}</span>
                  <ChoiceSelect
                    disabled={showEditModal.value}
                    required
                    value={form.value.discount_type ?? ''}
                    onValueChange={value => {
                      form.value.discount_type = value
                    }}
                    className="select select-bordered w-full"
                    options={[
                      { value: 'quota_increase', label: t('admin.quotaIncrease') },
                      { value: 'percentage', label: t('admin.percentage') },
                      { value: 'fixed', label: t('admin.fixed') },
                    ]}
                  />
                </label>
                {form.value.discount_type === 'quota_increase' ? (
                  <label className="y-field">
                    <span className="y-field-label">{t('uiAdmin2.coupons.fields.quotaIncrease')}</span>
                    <input
                      type="number"
                      min="1"
                      required={true}
                      value={form.value.quota_increase ?? ''}
                      onChange={($event) => {
                        form.value.quota_increase = toNumber($event.currentTarget.value)
                      }}
                      className="input input-bordered w-full font-mono"
                    />
                  </label>
                ) : null}
                {form.value.discount_type === 'percentage' || form.value.discount_type === 'fixed' ? (
                  <label className="y-field">
                    <span className="y-field-label">{t('uiAdmin2.coupons.fields.discountValue')}</span>
                    <input
                      type="number"
                      min={0}
                      max={form.value.discount_type === 'percentage' ? 100 : undefined}
                      step="0.01"
                      required={true}
                      value={form.value.discount_value ?? ''}
                      onChange={($event) => {
                        form.value.discount_value = toNumber($event.currentTarget.value)
                      }}
                      className="input input-bordered w-full font-mono"
                    />
                    <span className="y-field-hint">
                      {form.value.discount_type === 'percentage'
                        ? t('uiAdmin2.coupons.fields.discountPercentHint')
                        : t('uiAdmin2.coupons.fields.discountFixedHint')}
                    </span>
                  </label>
                ) : null}
              </div>
              <label className="y-field">
                <span className="y-field-label">{t('uiAdmin2.coupons.fields.maxUses')}</span>
                <input
                  type="number"
                  min="0"
                  value={form.value.max_uses ?? ''}
                  onChange={($event) => {
                    form.value.max_uses = toNumber($event.currentTarget.value)
                  }}
                  className="input input-bordered w-full font-mono"
                />
                <span className="y-field-hint">{t('uiAdmin2.coupons.fields.maxUsesHint')}</span>
              </label>
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <label className="y-field">
                  <span className="y-field-label">{t('uiAdmin2.coupons.fields.validFrom')}</span>
                  <input
                    type="datetime-local"
                    value={form.value.valid_from ?? ''}
                    onChange={($event) => {
                      form.value.valid_from = $event.currentTarget.value
                    }}
                    className="input input-bordered w-full font-mono"
                  />
                </label>
                <label className="y-field">
                  <span className="y-field-label">{t('uiAdmin2.coupons.fields.validUntil')}</span>
                  <input
                    type="datetime-local"
                    value={form.value.valid_until ?? ''}
                    onChange={($event) => {
                      form.value.valid_until = $event.currentTarget.value
                    }}
                    className="input input-bordered w-full font-mono"
                  />
                  <span className="y-field-hint">{t('uiAdmin2.coupons.fields.validUntilHint')}</span>
                </label>
              </div>
              <div className="space-y-2">
                {showEditModal.value ? (
                  <label
                    className="flex cursor-pointer items-start gap-3 rounded-md border border-y-line px-4 py-3"
                  >
                    <input
                      type="checkbox"
                      checked={Boolean(form.value.is_active)}
                      onChange={($event) => {
                        form.value.is_active = $event.currentTarget.checked
                      }}
                      className="checkbox checkbox-sm mt-0.5"
                    />
                    <span className="flex flex-col gap-0.5">
                      <span className="y-field-label">{t('uiAdmin2.coupons.fields.active')}</span>
                      <span className="y-field-hint">{t('uiAdmin2.coupons.fields.activeHint')}</span>
                    </span>
                  </label>
                ) : null}
                <label
                  className="flex cursor-pointer items-start gap-3 rounded-md border border-y-line px-4 py-3"
                >
                  <input
                    type="checkbox"
                    checked={Boolean(form.value.is_reusable)}
                    onChange={($event) => {
                      form.value.is_reusable = $event.currentTarget.checked
                    }}
                    className="checkbox checkbox-sm mt-0.5"
                  />
                  <span className="flex flex-col gap-0.5">
                    <span className="y-field-label">{t('uiAdmin2.coupons.fields.reusable')}</span>
                    <span className="y-field-hint">{t('uiAdmin2.coupons.fields.reusableHint')}</span>
                  </span>
                </label>
              </div>
              <CampaignFields rules={form.value.rules?JSON.parse(JSON.stringify(form.value.rules)):null} quota={form.value.discount_type==='quota_increase'} reusable={form.value.is_reusable} onChange={v=>{form.value.rules=v}}/>
              <div className="modal-action">
                <button
                  type="button"
                  onClick={closeModal}
                  className="btn btn-ghost"
                >
                  {t('uiAdmin2.cancel')}
                </button>
                <button type="submit" disabled={submitting.value} className="btn btn-primary">
                  {submitting.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                  {showEditModal.value ? t('uiAdmin2.saveChanges') : t('uiAdmin2.coupons.create')}
                </button>
              </div>
            </form>
          </div>
          <form
            method="dialog"
            onClick={closeModal}
            className="modal-backdrop"
          >
            <button>{t('uiAdmin2.close')}</button>
          </form>
        </dialog>
      </div>
    </>
  )
})
