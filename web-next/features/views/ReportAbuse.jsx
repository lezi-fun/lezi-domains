'use client'

import { ChoiceSelect } from '@/components/choice-select'
import Link from '@/components/route-link'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useRoute, useI18n, Message } from '@/features/hooks'
import { Check, CircleAlert } from 'lucide-react'
import axios from '../utils/axios'
import { ABUSE_EMAIL, SECURITY_EMAIL } from '../config/links'
export default observer(function ReportAbuse(props) {
  const route = useRoute()
  const { t } = useI18n()
  const abuseEmail = ABUSE_EMAIL
  const rootDomains = useBox([])
  const selectedRootDomain = useBox('')
  const subdomain = useBox('')
  const category = useBox('')
  const url = useBox('')
  const details = useBox('')
  const email = useBox('')
  const sending = useBox(false)
  const sent = useBox(false)
  const reportId = useBox(null)
  const submittedName = useBox('')
  const error = useBox('')
  const categories = derived(() => [
    {
      id: 'phishing',
      label: t('report.catPhishing'),
      hint: t('report.catPhishingHint'),
    },
    {
      id: 'malware',
      label: t('report.catMalware'),
      hint: t('report.catMalwareHint'),
    },
    {
      id: 'scam',
      label: t('report.catScam'),
      hint: t('report.catScamHint'),
    },
    {
      id: 'spam',
      label: t('report.catSpam'),
      hint: t('report.catSpamHint'),
    },
    {
      id: 'impersonation',
      label: t('report.catImpersonation'),
      hint: t('report.catImpersonationHint'),
    },
    {
      id: 'other',
      label: t('report.catOther'),
      hint: t('report.catOtherHint'),
    },
  ])
  const nextSteps = derived(() => [
    {
      title: t('report.next1Title'),
      desc: t('report.next1Desc'),
    },
    {
      title: t('report.next2Title'),
      desc: t('report.next2Desc'),
    },
    {
      title: t('report.next3Title'),
      desc: t('report.next3Desc'),
    },
  ])
  const selectedRoot = derived(() => rootDomains.value.find((d) => d.id === selectedRootDomain.value))
  const fullName = derived(() => {
    const name = subdomain.value.trim().toLowerCase()
    if (!name) return ''
    const root = selectedRoot.value?.domain
    return root ? `${name}.${root}` : name
  })
  useMount(async () => {
    try {
      const response = await axios.get('/api/public/root-domains')
      rootDomains.value = response.data.root_domains || []
      if (rootDomains.value.length > 0) {
        selectedRootDomain.value = rootDomains.value[0].id
      }
    } catch (err) {
      console.error('Failed to fetch root domains:', err)
    }
    prefillFromQuery()
  })
  const prefillFromQuery = () => {
    const q = route.query.domain
    if (!q || typeof q !== 'string') return
    const clean = q
      .trim()
      .toLowerCase()
      .replace(/^\.+|\.+$/g, '')
    if (!clean) return
    const match = rootDomains.value.find((d) => clean.endsWith('.' + d.domain))
    if (match) {
      subdomain.value = clean.slice(0, -(match.domain.length + 1))
      selectedRootDomain.value = match.id
    } else {
      subdomain.value = clean
    }
  }
  const validate = () => {
    const name = subdomain.value.trim().toLowerCase()
    const root = selectedRoot.value
    if (!name) return t('report.errSubdomainRequired')
    if (!/^[a-z0-9-]+$/.test(name) || name.startsWith('-') || name.endsWith('-')) {
      return t('report.errSubdomainInvalid', {
        root: root?.domain || '…',
      })
    }
    const minLen = root?.min_length || 1
    const maxLen = root?.max_length || 63
    if (name.length < minLen || name.length > maxLen) {
      return t('report.errSubdomainInvalid', {
        root: root?.domain || '…',
      })
    }
    if (!category.value) return t('report.errCategory')
    const trimmed = details.value.trim()
    if (trimmed.length < 10)
      return t('report.errDetailsShort', {
        min: 10,
      })
    if (trimmed.length > 5000)
      return t('report.errDetailsLong', {
        max: 5000,
      })
    if (url.value.trim()) {
      try {
        const u = new URL(url.value.trim())
        if (u.protocol !== 'http:' && u.protocol !== 'https:') throw new Error('bad protocol')
      } catch {
        return t('report.errUrl')
      }
    }
    if (email.value.trim() && !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email.value.trim())) {
      return t('report.errEmail')
    }
    return ''
  }
  const submit = async () => {
    error.value = validate()
    if (error.value) return
    sending.value = true
    try {
      const body = {
        subdomain: fullName.value,
        category: category.value,
        details: details.value.trim(),
      }
      if (url.value.trim()) body.url = url.value.trim()
      if (email.value.trim()) body.reporter_email = email.value.trim()
      const response = await axios.post('/api/public/abuse-reports', body)
      reportId.value = response.data?.id ?? null
      submittedName.value = fullName.value
      sent.value = true
    } catch (err) {
      const status = err.response?.status
      if (status === 429) {
        error.value = t('report.errRateLimited')
      } else if (status === 400 && err.response?.data?.error) {
        error.value = err.response.data.error
      } else {
        error.value = t('report.errGeneric')
      }
    } finally {
      sending.value = false
    }
  }
  const resetForm = () => {
    subdomain.value = ''
    category.value = ''
    url.value = ''
    details.value = ''
    email.value = ''
    error.value = ''
    sent.value = false
    reportId.value = null
    submittedName.value = ''
  }
  return (
    <>
      <div className="y-container flex flex-wrap items-start gap-x-12 gap-y-12 py-14 sm:py-16">
        <div
          style={{
            flexBasis: '560px',
          }}
          className="flex min-w-0 flex-1 flex-col gap-7"
        >
          <div className="flex flex-col gap-3.5">
            <p className="font-mono text-eyebrow uppercase tracking-[0.1em] text-y-danger-text">
              {t('report.eyebrow')}
            </p>
            <h1 className="y-headline text-[clamp(2.5rem,5.5vw,4rem)]">{t('report.title')}</h1>
            <Message
              keypath="report.lead"
              tag="p"
              className="m-0 max-w-[600px] text-lead text-y-muted"
              policy={
                <>
                  <Link
                    href="/acceptable-use"
                    className={
                      'text-y-mint-text underline decoration-y-mint-text/40 underline-offset-[3px] hover:text-y-mint-hover'
                    }
                  >
                    {t('report.policyLink')}
                  </Link>
                </>
              }
            />
          </div>
          {sent.value ? (
            <div role="status" className="y-mint-soft flex flex-col gap-3.5 rounded-xl border p-8">
              <span
                style={{
                  boxShadow: '0 0 24px rgb(var(--y-mint) / 0.5)',
                }}
                aria-hidden="true"
                className="flex h-12 w-12 items-center justify-center rounded-full bg-y-mint"
              >
                <Check size={24} strokeWidth={2.5} className="text-y-on-mint" />
              </span>
              <h2 className="m-0 text-[28px] font-extrabold leading-[34px] tracking-[-0.03em] text-y-text">
                {t('report.successTitle')}
              </h2>
              <Message
                keypath="report.successBody"
                tag="p"
                className="m-0 text-y-muted"
                id={
                  <>
                    <span className="font-mono text-y-text">{reportId.value}</span>
                  </>
                }
                name={
                  <>
                    <span className="font-mono text-y-text">{submittedName.value}</span>
                  </>
                }
              />
              <div>
                <button
                  type="button"
                  onClick={resetForm}
                  className="btn btn-outline"
                >
                  {t('report.another')}
                </button>
              </div>
            </div>
          ) : (
            <form
              noValidate={true}
              onSubmit={($event) => {
                $event.preventDefault()
                submit($event)
              }}
              className="flex flex-col gap-6"
            >
              <div className="y-field">
                <label htmlFor="report-sub" className="y-field-label">
                  {t('report.subdomainLabel')}{' '}
                  <span aria-hidden="true" className="text-y-danger-text">
                    *
                  </span>
                </label>
                <div
                  className={
                    'flex max-w-[520px] items-stretch overflow-hidden rounded-md border border-y-line-strong bg-y-bg font-mono text-base transition-colors focus-within:border-y-mint/70'
                  }
                >
                  <input
                    id="report-sub"
                    type="text"
                    placeholder={t('report.subdomainPlaceholder')}
                    autoComplete="off"
                    autoCapitalize="off"
                    spellCheck="false"
                    value={subdomain.value ?? ''}
                    onChange={($event) => {
                      subdomain.value = $event.currentTarget.value
                    }}
                    className={
                      'min-h-[48px] min-w-0 flex-1 bg-transparent px-4 text-right text-y-text outline-none placeholder:text-y-faint'
                    }
                  />
                  {rootDomains.value.length ? (
                    <span className="relative flex shrink-0 items-center border-l border-y-line-strong">
                      <ChoiceSelect
                        aria-label={t('report.suffixLabel')}
                        value={selectedRootDomain.value ?? ''}
                        onValueChange={value => {
                          selectedRootDomain.value = Number(value)
                        }}
                        className="suffix-choice h-full max-w-[11rem] bg-transparent px-3 text-y-muted"
                        options={rootDomains.value.map(domain => ({ value: domain.id, label: '.' + domain.domain }))}
                      />
                    </span>
                  ) : (
                    <span className="flex items-center pr-4 text-y-faint">.…</span>
                  )}
                </div>
              </div>
              <fieldset className="m-0 flex flex-col gap-2.5 border-0 p-0">
                <legend className="float-left w-full p-0 pb-2.5 text-sm font-medium text-y-text">
                  {t('report.categoryLegend')}{' '}
                  <span aria-hidden="true" className="text-y-danger-text">
                    *
                  </span>
                </legend>
                <div className="grid gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
                  {(categories.value ?? []).map((cat) => (
                    <button
                      key={cat.id}
                      type="button"
                      aria-pressed={category.value === cat.id}
                      onClick={($event) => {
                        category.value = cat.id
                        error.value = ''
                      }}
                      className="y-choice min-h-[76px]"
                    >
                      <span className="font-semibold text-y-text">{cat.label}</span>
                      <span className="text-[13px] leading-[18px] text-y-muted">{cat.hint}</span>
                    </button>
                  ))}
                </div>
              </fieldset>
              <div className="y-field">
                <label htmlFor="report-url" className="y-field-label">
                  {t('report.urlLabel')}{' '}
                  <span className="font-normal text-y-faint">{t('report.optional')}</span>
                </label>
                <input
                  id="report-url"
                  type="url"
                  placeholder="https://suspicious-site.example.com/login"
                  autoComplete="off"
                  spellCheck="false"
                  value={url.value ?? ''}
                  onChange={($event) => {
                    url.value = $event.currentTarget.value
                  }}
                  className="input input-bordered w-full font-mono text-[15px]"
                />
                <p className="y-field-hint">{t('report.urlHint')}</p>
              </div>
              <div className="y-field">
                <label htmlFor="report-details" className="y-field-label">
                  {t('report.detailsLabel')}{' '}
                  <span aria-hidden="true" className="text-y-danger-text">
                    *
                  </span>
                </label>
                <textarea
                  id="report-details"
                  rows="5"
                  maxLength={5000}
                  placeholder={t('report.detailsPlaceholder')}
                  value={details.value ?? ''}
                  onChange={($event) => {
                    details.value = $event.currentTarget.value
                  }}
                  className="textarea textarea-bordered w-full text-[15px]"
                />
                <p className="y-field-hint self-end font-mono">
                  {t('report.detailsCount', {
                    n: details.value.length,
                    max: 5000,
                  })}
                </p>
              </div>
              <div className="y-field max-w-[520px]">
                <label htmlFor="report-email" className="y-field-label">
                  {t('report.emailLabel')}{' '}
                  <span className="font-normal text-y-faint">{t('report.emailOptional')}</span>
                </label>
                <input
                  id="report-email"
                  type="email"
                  placeholder="you@example.com"
                  autoComplete="email"
                  value={email.value ?? ''}
                  onChange={($event) => {
                    email.value = $event.currentTarget.value
                  }}
                  className="input input-bordered w-full"
                />
              </div>
              {error.value ? (
                <div role="alert" className="flex items-start gap-2.5 text-sm text-y-danger-text">
                  <CircleAlert size={16} strokeWidth={1.5} className="mt-0.5 shrink-0" />
                  <span>{error.value}</span>
                </div>
              ) : null}
              <div className="flex flex-wrap items-center gap-4">
                <button
                  type="submit"
                  disabled={sending.value}
                  className="y-btn-ink min-h-[48px] rounded-md px-6"
                >
                  {sending.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                  {sending.value ? t('report.sending') : t('report.submit')}
                </button>
                <span className="max-w-[320px] text-[13px] leading-5 text-y-faint">
                  {t('report.confidential')}
                </span>
              </div>
            </form>
          )}
        </div>
        <aside className="flex w-full flex-col gap-4 lg:w-[360px] lg:shrink-0">
          <div className="y-card flex flex-col gap-[18px] p-6">
            <div className="y-eyebrow">{t('report.nextEyebrow')}</div>
            <ol className="m-0 flex list-none flex-col gap-[18px] p-0">
              {(nextSteps.value ?? []).map((step, i) => (
                <li key={i} className="flex gap-3.5">
                  <span className={clsx(i === 0 ? 'y-step-num' : 'y-step-num-muted')}>{i + 1}</span>
                  <div>
                    <div className="font-semibold text-y-text">{step.title}</div>
                    <div className="mt-0.5 text-sm leading-[22px] text-y-muted">{step.desc}</div>
                  </div>
                </li>
              ))}
            </ol>
          </div>
          <div className="y-danger-soft rounded-xl border px-6 py-5 text-sm leading-[22px] text-y-text">
            <strong className="font-semibold text-y-danger-text">{t('report.urgentTitle')}</strong>{' '}
            <Message
              keypath="report.urgentBody"
              tag="span"
              email={
                <>
                  <a
                    href={`mailto:${abuseEmail}`}
                    className="font-medium text-y-mint-text hover:text-y-mint-hover"
                  >
                    {abuseEmail}
                  </a>
                </>
              }
            />
            <div className="mt-2">
              安全问题请联系{' '}
              <a
                href={`mailto:${SECURITY_EMAIL}`}
                className="font-medium text-y-mint-text hover:text-y-mint-hover"
              >
                {SECURITY_EMAIL}
              </a>
            </div>
          </div>
        </aside>
      </div>
    </>
  )
})
