'use client'

import { Fragment, useRef } from 'react'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useWatch, useI18n, useToast } from '@/features/hooks'
import axios from '../utils/axios'
import { Search, Trash2, ChevronLeft, ChevronRight } from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import StatusDot from '../components/ui/StatusDot'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function AdminPendingDomains(props) {
  const { t, locale } = useI18n()
  const toast = useToast()
  const domains = useBox([])
  const searchQuery = useBox('')
  const loading = useBox(true)
  const deleteModal = useRef(null)
  const domainToDelete = useBox(null)
  const deleting = useBox(false)
  const pagination = useBox({
    page: 1,
    per_page: 50,
    total: 0,
    total_pages: 0,
  })
  const searchTimer = useRef(null)
  const pendingCount = derived(() => domains.value.filter((d) => d.status === 'pending').length)
  const healthyCount = derived(() => domains.value.filter((d) => d.status === 'healthy').length)
  const unhealthyCount = derived(() => domains.value.filter((d) => d.status === 'unhealthy').length)
  const fetchDomains = async (page = 1) => {
    loading.value = true
    try {
      const params = {
        page: page,
        per_page: pagination.value.per_page,
      }
      if (searchQuery.value) {
        params.search = searchQuery.value
      }
      const res = await axios.get('/api/admin/pending-domains', {
        params,
      })
      domains.value = res.data.pending_domains || []
      if (res.data.pagination) {
        pagination.value = res.data.pagination
      }
    } catch (error) {
      toast.error(t('adminPendingDomains.fetchFailed') + ': ' + (error.response?.data?.error || error.message))
    } finally {
      loading.value = false
    }
  }
  useWatch(searchQuery, () => {
    clearTimeout(searchTimer.current)
    searchTimer.current = setTimeout(() => {
      fetchDomains(1)
    }, 400)
  })
  const changePage = (page) => {
    if (page >= 1 && page <= pagination.value.total_pages) {
      fetchDomains(page)
      window.scrollTo({
        top: 0,
        behavior: 'smooth',
      })
    }
  }
  const visiblePages = derived(() => {
    const current = pagination.value.page
    const total = pagination.value.total_pages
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
  const statCells = derived(() => [
    {
      key: 'pending',
      dot: 'bg-y-info',
      label: t('adminPendingDomains.pending'),
      value: pendingCount.value,
    },
    {
      key: 'healthy',
      dot: 'bg-y-mint',
      label: t('adminPendingDomains.healthy'),
      value: healthyCount.value,
    },
    {
      key: 'unhealthy',
      dot: 'bg-y-danger',
      label: t('adminPendingDomains.unhealthy'),
      value: unhealthyCount.value,
    },
  ])
  const pendingStatusTone = (status) =>
    ({
      pending: 'info',
      healthy: 'ok',
      unhealthy: 'danger',
    })[status] || 'muted'
  const getStatusText = (status) => {
    return t(`adminPendingDomains.status_${status}`)
  }
  const formatDate = (date) => {
    if (!date) return '-'
    return new Date(date).toLocaleString(locale.value, {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
    })
  }
  const getDaysSince = (date) => {
    if (!date) return 0
    const now = new Date()
    const then = new Date(date)
    return Math.floor((now - then) / (1000 * 60 * 60 * 24))
  }
  const deleteDomain = (domain) => {
    domainToDelete.value = domain
    deleteModal.current?.showModal()
  }
  const closeDeleteModal = () => {
    deleteModal.current?.close()
    domainToDelete.value = null
  }
  const confirmDelete = async () => {
    if (!domainToDelete.value) return
    deleting.value = true
    try {
      await axios.delete(`/api/admin/pending-domains/${domainToDelete.value.id}`)
      toast.success(t('adminPendingDomains.deleteSuccess'))
      closeDeleteModal()
      await fetchDomains()
    } catch (error) {
      toast.error(t('adminPendingDomains.deleteFailed') + ': ' + (error.response?.data?.error || error.message))
    } finally {
      deleting.value = false
    }
  }
  useMount(() => {
    fetchDomains()
  })
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('shell.adminArea')}
          title={t('uiAdmin1.pending.title')}
          description={t('adminPendingDomains.description')}
          actions={
            <>
              <span className="y-chip font-mono">
                {t('adminPendingDomains.totalCount', {
                  count: pagination.value.total,
                })}
              </span>
            </>
          }
        />
        <section
          className="y-panel grid grid-cols-1 divide-y divide-y-line sm:grid-cols-3 sm:divide-x sm:divide-y-0"
        >
          {(statCells.value ?? []).map((stat) => (
            <div key={stat.key} className="space-y-2 p-5">
              <p className="y-label flex items-center gap-2">
                <span aria-hidden="true" className={clsx('y-dot', stat.dot)} /> {stat.label}
              </p>
              <p className="font-mono text-3xl font-medium tracking-tight text-y-text">{stat.value}</p>
            </div>
          ))}
        </section>
        <section className="y-panel overflow-hidden">
          <div className="y-panel-header">
            <label className="relative block w-full sm:max-w-sm">
              <span className="sr-only">{t('common.search')}</span>
              <Search
                size={16}
                strokeWidth={1.5}
                className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-y-faint"
              />
              <input
                type="text"
                placeholder={t('adminPendingDomains.searchPlaceholder')}
                value={searchQuery.value ?? ''}
                onChange={($event) => {
                  searchQuery.value = $event.currentTarget.value
                }}
                className="input input-bordered h-10 min-h-0 w-full pl-9 font-mono text-sm"
              />
            </label>
          </div>
          {loading.value ? (
            <YLoader label={t('common.loading')} />
          ) : domains.value.length === 0 ? (
            <EmptyState title={t('adminPendingDomains.noData')} />
          ) : (
            <div className="overflow-x-auto">
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>{t('adminPendingDomains.domain')}</th>
                    <th>{t('adminPendingDomains.rootDomain')}</th>
                    <th>{t('adminPendingDomains.status')}</th>
                    <th>{t('adminPendingDomains.registeredAt')}</th>
                    <th>{t('adminPendingDomains.expiresAt')}</th>
                    <th>{t('adminPendingDomains.firstFailedAt')}</th>
                    <th className="text-right">{t('adminPendingDomains.actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(domains.value ?? []).map((domain) => (
                    <tr key={domain.id}>
                      <td data-label={t('adminPendingDomains.domain')}>
                        <span className="y-domain">{domain.full_domain}</span>
                      </td>
                      <td data-label={t('adminPendingDomains.rootDomain')}>
                        {domain.root_domain?.domain ? (
                          <span className="font-mono text-sm text-y-muted">{domain.root_domain.domain}</span>
                        ) : (
                          <span className="text-y-faint">—</span>
                        )}
                      </td>
                      <td data-label={t('adminPendingDomains.status')}>
                        <StatusDot tone={pendingStatusTone(domain.status)} label={getStatusText(domain.status)} />
                      </td>
                      <td data-label={t('adminPendingDomains.registeredAt')} className="whitespace-nowrap text-sm text-y-muted">
                        {formatDate(domain.registered_at)}
                      </td>
                      <td data-label={t('adminPendingDomains.expiresAt')} className="whitespace-nowrap text-sm text-y-muted">{formatDate(domain.expires_at)}</td>
                      <td data-label={t('adminPendingDomains.firstFailedAt')} className="whitespace-nowrap">
                        {domain.first_failed_at ? (
                          <Fragment>
                            <span className="block text-sm text-y-danger-text">
                              {formatDate(domain.first_failed_at)}
                            </span>
                            <span className="block text-xs text-y-faint">
                              {t('adminPendingDomains.daysAgo', {
                                days: getDaysSince(domain.first_failed_at),
                              })}
                            </span>
                          </Fragment>
                        ) : (
                          <span className="text-y-faint">—</span>
                        )}
                      </td>
                      <td data-label={t('adminPendingDomains.actions')} className="text-right">
                        <button
                          type="button"
                          title={t('adminPendingDomains.delete')}
                          aria-label={t('adminPendingDomains.delete')}
                          onClick={($event) => {
                            deleteDomain(domain)
                          }}
                          className="btn btn-ghost btn-sm btn-square text-y-danger-text"
                        >
                          <Trash2 size={16} strokeWidth={1.5} />
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {!loading.value && pagination.value.total_pages > 1 ? (
            <div
              className={
                'flex flex-col items-center justify-between gap-3 border-t border-y-line px-5 py-3 sm:flex-row'
              }
            >
              <p className="font-mono text-xs text-y-faint">
                {t('uiAdmin1.pageOf', {
                  page: pagination.value.page,
                  total: pagination.value.total_pages,
                })}
              </p>
              <div className="join">
                <button
                  type="button"
                  disabled={pagination.value.page === 1}
                  aria-label={t('common.previous')}
                  onClick={($event) => {
                    changePage(pagination.value.page - 1)
                  }}
                  className="join-item btn btn-ghost btn-sm btn-square"
                >
                  <ChevronLeft size={16} strokeWidth={1.5} />
                </button>
                {(visiblePages.value ?? []).map((page, index) => (
                  <Fragment key={index}>
                    {typeof page === 'number' ? (
                      <button
                        type="button"
                        aria-current={page === pagination.value.page ? 'page' : undefined}
                        onClick={($event) => {
                          changePage(page)
                        }}
                        className={clsx(
                          'join-item btn btn-ghost btn-sm min-w-[2.125rem] px-2 font-mono font-medium',
                          page === pagination.value.page ? 'bg-y-surface-2 text-y-mint-text' : 'text-y-muted',
                        )}
                      >
                        {page}
                      </button>
                    ) : (
                      <span
                        className="join-item flex h-[2.125rem] items-center px-2 font-mono text-xs text-y-faint"
                      >
                        …
                      </span>
                    )}
                  </Fragment>
                ))}
                <button
                  type="button"
                  disabled={pagination.value.page === pagination.value.total_pages}
                  aria-label={t('common.next')}
                  onClick={($event) => {
                    changePage(pagination.value.page + 1)
                  }}
                  className="join-item btn btn-ghost btn-sm btn-square"
                >
                  <ChevronRight size={16} strokeWidth={1.5} />
                </button>
              </div>
            </div>
          ) : null}
        </section>
        <dialog ref={deleteModal} className="modal">
          <div className="modal-box">
            <h3 className="text-lg font-semibold text-y-text">
              {t('adminPendingDomains.confirmDelete')}
            </h3>
            <p className="mt-3 text-sm leading-6 text-y-muted">
              {t('adminPendingDomains.confirmDeleteMessage', {
                domain: domainToDelete.value?.full_domain,
              })}
            </p>
            <div className="modal-action">
              <button
                type="button"
                onClick={closeDeleteModal}
                className="btn btn-ghost"
              >
                {t('common.cancel')}
              </button>
              <button
                type="button"
                disabled={deleting.value}
                onClick={confirmDelete}
                className="btn btn-error"
              >
                {deleting.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                {t('common.delete')}
              </button>
            </div>
          </div>
          <form method="dialog" className="modal-backdrop">
            <button
              onClick={closeDeleteModal}
            >
              {t('common.close')}
            </button>
          </form>
        </dialog>
      </div>
    </>
  )
})
