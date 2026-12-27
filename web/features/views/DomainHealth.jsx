'use client'

import { Fragment } from 'react'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useI18n } from '@/features/hooks'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import axios from '../utils/axios'
import YLoader from '../components/brand/YLoader'
import StatusDot from '../components/ui/StatusDot'
import EmptyState from '../components/ui/EmptyState'
import LoadFailure from '../components/ui/LoadFailure'
import styles from '../components/ui/workspace-polish.module.css'
export default observer(function DomainHealth(props) {
  const { t, locale } = useI18n()
  const healthReports = useBox([])
  const stats = useBox(null)
  const statsLoading = useBox(true)
  const statsFailed = useBox(false)
  const failed = useBox(false)
  const loading = useBox(true)
  const selectedReport = useBox(null)
  const scans = useBox([])
  const loadingScans = useBox(false)
  const pagination = useBox({
    page: 1,
    page_size: 20,
    total: 0,
    total_pages: 0,
  })
  useMount(async () => {
    await Promise.all([fetchHealthReports(), fetchStatistics()])
  })
  const fetchHealthReports = async () => {
    loading.value = true
    failed.value = false
    try {
      const params = {
        page: pagination.value.page,
        page_size: pagination.value.page_size,
      }
      const response = await axios.get('/api/public/domain-health', {
        params,
      })
      healthReports.value = response.data.health_reports || []
      if (response.data.pagination) {
        pagination.value = response.data.pagination
      }
    } catch (error) {
      failed.value = true
    } finally {
      loading.value = false
    }
  }
  const goToPage = (page) => {
    if (page >= 1 && page <= pagination.value.total_pages) {
      pagination.value.page = page
      fetchHealthReports()
      // Scroll to top of the page
      window.scrollTo({
        top: 0,
        behavior: window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'instant' : 'smooth',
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
  const fetchStatistics = async () => {
    statsLoading.value = true
    statsFailed.value = false
    try {
      const response = await axios.get('/api/public/health-statistics')
      stats.value = response.data
    } catch (error) {
      stats.value = null
      statsFailed.value = true
    } finally { statsLoading.value = false }
  }
  const viewDetails = async (report) => {
    selectedReport.value = report
    loadingScans.value = true
    try {
      const response = await axios.get(`/api/public/domain-health/${report.domain_id}/scans`)
      scans.value = response.data.scans
    } catch (error) {
      console.error('Failed to fetch scans:', error)
    } finally {
      loadingScans.value = false
    }
  }
  const statCards = derived(() => [
    {
      key: 'total',
      label: t('health.totalDomains'),
      value: stats.value?.total_domains ?? '—',
      desc: t('health.beingMonitored'),
    },
    {
      key: 'healthy',
      label: t('health.healthy'),
      value: stats.value?.healthy_domains ?? '—',
      desc: t('health.allOperational'),
      dot: 'bg-y-mint',
    },
    {
      key: 'degraded',
      label: t('health.degraded'),
      value: stats.value?.degraded_domains ?? '—',
      desc: t('health.partialIssues'),
      dot: 'bg-y-warn',
    },
    {
      key: 'down',
      label: t('health.down'),
      value: stats.value?.down_domains ?? '—',
      desc: t('health.serviceUnavailable'),
      dot: 'bg-y-danger',
    },
  ])
  const closeDetails = () => {
    selectedReport.value = null
    scans.value = []
  }
  const healthTone = (health) => {
    const tones = {
      healthy: 'ok',
      degraded: 'warn',
      down: 'danger',
    }
    return tones[health] || 'muted'
  }
  const statusTone = (status) => {
    if (status === 'online' || status === 'resolved') return 'ok'
    if (status === 'offline' || status === 'failed') return 'danger'
    return 'muted'
  }
  const sslTone = (status) => {
    if (status === 'valid') return 'ok'
    if (status === 'invalid') return 'danger'
    return 'muted'
  }
  const safeBrowsingTone = (status) => {
    if (status === 'safe') return 'ok'
    if (status === 'unsafe') return 'danger'
    return 'muted'
  }
  const virusTotalTone = (status) => {
    if (status === 'clean') return 'ok'
    if (status === 'malicious') return 'danger'
    if (status === 'suspicious') return 'warn'
    return 'muted'
  }
  const formatSafeBrowsing = (status) => {
    const key = `health.${status || 'unknown'}`
    return t(key) !== key ? t(key) : status || t('health.unknown')
  }
  const formatVirusTotal = (status) => {
    const key = `health.${status || 'unknown'}`
    return t(key) !== key ? t(key) : status || t('health.unknown')
  }
  const formatHttpStatus = (status) => {
    const key = `health.${status || 'unknown'}`
    return t(key) !== key ? t(key) : status || t('health.unknown')
  }
  const formatDnsStatus = (status) => {
    const key = `health.${status || 'unknown'}`
    return t(key) !== key ? t(key) : status || t('health.unknown')
  }
  const formatSslStatus = (status) => {
    const key = `health.${status || 'unknown'}`
    return t(key) !== key ? t(key) : status || t('health.unknown')
  }
  const formatScanDetails = (details) => {
    try {
      const parsed = JSON.parse(details)
      if (parsed.safe !== undefined) {
        return parsed.safe ? t('health.safe') : t('health.unsafe')
      }
      if (parsed.malicious !== undefined) {
        return `M:${parsed.malicious} S:${parsed.suspicious} H:${parsed.harmless}`
      }
      return details
    } catch {
      return details
    }
  }
  const getUptimeClass = (uptime) => {
    if (uptime >= 99) return 'bg-y-mint'
    if (uptime >= 95) return 'bg-y-warn'
    return 'bg-y-danger'
  }
  const formatHealth = (health) => {
    const key = `health.${health}`
    return t(key) !== key ? t(key) : health
  }
  const formatDate = (dateString) => {
    if (!dateString) return t('health.never')
    return new Date(dateString).toLocaleString(locale.value, {
      month: 'short',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
    })
  }
  const formatDateTime = (dateString) => {
    return new Date(dateString).toLocaleString(locale.value, {
      year: 'numeric',
      month: 'short',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
    })
  }
  const truncate = (str, length) => {
    return str && str.length > length ? str.substring(0, length) + '...' : str
  }
  const maskDomain = (domain) => {
    if (!domain) return ''

    // Split domain into subdomain and root domain
    const parts = domain.split('.')
    if (parts.length < 2) return domain

    // Get the subdomain (first part)
    const subdomain = parts[0]

    // If subdomain is too short (1 char), don't mask
    if (subdomain.length <= 1) {
      return domain
    }

    // For 2-character subdomains: show first, mask rest
    if (subdomain.length === 2) {
      const maskedSubdomain = subdomain.substring(0, 1) + '*'
      parts[0] = maskedSubdomain
      return parts.join('.')
    }

    // For 3-character subdomains: show first and last, mask middle
    if (subdomain.length === 3) {
      const maskedSubdomain = subdomain.substring(0, 1) + '*' + subdomain.substring(2)
      parts[0] = maskedSubdomain
      return parts.join('.')
    }

    // For longer subdomains: show first 2 and last 1, mask the middle
    const maskedSubdomain = subdomain.substring(0, 2) + '****' + subdomain.substring(subdomain.length - 1)

    // Reconstruct the domain
    parts[0] = maskedSubdomain
    return parts.join('.')
  }
  const getScanDetailsTooltip = (scan) => {
    const details = []
    if (scan.http_status_code) {
      details.push(`HTTP ${scan.http_status_code}`)
    }
    if (scan.ssl_valid !== null) {
      details.push(`SSL: ${scan.ssl_valid ? t('health.valid') : t('health.invalid')}`)
    }
    if (scan.scan_details) {
      if (scan.scan_type === 'safebrowsing' || scan.scan_type === 'virustotal') {
        details.push(formatScanDetails(scan.scan_details))
      }
    }
    if (scan.error_message) {
      details.push(`Error: ${scan.error_message}`)
    }
    return details.join(' | ')
  }
  const getPendingAction = (report) => {
    // Check if already suspended
    if (report.is_suspended) {
      return 'suspended'
    }

    // Auto-suspend if malicious content detected
    if (report.safe_browsing_status === 'unsafe' || report.virustotal_status === 'malicious') {
      return 'auto-suspend'
    }

    // SSL 无效但网站在线：30 天暂停 / 90 天删除
    if (report.ssl_status === 'invalid' && report.http_status === 'online' && report.first_ssl_failed_at) {
      const days = Math.floor((new Date() - new Date(report.first_ssl_failed_at)) / (1000 * 60 * 60 * 24))
      if (days >= 90) return 'ssl-delete'
      if (days >= 30) return 'ssl-suspend'
      return 'ssl-warning'
    }

    // Check if domain is down (HTTP/DNS issues)
    const isDown = report.http_status === 'offline' || report.dns_status === 'failed'
    if (isDown) {
      if (report.first_failed_at) {
        const firstFailedDate = new Date(report.first_failed_at)
        const now = new Date()
        const daysSinceFailure = Math.floor((now - firstFailedDate) / (1000 * 60 * 60 * 24))
        if (daysSinceFailure >= 30) {
          return 'delete'
        } else if (daysSinceFailure >= 7) {
          return 'suspend'
        } else if (daysSinceFailure >= 0) {
          return 'warning'
        }
      } else {
        // Domain is down but not yet tracked - show monitoring status
        return 'monitoring'
      }
    }
    return null
  }
  const getPendingActionClass = (report) => {
    const action = getPendingAction(report)
    if (action === 'delete' || action === 'auto-suspend' || action === 'ssl-delete') return 'y-chip-danger'
    if (action === 'suspend' || action === 'warning' || action === 'monitoring' || action === 'ssl-suspend' || action === 'ssl-warning') return 'y-chip-warn'
    if (action === 'suspended') return 'y-chip'
    return ''
  }
  const getPendingActionText = (report) => {
    const action = getPendingAction(report)
    if (action === 'suspended') {
      return t('health.suspended')
    }
    if (action === 'auto-suspend') {
      return t('health.autoSuspended')
    }
    if (action === 'monitoring') {
      return t('health.actionPending')
    }
    if (action && action.startsWith('ssl-') && report.first_ssl_failed_at) {
      const days = Math.floor((new Date() - new Date(report.first_ssl_failed_at)) / (1000 * 60 * 60 * 24))
      if (action === 'ssl-delete') {
        return 'SSL ' + t('health.willDelete') + ' ' + t('health.daysRemaining', { days: Math.max(0, 90 - days) })
      }
      return 'SSL ' + t('health.willSuspend') + ' ' + t('health.daysRemaining', { days: Math.max(0, 30 - days) })
    }
    if (report.first_failed_at) {
      const firstFailedDate = new Date(report.first_failed_at)
      const now = new Date()
      const daysSinceFailure = Math.floor((now - firstFailedDate) / (1000 * 60 * 60 * 24))
      if (action === 'delete') {
        return (
          t('health.willDelete') +
          ' ' +
          t('health.daysRemaining', {
            days: Math.max(0, 30 - daysSinceFailure),
          })
        )
      }
      if (action === 'suspend') {
        return (
          t('health.willSuspend') +
          ' ' +
          t('health.daysRemaining', {
            days: Math.max(0, 7 - daysSinceFailure),
          })
        )
      }
      if (action === 'warning') {
        const daysUntilSuspend = 7 - daysSinceFailure
        return (
          t('health.willSuspend') +
          ' ' +
          t('health.daysRemaining', {
            days: daysUntilSuspend,
          })
        )
      }
    }
    return ''
  }
  const getPendingActionTooltip = (report) => {
    const action = getPendingAction(report)
    if (action === 'monitoring') {
      return 'Will suspend in 7 days if not resolved'
    }
    return ''
  }
  return (
    <>
      <div className="y-container py-14 sm:py-16">
        <div className="max-w-2xl">
          <p className="y-eyebrow">{t('uiPublic.health.eyebrow')}</p>
          <h1 className="y-h1 mt-4">{t('health.title')}</h1>
          <p className="y-lead mt-4">{t('health.subtitle')}</p>
        </div>
        <div
          className={
            'mt-10 grid grid-cols-2 gap-px overflow-hidden rounded-lg border border-y-line bg-y-line lg:grid-cols-4 ' + styles.healthGrid
          }
          aria-busy={statsLoading.value}
        >
          {(statCards.value ?? []).map((stat) => (
            <div key={stat.key} className="bg-y-surface px-5 py-5 sm:px-6 sm:py-6">
              <p className="y-label flex items-center gap-2">
                {stat.dot ? <span aria-hidden="true" className={clsx('y-dot', stat.dot)} /> : null} {stat.label}
              </p>
              <p className={'mt-3 font-mono text-3xl font-medium tracking-tight text-y-text ' + styles.metricValue} data-loading={statsLoading.value || undefined} aria-hidden={statsLoading.value || undefined}>{stat.value}</p>
              <p className="mt-1 text-sm text-y-faint">{stat.desc}</p>
            </div>
          ))}
        </div>
        {statsFailed.value && <div className="y-panel mt-3"><LoadFailure compact retry={fetchStatistics} /></div>}
        <div className="y-panel mt-6 overflow-hidden" aria-busy={loading.value}>
          <div className="y-panel-header">
            <h2 className="y-h3">{t('uiPublic.health.reportsTitle')}</h2>
            {!loading.value && !failed.value && pagination.value.total_pages > 1 ? (
              <span className="font-mono text-xs text-y-faint">
                {t('uiPublic.health.pageOf', {
                  page: pagination.value.page,
                  total: pagination.value.total_pages,
                })}
              </span>
            ) : null}
          </div>
          {loading.value ? (
            <YLoader label={t('common.loading')} />
          ) : failed.value ? (
            <LoadFailure retry={fetchHealthReports} />
          ) : healthReports.value.length === 0 ? (
            <EmptyState
              title={t('health.noHealthData')}
              description={t('health.noHealthDataDesc')}
            />
          ) : (
            <div className="overflow-x-auto">
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>{t('health.domain')}</th>
                    <th>{t('health.overallHealth')}</th>
                    <th>{t('health.http')}</th>
                    <th>{t('health.dns')}</th>
                    <th>{t('health.ssl')}</th>
                    <th>{t('health.safeBrowsing')}</th>
                    <th>{t('health.virusTotal')}</th>
                    <th>{t('health.uptime')}</th>
                    <th>{t('health.lastScanned')}</th>
                    <th>{t('health.actionPending')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(healthReports.value ?? []).map((report) => (
                    <tr key={report.domain_id}>
                      <td data-label={t('health.domain')} className="whitespace-nowrap font-mono font-medium">
                        {maskDomain(report.domain_name)}
                      </td>
                      <td data-label={t('health.overallHealth')} className="whitespace-nowrap">
                        <StatusDot
                          tone={healthTone(report.overall_health)}
                          label={formatHealth(report.overall_health)}
                        />
                      </td>
                      <td data-label={t('health.http')} className="whitespace-nowrap">
                        <StatusDot
                          tone={statusTone(report.http_status)}
                          label={formatHttpStatus(report.http_status)}
                        />
                      </td>
                      <td data-label={t('health.dns')} className="whitespace-nowrap">
                        <StatusDot
                          tone={statusTone(report.dns_status)}
                          label={formatDnsStatus(report.dns_status)}
                        />
                      </td>
                      <td data-label={t('health.ssl')} className="whitespace-nowrap">
                        <StatusDot tone={sslTone(report.ssl_status)} label={formatSslStatus(report.ssl_status)} />
                      </td>
                      <td data-label={t('health.safeBrowsing')} className="whitespace-nowrap">
                        <StatusDot
                          tone={safeBrowsingTone(report.safe_browsing_status)}
                          label={formatSafeBrowsing(report.safe_browsing_status)}
                        />
                      </td>
                      <td data-label={t('health.virusTotal')} className="whitespace-nowrap">
                        <StatusDot
                          tone={virusTotalTone(report.virustotal_status)}
                          label={formatVirusTotal(report.virustotal_status)}
                        />
                      </td>
                      <td data-label={t('health.uptime')}>
                        <div className="flex items-center gap-2.5">
                          <div
                            role="progressbar"
                            aria-valuenow={report.uptime_percentage}
                            aria-valuemin="0"
                            aria-valuemax="100"
                            className="h-1.5 w-20 overflow-hidden rounded-full bg-y-surface-2"
                          >
                            <div
                              style={{
                                width: `${report.uptime_percentage ?? 0}%`,
                              }}
                              className={clsx('h-full rounded-full', getUptimeClass(report.uptime_percentage))}
                            />
                          </div>
                          <span className="font-mono text-xs text-y-muted">
                            {report.uptime_percentage?.toFixed(1)}%
                          </span>
                        </div>
                      </td>
                      <td data-label={t('health.lastScanned')} className="whitespace-nowrap text-y-muted">{formatDate(report.last_scanned_at)}</td>
                      <td data-label={t('health.actionPending')}>
                        {getPendingAction(report) ? (
                          <span
                            title={getPendingActionTooltip(report)}
                            className={clsx('whitespace-nowrap', getPendingActionClass(report))}
                          >
                            {getPendingActionText(report)}
                          </span>
                        ) : (
                          <span className="text-y-faint">—</span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
        {!loading.value && !failed.value && pagination.value.total_pages > 1 ? (
          <nav aria-label={t('uiPublic.health.reportsTitle')} className="mt-6 flex justify-center">
            <div className="flex flex-wrap items-center gap-1">
              <button
                type="button"
                disabled={pagination.value.page === 1}
                aria-label={t('common.previous')}
                onClick={($event) => {
                  goToPage(pagination.value.page - 1)
                }}
                className="btn btn-ghost btn-sm px-2 disabled:border-transparent disabled:bg-transparent"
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
                        goToPage(page)
                      }}
                      className={clsx(
                        'btn btn-sm min-w-[2.125rem] px-2 font-mono',
                        page === pagination.value.page ? 'btn-outline bg-y-surface-2' : 'btn-ghost text-y-muted',
                      )}
                    >
                      {page}
                    </button>
                  ) : (
                    <span className="px-2 font-mono text-sm text-y-faint">…</span>
                  )}
                </Fragment>
              ))}
              <button
                type="button"
                disabled={pagination.value.page === pagination.value.total_pages}
                aria-label={t('common.next')}
                onClick={($event) => {
                  goToPage(pagination.value.page + 1)
                }}
                className="btn btn-ghost btn-sm px-2 disabled:border-transparent disabled:bg-transparent"
              >
                <ChevronRight size={16} strokeWidth={1.5} />
              </button>
            </div>
          </nav>
        ) : null}
        <dialog
          className={clsx('modal', {
            'modal-open': selectedReport.value,
          })}
        >
          <div className="modal-box w-11/12 max-w-4xl">
            {selectedReport.value ? (
              <div>
                <h3 className="break-all font-mono text-lg font-semibold text-y-text">
                  {maskDomain(selectedReport.value.domain_name)}
                </h3>
                <div className="mt-5 grid grid-cols-1 gap-3 sm:grid-cols-2 md:grid-cols-3">
                  <div className="y-inset px-4 py-3">
                    <p className="y-label">{t('health.overallHealth')}</p>
                    <StatusDot
                      tone={healthTone(selectedReport.value.overall_health)}
                      label={formatHealth(selectedReport.value.overall_health)}
                      className="mt-2"
                    />
                  </div>
                  <div className="y-inset px-4 py-3">
                    <p className="y-label">{t('health.httpStatus')}</p>
                    <StatusDot
                      tone={statusTone(selectedReport.value.http_status)}
                      label={formatHttpStatus(selectedReport.value.http_status)}
                      className="mt-2"
                    />
                  </div>
                  <div className="y-inset px-4 py-3">
                    <p className="y-label">{t('health.dnsStatus')}</p>
                    <StatusDot
                      tone={statusTone(selectedReport.value.dns_status)}
                      label={formatDnsStatus(selectedReport.value.dns_status)}
                      className="mt-2"
                    />
                  </div>
                  <div className="y-inset px-4 py-3">
                    <p className="y-label">{t('health.safeBrowsing')}</p>
                    <StatusDot
                      tone={safeBrowsingTone(selectedReport.value.safe_browsing_status)}
                      label={formatSafeBrowsing(selectedReport.value.safe_browsing_status)}
                      className="mt-2"
                    />
                  </div>
                  <div className="y-inset px-4 py-3">
                    <p className="y-label">{t('health.virusTotal')}</p>
                    <StatusDot
                      tone={virusTotalTone(selectedReport.value.virustotal_status)}
                      label={formatVirusTotal(selectedReport.value.virustotal_status)}
                      className="mt-2"
                    />
                  </div>
                  <div className="y-inset px-4 py-3">
                    <p className="y-label">{t('health.uptime')}</p>
                    <p className="mt-1.5 font-mono text-lg font-medium text-y-text">
                      {selectedReport.value.uptime_percentage?.toFixed(1)}%
                    </p>
                  </div>
                </div>
                {loadingScans.value ? (
                  <YLoader className="!py-8" />
                ) : scans.value.length > 0 ? (
                  <div className="mt-6">
                    <h4 className="text-sm font-semibold text-y-text">{t('health.recentScans')}</h4>
                    <div className="y-panel mt-3 overflow-x-auto">
                      <table data-responsive="rows" className="y-table">
                        <thead>
                          <tr>
                            <th>{t('health.scanType')}</th>
                            <th>{t('health.status')}</th>
                            <th>{t('health.responseTime')}</th>
                            <th>{t('health.scanDetails')}</th>
                            <th>{t('health.scannedAt')}</th>
                          </tr>
                        </thead>
                        <tbody>
                          {(scans.value ?? []).map((scan) => (
                            <tr key={scan.id}>
                              <td data-label={t('health.scanType')}>
                                <span className="y-tag">{scan.scan_type.toUpperCase()}</span>
                              </td>
                              <td data-label={t('health.status')} className="whitespace-nowrap">
                                <StatusDot
                                  tone={scan.status === 'success' ? 'ok' : 'danger'}
                                  label={scan.status}
                                />
                              </td>
                              <td data-label={t('health.responseTime')} className="whitespace-nowrap font-mono text-xs text-y-muted">
                                {scan.response_time ? scan.response_time + 'ms' : '—'}
                              </td>
                              <td data-label={t('health.scanDetails')} className="max-w-xs text-sm text-y-muted">
                                <div title={getScanDetailsTooltip(scan)} className="truncate">
                                  {scan.http_status_code ? (
                                    <span className="font-mono">HTTP {scan.http_status_code}</span>
                                  ) : null}
                                  {scan.ssl_valid !== null ? (
                                    <span className="ml-2">
                                      SSL:{' '}
                                      {scan.ssl_valid ? t('health.valid') : t('health.invalid')}
                                    </span>
                                  ) : null}
                                  {scan.scan_type === 'safebrowsing' && scan.scan_details ? (
                                    <span className="ml-2">{formatScanDetails(scan.scan_details)}</span>
                                  ) : null}
                                  {scan.scan_type === 'virustotal' && scan.scan_details ? (
                                    <span className="ml-2 font-mono">
                                      {formatScanDetails(scan.scan_details)}
                                    </span>
                                  ) : null}
                                  {scan.error_message ? (
                                    <span className="ml-2 text-y-danger-text">
                                      {truncate(scan.error_message, 50)}
                                    </span>
                                  ) : null}
                                </div>
                              </td>
                              <td data-label={t('health.scannedAt')} className="whitespace-nowrap text-xs text-y-muted">
                                {formatDateTime(scan.scanned_at)}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  </div>
                ) : null}
              </div>
            ) : null}
            <div className="modal-action">
              <button
                type="button"
                onClick={closeDetails}
                className="btn btn-ghost"
              >
                {t('health.close')}
              </button>
            </div>
          </div>
          <form
            method="dialog"
            onClick={closeDetails}
            className="modal-backdrop"
          >
            <button>close</button>
          </form>
        </dialog>
      </div>
    </>
  )
})
