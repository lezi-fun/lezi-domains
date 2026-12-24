'use client'

import { Fragment, useRef } from 'react'
import Link from '@/components/route-link'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useUnmount, useI18n, Message } from '@/features/hooks'
import { Check, TriangleAlert, OctagonX, LoaderCircle, RefreshCw } from 'lucide-react'
import axios from '../utils/axios'
import StatusDot from '../components/ui/StatusDot'
export default observer(function Status(props) {
  const { t } = useI18n()
  const loading = useBox(false)
  const apiError = useBox(false)
  const dohError = useBox(false)
  const overallStatus = useBox('checking') // operational | degraded | outage | checking
  // operational | degraded | outage | checking
  const apiComponents = useBox([])
  const websiteMs = useBox(null)
  const websiteOk = useBox(null)
  const lastCheckedAt = useBox(null)
  const now = useBox(Date.now())
  const nameservers = useBox([])
  const rootDomains = useBox([])
  const toneFor = (status) =>
    ({
      operational: 'ok',
      degraded: 'warn',
      outage: 'danger',
    })[status] || 'muted'
  const labelFor = (status) =>
    ({
      operational: t('status.sOperational'),
      degraded: t('status.sDegraded'),
      outage: t('status.sOutage'),
      checking: t('status.sChecking'),
    })[status] || t('status.sUnknown')
  const overall = derived(() => ({
    tone: overallStatus.value === 'checking' ? 'muted' : toneFor(overallStatus.value),
    title:
      {
        operational: t('status.overallOperational'),
        degraded: t('status.overallDegraded'),
        outage: t('status.overallOutage'),
        checking: t('status.overallChecking'),
      }[overallStatus.value] || t('status.sUnknown'),
  }))
  const heroClass = derived(
    () =>
      ({
        ok: 'y-mint-soft',
        warn: 'y-warn-soft',
        danger: 'y-danger-soft',
        muted: 'bg-y-surface border-y-line',
      })[overall.value.tone],
  )
  const componentRows = derived(() => {
    const rows = [
      {
        key: 'website',
        label: t('status.cWebsite'),
        host: window.location.host,
        latencyMs: websiteMs.value,
        tone: websiteOk.value === null ? 'muted' : websiteOk.value ? 'ok' : 'danger',
        statusLabel:
          websiteOk.value === null
            ? t('status.sChecking')
            : websiteOk.value
              ? t('status.sOperational')
              : t('status.sOutage'),
      },
    ]
    const labels = {
      api: t('status.cApi'),
      database: t('status.cDatabase'),
      cache: t('status.cCache'),
      dns_api: t('status.cDnsApi'),
    }
    if (apiComponents.value.length) {
      for (const c of apiComponents.value) {
        rows.push({
          key: c.key,
          label: labels[c.key] || c.key,
          host: '',
          latencyMs: c.latency_ms ?? null,
          tone: toneFor(c.status),
          statusLabel: labelFor(c.status),
        })
      }
    } else if (apiError.value) {
      for (const key of ['api', 'database', 'cache', 'dns_api']) {
        rows.push({
          key,
          label: labels[key],
          host: '',
          latencyMs: null,
          tone: 'danger',
          statusLabel: t('status.sOutage'),
        })
      }
    } else {
      for (const key of ['api', 'database', 'cache', 'dns_api']) {
        rows.push({
          key,
          label: labels[key],
          host: '',
          latencyMs: null,
          tone: 'muted',
          statusLabel: t('status.sChecking'),
        })
      }
    }
    return rows
  })
  const lastCheckAgo = derived(() => {
    if (!lastCheckedAt.value) return ''
    const s = Math.max(0, Math.round((now.value - lastCheckedAt.value) / 1000))
    if (s < 5) return t('status.justNow')
    if (s < 60)
      return t('status.secondsAgo', {
        n: s,
      })
    return t('status.minutesAgo', {
      n: Math.floor(s / 60),
    })
  })
  const DOH = 'https://cloudflare-dns.com/dns-query'
  const dohQuery = async (name, type) => {
    const started = performance.now()
    const res = await fetch(`${DOH}?name=${encodeURIComponent(name)}&type=${type}`, {
      headers: {
        accept: 'application/dns-json',
      },
    })
    const ms = Math.round(performance.now() - started)
    if (!res.ok) throw new Error(`DoH ${res.status}`)
    const json = await res.json()
    const typeNum = {
      A: 1,
      NS: 2,
      AAAA: 28,
    }[type]
    const answers = (json.Answer || [])
      .filter((a) => a.type === typeNum)
      .map((a) => String(a.data).replace(/\.$/, ''))
    return {
      answers,
      ms,
    }
  }
  const checkNameservers = async (hosts) => {
    nameservers.value = hosts.map((name) => ({
      name,
      v4: [],
      v6: [],
      ms: null,
      ok: false,
      done: false,
      error: false,
    }))
    await Promise.all(
      nameservers.value.map(async (ns) => {
        try {
          const [a, aaaa] = await Promise.all([
            dohQuery(ns.name, 'A'),
            dohQuery(ns.name, 'AAAA').catch(() => ({
              answers: [],
              ms: null,
            })),
          ])
          ns.v4 = a.answers
          ns.v6 = aaaa.answers
          ns.ms = a.ms
          ns.ok = a.answers.length > 0
        } catch {
          ns.error = true
        } finally {
          ns.done = true
        }
      }),
    )
  }
  const checkRootDomains = async (domains) => {
    rootDomains.value = domains.map((domain) => ({
      domain,
      ns: [],
      done: false,
    }))
    await Promise.all(
      rootDomains.value.map(async (r) => {
        try {
          const { answers } = await dohQuery(r.domain, 'NS')
          r.ns = answers
        } catch {
          r.ns = []
        } finally {
          r.done = true
        }
      }),
    )
  }
  const checkWebsite = async () => {
    const started = performance.now()
    try {
      const res = await fetch('/', {
        cache: 'no-store',
      })
      websiteMs.value = Math.round(performance.now() - started)
      websiteOk.value = res.ok
    } catch {
      websiteMs.value = null
      websiteOk.value = false
    }
  }
  const loadAll = async () => {
    loading.value = true
    const websitePromise = checkWebsite()
    try {
      const response = await axios.get('/api/public/status', {
        timeout: 8000,
      })
      const data = response.data || {}
      apiError.value = false
      apiComponents.value = Array.isArray(data.components) ? data.components : []
      overallStatus.value = ['operational', 'degraded', 'outage'].includes(data.status) ? data.status : 'checking'
      lastCheckedAt.value = data.checked_at ? new Date(data.checked_at).getTime() : Date.now()
      now.value = Date.now()
      const nsHosts = Array.isArray(data.nameservers) ? data.nameservers : []
      const roots = Array.isArray(data.root_domains) ? data.root_domains : []
      await Promise.all([checkNameservers(nsHosts), checkRootDomains(roots)])
    } catch (err) {
      console.error('Failed to fetch status:', err)
      apiError.value = true
      apiComponents.value = []
      overallStatus.value = 'outage'
      lastCheckedAt.value = Date.now()
      now.value = Date.now()
    } finally {
      await websitePromise
      loading.value = false
    }
  }
  const refreshTimer = useRef(null)
  const clockTimer = useRef(null)
  useMount(() => {
    loadAll()
    refreshTimer.current = setInterval(loadAll, 60000)
    clockTimer.current = setInterval(() => {
      now.value = Date.now()
    }, 1000)
  })
  useUnmount(() => {
    clearInterval(refreshTimer.current)
    clearInterval(clockTimer.current)
  })
  return (
    <>
      <div className="mx-auto flex w-full max-w-[960px] flex-col gap-8 px-5 py-12 sm:px-6 sm:py-16">
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="y-h1">{t('status.pageTitle')}</h1>
          <span className="y-site-badge">{t('status.badge')}</span>
          <button
            type="button"
            disabled={loading.value}
            onClick={loadAll}
            className="btn btn-outline btn-sm ml-auto gap-1.5"
          >
            <RefreshCw
              size={14}
              strokeWidth={1.5}
              aria-hidden="true"
              className={clsx({
                'animate-spin': loading.value,
              })}
            />{' '}
            {t('status.refresh')}
          </button>
        </div>
        <section
          className={clsx(
            'relative flex flex-wrap items-center gap-x-6 gap-y-4 overflow-hidden rounded-xl border p-7',
            heroClass.value,
          )}
        >
          <div
            aria-hidden="true"
            className="y-glow pointer-events-none absolute -top-40 right-[-120px] h-[420px] w-[420px]"
          />
          <span
            style={
              overall.value.tone === 'ok'
                ? {
                    boxShadow: '0 0 24px rgb(var(--y-mint) / 0.6)',
                  }
                : undefined
            }
            aria-hidden="true"
            className={clsx(
              'relative flex h-11 w-11 shrink-0 items-center justify-center rounded-full',
              overall.value.tone === 'ok'
                ? 'bg-y-mint'
                : overall.value.tone === 'muted'
                  ? 'bg-y-surface-2'
                  : overall.value.tone === 'warn'
                    ? 'bg-y-warn'
                    : 'bg-y-danger',
            )}
          >
            {overall.value.tone === 'ok' ? (
              <Check size={22} strokeWidth={2.6} className="text-y-on-mint" />
            ) : overall.value.tone === 'warn' ? (
              <TriangleAlert size={20} strokeWidth={2.4} className="text-y-bg" />
            ) : overall.value.tone === 'danger' ? (
              <OctagonX size={20} strokeWidth={2.4} className="text-y-bg" />
            ) : (
              <LoaderCircle size={20} strokeWidth={2} className="animate-spin text-y-muted" />
            )}
          </span>
          <div className="relative min-w-0 flex-1">
            <h2 className="m-0 text-3xl font-extrabold leading-9 tracking-[-0.03em] text-y-text">
              {overall.value.title}
            </h2>
            <div className="mt-1 text-sm text-y-muted">
              {t('status.overallSub')}
              {lastCheckedAt.value ? (
                <Fragment>
                  {' '}
                  ·{' '}
                  {t('status.lastCheck', {
                    ago: lastCheckAgo.value,
                  })}
                </Fragment>
              ) : null}
            </div>
          </div>
        </section>
        <section className="y-panel overflow-hidden">
          <div className="y-panel-header">
            <h2 className="m-0 text-lg font-bold text-y-text">{t('status.componentsTitle')}</h2>
          </div>
          {(componentRows.value ?? []).map((c) => (
            <div
              key={c.key}
              className={
                'flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-y-line px-5 py-4 last:border-b-0'
              }
            >
              <span className="font-semibold text-y-text">{c.label}</span>
              {c.host ? <span className="font-mono text-[13px] text-y-faint">{c.host}</span> : null}
              <span className="ml-auto flex items-center gap-4">
                {c.latencyMs !== null ? (
                  <span className="font-mono text-[13px] text-y-muted">
                    {t('status.ms', {
                      n: c.latencyMs,
                    })}
                  </span>
                ) : null}
                <StatusDot tone={c.tone} label={c.statusLabel} />
              </span>
            </div>
          ))}
          {apiError.value ? (
            <p className="m-0 border-t border-y-line px-5 py-3 text-sm text-y-warn">
              {t('status.apiUnreachable')}
            </p>
          ) : null}
        </section>
        {nameservers.value.length || dohError.value ? (
          <section className="flex flex-col gap-4">
            <div>
              <h2 className="m-0 text-lg font-bold text-y-text">{t('status.nameserversTitle')}</h2>
              <p className="m-0 mt-1 text-sm text-y-muted">{t('status.nameserversDesc')}</p>
            </div>
            {dohError.value ? (
              <p className="m-0 text-sm text-y-warn">{t('status.dohUnavailable')}</p>
            ) : null}
            <div className="grid gap-4 sm:grid-cols-2">
              {(nameservers.value ?? []).map((ns) => (
                <div key={ns.name} className="y-card flex flex-col gap-2.5 p-5">
                  <div className="flex items-center justify-between gap-3">
                    <span className="y-domain text-[17px]">{ns.name}</span>
                    {ns.done ? (
                      <span
                        role="img"
                        aria-label={ns.ok ? t('status.resolves') : t('status.notResolving')}
                        className={clsx(ns.ok ? 'y-dot-live' : 'y-dot bg-y-danger')}
                      />
                    ) : (
                      <span className="loading loading-spinner loading-xs" />
                    )}
                  </div>
                  <div className="text-sm text-y-muted">PowerDNS</div>
                  <div className="flex flex-col gap-1 font-mono text-[13px]">
                    <span className="text-y-faint">
                      {t('status.ipv4')}:{' '}
                      <span className={clsx(ns.v4.length ? 'text-y-text' : 'text-y-danger-text')}>
                        {ns.done ? ns.v4.join(', ') || t('status.none') : '…'}
                      </span>
                    </span>
                    <span className="text-y-faint">
                      {t('status.ipv6')}:{' '}
                      <span className={clsx(ns.v6.length ? 'text-y-text' : 'text-y-faint')}>
                        {ns.done ? ns.v6.join(', ') || t('status.none') : '…'}
                      </span>
                    </span>
                  </div>
                  {ns.done && ns.ms !== null ? (
                    <div className="text-[13px] text-y-faint">
                      {t('status.lookup')}{' '}
                      <span className="font-mono text-y-muted">
                        {t('status.ms', {
                          n: ns.ms,
                        })}
                      </span>
                    </div>
                  ) : ns.done && ns.error ? (
                    <div className="text-[13px] text-y-danger-text">{t('status.lookupFailed')}</div>
                  ) : null}
                </div>
              ))}
            </div>
          </section>
        ) : null}
        {rootDomains.value.length ? (
          <section className="y-panel overflow-hidden">
            <div className="y-panel-header">
              <div>
                <h2 className="m-0 text-lg font-bold text-y-text">{t('status.rootsTitle')}</h2>
                <p className="m-0 mt-1 text-sm text-y-muted">{t('status.rootsDesc')}</p>
              </div>
            </div>
            {(rootDomains.value ?? []).map((r) => (
              <div
                key={r.domain}
                className={
                  'flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-y-line px-5 py-4 last:border-b-0'
                }
              >
                <span className="y-domain">{r.domain}</span>
                <span className="ml-auto flex flex-wrap items-center justify-end gap-2">
                  {r.done ? (
                    <Fragment>
                      {r.ns.length ? (
                        <Fragment>
                          {(r.ns ?? []).map((n) => (
                            <span key={n} className="y-chip font-mono">
                              {n}
                            </span>
                          ))}
                        </Fragment>
                      ) : (
                        <span className="text-sm text-y-warn">{t('status.noNs')}</span>
                      )}
                      <StatusDot
                        tone={r.ns.length ? 'ok' : 'warn'}
                        label={r.ns.length ? t('status.resolves') : t('status.notResolving')}
                      />
                    </Fragment>
                  ) : (
                    <span className="loading loading-spinner loading-xs" />
                  )}
                </span>
              </div>
            ))}
          </section>
        ) : null}
        <section className="flex flex-col gap-4">
          <h2 className="m-0 text-[28px] font-extrabold uppercase leading-[34px] tracking-[-0.03em] text-y-text">
            {t('status.incidentsTitle')}
          </h2>
          <div className="flex flex-col border-t border-y-line">
            <div className="flex flex-wrap gap-x-6 gap-y-2 border-b border-y-line py-4">
              <span className="w-[120px] text-sm text-y-faint">{t('status.today')}</span>
              <span
                style={{
                  flexBasis: '300px',
                }}
                className="min-w-0 flex-1 text-y-muted"
              >
                {t('status.noIncidents')}
              </span>
            </div>
          </div>
          <Message
            keypath="status.maintenance"
            tag="div"
            className="text-sm text-y-faint"
            link={
              <>
                <Link href="/announcements" className="text-y-mint-text hover:text-y-mint-hover">
                  {t('status.maintenanceLink')}
                </Link>
              </>
            }
          />
          <div className="text-sm text-y-faint">{t('status.footnote')}</div>
        </section>
      </div>
    </>
  )
})
