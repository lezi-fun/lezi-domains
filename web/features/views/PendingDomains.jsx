'use client'

import { useRef } from 'react'
import { observer } from 'mobx-react-lite'
import { useBox, derived, useMount, useWatch, useI18n, useToast } from '@/features/hooks'
import { ChevronLeft, ChevronRight, Info, Search } from 'lucide-react'
import axios from '../utils/axios'
import YLoader from '../components/brand/YLoader'
import StatusDot from '../components/ui/StatusDot'
import EmptyState from '../components/ui/EmptyState'
export default observer(function PendingDomains(props) {
  const { t, locale } = useI18n()
  const toast = useToast()
  const domains = useBox([])
  const searchQuery = useBox('')
  const loading = useBox(true)
  const pagination = useBox({
    page: 1,
    per_page: 50,
    total: 0,
    total_pages: 0,
  })
  const searchTimer = useRef(null)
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
      const res = await axios.get('/api/public/pending-domains', {
        params,
      })
      domains.value = res.data.pending_domains || []
      if (res.data.pagination) {
        pagination.value = res.data.pagination
      }
    } catch (error) {
      toast.error(t('pendingDomains.fetchFailed') + ': ' + (error.response?.data?.error || error.message))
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
  const getStatusText = (status) => {
    return t(`pendingDomains.status_${status}`)
  }
  const statusTone = (status) => {
    const tones = {
      pending: 'info',
      healthy: 'ok',
      unhealthy: 'danger',
    }
    return tones[status] || 'muted'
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
  useMount(() => {
    fetchDomains()
  })
  return (
    <>
      <div className="y-container py-14 sm:py-16">
        <div className="max-w-2xl">
          <p className="y-eyebrow">{t('uiPublic.pending.eyebrow')}</p>
          <h1 className="y-h1 mt-4">{t('pendingDomains.title')}</h1>
          <p className="y-lead mt-4">{t('pendingDomains.description')}</p>
        </div>
        <div
          className={
            'mt-10 grid grid-cols-1 gap-px overflow-hidden rounded-lg border border-y-line bg-y-line sm:grid-cols-3'
          }
        >
          <div className="bg-y-surface px-6 py-6">
            <p className="y-label">{t('pendingDomains.total')}</p>
            <p className="mt-3 font-mono text-3xl font-medium tracking-tight text-y-text">
              {pagination.value.total}
            </p>
          </div>
          <div className="bg-y-surface px-6 py-6">
            <p className="y-label flex items-center gap-2">
              <span aria-hidden="true" className="y-dot bg-y-mint" />
              {t('pendingDomains.healthy')}
            </p>
            <p className="mt-3 font-mono text-3xl font-medium tracking-tight text-y-text">
              {healthyCount.value}
            </p>
          </div>
          <div className="bg-y-surface px-6 py-6">
            <p className="y-label flex items-center gap-2">
              <span aria-hidden="true" className="y-dot bg-y-danger" />
              {t('pendingDomains.unhealthy')}
            </p>
            <p className="mt-3 font-mono text-3xl font-medium tracking-tight text-y-text">
              {unhealthyCount.value}
            </p>
            <p className="mt-1 text-sm text-y-faint">{t('pendingDomains.willBeDeleted')}</p>
          </div>
        </div>
        <div className="y-panel mt-6 overflow-hidden">
          <div className="border-b border-y-line p-3 sm:p-4">
            <label className="relative block">
              <Search
                size={16}
                strokeWidth={1.5}
                className="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-y-faint"
              />
              <input
                type="text"
                placeholder={t('pendingDomains.searchPlaceholder')}
                autoComplete="off"
                autoCapitalize="off"
                spellCheck="false"
                value={searchQuery.value ?? ''}
                onChange={($event) => {
                  searchQuery.value = $event.currentTarget.value
                }}
                className="input input-bordered w-full pl-10 font-mono"
              />
            </label>
          </div>
          {loading.value ? (
            <YLoader label={t('common.loading')} />
          ) : (
            <div className="overflow-x-auto">
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>{t('pendingDomains.domain')}</th>
                    <th>{t('pendingDomains.rootDomain')}</th>
                    <th>{t('pendingDomains.status')}</th>
                    <th>{t('pendingDomains.expiresAt')}</th>
                    <th>{t('pendingDomains.firstFailedAt')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(domains.value ?? []).map((domain) => (
                    <tr key={domain.id}>
                      <td data-label={t('pendingDomains.domain')} className="font-mono font-medium">{domain.full_domain}</td>
                      <td data-label={t('pendingDomains.rootDomain')} className="font-mono text-y-muted">{domain.root_domain?.domain || 'N/A'}</td>
                      <td data-label={t('pendingDomains.status')} className="whitespace-nowrap">
                        <StatusDot tone={statusTone(domain.status)} label={getStatusText(domain.status)} />
                      </td>
                      <td data-label={t('pendingDomains.expiresAt')} className="whitespace-nowrap font-mono text-xs text-y-muted">
                        {formatDate(domain.expires_at)}
                      </td>
                      <td data-label={t('pendingDomains.firstFailedAt')} className="whitespace-nowrap">
                        {domain.first_failed_at ? (
                          <div>
                            <span className="font-mono text-xs text-y-danger-text">
                              {formatDate(domain.first_failed_at)}
                            </span>
                            <p className="mt-1 text-xs text-y-muted">
                              {t('pendingDomains.daysAgo', {
                                days: getDaysSince(domain.first_failed_at),
                              })}{' '}
                              {getDaysSince(domain.first_failed_at) >= 30 ? (
                                <span className="font-medium text-y-danger-text">
                                  {' '}
                                  · {t('pendingDomains.willBeDeleted')}
                                </span>
                              ) : null}
                            </p>
                          </div>
                        ) : (
                          <span className="text-y-faint">—</span>
                        )}
                      </td>
                    </tr>
                  ))}
                  {domains.value.length === 0 ? (
                    <tr>
                      <td colSpan="5" className="!p-0">
                        <EmptyState title={t('pendingDomains.noData')} />
                      </td>
                    </tr>
                  ) : null}
                </tbody>
              </table>
            </div>
          )}
        </div>
        {!loading.value && pagination.value.total_pages > 1 ? (
          <nav className="mt-6 flex items-center justify-center gap-2">
            <button
              type="button"
              disabled={pagination.value.page === 1}
              aria-label={t('common.previous')}
              onClick={($event) => {
                changePage(pagination.value.page - 1)
              }}
              className="btn btn-ghost btn-sm px-2 disabled:border-transparent disabled:bg-transparent"
            >
              <ChevronLeft size={16} strokeWidth={1.5} />
            </button>
            <span className="px-2 font-mono text-sm text-y-muted">
              {t('pendingDomains.page')} {pagination.value.page} / {pagination.value.total_pages}
            </span>
            <button
              type="button"
              disabled={pagination.value.page === pagination.value.total_pages}
              aria-label={t('common.next')}
              onClick={($event) => {
                changePage(pagination.value.page + 1)
              }}
              className="btn btn-ghost btn-sm px-2 disabled:border-transparent disabled:bg-transparent"
            >
              <ChevronRight size={16} strokeWidth={1.5} />
            </button>
          </nav>
        ) : null}
        <div className="y-panel mt-6 flex items-start gap-3 px-5 py-4">
          <Info size={18} strokeWidth={1.5} className="mt-0.5 shrink-0 text-y-info" />
          <p className="text-sm leading-6 text-y-muted">{t('pendingDomains.infoText')}</p>
        </div>
      </div>
    </>
  )
})
