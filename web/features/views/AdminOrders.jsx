'use client'

import { Fragment, useRef } from 'react'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useWatch, useI18n, useCurrency, useToast } from '@/features/hooks'
import axios from '../utils/axios'
import { Search, X, Eye, ChevronLeft, ChevronRight } from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function AdminOrders(props) {
  const { t, locale } = useI18n()
  const toast = useToast()
  const { formatPrice } = useCurrency()
  const orders = useBox([])
  const loading = useBox(true)
  const currentPage = useBox(1)
  const pageSize = useBox(20)
  const pagination = useBox({
    page: 1,
    page_size: 20,
    total: 0,
    total_page: 0,
  })
  const filterStatus = useBox('')
  const searchQuery = useBox('')
  const showDetailsModal = useBox(false)
  const selectedOrder = useBox(null)
  const searchTimeout = useRef(null)
  const totalRevenue = derived(() => {
    return orders.value
      .filter((o) => o.status === 'completed')
      .reduce((sum, o) => sum + parseFloat(o.final_price || 0), 0)
  })
  const visiblePages = derived(() => {
    const current = currentPage.value
    const total = pagination.value.total_page
    const pages = []
    if (total <= 7) {
      for (let i = 1; i <= total; i++) {
        pages.push(i)
      }
    } else {
      if (current <= 4) {
        for (let i = 1; i <= 5; i++) {
          pages.push(i)
        }
        pages.push('...')
        pages.push(total)
      } else if (current >= total - 3) {
        pages.push(1)
        pages.push('...')
        for (let i = total - 4; i <= total; i++) {
          pages.push(i)
        }
      } else {
        pages.push(1)
        pages.push('...')
        for (let i = current - 1; i <= current + 1; i++) {
          pages.push(i)
        }
        pages.push('...')
        pages.push(total)
      }
    }
    return pages.filter((p) => p !== '...' || pages.indexOf(p) === pages.lastIndexOf(p))
  })
  const getStatusCount = (status) => {
    return orders.value.filter((o) => o.status === status).length
  }
  const getStatusBadgeClass = (status) => {
    const classMap = {
      pending: 'y-chip-warn',
      processing: 'y-chip-info',
      paid: 'y-chip-mint',
      completed: 'y-chip-mint',
      cancelled: 'y-chip-danger',
      failed: 'y-chip-danger',
    }
    return classMap[status] || 'y-chip'
  }
  const statusFilters = derived(() => [
    {
      value: '',
      label: t('admin.orderManagement.filters.all'),
    },
    {
      value: 'pending',
      label: t('admin.orderManagement.filters.pending'),
    },
    {
      value: 'processing',
      label: t('admin.orderManagement.filters.processing'),
    },
    {
      value: 'completed',
      label: t('admin.orderManagement.filters.completed'),
    },
    {
      value: 'cancelled',
      label: t('admin.orderManagement.filters.cancelled'),
    },
  ])
  const fetchOrders = async () => {
    try {
      const params = {
        page: currentPage.value,
        page_size: pageSize.value,
      }
      if (filterStatus.value) {
        params.status = filterStatus.value
      }
      if (searchQuery.value) {
        params.search = searchQuery.value
      }
      const response = await axios.get('/api/admin/orders', {
        params,
      })
      orders.value = response.data.orders || []
      pagination.value = response.data.pagination || {}
    } catch (error) {
      toast.error(t('admin.orderManagement.fetchError'))
    } finally {
      loading.value = false
    }
  }
  const debouncedSearch = () => {
    if (searchTimeout.current) {
      clearTimeout(searchTimeout.current)
    }
    searchTimeout.current = setTimeout(() => {
      currentPage.value = 1
      fetchOrders()
    }, 500)
  }
  const clearSearch = () => {
    searchQuery.value = ''
    currentPage.value = 1
    fetchOrders()
  }
  const goToPage = (page) => {
    if (page >= 1 && page <= pagination.value.total_page) {
      currentPage.value = page
      fetchOrders()
    }
  }
  const viewOrderDetails = (order) => {
    selectedOrder.value = order
    showDetailsModal.value = true
  }
  const formatDate = (date) => {
    return new Date(date).toLocaleString(locale.value)
  }
  useWatch(filterStatus, () => {
    currentPage.value = 1
    fetchOrders()
  })
  useMount(() => {
    fetchOrders()
  })
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('uiAdmin2.eyebrow')}
          title={t('uiAdmin2.orders.title')}
          description={t('uiAdmin2.orders.description')}
          actions={
            <>
              <span className="font-mono text-sm text-y-faint">
                {t('uiAdmin2.orders.totalCount', {
                  count: pagination.value.total || 0,
                })}
              </span>
            </>
          }
        />
        <div className="grid grid-cols-2 gap-3 lg:grid-cols-5">
          <div className="y-panel p-5">
            <p className="y-label">{t('uiAdmin2.orders.stats.total')}</p>
            <p className="mt-2 font-mono text-3xl font-medium tracking-tight text-y-text">
              {pagination.value.total || 0}
            </p>
          </div>
          <div className="y-panel p-5">
            <p className="y-label">{t('uiAdmin2.orders.stats.pending')}</p>
            <p className="mt-2 font-mono text-3xl font-medium tracking-tight text-y-text">
              {getStatusCount('pending')}
            </p>
            <p className="y-field-hint mt-1">{t('uiAdmin2.onThisPage')}</p>
          </div>
          <div className="y-panel p-5">
            <p className="y-label">{t('uiAdmin2.orders.stats.completed')}</p>
            <p className="mt-2 font-mono text-3xl font-medium tracking-tight text-y-text">
              {getStatusCount('completed')}
            </p>
            <p className="y-field-hint mt-1">{t('uiAdmin2.onThisPage')}</p>
          </div>
          <div className="y-panel p-5">
            <p className="y-label">{t('uiAdmin2.orders.stats.cancelled')}</p>
            <p className="mt-2 font-mono text-3xl font-medium tracking-tight text-y-text">
              {getStatusCount('cancelled')}
            </p>
            <p className="y-field-hint mt-1">{t('uiAdmin2.onThisPage')}</p>
          </div>
          <div className="y-panel col-span-2 p-5 lg:col-span-1">
            <p className="y-label">{t('uiAdmin2.orders.stats.revenue')}</p>
            <p className="mt-2 truncate font-mono text-3xl font-medium tracking-tight text-y-text">
              {formatPrice(totalRevenue.value)}
            </p>
            <p className="y-field-hint mt-1">{t('uiAdmin2.onThisPage')}</p>
          </div>
        </div>
        <section className="y-panel">
          <div className="y-panel-header">
            <div className="max-w-full overflow-x-auto">
              <div
                role="tablist"
                aria-label={t('uiAdmin2.orders.filterLabel')}
                className="tabs tabs-boxed tabs-sm w-max"
              >
                {(statusFilters.value ?? []).map((option) => (
                  <button
                    key={option.value || 'all'}
                    type="button"
                    role="tab"
                    aria-selected={filterStatus.value === option.value}
                    onClick={($event) => {
                      filterStatus.value = option.value
                    }}
                    className={clsx('tab', {
                      'tab-active': filterStatus.value === option.value,
                    })}
                  >
                    {option.label}
                  </button>
                ))}
              </div>
            </div>
            <label className="input input-bordered input-sm flex h-10 w-full items-center gap-2 sm:max-w-sm">
              <Search size={16} strokeWidth={1.5} className="shrink-0 text-y-faint" />
              <input
                type="text"
                placeholder={t('admin.orderManagement.searchPlaceholder')}
                value={searchQuery.value ?? ''}
                onChange={($event) => {
                  searchQuery.value = $event.currentTarget.value
                  debouncedSearch($event)
                }}
                className="min-w-0 grow bg-transparent text-sm"
              />
              {searchQuery.value ? (
                <button
                  type="button"
                  aria-label={t('uiAdmin2.clearSearch')}
                  title={t('uiAdmin2.clearSearch')}
                  onClick={clearSearch}
                  className="btn btn-ghost btn-xs btn-square"
                >
                  <X size={14} strokeWidth={1.5} />
                </button>
              ) : null}
            </label>
          </div>
          {searchQuery.value ? (
            <p className="border-b border-y-line px-5 py-2.5 text-sm text-y-muted">
              {t('admin.orderManagement.searchResults', {
                count: orders.value.length,
                query: searchQuery.value,
              })}
            </p>
          ) : null}
          {loading.value && orders.value.length === 0 ? (
            <YLoader label={t('uiAdmin2.loading')} />
          ) : orders.value.length === 0 ? (
            <EmptyState
              title={t('uiAdmin2.orders.emptyTitle')}
              description={
                searchQuery.value || filterStatus.value
                  ? t('uiAdmin2.orders.emptyFilteredDescription')
                  : t('uiAdmin2.orders.emptyDescription')
              }
            >
              {searchQuery.value ? (
                <button
                  type="button"
                  onClick={clearSearch}
                  className="btn btn-outline btn-sm"
                >
                  {t('uiAdmin2.clearSearch')}
                </button>
              ) : null}
            </EmptyState>
          ) : (
            <div className="overflow-x-auto">
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>{t('admin.orderManagement.table.orderNumber')}</th>
                    <th>{t('admin.orderManagement.table.user')}</th>
                    <th>{t('admin.orderManagement.table.domain')}</th>
                    <th>{t('admin.orderManagement.table.rootDomain')}</th>
                    <th className="text-right">{t('admin.orderManagement.table.amount')}</th>
                    <th>{t('admin.orderManagement.table.status')}</th>
                    <th>{t('admin.orderManagement.table.createdAt')}</th>
                    <th className="text-right">{t('admin.orderManagement.table.actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(orders.value ?? []).map((order) => (
                    <tr key={order.id}>
                      <td data-label={t('admin.orderManagement.table.orderNumber')} className="whitespace-nowrap font-mono text-xs text-y-text">{order.order_number}</td>
                      <td data-label={t('admin.orderManagement.table.user')}>
                        {order.user ? (
                          <Fragment>
                            <p className="font-medium text-y-text">{order.user.username}</p>
                            <p className="font-mono text-xs text-y-faint">ID {order.user_id}</p>
                          </Fragment>
                        ) : (
                          <span className="text-y-faint">—</span>
                        )}
                      </td>
                      <td data-label={t('admin.orderManagement.table.domain')}>
                        <span className="y-domain text-sm">{order.subdomain}</span>
                      </td>
                      <td data-label={t('admin.orderManagement.table.rootDomain')}>
                        {order.root_domain ? (
                          <span className="font-mono text-sm text-y-muted">{order.root_domain.domain}</span>
                        ) : (
                          <span className="text-y-faint">—</span>
                        )}
                      </td>
                      <td data-label={t('admin.orderManagement.table.amount')} className="whitespace-nowrap text-right">
                        <p className="font-mono font-medium text-y-text">
                          {formatPrice(Number(order.final_price || 0))}
                        </p>
                        {order.base_price !== undefined && order.base_price !== null ? (
                          <p className="font-mono text-xs text-y-faint">
                            {t('admin.orderManagement.table.originalPrice')}{' '}
                            {formatPrice(Number(order.base_price || 0))}
                          </p>
                        ) : null}
                      </td>
                      <td data-label={t('admin.orderManagement.table.status')}>
                        <span className={clsx(getStatusBadgeClass(order.status))}>
                          {t(`admin.orderManagement.status.${order.status}`)}
                        </span>
                      </td>
                      <td data-label={t('admin.orderManagement.table.createdAt')} className="whitespace-nowrap text-y-muted">{formatDate(order.created_at)}</td>
                      <td data-label={t('admin.orderManagement.table.actions')} className="text-right">
                        <button
                          type="button"
                          title={t('admin.orderManagement.table.viewDetails')}
                          aria-label={t('admin.orderManagement.table.viewDetails')}
                          onClick={($event) => {
                            viewOrderDetails(order)
                          }}
                          className="btn btn-ghost btn-sm btn-square"
                        >
                          <Eye size={16} strokeWidth={1.5} />
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
        {pagination.value.total_page > 1 ? (
          <div className="flex flex-col items-center justify-between gap-3 sm:flex-row">
            <p className="font-mono text-xs text-y-faint">
              {t('uiAdmin2.pageOf', {
                page: currentPage.value,
                total: pagination.value.total_page,
              })}
            </p>
            <div className="join">
              <button
                type="button"
                disabled={currentPage.value === 1}
                aria-label={t('uiAdmin2.previousPage')}
                onClick={($event) => {
                  goToPage(currentPage.value - 1)
                }}
                className={
                  'join-item btn btn-outline btn-sm disabled:border-y-line disabled:bg-transparent disabled:text-y-faint'
                }
              >
                <ChevronLeft size={16} strokeWidth={1.5} />
              </button>
              {(visiblePages.value ?? []).map((page, index) => (
                <Fragment key={index}>
                  {typeof page === 'number' ? (
                    <button
                      type="button"
                      aria-current={page === currentPage.value ? 'page' : undefined}
                      onClick={($event) => {
                        goToPage(page)
                      }}
                      className={clsx('join-item btn btn-outline btn-sm font-mono', {
                        'bg-y-surface-2 !text-y-mint-text': page === currentPage.value,
                      })}
                    >
                      {page}
                    </button>
                  ) : (
                    <button
                      type="button"
                      tabIndex="-1"
                      className="join-item btn btn-outline btn-sm btn-disabled font-mono"
                    >
                      …
                    </button>
                  )}
                </Fragment>
              ))}
              <button
                type="button"
                disabled={currentPage.value === pagination.value.total_page}
                aria-label={t('uiAdmin2.nextPage')}
                onClick={($event) => {
                  goToPage(currentPage.value + 1)
                }}
                className={
                  'join-item btn btn-outline btn-sm disabled:border-y-line disabled:bg-transparent disabled:text-y-faint'
                }
              >
                <ChevronRight size={16} strokeWidth={1.5} />
              </button>
            </div>
          </div>
        ) : null}
        {showDetailsModal.value ? (
          <div className="modal modal-open">
            <div className="modal-box relative max-w-2xl">
              <button
                type="button"
                aria-label={t('uiAdmin2.close')}
                onClick={($event) => {
                  showDetailsModal.value = false
                }}
                className="btn btn-ghost btn-sm btn-square absolute right-3 top-3"
              >
                <X size={16} strokeWidth={1.5} />
              </button>
              <h3 className="text-lg font-semibold text-y-text">
                {t('admin.orderManagement.details.title')}
              </h3>
              {selectedOrder.value ? (
                <div className="mt-6 space-y-4">
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <p className="font-mono text-sm text-y-text break-all">{selectedOrder.value.order_number}</p>
                    <span className={clsx(getStatusBadgeClass(selectedOrder.value.status))}>
                      {t(`admin.orderManagement.status.${selectedOrder.value.status}`)}
                    </span>
                  </div>
                  <dl
                    className={
                      'grid grid-cols-1 gap-x-6 gap-y-4 rounded-md border border-y-line p-4 sm:grid-cols-2'
                    }
                  >
                    <div>
                      <dt className="y-label">{t('admin.orderManagement.details.domain')}</dt>
                      <dd className="mt-1 y-domain text-sm">{selectedOrder.value.subdomain}</dd>
                    </div>
                    <div>
                      <dt className="y-label">{t('admin.orderManagement.details.rootDomain')}</dt>
                      <dd className="mt-1 font-mono text-sm text-y-text">
                        {selectedOrder.value.root_domain?.domain || '—'}
                      </dd>
                    </div>
                    <div>
                      <dt className="y-label">{t('admin.orderManagement.details.user')}</dt>
                      <dd className="mt-1 text-sm text-y-text">{selectedOrder.value.user?.username || '—'}</dd>
                    </div>
                    <div>
                      <dt className="y-label">{t('admin.orderManagement.details.userId')}</dt>
                      <dd className="mt-1 font-mono text-sm text-y-text">{selectedOrder.value.user_id}</dd>
                    </div>
                    <div>
                      <dt className="y-label">{t('admin.orderManagement.details.years')}</dt>
                      <dd className="mt-1 text-sm text-y-text">
                        {t('admin.orderManagement.details.yearsValue', {
                          count: selectedOrder.value.years,
                        })}
                      </dd>
                    </div>
                    {selectedOrder.value.coupon_code ? (
                      <div>
                        <dt className="y-label">{t('admin.orderManagement.details.couponCode')}</dt>
                        <dd className="mt-1">
                          <span className="y-tag">{selectedOrder.value.coupon_code}</span>
                        </dd>
                      </div>
                    ) : null}
                    <div>
                      <dt className="y-label">{t('admin.orderManagement.details.createdAt')}</dt>
                      <dd className="mt-1 text-sm text-y-text">{formatDate(selectedOrder.value.created_at)}</dd>
                    </div>
                    {selectedOrder.value.updated_at ? (
                      <div>
                        <dt className="y-label">{t('admin.orderManagement.details.updatedAt')}</dt>
                        <dd className="mt-1 text-sm text-y-text">
                          {formatDate(selectedOrder.value.updated_at)}
                        </dd>
                      </div>
                    ) : null}
                  </dl>
                  <dl className="y-inset divide-y divide-y-line text-sm">
                    <div className="flex items-center justify-between gap-4 px-4 py-3">
                      <dt className="text-y-muted">
                        {t('admin.orderManagement.details.originalPrice')}
                      </dt>
                      <dd className="font-mono text-y-text">
                        {formatPrice(Number(selectedOrder.value.base_price || 0))}
                      </dd>
                    </div>
                    <div className="flex items-center justify-between gap-4 px-4 py-3">
                      <dt className="text-y-muted">{t('admin.orderManagement.details.discount')}</dt>
                      <dd className="font-mono text-y-text">
                        -{formatPrice(Number(selectedOrder.value.discount_amount || 0))}
                      </dd>
                    </div>
                    <div className="flex items-center justify-between gap-4 px-4 py-3">
                      <dt className="font-medium text-y-text">
                        {t('admin.orderManagement.details.finalAmount')}
                      </dt>
                      <dd className="font-mono text-base font-medium text-y-mint-text">
                        {formatPrice(Number(selectedOrder.value.final_price || 0))}
                      </dd>
                    </div>
                  </dl>
                </div>
              ) : null}
              <div className="modal-action">
                <button
                  type="button"
                  onClick={($event) => {
                    showDetailsModal.value = false
                  }}
                  className="btn btn-ghost"
                >
                  {t('uiAdmin2.close')}
                </button>
              </div>
            </div>
          </div>
        ) : null}
      </div>
    </>
  )
})
