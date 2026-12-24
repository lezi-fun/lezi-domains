'use client'

import { useRef } from 'react'
import Link from '@/components/route-link'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useUnmount, useI18n, useSiteConfigStore, Message } from '@/features/hooks'
import { Check, X } from 'lucide-react'
import { ABUSE_EMAIL, SUPPORT_EMAIL } from '../config/links'
export default observer(function AcceptableUse(props) {
  const { t } = useI18n()
  const siteConfigStore = useSiteConfigStore()
  const siteName = derived(() => siteConfigStore.siteName || '乐子Domain')
  const abuseEmail = ABUSE_EMAIL
  const supportEmail = SUPPORT_EMAIL
  const notAllowed = [
    {
      t: 's3PhishingT',
      d: 's3PhishingD',
    },
    {
      t: 's3MalwareT',
      d: 's3MalwareD',
    },
    {
      t: 's3FraudT',
      d: 's3FraudD',
    },
    {
      t: 's3SpamT',
      d: 's3SpamD',
    },
    {
      t: 's3ImpersonationT',
      d: 's3ImpersonationD',
    },
    {
      t: 's3IllegalT',
      d: 's3IllegalD',
    },
    {
      t: 's3SquattingT',
      d: 's3SquattingD',
    },
    {
      t: 's3AttacksT',
      d: 's3AttacksD',
    },
  ]
  const toc = derived(() => [
    {
      id: 's1',
      n: 1,
      label: t('aup.s1Toc', {
        site: siteName.value,
      }),
    },
    {
      id: 's2',
      n: 2,
      label: t('aup.s2Title'),
    },
    {
      id: 's3',
      n: 3,
      label: t('aup.s3Title'),
    },
    {
      id: 's4',
      n: 4,
      label: t('aup.s4Title'),
    },
    {
      id: 's5',
      n: 5,
      label: t('aup.s5Title'),
    },
    {
      id: 's6',
      n: 6,
      label: t('aup.s6Toc'),
    },
    {
      id: 's7',
      n: 7,
      label: t('aup.s7Title'),
    },
    {
      id: 's8',
      n: 8,
      label: t('aup.s8Toc'),
    },
  ])
  const activeSection = useBox('s1')
  const observer = useRef(null)
  useMount(() => {
    document.documentElement.style.scrollBehavior = 'smooth'
    observer.current = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          if (entry.isIntersecting) activeSection.value = entry.target.id
        }
      },
      {
        rootMargin: '-15% 0px -70% 0px',
      },
    )
    for (const item of toc.value) {
      const el = document.getElementById(item.id)
      if (el) observer.current.observe(el)
    }
  })
  useUnmount(() => {
    document.documentElement.style.scrollBehavior = ''
    observer.current?.disconnect()
  })
  return (
    <>
      <div>
        <section className="relative overflow-hidden border-b border-y-line">
          <div aria-hidden="true" className="y-dot-grid pointer-events-none absolute inset-0" />
          <div className="y-container relative flex flex-col gap-4 pb-14 pt-16 sm:pt-20">
            <p className="y-eyebrow">{t('aup.eyebrow')}</p>
            <h1 className="y-headline text-[clamp(2.5rem,6vw,4.5rem)]">{t('aup.title')}</h1>
            <p className="m-0 max-w-[640px] text-lead text-y-muted">
              {t('aup.lead', {
                site: siteName.value,
              })}
            </p>
            <div className="flex flex-wrap gap-x-6 gap-y-2 text-sm text-y-faint">
              <span>
                {t('aup.effective', {
                  date: t('aup.effectiveDate'),
                })}
              </span>
              <span aria-hidden="true">·</span>
              <span>{t('aup.version')}</span>
              <span aria-hidden="true">·</span>
              <Message
                keypath="aup.contact"
                tag="span"
                email={
                  <>
                    <a href={`mailto:${abuseEmail}`} className="text-y-mint-text hover:text-y-mint-hover">
                      {abuseEmail}
                    </a>
                  </>
                }
              />
            </div>
          </div>
        </section>
        <div className="y-container flex flex-wrap items-start gap-x-16">
          <nav
            aria-label={t('aup.tocLabel')}
            className="w-full py-10 text-sm leading-5 lg:sticky lg:top-24 lg:w-56 lg:shrink-0"
          >
            <div className="y-label pb-2">{t('aup.tocLabel')}</div>
            {(toc.value ?? []).map((item) => (
              <a
                key={item.id}
                href={`#${item.id}`}
                className={clsx(
                  'block py-1.5 transition-colors',
                  activeSection.value === item.id
                    ? 'font-medium text-y-mint-text'
                    : 'text-y-muted hover:text-y-text',
                )}
              >
                {item.n}. {item.label}
              </a>
            ))}
          </nav>
          <main
            style={{
              flexBasis: '560px',
            }}
            className="min-w-0 max-w-[760px] flex-1 pb-24 pt-10"
          >
            <div className="grid gap-4 pb-8 sm:grid-cols-2">
              <div className="y-mint-soft flex flex-col gap-2.5 rounded-lg border p-5">
                <div className="flex items-center gap-2 font-bold text-y-mint-text">
                  <Check size={18} strokeWidth={2} aria-hidden="true" /> {t('aup.goTitle')}
                </div>
                <ul className="m-0 flex list-none flex-col gap-1.5 p-0 text-[15px] text-y-text">
                  {(
                    Array.from(
                      {
                        length: 4,
                      },
                      (_, i) => i + 1,
                    ) ?? []
                  ).map((i) => (
                    <li key={i} className="flex items-baseline gap-2.5">
                      <span aria-hidden="true" className="y-dot relative top-[-1px] bg-y-mint" />
                      {t(`aup.go${i}`)}
                    </li>
                  ))}
                </ul>
              </div>
              <div className="y-danger-soft flex flex-col gap-2.5 rounded-lg border p-5">
                <div className="flex items-center gap-2 font-bold text-y-danger-text">
                  <X size={18} strokeWidth={2} aria-hidden="true" /> {t('aup.neverTitle')}
                </div>
                <ul className="m-0 flex list-none flex-col gap-1.5 p-0 text-[15px] text-y-text">
                  {(
                    Array.from(
                      {
                        length: 4,
                      },
                      (_, i) => i + 1,
                    ) ?? []
                  ).map((i) => (
                    <li key={i} className="flex items-baseline gap-2.5">
                      <span aria-hidden="true" className="y-dot relative top-[-1px] bg-y-danger" />
                      {t(`aup.never${i}`)}
                    </li>
                  ))}
                </ul>
              </div>
            </div>
            <section id="s1" className="doc-section scroll-mt-24">
              <h2 className="doc-h2">
                <span>01</span>
                {t('aup.s1Title', {
                  site: siteName.value,
                })}
              </h2>
              <p className="doc-p">{t('aup.s1Body')}</p>
            </section>
            <section id="s2" className="doc-section scroll-mt-24">
              <h2 className="doc-h2">
                <span>02</span>
                {t('aup.s2Title')}
              </h2>
              <ul className="doc-list">
                {(['s2a', 's2b', 's2c', 's2d'] ?? []).map((key) => (
                  <li key={key}>{t(`aup.${key}`)}</li>
                ))}
              </ul>
            </section>
            <section id="s3" className="doc-section scroll-mt-24">
              <h2 className="doc-h2">
                <span>03</span>
                {t('aup.s3Title')}
              </h2>
              <ul className="doc-list">
                {(notAllowed ?? []).map((item) => (
                  <li key={item.t}>
                    <strong className="font-semibold text-y-text">
                      {t(`aup.${item.t}`, {
                        site: siteName.value,
                      })}
                    </strong>{' '}
                    {t(`aup.${item.d}`)}
                  </li>
                ))}
              </ul>
            </section>
            <section id="s4" className="doc-section scroll-mt-24">
              <h2 className="doc-h2">
                <span>04</span>
                {t('aup.s4Title')}
              </h2>
              <ul className="doc-list">
                <li>{t('aup.s4Quota')}</li>
                <li>{t('aup.s4Inactive')}</li>
                <li>
                  <Message
                    keypath="aup.s4Reserved"
                    tag="span"
                    www={
                      <>
                        <span className="font-mono text-y-text">www</span>
                      </>
                    }
                    mail={
                      <>
                        <span className="font-mono text-y-text">mail</span>
                      </>
                    }
                    admin={
                      <>
                        <span className="font-mono text-y-text">admin</span>
                      </>
                    }
                  />
                </li>
              </ul>
            </section>
            <section id="s5" className="doc-section scroll-mt-24">
              <h2 className="doc-h2">
                <span>05</span>
                {t('aup.s5Title')}
              </h2>
              <p className="doc-p">{t('aup.s5Body')}</p>
              <div className="grid gap-3 sm:grid-cols-3">
                <div className="y-panel p-4">
                  <div className="font-mono text-xs text-y-warn">
                    {t('aup.step', {
                      n: 1,
                    })}
                  </div>
                  <div className="mt-1 font-semibold text-y-text">{t('aup.s5WarnTitle')}</div>
                  <div className="mt-1 text-sm leading-[22px] text-y-muted">{t('aup.s5WarnDesc')}</div>
                </div>
                <div className="y-panel p-4">
                  <div className="font-mono text-xs text-y-danger-text">
                    {t('aup.step', {
                      n: 2,
                    })}
                  </div>
                  <div className="mt-1 font-semibold text-y-text">{t('aup.s5SuspendTitle')}</div>
                  <div className="mt-1 text-sm leading-[22px] text-y-muted">
                    {t('aup.s5SuspendDesc')}
                  </div>
                </div>
                <div className="y-panel p-4">
                  <div className="font-mono text-xs text-y-danger">
                    {t('aup.step', {
                      n: 3,
                    })}
                  </div>
                  <div className="mt-1 font-semibold text-y-text">{t('aup.s5RemoveTitle')}</div>
                  <div className="mt-1 text-sm leading-[22px] text-y-muted">{t('aup.s5RemoveDesc')}</div>
                </div>
              </div>
            </section>
            <section id="s6" className="doc-section scroll-mt-24">
              <h2 className="doc-h2">
                <span>06</span>
                {t('aup.s6Title')}
              </h2>
              <Message
                keypath="aup.s6Body"
                tag="p"
                className="doc-p"
                form={
                  <>
                    <Link href="/report" className="doc-link">
                      {t('aup.s6Form')}
                    </Link>
                  </>
                }
                email={
                  <>
                    <a href={`mailto:${abuseEmail}`} className="doc-link">
                      {abuseEmail}
                    </a>
                  </>
                }
              />
            </section>
            <section id="s7" className="doc-section scroll-mt-24">
              <h2 className="doc-h2">
                <span>07</span>
                {t('aup.s7Title')}
              </h2>
              <Message
                keypath="aup.s7Body"
                tag="p"
                className="doc-p"
                email={
                  <>
                    <a href={`mailto:${supportEmail}`} className="doc-link">
                      {supportEmail}
                    </a>
                  </>
                }
              />
            </section>
            <section id="s8" className="doc-section scroll-mt-24">
              <h2 className="doc-h2">
                <span>08</span>
                {t('aup.s8Title')}
              </h2>
              <Message
                keypath="aup.s8Body"
                tag="p"
                className="doc-p"
                announcements={
                  <>
                    <Link href="/announcements" className="doc-link">
                      {t('aup.s8Announcements')}
                    </Link>
                  </>
                }
              />
            </section>
            <div className="y-card mt-4 flex flex-wrap items-center justify-between gap-4 p-6">
              <div>
                <div className="text-lg font-bold text-y-text">{t('aup.ctaTitle')}</div>
                <div className="mt-1 text-sm text-y-muted">{t('aup.ctaDesc')}</div>
              </div>
              <Link
                href="/report"
                className={
                  'inline-flex min-h-[44px] items-center rounded-md border border-y-danger-text/70 px-5 text-[15px] font-semibold text-y-danger-text transition-colors hover:bg-y-danger/10'
                }
              >
                {t('aup.ctaButton')}
              </Link>
            </div>
          </main>
        </div>
      </div>
    </>
  )
})
