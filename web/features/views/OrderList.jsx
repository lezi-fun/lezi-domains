'use client'

import { confirmDialog } from '@/features/confirm'

import { Fragment, useLayoutEffect, useRef } from 'react'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useUnmount, useRouter, useI18n, useCurrency, useToast } from '@/features/hooks'
import axios from '../utils/axios'
import { ChevronLeft, ChevronRight, X } from 'lucide-react'
import { useUi } from '@/components/providers'
import LoadFailure from '../components/ui/LoadFailure'
import styles from '../components/ui/workspace-polish.module.css'
import PageHeader from '../components/ui/PageHeader'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function OrderList(props) {
  const navRouter = useRouter()
  const toast = useToast()
  const { formatPrice } = useCurrency()
  const { t, locale } = useI18n()
  const { t: tr } = useUi()
  const statusFilters = derived(() => [
    {
      value: '',
      label: t('order.all'),
    },
    {
      value: 'pending',
      label: t('order.pending'),
    },
    {
      value: 'paid',
      label: t('order.paid'),
    },
    {
      value: 'cancelled',
      label: t('order.cancelled'),
    },
    {
      value: 'expired',
      label: t('order.expired'),
    },
  ])
  const termLabel = (order) =>
    order.is_lifetime ? t('uiUser.orders.lifetime') : t('uiUser.orders.years', order.years)
  const loading = useBox(true)
  const failed = useBox(false)
  const request = useRef(null)
  const dialog = useRef(null)
  const paying = useBox(null)
  const cancelling = useBox(null)
  const orders = useBox([])
  const total = useBox(0)
  const page = useBox(1)
  const pageSize = useBox(20)
  const statusFilter = useBox('')
  const showDetailsModal = useBox(false)
  const selectedOrder = useBox(null)
  useLayoutEffect(() => {
    const el = dialog.current
    if (!el) return
    if (showDetailsModal.value && !el.open) el.showModal()
    if (!showDetailsModal.value && el.open) el.close()
  }, [showDetailsModal.value])
  useUnmount(() => request.current?.abort())
  useMount(async () => {
    await fetchOrders()
  })
  const fetchOrders = async () => {
    request.current?.abort()
    const controller = new AbortController()
    request.current = controller
    loading.value = true
    failed.value = false
    try {
      const params = {
        page: page.value,
        page_size: pageSize.value,
      }
      if (statusFilter.value) {
        params.status = statusFilter.value
      }
      const response = await axios.get('/api/orders', {
        params, signal: controller.signal,
      })
      if (controller.signal.aborted) return
      orders.value = response.data.orders || []
      total.value = response.data.total || 0
    } catch (error) {
      if (!controller.signal.aborted) failed.value = true
    } finally {
      if (!controller.signal.aborted) loading.value = false
    }
  }
  const payOrder = async (order) => {
    paying.value = order.id
    try {
      const response = await axios.post(`/api/payments/${order.id}/initiate`)
      const redirectURL = response.data.redirect_url
      window.location.href = redirectURL
    } catch (error) {
      console.error('Failed to initiate payment:', error)
      toast.error(error.response?.data?.error || 'Failed to initiate payment')
      paying.value = null
    }
  }
  const cancelOrder = async (order) => {
    if (!await confirmDialog(`Are you sure you want to cancel order #${order.order_number}?`)) {
      return
    }
    cancelling.value = order.id
    try {
      await axios.post(`/api/orders/${order.id}/cancel`)
      toast.success('Order cancelled successfully')
      await fetchOrders()
    } catch (error) {
      console.error('Failed to cancel order:', error)
      toast.error(error.response?.data?.error || 'Failed to cancel order')
    } finally {
      cancelling.value = null
    }
  }
  const viewDetails = (order) => {
    selectedOrder.value = order
    showDetailsModal.value = true
  }
  const changePage = (newPage) => {
    page.value = newPage
    fetchOrders()
  }
  const getStatusBadgeClass = (status) => {
    const classes = {
      pending: 'y-chip-warn',
      paid: 'y-chip-mint',
      cancelled: 'y-chip',
      expired: 'y-chip',
      refunded: 'y-chip-info',
    }
    return classes[status] || 'y-chip'
  }
  const formatDate = (dateStr) => {
    if (!dateStr) return '-'
    const date = new Date(dateStr)
    return date.toLocaleDateString(locale.value)
  }
  const formatDateTime = (dateStr) => {
    if (!dateStr) return '-'
    const date = new Date(dateStr)
    return date.toLocaleString(locale.value)
  }
  const isExpired = (order) => {
    if (!order.expires_at) return false
    const now = new Date()
    const expiresAt = new Date(order.expires_at)
    return now > expiresAt
  }
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('uiUser.orders.eyebrow')}
          title={t('uiUser.orders.title')}
          description={t('uiUser.orders.description')}
        />
        <div role="group" aria-label={tr('订单状态筛选', 'Filter by order status')} className={styles.orderFilters}>
            {(statusFilters.value ?? []).map((f) => (
              <button
                key={f.value || 'all'}
                type="button"
                aria-pressed={statusFilter.value === f.value}
                onClick={() => {
                  if (statusFilter.value === f.value && !failed.value) return
                  statusFilter.value = f.value
                  page.value = 1
                  fetchOrders()
                }}
              >
                {f.label}
              </button>
            ))}
        </div>
        <section className="y-panel" aria-busy={loading.value}>
          {loading.value ? (
            <YLoader label={t('uiUser.common.loading')} />
          ) : failed.value ? (
            <LoadFailure retry={fetchOrders} />
          ) : orders.value.length === 0 ? (
            <EmptyState
              title={statusFilter.value ? tr('没有符合条件的订单', 'No matching orders') : t('uiUser.orders.emptyTitle')}
              description={statusFilter.value ? tr('试试其他状态，或查看全部订单。', 'Try a different status or view all orders.') : t('uiUser.orders.emptyDesc')}
            >
              <button
                type="button"
                onClick={($event) => {
                  if (statusFilter.value) {
                    statusFilter.value = ''
                    page.value = 1
                    fetchOrders()
                  } else navRouter.push('/')
                }}
                className="btn btn-primary"
              >
                {statusFilter.value ? tr('查看全部订单', 'View all orders') : t('uiUser.orders.claim')}
              </button>
            </EmptyState>
          ) : (
            <Fragment>
              <div className={'hidden overflow-x-auto md:block ' + styles.orderTable}>
                <table data-responsive="rows" className="y-table">
                  <thead>
                    <tr>
                      <th>{t('uiUser.orders.domain')}</th>
                      <th>{t('uiUser.orders.number')}</th>
                      <th>{t('uiUser.orders.status')}</th>
                      <th>{t('uiUser.orders.term')}</th>
                      <th>{t('uiUser.orders.created')}</th>
                      <th className="text-right">{t('uiUser.orders.total')}</th>
                      <th className="text-right">
                        <span className="sr-only">{t('uiUser.orders.actions')}</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {(orders.value ?? []).map((order) => (
                      <tr key={order.id}>
                        <td data-label={t('uiUser.orders.domain')} className="whitespace-nowrap font-mono text-[13px] font-medium text-y-text">
                          {order.full_domain}
                        </td>
                        <td data-label={t('uiUser.orders.number')} className="whitespace-nowrap font-mono text-[13px] text-y-muted">
                          {order.order_number}
                        </td>
                        <td data-label={t('uiUser.orders.status')} className="whitespace-nowrap">
                          <span className={clsx(getStatusBadgeClass(order.status))}>
                            {t('order.' + order.status)}
                          </span>
                          {order.expires_at && order.status === 'pending' ? (
                            <p className="mt-1 font-mono text-[11px] text-y-faint">
                              {t('uiUser.orders.expiresOn', {
                                date: formatDate(order.expires_at),
                              })}
                            </p>
                          ) : null}
                        </td>
                        <td data-label={t('uiUser.orders.term')} className="whitespace-nowrap text-y-muted">{termLabel(order)}</td>
                        <td data-label={t('uiUser.orders.created')} className="whitespace-nowrap font-mono text-[13px] text-y-muted">
                          {formatDate(order.created_at)}
                        </td>
                        <td data-label={t('uiUser.orders.total')} className="whitespace-nowrap text-right">
                          <span className="font-mono font-medium text-y-text">
                            {formatPrice(order.final_price)}
                          </span>
                          {order.discount_amount > 0 ? (
                            <p className="mt-0.5 font-mono text-[11px] text-y-mint-text">
                              −{formatPrice(order.discount_amount)}
                            </p>
                          ) : null}
                        </td>
                        <td data-label={t('uiUser.orders.actions')}>
                          <div className="flex justify-end gap-1 whitespace-nowrap">
                            {order.status === 'pending' && !isExpired(order) ? (
                              <button
                                type="button"
                                disabled={paying.value === order.id}
                                onClick={($event) => {
                                  payOrder(order)
                                }}
                                className="btn btn-primary btn-sm"
                              >
                                {paying.value === order.id ? (
                                  <span className="loading loading-spinner loading-xs" />
                                ) : (
                                  <span>{t('uiUser.orders.pay')}</span>
                                )}
                              </button>
                            ) : null}
                            {order.status === 'pending' || order.status === 'expired' ? (
                              <button
                                type="button"
                                disabled={cancelling.value === order.id}
                                onClick={($event) => {
                                  cancelOrder(order)
                                }}
                                className="btn btn-ghost btn-sm text-y-danger-text"
                              >
                                {cancelling.value === order.id ? (
                                  <span className="loading loading-spinner loading-xs" />
                                ) : (
                                  <span>{t('uiUser.orders.cancel')}</span>
                                )}
                              </button>
                            ) : null}
                            <button
                              type="button"
                              title={t('uiUser.orders.details')}
                              aria-label={t('uiUser.orders.details')}
                              onClick={($event) => {
                                viewDetails(order)
                              }}
                              className="btn btn-ghost btn-sm btn-square"
                            >
                              <ChevronRight size={16} strokeWidth={1.5} />
                            </button>
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <ul className={'divide-y divide-y-line md:hidden ' + styles.orderRows}>
                {(orders.value ?? []).map((order) => (
                  <li key={order.id} className="space-y-3 px-5 py-4">
                    <div className="flex items-start justify-between gap-3">
                      <div className="min-w-0">
                        <p className="y-domain">{order.full_domain}</p>
                        <p className="mt-1 font-mono text-xs text-y-faint">{order.order_number}</p>
                      </div>
                      <span className={clsx('shrink-0', getStatusBadgeClass(order.status))}>
                        {t('order.' + order.status)}
                      </span>
                    </div>
                    <div className="flex items-end justify-between gap-3">
                      <div className="space-y-0.5 text-xs text-y-muted">
                        <p>
                          {termLabel(order)} · <span className="font-mono">{formatDate(order.created_at)}</span>
                        </p>
                        {order.expires_at && order.status === 'pending' ? (
                          <p className="font-mono text-y-faint">
                            {t('uiUser.orders.expiresOn', {
                              date: formatDate(order.expires_at),
                            })}
                          </p>
                        ) : null}
                      </div>
                      <div className="text-right">
                        <p className="font-mono text-lg font-medium text-y-text">
                          {formatPrice(order.final_price)}
                        </p>
                        {order.discount_amount > 0 ? (
                          <p className="font-mono text-[11px] text-y-mint-text">
                            −{formatPrice(order.discount_amount)}
                          </p>
                        ) : null}
                      </div>
                    </div>
                    <div className={styles.orderActions}>
                      {order.status === 'pending' && !isExpired(order) ? (
                        <button
                          type="button"
                          disabled={paying.value === order.id}
                          onClick={($event) => {
                            payOrder(order)
                          }}
                          className="btn btn-primary btn-sm"
                        >
                          {paying.value === order.id ? (
                            <span className="loading loading-spinner loading-xs" />
                          ) : (
                            <span>{t('uiUser.orders.pay')}</span>
                          )}
                        </button>
                      ) : null}
                      {order.status === 'pending' || order.status === 'expired' ? (
                        <button
                          type="button"
                          disabled={cancelling.value === order.id}
                          onClick={($event) => {
                            cancelOrder(order)
                          }}
                          className="btn btn-ghost btn-sm text-y-danger-text"
                        >
                          {cancelling.value === order.id ? (
                            <span className="loading loading-spinner loading-xs" />
                          ) : (
                            <span>{t('uiUser.orders.cancel')}</span>
                          )}
                        </button>
                      ) : null}
                      <button
                        type="button"
                        onClick={($event) => {
                          viewDetails(order)
                        }}
                        className="btn btn-ghost btn-sm ml-auto"
                      >
                        {t('uiUser.orders.details')}
                      </button>
                    </div>
                  </li>
                ))}
              </ul>
            </Fragment>
          )}
        </section>
        {!loading.value && !failed.value && total.value > pageSize.value ? (
          <div className="flex items-center justify-center gap-2">
            <button
              type="button"
              disabled={page.value === 1}
              aria-label={tr('上一页', 'Previous')}
              onClick={($event) => {
                changePage(page.value - 1)
              }}
              className="btn btn-outline btn-sm btn-square"
            >
              <ChevronLeft size={16} strokeWidth={1.5} />
            </button>
            <span className="px-3 font-mono text-sm text-y-muted">
              {t('uiUser.orders.page', {
                page: page.value,
              })}
            </span>
            <button
              type="button"
              disabled={page.value * pageSize.value >= total.value}
              aria-label={tr('下一页', 'Next')}
              onClick={($event) => {
                changePage(page.value + 1)
              }}
              className="btn btn-outline btn-sm btn-square"
            >
              <ChevronRight size={16} strokeWidth={1.5} />
            </button>
          </div>
        ) : null}
        <dialog ref={dialog} className={styles.orderDialog} aria-labelledby="order-detail-title"
          onClose={() => { showDetailsModal.value = false }}
          onClick={event => { if (event.target === event.currentTarget) dialog.current?.close() }}>

          {selectedOrder.value ? (
            <div className={styles.dialogBody}>
              <div className={styles.dialogHeader}>
                <div className="min-w-0">
                  <h3 id="order-detail-title" className="text-lg font-semibold text-y-text">
                    {t('uiUser.orders.detailsTitle')}
                  </h3>
                  <p className="mt-1 font-mono text-sm text-y-muted">{selectedOrder.value.order_number}</p>
                </div>
                <button type="button" autoFocus className={'icon-button ' + styles.close} aria-label={t('common.close')}
                  onClick={() => dialog.current?.close()}><X size={20} aria-hidden /></button>
              </div>
              <dl className="mt-5 grid grid-cols-2 gap-x-4 gap-y-4">
                <div className="col-span-2">
                  <dt className="y-label">{t('uiUser.orders.status')}</dt>
                  <dd className="mt-1.5"><span className={getStatusBadgeClass(selectedOrder.value.status)}>{t('order.' + selectedOrder.value.status)}</span></dd>
                </div>
                <div className="col-span-2">
                  <dt className="y-label">{t('uiUser.orders.domain')}</dt>
                  <dd className="y-domain mt-1.5">{selectedOrder.value.full_domain}</dd>
                </div>
                <div>
                  <dt className="y-label">{t('uiUser.orders.term')}</dt>
                  <dd className="mt-1.5 text-sm text-y-text">{termLabel(selectedOrder.value)}</dd>
                </div>
                <div>
                  <dt className="y-label">{t('uiUser.orders.created')}</dt>
                  <dd className="mt-1.5 font-mono text-[13px] text-y-text">
                    {formatDateTime(selectedOrder.value.created_at)}
                  </dd>
                </div>
                {selectedOrder.value.paid_at ? (
                  <div>
                    <dt className="y-label">{t('uiUser.orders.paidAt')}</dt>
                    <dd className="mt-1.5 font-mono text-[13px] text-y-text">
                      {formatDateTime(selectedOrder.value.paid_at)}
                    </dd>
                  </div>
                ) : null}
                {selectedOrder.value.expires_at && selectedOrder.value.status === 'pending' ? (
                  <div>
                    <dt className="y-label">{t('uiUser.orders.expiresAt')}</dt>
                    <dd className="mt-1.5 font-mono text-[13px] text-y-text">
                      {formatDateTime(selectedOrder.value.expires_at)}
                    </dd>
                  </div>
                ) : null}
              </dl>
              <div className={'y-inset mt-6 space-y-2 px-4 py-4 text-sm ' + styles.dialogPrice}>
                <div className="flex justify-between gap-4">
                  <span className="text-y-muted">{t('uiUser.orders.basePrice')}</span>
                  <span className="font-mono text-y-text">{formatPrice(selectedOrder.value.base_price)}</span>
                </div>
                {selectedOrder.value.discount_amount > 0 ? (
                  <div className="flex justify-between gap-4">
                    <span className="text-y-muted">{t('uiUser.orders.discount')}</span>
                    <span className="font-mono text-y-mint-text">
                      −{formatPrice(selectedOrder.value.discount_amount)}
                    </span>
                  </div>
                ) : null}
                <div className="y-divider !my-3" />
                <div className="flex items-baseline justify-between gap-4">
                  <span className="font-medium text-y-text">{t('uiUser.orders.total')}</span>
                  <span className="font-mono text-xl font-medium text-y-text">
                    {formatPrice(selectedOrder.value.final_price)}
                  </span>
                </div>
              </div>
              <div className={styles.dialogFooter}>
                <button
                  type="button"
                  onClick={($event) => {
                    dialog.current?.close()
                  }}
                  className="btn btn-ghost"
                >
                  {t('common.close')}
                </button>
              </div>
            </div>
          ) : null}
        </dialog>
      </div>
    </>
  )
})
