'use client'

import { ChoiceSelect } from '@/components/choice-select'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useI18n, useToast } from '@/features/hooks'
import { RefreshCw, Search, ChevronLeft, ChevronRight, Check, X } from 'lucide-react'
import axios from '../utils/axios'
import PageHeader from '../components/ui/PageHeader'
import StatusDot from '../components/ui/StatusDot'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function AdminScanStatus(props) {
  const { t, locale } = useI18n()
  const toast = useToast()

  // Tab state
  const activeTab = useBox('summaries')
  const quota = useBox({})
  const loadingQuota = useBox(false)
  const summaries = useBox([])
  const loadingSummaries = useBox(false)
  const searchQuery = useBox('')
  const statusFilter = useBox('')
  const summaryPagination = useBox({
    page: 1,
    page_size: 50,
    total: 0,
    total_pages: 0,
  })
  const selectedDomain = useBox(null)
  const scanRecords = useBox([])
  const loadingRecords = useBox(false)
  const recordPagination = useBox({
    page: 1,
    page_size: 50,
    total: 0,
    total_pages: 0,
  })
  const suspendHistories = useBox([])
  const loadingHistory = useBox(false)
  const historySearchQuery = useBox('')
  const historyPagination = useBox({
    page: 1,
    page_size: 20,
    total: 0,
    total_pages: 0,
  })
  useMount(() => {
    fetchQuota()
    fetchSuspendHistory()
    fetchSummaries()
  })
  const fetchQuota = async () => {
    loadingQuota.value = true
    try {
      const response = await axios.get('/api/admin/api-quota')
      quota.value = response.data
    } catch (error) {
      console.error('Failed to fetch quota:', error)
      toast.error(t('scanStatus.fetchQuotaFailed'))
    } finally {
      loadingQuota.value = false
    }
  }
  const fetchSummaries = async () => {
    loadingSummaries.value = true
    try {
      const params = {
        page: summaryPagination.value.page,
        page_size: summaryPagination.value.page_size,
      }
      if (searchQuery.value) {
        params.search = searchQuery.value
      }
      if (statusFilter.value) {
        params.status = statusFilter.value
      }
      const response = await axios.get('/api/admin/scan-summaries', {
        params,
      })
      summaries.value = response.data.summaries || []
      if (response.data.pagination) {
        summaryPagination.value = response.data.pagination
      }
    } catch (error) {
      console.error('Failed to fetch summaries:', error)
      toast.error(t('scanStatus.fetchSummariesFailed'))
    } finally {
      loadingSummaries.value = false
    }
  }
  const goToSummaryPage = (page) => {
    summaryPagination.value.page = page
    fetchSummaries()
  }
  const fetchSuspendHistory = async () => {
    loadingHistory.value = true
    try {
      const params = {
        page: historyPagination.value.page,
        page_size: historyPagination.value.page_size,
      }
      if (historySearchQuery.value) {
        params.search = historySearchQuery.value
      }
      const response = await axios.get('/api/admin/suspend-history', {
        params,
      })
      suspendHistories.value = response.data.histories || []
      if (response.data.pagination) {
        historyPagination.value = response.data.pagination
      }
    } catch (error) {
      console.error('Failed to fetch suspend history:', error)
      toast.error(t('scanStatus.fetchHistoryFailed'))
    } finally {
      loadingHistory.value = false
    }
  }
  const goToHistoryPage = (page) => {
    historyPagination.value.page = page
    fetchSuspendHistory()
  }
  const viewDetails = async (summary) => {
    selectedDomain.value = summary
    recordPagination.value.page = 1
    await fetchScanRecords()
  }
  const fetchScanRecords = async () => {
    if (!selectedDomain.value) return
    loadingRecords.value = true
    try {
      const params = {
        domain_id: selectedDomain.value.domain_id,
        page: recordPagination.value.page,
        page_size: recordPagination.value.page_size,
      }
      const response = await axios.get('/api/admin/scan-records', {
        params,
      })
      scanRecords.value = response.data.scans || []
      if (response.data.pagination) {
        recordPagination.value = response.data.pagination
      }
    } catch (error) {
      console.error('Failed to fetch scan records:', error)
      toast.error(t('scanStatus.fetchRecordsFailed'))
    } finally {
      loadingRecords.value = false
    }
  }
  const goToRecordPage = (page) => {
    recordPagination.value.page = page
    fetchScanRecords()
  }
  const closeDetails = () => {
    selectedDomain.value = null
    scanRecords.value = []
  }
  const quotaMeter = (key, name, data, fallbackLimit) => {
    const used = data?.used || 0
    const limit = data?.limit || fallbackLimit
    const remaining = data?.remaining ?? Math.max(limit - used, 0)
    const pct = limit > 0 ? Math.min(100, Math.round((used / limit) * 100)) : 0
    const barClass = pct >= 100 ? 'bg-y-danger' : pct >= 85 ? 'bg-y-warn' : 'bg-y-mint'
    return {
      key,
      name,
      used,
      limit,
      remaining,
      pct,
      barClass,
    }
  }
  const quotaMeters = derived(() => [
    quotaMeter('google_safe_browsing', 'Google Safe Browsing', quota.value.google_safe_browsing, 10000),
    quotaMeter('virustotal', 'VirusTotal', quota.value.virustotal, 500),
  ])
  const healthLabel = (health) => {
    if (['healthy', 'degraded', 'down'].includes(health)) return t(`scanStatus.${health}`)
    return health || '-'
  }
  const getHealthTone = (health) => {
    const tones = {
      healthy: 'ok',
      degraded: 'warn',
      down: 'danger',
    }
    return tones[health] || 'muted'
  }
  const getStatusTone = (status) => {
    if (
      status === 'success' ||
      status === 'online' ||
      status === 'resolved' ||
      status === 'valid' ||
      status === 'safe' ||
      status === 'clean'
    ) {
      return 'ok'
    }
    if (
      status === 'failed' ||
      status === 'offline' ||
      status === 'invalid' ||
      status === 'unsafe' ||
      status === 'malicious'
    ) {
      return 'danger'
    }
    return 'muted'
  }
  const getScanStatusTone = (status) => {
    if (status === 'success') return 'ok'
    if (status === 'threat_detected') return 'danger'
    if (status === 'failed') return 'warn'
    if (status === 'quota_exceeded') return 'info'
    return 'muted'
  }
  const getSafeBrowsingTone = (status) => {
    if (status === 'safe') return 'ok'
    if (status === 'unsafe') return 'danger'
    return 'muted'
  }
  const getVirusTotalTone = (status) => {
    if (status === 'clean') return 'ok'
    if (status === 'malicious') return 'danger'
    if (status === 'suspicious') return 'warn'
    return 'muted'
  }
  const getUptimeClass = (uptime) => {
    if (!uptime) return 'text-y-faint'
    if (uptime >= 99) return 'text-y-mint-text font-medium'
    if (uptime >= 95) return 'text-y-text'
    if (uptime >= 90) return 'text-y-warn'
    return 'text-y-danger-text font-medium'
  }
  const formatDate = (dateString) => {
    if (!dateString) return '-'
    return new Date(dateString).toLocaleString(locale.value, {
      month: 'short',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
    })
  }
  const formatDateTime = (dateString) => {
    if (!dateString) return '-'
    return new Date(dateString).toLocaleString(locale.value, {
      year: 'numeric',
      month: 'short',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
    })
  }
  const formatScanDetails = (details) => {
    if (!details) return '-'
    try {
      const parsed = JSON.parse(details)
      if (parsed.safe !== undefined) {
        return parsed.safe ? 'Safe' : 'Unsafe'
      }
      if (parsed.malicious !== undefined) {
        return `M:${parsed.malicious} S:${parsed.suspicious} H:${parsed.harmless}`
      }
      return details.substring(0, 50)
    } catch {
      return details.substring(0, 50)
    }
  }
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('shell.adminArea')}
          title={t('uiAdmin3.scan.title')}
          description={t('uiAdmin3.scan.description')}
          actions={
            <>
              <button
                type="button"
                disabled={loadingQuota.value}
                onClick={fetchQuota}
                className="btn btn-outline btn-sm gap-1.5"
              >
                <RefreshCw
                  size={16}
                  strokeWidth={1.5}
                  className={clsx({
                    'animate-spin': loadingQuota.value,
                  })}
                />{' '}
                {t('uiAdmin3.scan.refreshQuota')}
              </button>
            </>
          }
        />
        <section className="y-panel">
          <div className="y-panel-header">
            <h2 className="text-base font-semibold text-y-text">{t('uiAdmin3.scan.quotaTitle')}</h2>
          </div>
          {loadingQuota.value ? (
            <YLoader size={32} />
          ) : (
            <div className="grid grid-cols-1 md:grid-cols-2">
              {(quotaMeters.value ?? []).map((meter, index) => (
                <div
                  key={meter.key}
                  className={clsx('space-y-3 px-5 py-5', {
                    'border-t border-y-line md:border-l md:border-t-0': index > 0,
                  })}
                >
                  <div className="flex items-center justify-between gap-3">
                    <p className="y-label">{meter.name}</p>
                    <span className="font-mono text-xs text-y-faint">{meter.pct}%</span>
                  </div>
                  <p className="font-mono text-3xl font-medium tracking-tight text-y-text">
                    {meter.used}
                    <span className="text-lg text-y-faint"> / {meter.limit}</span>
                  </p>
                  <div
                    role="progressbar"
                    aria-valuenow={meter.used}
                    aria-valuemin="0"
                    aria-valuemax={meter.limit}
                    className="h-1 w-full overflow-hidden rounded-full bg-y-surface-2"
                  >
                    <div
                      style={{
                        width: meter.pct + '%',
                      }}
                      className={clsx('h-full rounded-full transition-[width] duration-300', meter.barClass)}
                    />
                  </div>
                  <p className="text-sm text-y-muted">
                    {t('scanStatus.remaining')}:{' '}
                    <span className="font-mono text-y-text">{meter.remaining}</span>
                  </p>
                </div>
              ))}
            </div>
          )}
        </section>
        <section className="y-panel">
          <div className="y-panel-header">
            <div role="tablist" className="tabs tabs-boxed w-full sm:w-fit">
              <button
                type="button"
                role="tab"
                aria-selected={activeTab.value === 'summaries'}
                onClick={($event) => {
                  activeTab.value = 'summaries'
                }}
                className={clsx('tab flex-1 sm:flex-none', {
                  'tab-active': activeTab.value === 'summaries',
                })}
              >
                {t('uiAdmin3.scan.summariesTab')}
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={activeTab.value === 'history'}
                onClick={($event) => {
                  activeTab.value = 'history'
                }}
                className={clsx('tab flex-1 sm:flex-none', {
                  'tab-active': activeTab.value === 'history',
                })}
              >
                {t('uiAdmin3.scan.historyTab')}
              </button>
            </div>
          </div>
          <div hidden={!(activeTab.value === 'summaries')}>
            <div className="flex flex-col gap-3 border-b border-y-line px-5 py-4 sm:flex-row sm:items-center">
              <label className="input input-bordered flex min-w-0 flex-1 items-center gap-2">
                <Search size={16} strokeWidth={1.5} className="shrink-0 text-y-faint" />
                <input
                  type="text"
                  placeholder={t('scanStatus.searchPlaceholder')}
                  autoComplete="off"
                  spellCheck="false"
                  value={searchQuery.value ?? ''}
                  onKeyUp={($event) => {
                    if ($event.key !== 'Enter') return
                    fetchSummaries($event)
                  }}
                  onChange={($event) => {
                    searchQuery.value = $event.currentTarget.value
                  }}
                  className="min-w-0 grow bg-transparent font-mono text-sm"
                />
              </label>
              <ChoiceSelect
                value={statusFilter.value ?? ''}
                onValueChange={value => {
                  statusFilter.value = value
                  fetchSummaries()
                }}
                className="select select-bordered sm:w-44"
                aria-label={t('admin.status')}
                options={[
                  { value: '', label: t('scanStatus.allStatus') },
                  { value: 'healthy', label: t('scanStatus.healthy') },
                  { value: 'degraded', label: t('scanStatus.degraded') },
                  { value: 'down', label: t('scanStatus.down') },
                ]}
              />
              <button
                type="button"
                onClick={fetchSummaries}
                className="btn btn-primary"
              >
                {t('scanStatus.search')}
              </button>
            </div>
            {loadingSummaries.value ? (
              <YLoader label={t('common.loading')} />
            ) : summaries.value.length === 0 ? (
              <EmptyState
                title={t('scanStatus.noData')}
                description={t('uiAdmin3.scan.noDataDesc')}
              />
            ) : (
              <div>
                <div className="overflow-x-auto">
                  <table data-responsive="rows" className="y-table">
                    <thead>
                      <tr>
                        <th>{t('scanStatus.domain')}</th>
                        <th>{t('scanStatus.overallHealth')}</th>
                        <th>{t('scanStatus.httpStatus')}</th>
                        <th>{t('scanStatus.dnsStatus')}</th>
                        <th>{t('scanStatus.sslStatus')}</th>
                        <th>{t('scanStatus.safeBrowsing')}</th>
                        <th>{t('scanStatus.virusTotal')}</th>
                        <th>{t('scanStatus.uptime')}</th>
                        <th>{t('scanStatus.lastScanned')}</th>
                        <th className="text-right">{t('scanStatus.actions')}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {(summaries.value ?? []).map((summary) => (
                        <tr key={summary.domain_id}>
                          <td data-label={t('scanStatus.domain')}>
                            <span className="y-domain whitespace-nowrap">{summary.domain_name}</span>
                          </td>
                          <td data-label={t('scanStatus.overallHealth')} className="whitespace-nowrap">
                            <StatusDot
                              tone={getHealthTone(summary.overall_health)}
                              label={healthLabel(summary.overall_health)}
                            />
                          </td>
                          <td data-label={t('scanStatus.httpStatus')} className="whitespace-nowrap">
                            <StatusDot
                              tone={getStatusTone(summary.http_status)}
                              label={summary.http_status || '-'}
                            />
                          </td>
                          <td data-label={t('scanStatus.dnsStatus')} className="whitespace-nowrap">
                            <StatusDot
                              tone={getStatusTone(summary.dns_status)}
                              label={summary.dns_status || '-'}
                            />
                          </td>
                          <td data-label={t('scanStatus.sslStatus')} className="whitespace-nowrap">
                            <StatusDot
                              tone={getStatusTone(summary.ssl_status)}
                              label={summary.ssl_status || '-'}
                            />
                          </td>
                          <td data-label={t('scanStatus.safeBrowsing')} className="whitespace-nowrap">
                            <StatusDot
                              tone={getSafeBrowsingTone(summary.safe_browsing_status)}
                              label={summary.safe_browsing_status || '-'}
                            />
                          </td>
                          <td data-label={t('scanStatus.virusTotal')} className="whitespace-nowrap">
                            <StatusDot
                              tone={getVirusTotalTone(summary.virustotal_status)}
                              label={summary.virustotal_status || '-'}
                            />
                          </td>
                          <td data-label={t('scanStatus.uptime')} className="whitespace-nowrap font-mono text-sm">
                            <span className={clsx(getUptimeClass(summary.uptime_percentage))}>
                              {summary.uptime_percentage ? summary.uptime_percentage.toFixed(2) + '%' : '-'}
                            </span>
                          </td>
                          <td data-label={t('scanStatus.lastScanned')} className="whitespace-nowrap font-mono text-xs text-y-muted">
                            {formatDate(summary.last_scanned_at)}
                          </td>
                          <td data-label={t('scanStatus.actions')} className="text-right">
                            <button
                              type="button"
                              onClick={($event) => {
                                viewDetails(summary)
                              }}
                              className="btn btn-ghost btn-xs gap-1"
                            >
                              {t('scanStatus.viewDetails')} <ChevronRight size={14} strokeWidth={1.5} />
                            </button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
                {summaryPagination.value.total_pages > 1 ? (
                  <div className="flex items-center justify-between gap-3 border-t border-y-line px-5 py-3">
                    <span className="font-mono text-xs text-y-faint">
                      {t('uiAdmin3.pageOf', {
                        page: summaryPagination.value.page,
                        total: summaryPagination.value.total_pages,
                      })}
                    </span>
                    <div className="flex items-center gap-1">
                      <button
                        type="button"
                        disabled={summaryPagination.value.page === 1}
                        aria-label={t('uiAdmin3.prevPage')}
                        onClick={($event) => {
                          goToSummaryPage(summaryPagination.value.page - 1)
                        }}
                        className="btn btn-ghost btn-sm btn-square"
                      >
                        <ChevronLeft size={16} strokeWidth={1.5} />
                      </button>
                      <button
                        type="button"
                        disabled={summaryPagination.value.page === summaryPagination.value.total_pages}
                        aria-label={t('uiAdmin3.nextPage')}
                        onClick={($event) => {
                          goToSummaryPage(summaryPagination.value.page + 1)
                        }}
                        className="btn btn-ghost btn-sm btn-square"
                      >
                        <ChevronRight size={16} strokeWidth={1.5} />
                      </button>
                    </div>
                  </div>
                ) : null}
              </div>
            )}
          </div>
          <div hidden={!(activeTab.value === 'history')}>
            <div className="flex flex-col gap-3 border-b border-y-line px-5 py-4 sm:flex-row sm:items-center">
              <label className="input input-bordered flex min-w-0 flex-1 items-center gap-2">
                <Search size={16} strokeWidth={1.5} className="shrink-0 text-y-faint" />
                <input
                  type="text"
                  placeholder={t('scanStatus.searchDomain')}
                  autoComplete="off"
                  spellCheck="false"
                  value={historySearchQuery.value ?? ''}
                  onKeyUp={($event) => {
                    if ($event.key !== 'Enter') return
                    fetchSuspendHistory($event)
                  }}
                  onChange={($event) => {
                    historySearchQuery.value = $event.currentTarget.value
                  }}
                  className="min-w-0 grow bg-transparent font-mono text-sm"
                />
              </label>
              <button
                type="button"
                onClick={fetchSuspendHistory}
                className="btn btn-primary"
              >
                {t('scanStatus.search')}
              </button>
            </div>
            {loadingHistory.value ? (
              <YLoader label={t('common.loading')} />
            ) : suspendHistories.value.length === 0 ? (
              <EmptyState
                title={t('scanStatus.noHistory')}
                description={t('uiAdmin3.scan.noHistoryDesc')}
              />
            ) : (
              <div>
                <div className="overflow-x-auto">
                  <table data-responsive="rows" className="y-table">
                    <thead>
                      <tr>
                        <th>{t('scanStatus.domain')}</th>
                        <th>{t('scanStatus.reason')}</th>
                        <th>{t('scanStatus.details')}</th>
                        <th>{t('scanStatus.suspendedAt')}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {(suspendHistories.value ?? []).map((history) => (
                        <tr key={history.id}>
                          <td data-label={t('scanStatus.domain')}>
                            <span className="y-domain whitespace-nowrap">{history.domain_name}</span>
                          </td>
                          <td data-label={t('scanStatus.reason')} className="whitespace-nowrap">
                            <span className="y-chip-danger">{history.reason}</span>
                          </td>
                          <td data-label={t('scanStatus.details')}>
                            <p className="min-w-[16rem] max-w-md text-sm text-y-muted">{history.details}</p>
                          </td>
                          <td data-label={t('scanStatus.suspendedAt')} className="whitespace-nowrap font-mono text-xs text-y-muted">
                            {formatDateTime(history.created_at)}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
                {historyPagination.value.total_pages > 1 ? (
                  <div className="flex items-center justify-between gap-3 border-t border-y-line px-5 py-3">
                    <span className="font-mono text-xs text-y-faint">
                      {t('uiAdmin3.pageOf', {
                        page: historyPagination.value.page,
                        total: historyPagination.value.total_pages,
                      })}
                    </span>
                    <div className="flex items-center gap-1">
                      <button
                        type="button"
                        disabled={historyPagination.value.page === 1}
                        aria-label={t('uiAdmin3.prevPage')}
                        onClick={($event) => {
                          goToHistoryPage(historyPagination.value.page - 1)
                        }}
                        className="btn btn-ghost btn-sm btn-square"
                      >
                        <ChevronLeft size={16} strokeWidth={1.5} />
                      </button>
                      <button
                        type="button"
                        disabled={historyPagination.value.page === historyPagination.value.total_pages}
                        aria-label={t('uiAdmin3.nextPage')}
                        onClick={($event) => {
                          goToHistoryPage(historyPagination.value.page + 1)
                        }}
                        className="btn btn-ghost btn-sm btn-square"
                      >
                        <ChevronRight size={16} strokeWidth={1.5} />
                      </button>
                    </div>
                  </div>
                ) : null}
              </div>
            )}
          </div>
        </section>
        <dialog
          className={clsx('modal', {
            'modal-open': selectedDomain.value,
          })}
        >
          <div className="modal-box w-11/12 max-w-5xl">
            <div className="flex items-start justify-between gap-4">
              <div className="min-w-0 space-y-1">
                <h3 className="text-lg font-semibold text-y-text">{t('uiAdmin3.scan.recordsTitle')}</h3>
                <p className="y-domain text-sm">{selectedDomain.value?.domain_name}</p>
              </div>
              <button
                type="button"
                aria-label={t('scanStatus.close')}
                onClick={closeDetails}
                className="btn btn-ghost btn-sm btn-square"
              >
                <X size={18} strokeWidth={1.5} />
              </button>
            </div>
            {loadingRecords.value ? (
              <YLoader label={t('common.loading')} />
            ) : scanRecords.value.length === 0 ? (
              <EmptyState
                title={t('scanStatus.noRecords')}
                description={t('uiAdmin3.scan.noRecordsDesc')}
              />
            ) : (
              <div className="y-panel mt-5">
                <div className="overflow-x-auto">
                  <table data-responsive="rows" className="y-table">
                    <thead>
                      <tr>
                        <th>{t('scanStatus.scanType')}</th>
                        <th>{t('scanStatus.status')}</th>
                        <th>{t('scanStatus.responseTime')}</th>
                        <th>{t('scanStatus.details')}</th>
                        <th>{t('scanStatus.scannedAt')}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {(scanRecords.value ?? []).map((record) => (
                        <tr key={record.id}>
                          <td data-label={t('scanStatus.scanType')}>
                            <span className="y-tag">{record.scan_type}</span>
                          </td>
                          <td data-label={t('scanStatus.status')} className="whitespace-nowrap">
                            <StatusDot tone={getScanStatusTone(record.status)} label={record.status} />
                          </td>
                          <td data-label={t('scanStatus.responseTime')} className="whitespace-nowrap font-mono text-sm text-y-muted">
                            {record.response_time ? record.response_time + 'ms' : '-'}
                          </td>
                          <td data-label={t('scanStatus.details')}>
                            <div className="max-w-xs space-y-0.5 text-xs">
                              {record.http_status_code ? (
                                <p className="font-mono text-y-muted">
                                  {' '}
                                  HTTP <span className="text-y-text">{record.http_status_code}</span>
                                </p>
                              ) : null}
                              {record.ssl_valid !== null ? (
                                <p className="inline-flex items-center gap-1 font-mono text-y-muted">
                                  {' '}
                                  SSL{' '}
                                  <span
                                    className={clsx(
                                      record.ssl_valid ? 'text-y-mint-text' : 'text-y-danger-text',
                                      'inline-flex items-center gap-0.5',
                                    )}
                                  >
                                    {record.ssl_valid ? (
                                      <Check size={12} strokeWidth={2} />
                                    ) : (
                                      <X size={12} strokeWidth={2} />
                                    )}{' '}
                                    {record.ssl_valid
                                      ? t('uiAdmin3.scan.sslValid')
                                      : t('uiAdmin3.scan.sslInvalid')}
                                  </span>
                                </p>
                              ) : null}
                              {record.error_message ? (
                                <p title={record.error_message} className="truncate text-y-danger-text">
                                  {record.error_message}
                                </p>
                              ) : null}
                              {record.scan_details ? (
                                <p title={record.scan_details} className="truncate font-mono text-y-muted">
                                  {formatScanDetails(record.scan_details)}
                                </p>
                              ) : null}
                            </div>
                          </td>
                          <td data-label={t('scanStatus.scannedAt')} className="whitespace-nowrap font-mono text-xs text-y-muted">
                            {formatDateTime(record.scanned_at)}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
                {recordPagination.value.total_pages > 1 ? (
                  <div className="flex items-center justify-between gap-3 border-t border-y-line px-5 py-3">
                    <span className="font-mono text-xs text-y-faint">
                      {t('uiAdmin3.pageOf', {
                        page: recordPagination.value.page,
                        total: recordPagination.value.total_pages,
                      })}
                    </span>
                    <div className="flex items-center gap-1">
                      <button
                        type="button"
                        disabled={recordPagination.value.page === 1}
                        aria-label={t('uiAdmin3.prevPage')}
                        onClick={($event) => {
                          goToRecordPage(recordPagination.value.page - 1)
                        }}
                        className="btn btn-ghost btn-sm btn-square"
                      >
                        <ChevronLeft size={16} strokeWidth={1.5} />
                      </button>
                      <button
                        type="button"
                        disabled={recordPagination.value.page === recordPagination.value.total_pages}
                        aria-label={t('uiAdmin3.nextPage')}
                        onClick={($event) => {
                          goToRecordPage(recordPagination.value.page + 1)
                        }}
                        className="btn btn-ghost btn-sm btn-square"
                      >
                        <ChevronRight size={16} strokeWidth={1.5} />
                      </button>
                    </div>
                  </div>
                ) : null}
              </div>
            )}
            <div className="modal-action">
              <button
                type="button"
                onClick={closeDetails}
                className="btn btn-ghost"
              >
                {t('scanStatus.close')}
              </button>
            </div>
          </div>
          <form
            method="dialog"
            onClick={closeDetails}
            className="modal-backdrop"
          >
            <button>{t('scanStatus.close')}</button>
          </form>
        </dialog>
      </div>
    </>
  )
})
