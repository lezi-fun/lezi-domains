'use client'

import { SharedText } from '@/components/shared-element'
import { isLifetime } from '@/lib/api'
import { LifetimeLabel } from '@/components/lifetime-label'

import Link from '@/components/route-link'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useRoute, useI18n, Message } from '@/features/hooks'
import { Search, SearchX, TriangleAlert } from 'lucide-react'
import axios from '../utils/axios'
import YLoader from '../components/brand/YLoader'
import StatusDot from '../components/ui/StatusDot'

function WhoisHeading({ domain }) {
  const { t } = useI18n()
  return <>
    <nav
      aria-label="Breadcrumb"
      className="flex items-center gap-2 font-mono text-eyebrow uppercase"
    >
      <Link href="/" className="text-y-faint transition-colors hover:text-y-text">
        {t('nav.home')}
      </Link>
      <span aria-hidden="true" className="text-y-faint">
        /
      </span>
      <span className="text-y-mint-text">{t('whois.breadcrumb')}</span>
    </nav>
    <h1
      className={
        'mt-4 break-all font-mono text-[clamp(1.75rem,5vw,2.75rem)] font-medium leading-tight tracking-[-0.03em] text-y-text'
      }
    >
      <SharedText name="search-domain">{domain}</SharedText>
    </h1>
    <p className="y-lead mt-3">{t('uiPublic.whois.registrationDesc')}</p>
  </>
}

export default observer(function WhoisDetail(props) {
  const { t, locale } = useI18n()
  const route = useRoute()
  const domain = useBox(route.params.domain)
  const whois = useBox(null)
  const loading = useBox(true)
  const notFound = useBox(false)
  const isExpiringSoon = derived(() => {
    if (!whois.value?.expires_at || isLifetime(whois.value)) return false
    const diff = new Date(whois.value.expires_at) - new Date()
    return diff > 0 && diff < 30 * 24 * 60 * 60 * 1000
  })
  const formatDate = (dateStr) => {
    if (!dateStr) return 'N/A'
    return new Date(dateStr).toLocaleString(locale.value)
  }
  const whoisStatusTone = (status) => {
    if (status === 'active') return 'ok'
    if (status === 'suspended') return 'warn'
    if (status === 'expired') return 'danger'
    return 'muted'
  }
  const healthTone = (health) => {
    if (health === 'healthy') return 'ok'
    if (health === 'degraded') return 'warn'
    if (health === 'down') return 'danger'
    return 'muted'
  }
  const statusTone = (value, okValues, badValues) => {
    if (okValues.includes(value)) return 'ok'
    if (badValues.includes(value)) return 'danger'
    return 'muted'
  }
  const uptimeBarClass = (pct) => {
    if (pct >= 90) return 'bg-y-mint'
    if (pct >= 50) return 'bg-y-warn'
    return 'bg-y-danger'
  }
  const fetchWhois = async () => {
    loading.value = true
    notFound.value = false
    try {
      const response = await axios.get(`/api/public/whois/${domain.value}`)
      whois.value = response.data
    } catch (error) {
      if (error.response?.status === 404) {
        notFound.value = true
      }
    } finally {
      loading.value = false
    }
  }
  useMount(() => {
    fetchWhois()
  })
  return (
    <>
      <div className="y-container py-14 sm:py-16">
        <div className="mx-auto max-w-3xl">
          {loading.value ? (
            <div>
              <WhoisHeading domain={domain.value} />
              <YLoader label={t('common.loading')} className="min-h-[300px]" />
            </div>
          ) : notFound.value ? (
            <div className="y-panel flex flex-col items-center px-6 py-14 text-center">
              <span className="y-icon-tile">
                <SearchX size={20} strokeWidth={1.5} />
              </span>
              <h1 className="y-h3 mt-5">{t('whois.notFound')}</h1>
              <Message
                keypath="whois.notFoundDesc"
                tag="p"
                className="mt-2 max-w-md text-sm leading-6 text-y-muted"
                domain={
                  <>
                    <span className="y-domain">{domain.value}</span>
                  </>
                }
              />
              <Link href="/" className="btn btn-primary mt-6">
                {t('whois.searchAnother')}
              </Link>
            </div>
          ) : whois.value ? (
            <div>
              <WhoisHeading domain={whois.value.full_domain} />
              {whois.value.days_until_deletion !== null && whois.value.days_until_deletion !== undefined ? (
                <div
                  className={clsx(
                    'alert mt-8 flex items-start text-left',
                    whois.value.days_until_deletion <= 3 ? 'alert-error' : 'alert-warning',
                  )}
                >
                  <TriangleAlert size={18} strokeWidth={1.5} className="mt-0.5 shrink-0" />
                  <div>
                    <p className="font-semibold">{t('whois.pendingDeletion')}</p>
                    <Message
                      keypath="whois.pendingDeletionDesc"
                      tag="p"
                      className="mt-0.5 text-sm"
                      days={
                        <>
                          <strong className="font-mono">
                            {whois.value.days_until_deletion}{' '}
                            {whois.value.days_until_deletion !== 1
                              ? t('whois.days')
                              : t('whois.day')}
                          </strong>
                        </>
                      }
                    />
                  </div>
                </div>
              ) : whois.value.days_until_suspension !== null && whois.value.days_until_suspension !== undefined ? (
                <div className="alert alert-warning mt-8 flex items-start text-left">
                  <TriangleAlert size={18} strokeWidth={1.5} className="mt-0.5 shrink-0" />
                  <div>
                    <p className="font-semibold">{t('whois.healthCheckFailed')}</p>
                    <Message
                      keypath="whois.healthCheckFailedDesc"
                      tag="p"
                      className="mt-0.5 text-sm"
                      days={
                        <>
                          <strong className="font-mono">
                            {whois.value.days_until_suspension}{' '}
                            {whois.value.days_until_suspension !== 1
                              ? t('whois.days')
                              : t('whois.day')}
                          </strong>
                        </>
                      }
                    />
                  </div>
                </div>
              ) : null}
              <section className="y-panel mt-8">
                <div className="y-panel-header">
                  <h2 className="text-sm font-semibold text-y-text">{t('whois.registrationInfo')}</h2>
                </div>
                <dl className="divide-y divide-y-line">
                  <div className="whois-row">
                    <dt className="y-label">{t('whois.domain')}</dt>
                    <dd className="y-domain text-sm">{whois.value.full_domain}</dd>
                  </div>
                  <div className="whois-row">
                    <dt className="y-label">{t('whois.status')}</dt>
                    <dd>
                      <StatusDot tone={whoisStatusTone(whois.value.status)} label={whois.value.status} />
                    </dd>
                  </div>
                  <div className="whois-row">
                    <dt className="y-label">{t('whois.registered')}</dt>
                    <dd className="text-sm text-y-text">{formatDate(whois.value.registered_at)}</dd>
                  </div>
                  <div className="whois-row">
                    <dt className="y-label">{t('whois.expires')}</dt>
                    <dd
                      className={clsx(
                        'flex flex-wrap items-center gap-2 text-sm',
                        isExpiringSoon.value ? 'font-medium text-y-warn' : 'text-y-text',
                      )}
                    >
                      {isLifetime(whois.value) ? <LifetimeLabel /> : formatDate(whois.value.expires_at)}{' '}
                      {isExpiringSoon.value ? (
                        <span className="y-chip-warn">{t('whois.expiringSoon')}</span>
                      ) : null}
                    </dd>
                  </div>
                  {whois.value.suspended_at ? (
                    <div className="whois-row">
                      <dt className="y-label">{t('whois.suspended')}</dt>
                      <dd className="text-sm text-y-warn">{formatDate(whois.value.suspended_at)}</dd>
                    </div>
                  ) : null}
                  {whois.value.suspend_reason ? (
                    <div className="whois-row">
                      <dt className="y-label">{t('whois.suspendReason')}</dt>
                      <dd className="text-sm text-y-warn">{whois.value.suspend_reason}</dd>
                    </div>
                  ) : null}
                  {whois.value.first_failed_at ? (
                    <div className="whois-row">
                      <dt className="y-label">{t('whois.firstFailed')}</dt>
                      <dd className="text-sm text-y-text">{formatDate(whois.value.first_failed_at)}</dd>
                    </div>
                  ) : null}
                  {whois.value.nameservers && whois.value.nameservers.length ? (
                    <div className="whois-row">
                      <dt className="y-label">{t('whois.nameservers')}</dt>
                      <dd className="space-y-1">
                        {(whois.value.nameservers ?? []).map((ns) => (
                          <div key={ns} className="break-all font-mono text-sm text-y-text">
                            {ns}
                          </div>
                        ))}
                      </dd>
                    </div>
                  ) : null}
                </dl>
              </section>
              {whois.value.scan ? (
                <section className="y-panel mt-6">
                  <div className="y-panel-header">
                    <h2 className="text-sm font-semibold text-y-text">{t('whois.healthMonitoring')}</h2>
                    <span className="text-xs text-y-faint">
                      {t('whois.lastScanned')}:{' '}
                      {whois.value.scan.last_scanned_at
                        ? formatDate(whois.value.scan.last_scanned_at)
                        : t('whois.never')}
                    </span>
                  </div>
                  <div
                    className={
                      'flex flex-col gap-4 border-b border-y-line px-5 py-4 sm:flex-row sm:items-center sm:gap-6'
                    }
                  >
                    <StatusDot
                      tone={healthTone(whois.value.scan.overall_health)}
                      label={whois.value.scan.overall_health || 'unknown'}
                      className="shrink-0 font-medium"
                    />
                    <div className="flex-1">
                      <div className="mb-1.5 flex justify-between text-xs">
                        <span className="y-label">{t('whois.uptime')}</span>
                        <span className="font-mono text-y-muted">
                          {whois.value.scan.uptime_percentage?.toFixed(1)}%
                        </span>
                      </div>
                      <div
                        role="progressbar"
                        aria-valuenow={whois.value.scan.uptime_percentage ?? 0}
                        aria-valuemin="0"
                        aria-valuemax="100"
                        className="h-1.5 w-full overflow-hidden rounded-full bg-y-surface-2"
                      >
                        <div
                          style={{
                            width: `${whois.value.scan.uptime_percentage ?? 0}%`,
                          }}
                          className={clsx(
                            'h-full rounded-full transition-all',
                            uptimeBarClass(whois.value.scan.uptime_percentage),
                          )}
                        />
                      </div>
                    </div>
                  </div>
                  <dl className="divide-y divide-y-line">
                    <div className="whois-row">
                      <dt className="y-label">{t('whois.http')}</dt>
                      <dd>
                        <StatusDot
                          tone={statusTone(whois.value.scan.http_status, ['online'], ['offline'])}
                          label={whois.value.scan.http_status || 'unknown'}
                        />
                      </dd>
                    </div>
                    <div className="whois-row">
                      <dt className="y-label">{t('whois.dns')}</dt>
                      <dd>
                        <StatusDot
                          tone={statusTone(whois.value.scan.dns_status, ['resolved', 'success'], ['failed'])}
                          label={whois.value.scan.dns_status || 'unknown'}
                        />
                      </dd>
                    </div>
                    <div className="whois-row">
                      <dt className="y-label">{t('whois.ssl')}</dt>
                      <dd>
                        <StatusDot
                          tone={statusTone(whois.value.scan.ssl_status, ['valid'], ['invalid'])}
                          label={whois.value.scan.ssl_status || 'unknown'}
                        />
                      </dd>
                    </div>
                    <div className="whois-row">
                      <dt className="y-label">{t('whois.safeBrowsing')}</dt>
                      <dd>
                        <StatusDot
                          tone={statusTone(
                            whois.value.scan.safe_browsing_status,
                            ['safe'],
                            ['unsafe', 'threat_detected'],
                          )}
                          label={whois.value.scan.safe_browsing_status || 'unknown'}
                        />
                      </dd>
                    </div>
                    <div className="whois-row">
                      <dt className="y-label">{t('whois.virusTotal')}</dt>
                      <dd>
                        <StatusDot
                          tone={statusTone(
                            whois.value.scan.virustotal_status,
                            ['clean'],
                            ['malicious', 'suspicious'],
                          )}
                          label={whois.value.scan.virustotal_status || 'unknown'}
                        />
                      </dd>
                    </div>
                    <div className="whois-row">
                      <dt className="y-label">{t('whois.totalScans')}</dt>
                      <dd className="font-mono text-sm text-y-text">
                        {t('whois.totalScansValue', {
                          total: whois.value.scan.total_scans,
                          successful: whois.value.scan.successful_scans,
                        })}
                      </dd>
                    </div>
                  </dl>
                </section>
              ) : null}
              <div className="mt-8 flex justify-center">
                <Link href="/" className="btn btn-outline btn-sm gap-1.5">
                  <Search size={16} strokeWidth={1.5} /> {t('whois.searchAnother')}
                </Link>
              </div>
            </div>
          ) : null}
        </div>
      </div>
    </>
  )
})
