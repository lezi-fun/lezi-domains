'use client'

import { Fragment, useRef } from 'react'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useI18n, useToast } from '@/features/hooks'
import axios from '../utils/axios'
import { formatDateTime } from '../utils/time'
import { RefreshCw, Search, X, Eye, Trash2, ChevronLeft, ChevronRight, Copy } from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function AdminAbuseReports(props) {
  const { t } = useI18n()
  const toast = useToast()
  const loading = useBox(false)
  const reports = useBox([])
  const counts = useBox({
    open: 0,
    reviewing: 0,
    resolved: 0,
    dismissed: 0,
  })
  const total = useBox(0)
  const page = useBox(1)
  const pageSize = 20
  const statusFilter = useBox('')
  const searchQuery = useBox('')
  const showDetail = useBox(false)
  const selected = useBox(null)
  const draftStatus = useBox('open')
  const draftNote = useBox('')
  const saving = useBox(false)
  const showDelete = useBox(false)
  const deleteTarget = useBox(null)
  const deleting = useBox(false)
  const statusKeys = ['open', 'reviewing', 'resolved', 'dismissed']
  const statusTabs = derived(() => {
    const allCount = statusKeys.reduce((sum, k) => sum + (counts.value[k] || 0), 0)
    return [
      {
        key: '',
        label: t('abuseAdmin.tabs.all'),
        count: allCount,
      },
      ...statusKeys.map((k) => ({
        key: k,
        label: t(`abuseAdmin.tabs.${k}`),
        count: counts.value[k] || 0,
      })),
    ]
  })
  const totalPages = derived(() => Math.max(1, Math.ceil(total.value / pageSize)))
  const statusOptions = derived(() => [
    ...statusKeys.map((k) => ({
      value: k,
      label: t(`abuseAdmin.status.${k}`),
    })),
  ])
  const dirty = derived(() => {
    if (!selected.value) return false
    return draftStatus.value !== selected.value.status || draftNote.value !== (selected.value.admin_note || '')
  })
  const fetchReports = async () => {
    loading.value = true
    try {
      const params = {
        page: page.value,
        page_size: pageSize,
      }
      if (statusFilter.value) params.status = statusFilter.value
      if (searchQuery.value.trim()) params.search = searchQuery.value.trim()
      const { data } = await axios.get('/api/admin/abuse-reports', {
        params,
      })
      reports.value = data.reports || []
      total.value = data.total || 0
      counts.value = {
        open: 0,
        reviewing: 0,
        resolved: 0,
        dismissed: 0,
        ...(data.counts || {}),
      }
    } catch (error) {
      toast.error(error.response?.data?.error || t('abuseAdmin.toasts.fetchFailed'))
    } finally {
      loading.value = false
    }
  }
  const searchTimeout = useRef(null)
  const debouncedSearch = () => {
    if (searchTimeout.current) clearTimeout(searchTimeout.current)
    searchTimeout.current = setTimeout(() => {
      page.value = 1
      fetchReports()
    }, 400)
  }
  const clearSearch = () => {
    searchQuery.value = ''
    page.value = 1
    fetchReports()
  }
  const filterByStatus = (key) => {
    statusFilter.value = key
    page.value = 1
    fetchReports()
  }
  const goToPage = (p) => {
    if (p < 1 || p > totalPages.value) return
    page.value = p
    fetchReports()
  }
  const openDetail = (report) => {
    selected.value = report
    draftStatus.value = report.status
    draftNote.value = report.admin_note || ''
    showDetail.value = true
  }
  const closeDetail = () => {
    showDetail.value = false
    selected.value = null
  }
  const saveDetail = async () => {
    if (!selected.value) return
    saving.value = true
    try {
      const { data } = await axios.put(`/api/admin/abuse-reports/${selected.value.id}`, {
        status: draftStatus.value,
        admin_note: draftNote.value,
      })
      const updated = data.report
      const idx = reports.value.findIndex((r) => r.id === updated.id)
      if (idx !== -1) reports.value[idx] = updated
      selected.value = updated
      draftStatus.value = updated.status
      draftNote.value = updated.admin_note || ''
      toast.success(t('abuseAdmin.toasts.saveSuccess'))
      fetchReports()
    } catch (error) {
      toast.error(error.response?.data?.error || t('abuseAdmin.toasts.saveFailed'))
    } finally {
      saving.value = false
    }
  }
  const confirmDelete = (report) => {
    if (!report) return
    deleteTarget.value = report
    showDelete.value = true
  }
  const handleDelete = async () => {
    if (!deleteTarget.value) return
    deleting.value = true
    try {
      await axios.delete(`/api/admin/abuse-reports/${deleteTarget.value.id}`)
      toast.success(t('abuseAdmin.toasts.deleteSuccess'))
      showDelete.value = false
      if (selected.value?.id === deleteTarget.value.id) closeDetail()
      deleteTarget.value = null
      if (reports.value.length === 1 && page.value > 1) page.value -= 1
      fetchReports()
    } catch (error) {
      toast.error(error.response?.data?.error || t('abuseAdmin.toasts.deleteFailed'))
    } finally {
      deleting.value = false
    }
  }
  const copyUrl = async (url) => {
    try {
      await navigator.clipboard.writeText(url)
      toast.success(t('abuseAdmin.toasts.copySuccess'))
    } catch {
      toast.error(t('abuseAdmin.toasts.copyFailed'))
    }
  }
  const statusLabel = (s) => (statusKeys.includes(s) ? t(`abuseAdmin.status.${s}`) : s)
  const categoryLabel = (c) => t(`abuseAdmin.categories.${c}`, c)
  const domainStatusLabel = (s) =>
    s ? t(`abuseAdmin.domainStatus.${s}`, s) : t('abuseAdmin.domainStatus.unknown')
  const statusChipClass = (s) =>
    ({
      open: 'y-chip-danger',
      reviewing: 'y-chip-warn',
      resolved: 'y-chip-mint',
      dismissed: 'y-chip',
    })[s] || 'y-chip'
  const domainStatusChipClass = (s) =>
    ({
      active: 'y-chip-mint',
      suspended: 'y-chip-danger',
      expired: 'y-chip-warn',
    })[s] || 'y-chip'
  useMount(fetchReports)
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('shell.adminArea')}
          title={t('abuseAdmin.title')}
          description={t('abuseAdmin.description')}
          actions={
            <>
              <button
                type="button"
                disabled={loading.value}
                onClick={fetchReports}
                className="btn btn-outline gap-2"
              >
                {loading.value ? (
                  <span className="loading loading-spinner loading-sm" />
                ) : (
                  <RefreshCw size={16} strokeWidth={1.5} />
                )}{' '}
                {t('abuseAdmin.refresh')}
              </button>
            </>
          }
        />
        <div
          role="group"
          aria-label={t('abuseAdmin.columns.status')}
          className="y-seg w-fit max-w-full overflow-x-auto"
        >
          {(statusTabs.value ?? []).map((tab) => (
            <button
              key={tab.key}
              type="button"
              aria-pressed={statusFilter.value === tab.key}
              onClick={($event) => {
                filterByStatus(tab.key)
              }}
            >
              {tab.label} <span className="ml-1.5 font-mono text-xs opacity-80">{tab.count}</span>
            </button>
          ))}
        </div>
        <section className="y-panel overflow-hidden">
          <div className="y-panel-header">
            <label className="relative block w-full sm:max-w-md">
              <span className="sr-only">{t('common.search')}</span>
              <Search
                size={16}
                strokeWidth={1.5}
                className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-y-faint"
              />
              <input
                type="text"
                placeholder={t('abuseAdmin.searchPlaceholder')}
                value={searchQuery.value ?? ''}
                onChange={($event) => {
                  searchQuery.value = $event.currentTarget.value
                  debouncedSearch($event)
                }}
                className="input input-bordered h-10 min-h-0 w-full pl-9 pr-10 text-sm"
              />
              {searchQuery.value ? (
                <button
                  type="button"
                  aria-label={t('uiAdmin1.clearSearch')}
                  onClick={clearSearch}
                  className={
                    'btn btn-ghost btn-xs btn-square absolute right-2 top-1/2 -translate-y-1/2 text-y-faint'
                  }
                >
                  <X size={14} strokeWidth={1.5} />
                </button>
              ) : null}
            </label>
            <span className="font-mono text-xs text-y-faint">
              {t('abuseAdmin.totalCount', {
                count: total.value,
              })}
            </span>
          </div>
          {loading.value ? (
            <YLoader label={t('common.loading')} />
          ) : reports.value.length === 0 ? (
            <EmptyState
              title={
                searchQuery.value || statusFilter.value
                  ? t('abuseAdmin.noResults')
                  : t('abuseAdmin.noReports')
              }
              description={searchQuery.value || statusFilter.value ? '' : t('abuseAdmin.noReportsDesc')}
            />
          ) : (
            <div className="overflow-x-auto">
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>{t('abuseAdmin.columns.created')}</th>
                    <th>{t('abuseAdmin.columns.subdomain')}</th>
                    <th>{t('abuseAdmin.columns.category')}</th>
                    <th>{t('abuseAdmin.columns.reporter')}</th>
                    <th>{t('abuseAdmin.columns.status')}</th>
                    <th className="text-right">{t('abuseAdmin.columns.actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(reports.value ?? []).map((report) => (
                    <tr key={report.id}>
                      <td data-label={t('abuseAdmin.columns.created')} className="whitespace-nowrap text-sm text-y-muted">
                        {formatDateTime(report.created_at)}
                      </td>
                      <td data-label={t('abuseAdmin.columns.subdomain')}>
                        <button
                          type="button"
                          onClick={($event) => {
                            openDetail(report)
                          }}
                          className="y-domain block text-left"
                        >
                          {report.subdomain}
                        </button>
                        {report.domain_id ? (
                          <span className={clsx('mt-1 inline-block', domainStatusChipClass(report.domain_status))}>
                            {domainStatusLabel(report.domain_status)}
                          </span>
                        ) : (
                          <span className="y-tag mt-1">{t('abuseAdmin.notRegistered')}</span>
                        )}
                      </td>
                      <td data-label={t('abuseAdmin.columns.category')}>
                        <span className="y-tag">{categoryLabel(report.category)}</span>
                      </td>
                      <td data-label={t('abuseAdmin.columns.reporter')}>
                        {report.reporter_email ? (
                          <span className="break-all text-sm text-y-muted">{report.reporter_email}</span>
                        ) : (
                          <span className="text-y-faint">—</span>
                        )}
                      </td>
                      <td data-label={t('abuseAdmin.columns.status')} className="whitespace-nowrap">
                        <span className={clsx(statusChipClass(report.status))}>{statusLabel(report.status)}</span>
                      </td>
                      <td data-label={t('abuseAdmin.columns.actions')}>
                        <div className="flex justify-end gap-1">
                          <button
                            type="button"
                            title={t('abuseAdmin.actions.view')}
                            aria-label={t('abuseAdmin.actions.view')}
                            onClick={($event) => {
                              openDetail(report)
                            }}
                            className="btn btn-ghost btn-sm btn-square"
                          >
                            <Eye size={16} strokeWidth={1.5} />
                          </button>
                          <button
                            type="button"
                            title={t('common.delete')}
                            aria-label={t('common.delete')}
                            onClick={($event) => {
                              confirmDelete(report)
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
          {!loading.value && totalPages.value > 1 ? (
            <div
              className={
                'flex flex-col items-center justify-between gap-3 border-t border-y-line px-5 py-3 sm:flex-row'
              }
            >
              <p className="font-mono text-xs text-y-faint">
                {t('uiAdmin1.pageOf', {
                  page: page.value,
                  total: totalPages.value,
                })}
              </p>
              <div className="join">
                <button
                  type="button"
                  disabled={page.value === 1}
                  aria-label={t('common.previous')}
                  onClick={($event) => {
                    goToPage(page.value - 1)
                  }}
                  className="join-item btn btn-ghost btn-sm btn-square"
                >
                  <ChevronLeft size={16} strokeWidth={1.5} />
                </button>
                <span className="join-item flex h-[2.125rem] items-center px-3 font-mono text-xs text-y-muted">
                  {page.value}
                </span>
                <button
                  type="button"
                  disabled={page.value >= totalPages.value}
                  aria-label={t('common.next')}
                  onClick={($event) => {
                    goToPage(page.value + 1)
                  }}
                  className="join-item btn btn-ghost btn-sm btn-square"
                >
                  <ChevronRight size={16} strokeWidth={1.5} />
                </button>
              </div>
            </div>
          ) : null}
        </section>
        <dialog
          className={clsx('modal', {
            'modal-open': showDetail.value,
          })}
        >
          <div className="modal-box w-11/12 max-w-2xl">
            {selected.value ? (
              <div className="space-y-5">
                <div className="flex flex-wrap items-center gap-3">
                  <h3 className="text-lg font-semibold text-y-text">{t('abuseAdmin.detail.title')}</h3>
                  <span className="y-domain">{selected.value.subdomain}</span>
                  <span className={clsx(statusChipClass(selected.value.status))}>
                    {statusLabel(selected.value.status)}
                  </span>
                </div>
                <dl className="grid grid-cols-1 gap-x-6 gap-y-4 sm:grid-cols-2">
                  <div>
                    <dt className="y-label">{t('abuseAdmin.detail.id')}</dt>
                    <dd className="mt-1 font-mono text-sm text-y-text">{selected.value.id}</dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('abuseAdmin.detail.reportedAt')}</dt>
                    <dd className="mt-1 text-sm text-y-text">{formatDateTime(selected.value.created_at)}</dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('abuseAdmin.detail.category')}</dt>
                    <dd className="mt-1">
                      <span className="y-tag">{categoryLabel(selected.value.category)}</span>
                    </dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('abuseAdmin.detail.reporterEmail')}</dt>
                    <dd className="mt-1 break-all text-sm text-y-text">
                      {selected.value.reporter_email || '—'}
                    </dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('abuseAdmin.detail.reporterIp')}</dt>
                    <dd className="mt-1 font-mono text-sm text-y-text">{selected.value.reporter_ip || '—'}</dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('abuseAdmin.detail.matchedDomain')}</dt>
                    <dd className="mt-1 text-sm text-y-text">
                      {selected.value.domain_id ? (
                        <Fragment>
                          <span className="font-mono">#{selected.value.domain_id}</span>
                          <span className={clsx('ml-2', domainStatusChipClass(selected.value.domain_status))}>
                            {domainStatusLabel(selected.value.domain_status)}
                          </span>
                        </Fragment>
                      ) : (
                        <span className="text-y-faint">{t('abuseAdmin.notRegistered')}</span>
                      )}
                    </dd>
                  </div>
                  {selected.value.resolved_at ? (
                    <div>
                      <dt className="y-label">{t('abuseAdmin.detail.resolvedAt')}</dt>
                      <dd className="mt-1 text-sm text-y-text">{formatDateTime(selected.value.resolved_at)}</dd>
                    </div>
                  ) : null}
                </dl>
                <div>
                  <p className="y-label">{t('abuseAdmin.detail.url')}</p>
                  {selected.value.url ? (
                    <div className="y-inset mt-1.5 flex items-start gap-2 px-3 py-2">
                      <span className="min-w-0 flex-1 break-all font-mono text-xs text-y-text">
                        {selected.value.url}
                      </span>
                      <button
                        type="button"
                        title={t('abuseAdmin.detail.copyUrl')}
                        aria-label={t('abuseAdmin.detail.copyUrl')}
                        onClick={($event) => {
                          copyUrl(selected.value.url)
                        }}
                        className="btn btn-ghost btn-xs btn-square shrink-0"
                      >
                        <Copy size={14} strokeWidth={1.5} />
                      </button>
                    </div>
                  ) : null}
                  {selected.value.url ? (
                    <p className="mt-1.5 text-xs text-y-warn">{t('abuseAdmin.detail.urlWarning')}</p>
                  ) : (
                    <p className="mt-1.5 text-sm text-y-faint">{t('abuseAdmin.detail.noUrl')}</p>
                  )}
                </div>
                <div>
                  <p className="y-label">{t('abuseAdmin.detail.details')}</p>
                  <div
                    className={
                      'y-inset mt-1.5 max-h-48 overflow-y-auto whitespace-pre-wrap break-words px-3 py-2 text-sm leading-6 text-y-text'
                    }
                  >
                    {selected.value.details}
                  </div>
                </div>
                <div className="y-field">
                  <label htmlFor="abuse-admin-note" className="y-field-label">
                    {t('abuseAdmin.detail.adminNote')}
                  </label>
                  <textarea
                    id="abuse-admin-note"
                    placeholder={t('abuseAdmin.detail.adminNotePlaceholder')}
                    value={draftNote.value ?? ''}
                    onChange={($event) => {
                      draftNote.value = $event.currentTarget.value
                    }}
                    className="textarea textarea-bordered h-24 w-full"
                  />
                </div>
                <div className="y-field">
                  <span className="y-field-label">{t('abuseAdmin.detail.setStatus')}</span>
                  <div className="flex flex-wrap gap-2">
                    {(statusOptions.value ?? []).map((opt) => (
                      <button
                        key={opt.value}
                        type="button"
                        aria-pressed={draftStatus.value === opt.value}
                        onClick={($event) => {
                          draftStatus.value = opt.value
                        }}
                        className={clsx(
                          'btn btn-sm',
                          draftStatus.value === opt.value ? 'btn-primary' : 'btn-outline',
                        )}
                      >
                        {opt.label}
                      </button>
                    ))}
                  </div>
                </div>
              </div>
            ) : null}
            <div className="modal-action justify-between">
              <button
                type="button"
                onClick={($event) => {
                  confirmDelete(selected.value)
                }}
                className="btn btn-error btn-outline"
              >
                {t('common.delete')}
              </button>
              <div className="flex gap-2">
                <button
                  type="button"
                  onClick={closeDetail}
                  className="btn btn-ghost"
                >
                  {t('common.cancel')}
                </button>
                <button
                  type="button"
                  disabled={saving.value || !dirty.value}
                  onClick={saveDetail}
                  className="btn btn-primary"
                >
                  {saving.value ? (
                    <span className="loading loading-spinner loading-sm" />
                  ) : (
                    <span>{t('abuseAdmin.actions.save')}</span>
                  )}
                </button>
              </div>
            </div>
          </div>
          <form
            method="dialog"
            onClick={closeDetail}
            className="modal-backdrop"
          >
            <button>{t('common.close')}</button>
          </form>
        </dialog>
        <dialog
          className={clsx('modal', {
            'modal-open': showDelete.value,
          })}
        >
          <div className="modal-box">
            <h3 className="text-lg font-semibold text-y-text">{t('abuseAdmin.confirmDeleteTitle')}</h3>
            <p className="mt-3 text-sm leading-6 text-y-muted">
              {t('abuseAdmin.confirmDeleteMessage', {
                subdomain: deleteTarget.value?.subdomain,
              })}
            </p>
            <div className="modal-action">
              <button
                type="button"
                onClick={($event) => {
                  showDelete.value = false
                }}
                className="btn btn-ghost"
              >
                {t('common.cancel')}
              </button>
              <button
                type="button"
                disabled={deleting.value}
                onClick={handleDelete}
                className="btn btn-error"
              >
                {deleting.value ? (
                  <span className="loading loading-spinner loading-sm" />
                ) : (
                  <span>{t('common.delete')}</span>
                )}
              </button>
            </div>
          </div>
          <form
            method="dialog"
            onClick={($event) => {
              showDelete.value = false
            }}
            className="modal-backdrop"
          >
            <button>{t('common.close')}</button>
          </form>
        </dialog>
      </div>
    </>
  )
})
