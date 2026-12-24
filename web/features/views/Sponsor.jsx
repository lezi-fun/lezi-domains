'use client'

import { useRef } from 'react'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import {
  useBox,
  derived,
  useMount,
  afterPaint,
  useRoute,
  useI18n,
  useTheme,
  useToast,
  useSiteConfigStore,
  Dynamic,
  Message,
} from '@/features/hooks'
import {
  Heart,
  HeartHandshake,
  Handshake,
  ArrowDown,
  ArrowUpRight,
  Plus,
  TriangleAlert,
  RefreshCw,
  Coins,
  Copy,
  Check,
  Github,
  Sparkles,
  Server,
  Network,
  CodeXml,
  Star,
  Share2,
  Bug,
  GitPullRequest,
} from 'lucide-react'
import axios from '../utils/axios'
import { copyText } from '../utils/clipboard'
import { GITHUB_URL, SUPPORT_EMAIL } from '../config/links'
import SponsorLogo from '../components/sponsor/SponsorLogo'
import PartnerApplicationForm from '../components/sponsor/PartnerApplicationForm'
export default observer(function Sponsor(props) {
  const route = useRoute()
  const { t, locale } = useI18n()
  const toast = useToast()
  const { isDark } = useTheme()
  const siteConfigStore = useSiteConfigStore()
  const supportEmail = SUPPORT_EMAIL
  const TIERS = ['partner', 'sponsor', 'backer']
  const loading = useBox(true)
  const loadError = useBox(false)
  const sponsors = useBox([])
  const payment = useBox({
    usdt_trc20_address: '',
    github_sponsors_url: '',
  })
  const copiedAddress = useBox(false)
  const usdtAddress = derived(() => (payment.value.usdt_trc20_address || '').trim())
  const githubSponsorsUrl = derived(() => (payment.value.github_sponsors_url || '').trim())
  const mailto = (subject) => `mailto:${SUPPORT_EMAIL}?subject=${encodeURIComponent(subject)}`
  const partnerMailto = derived(() => mailto(t('sponsor.mailSubjectPartner')))
  const partnerFormRef = useRef(null)
  const groups = derived(() => {
    const byTier = {
      partner: [],
      sponsor: [],
      backer: [],
    }
    for (const s of sponsors.value) {
      const tier = TIERS.includes(s.tier) ? s.tier : 'backer'
      byTier[tier].push(s)
    }
    return TIERS.filter((tier) => byTier[tier].length).map((tier) => ({
      tier,
      items: byTier[tier],
    }))
  })
  const waysGridClass = derived(() => {
    const count = (loading.value ? 1 : 0) + (usdtAddress.value ? 1 : 0) + (githubSponsorsUrl.value ? 1 : 0) + 1
    if (count >= 3) return 'md:grid-cols-2 lg:grid-cols-3'
    if (count === 2) return 'md:grid-cols-2'
    return 'max-w-[640px]'
  })
  const logoFor = (s) => (isDark.value && s.logo_dark_url ? s.logo_dark_url : s.logo_url) || ''
  const descriptionFor = (s) => {
    const zh = (s.description_zh || '').trim()
    const en = (s.description_en || '').trim()
    return String(locale.value).startsWith('zh') ? zh || en : en || zh
  }
  const sustains = derived(() => [
    {
      key: 'servers',
      icon: Server,
      title: t('sponsor.sustains.serversTitle'),
      desc: t('sponsor.sustains.serversDesc'),
    },
    {
      key: 'dns',
      icon: Network,
      title: t('sponsor.sustains.dnsTitle'),
      desc: t('sponsor.sustains.dnsDesc'),
    },
    {
      key: 'dev',
      icon: CodeXml,
      title: t('sponsor.sustains.devTitle'),
      desc: t('sponsor.sustains.devDesc'),
    },
  ])
  const shareSite = async () => {
    const url = window.location.origin + '/'
    if (navigator.share) {
      try {
        await navigator.share({
          title: siteConfigStore.siteName || '乐子Domain',
          text: t('sponsor.shareText'),
          url,
        })
        return
      } catch (err) {
        if (err?.name === 'AbortError') return
      }
    }
    if (await copyText(url)) toast.success(t('sponsor.linkCopied'))
    else toast.error(t('sponsor.copyFailed'))
  }
  const helpItems = derived(() => [
    {
      key: 'star',
      icon: Star,
      href: GITHUB_URL,
      title: t('sponsor.help.starTitle'),
      desc: t('sponsor.help.starDesc'),
    },
    {
      key: 'share',
      icon: Share2,
      action: shareSite,
      title: t('sponsor.help.shareTitle'),
      desc: t('sponsor.help.shareDesc'),
    },
    {
      key: 'bugs',
      icon: Bug,
      href: `${GITHUB_URL}/issues`,
      title: t('sponsor.help.bugsTitle'),
      desc: t('sponsor.help.bugsDesc'),
    },
    {
      key: 'code',
      icon: GitPullRequest,
      href: GITHUB_URL,
      title: t('sponsor.help.codeTitle'),
      desc: t('sponsor.help.codeDesc'),
    },
  ])
  const copiedTimer = useRef(null)
  const copyAddress = async () => {
    if (await copyText(usdtAddress.value)) {
      toast.success(t('sponsor.copied'))
      copiedAddress.value = true
      clearTimeout(copiedTimer.current)
      copiedTimer.current = setTimeout(() => {
        copiedAddress.value = false
      }, 2000)
    } else {
      toast.error(t('sponsor.copyFailed'))
    }
  }
  const scrollToSupport = () => {
    document.getElementById('support')?.scrollIntoView({
      behavior: 'smooth',
      block: 'start',
    })
  }
  const scrollToPartner = (type) => {
    if (type) partnerFormRef.current?.setType(type)
    document.getElementById('become-partner')?.scrollIntoView({
      behavior: 'smooth',
      block: 'start',
    })
    // Move focus for keyboard and screen reader users without fighting the smooth scroll or opening a mobile keyboard.
    document.getElementById('partner-title')?.focus({
      preventScroll: true,
    })
  }
  const load = async () => {
    loading.value = true
    loadError.value = false
    try {
      const { data } = await axios.get('/api/public/sponsors')
      sponsors.value = Array.isArray(data?.sponsors) ? data.sponsors : []
      payment.value = {
        usdt_trc20_address: data?.payment?.usdt_trc20_address || '',
        github_sponsors_url: data?.payment?.github_sponsors_url || '',
      }
    } catch (err) {
      console.error('Failed to fetch sponsors:', err)
      loadError.value = true
    } finally {
      loading.value = false
    }
  }
  useMount(async () => {
    await load()
    // The router resets scroll to the top, so honour a #become-partner deep link once the content above has its final height.
    if (route.hash === '#become-partner') {
      await afterPaint()
      document.getElementById('become-partner')?.scrollIntoView({
        block: 'start',
      })
    }
  })
  return (
    <>
      <div>
        <section className="relative overflow-hidden border-b border-y-line">
          <div aria-hidden="true" className="y-dot-grid pointer-events-none absolute inset-0" />
          <div
            aria-hidden="true"
            className="y-glow pointer-events-none absolute -top-48 right-[-160px] h-[560px] w-[560px]"
          />
          <div className="y-container relative flex flex-col gap-5 pb-16 pt-16 sm:pb-20 sm:pt-24">
            <p className="y-eyebrow m-0 flex items-center gap-2">
              <Heart size={14} strokeWidth={2} aria-hidden="true" /> {t('sponsor.eyebrow')}
            </p>
            <Message
              keypath="sponsor.heroTitle"
              tag="h1"
              className="y-headline m-0 max-w-[920px] text-[clamp(2.75rem,7vw,5.25rem)]"
              accent={
                <>
                  <em>{t('sponsor.heroAccent')}</em>
                </>
              }
            />
            <p className="y-lead m-0 max-w-[640px]">{t('sponsor.heroLead')}</p>
            <div className="mt-2 flex flex-wrap items-center gap-3">
              <a
                href="#support"
                onClick={($event) => {
                  $event.preventDefault()
                  scrollToSupport($event)
                }}
                className="y-btn-ink min-h-[48px] px-6"
              >
                {t('sponsor.ctaSupport')} <ArrowDown size={16} strokeWidth={2} aria-hidden="true" />
              </a>
              <a
                href="#become-partner"
                onClick={($event) => {
                  $event.preventDefault()
                  scrollToPartner()
                }}
                className="btn btn-outline min-h-[48px] rounded-full px-6"
              >
                <Handshake size={16} strokeWidth={1.5} aria-hidden="true" /> {t('sponsor.becomePartner')}
              </a>
            </div>
            <p className="m-0 mt-3 font-mono text-xs uppercase tracking-[0.08em] text-y-faint">
              {t('sponsor.brandLine')}
            </p>
          </div>
        </section>
        <section
          aria-labelledby="sponsor-partners-title"
          className="y-container flex flex-col gap-10 py-16 sm:py-20"
        >
          <div className="flex flex-wrap items-end justify-between gap-x-8 gap-y-5">
            <div className="flex min-w-0 max-w-[680px] flex-col gap-3">
              <p className="y-eyebrow m-0">{t('sponsor.partnersEyebrow')}</p>
              <Message
                id="sponsor-partners-title"
                keypath="sponsor.partnersTitle"
                tag="h2"
                className="y-title m-0"
                accent={
                  <>
                    <em>{t('sponsor.partnersAccent')}</em>
                  </>
                }
              />
              <p className="m-0 text-y-muted">{t('sponsor.partnersLead')}</p>
            </div>
            <a
              href="#become-partner"
              onClick={($event) => {
                $event.preventDefault()
                scrollToPartner()
              }}
              className="btn btn-outline btn-sm gap-1.5"
            >
              <Plus size={14} strokeWidth={1.75} aria-hidden="true" /> {t('sponsor.becomePartner')}
            </a>
          </div>
          {loading.value ? (
            <div
              role="status"
              aria-label={t('sponsor.loading')}
              className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3"
            >
              {(
                Array.from(
                  {
                    length: 3,
                  },
                  (_, i) => i + 1,
                ) ?? []
              ).map((i) => (
                <div key={i} className="y-card flex flex-col gap-4 p-6">
                  <div className="h-12 w-28 animate-pulse rounded-md bg-y-surface-2" />
                  <div className="h-4 w-1/2 animate-pulse rounded bg-y-surface-2" />
                  <div className="h-3 w-full animate-pulse rounded bg-y-surface-2" />
                  <div className="h-3 w-4/5 animate-pulse rounded bg-y-surface-2" />
                </div>
              ))}
            </div>
          ) : loadError.value ? (
            <div
              role="alert"
              className="y-warn-soft flex flex-wrap items-center gap-x-4 gap-y-3 rounded-lg border px-5 py-4"
            >
              <TriangleAlert size={18} strokeWidth={1.5} aria-hidden="true" className="shrink-0 text-y-warn" />
              <span className="min-w-0 flex-1 text-sm text-y-text">{t('sponsor.loadFailed')}</span>
              <button
                type="button"
                onClick={load}
                className="btn btn-outline btn-sm gap-1.5"
              >
                <RefreshCw size={14} strokeWidth={1.5} aria-hidden="true" /> {t('sponsor.retry')}
              </button>
            </div>
          ) : groups.value.length === 0 ? (
            <div
              className={
                'relative flex flex-col items-start gap-4 overflow-hidden rounded-xl border border-dashed border-y-line-strong p-8 sm:flex-row sm:items-center sm:gap-6'
              }
            >
              <span aria-hidden="true" className="y-icon-tile h-14 w-14">
                <HeartHandshake size={26} strokeWidth={1.5} />
              </span>
              <div className="min-w-0 flex-1">
                <h3 className="m-0 text-xl font-bold text-y-text">{t('sponsor.emptyTitle')}</h3>
                <p className="m-0 mt-1.5 max-w-[560px] text-sm leading-6 text-y-muted">
                  {t('sponsor.emptyDesc')}
                </p>
              </div>
              <a
                href="#become-partner"
                onClick={($event) => {
                  $event.preventDefault()
                  scrollToPartner()
                }}
                className="y-btn-ink shrink-0"
              >
                {t('sponsor.becomePartner')}
              </a>
            </div>
          ) : (
            <div className="flex flex-col gap-12">
              {(groups.value ?? []).map((group) => (
                <div key={group.tier} className="flex flex-col gap-5">
                  <div className="flex items-center gap-3">
                    <span className="y-label">{t(`sponsor.tiers.${group.tier}`)}</span>
                    <span className="font-mono text-xs text-y-faint">{group.items.length}</span>
                    <span aria-hidden="true" className="h-px flex-1 bg-y-line" />
                  </div>
                  <div
                    className={clsx(
                      'grid gap-4',
                      group.tier === 'partner' ? 'sm:grid-cols-2 lg:grid-cols-3' : 'grid-cols-2 lg:grid-cols-4',
                    )}
                  >
                    {(group.items ?? []).map((s) => (
                      <Dynamic
                        as={s.website_url ? 'a' : 'div'}
                        key={s.id}
                        href={s.website_url || undefined}
                        target={s.website_url ? '_blank' : undefined}
                        rel={s.website_url ? 'noopener sponsored' : undefined}
                        aria-label={
                          s.website_url
                            ? t('sponsor.visitSite', {
                                name: s.name,
                              })
                            : undefined
                        }
                        className={clsx(
                          'y-card group flex min-w-0 flex-col',
                          group.tier === 'partner' ? 'gap-4 p-6' : 'gap-3 p-4 sm:p-5',
                        )}
                      >
                        <div className={clsx('flex items-center', group.tier === 'partner' ? 'h-12' : 'h-9')}>
                          <SponsorLogo src={logoFor(s)} name={s.name} small={group.tier !== 'partner'} />
                        </div>
                        <div className="flex min-w-0 items-center gap-1.5">
                          <span
                            className={clsx(
                              'truncate font-semibold text-y-text',
                              group.tier === 'partner' ? 'text-[17px]' : 'text-[15px]',
                            )}
                          >
                            {s.name}
                          </span>
                          {s.website_url ? (
                            <ArrowUpRight
                              size={15}
                              strokeWidth={1.75}
                              aria-hidden="true"
                              className="shrink-0 text-y-faint transition-colors group-hover:text-y-mint-text"
                            />
                          ) : null}
                        </div>
                        {descriptionFor(s) ? (
                          <p
                            className={clsx(
                              'm-0 text-y-muted',
                              group.tier === 'partner'
                                ? 'line-clamp-3 text-sm leading-6'
                                : 'line-clamp-2 text-[13px] leading-5',
                            )}
                          >
                            {descriptionFor(s)}
                          </p>
                        ) : null}
                      </Dynamic>
                    ))}
                  </div>
                </div>
              ))}
            </div>
          )}
        </section>
        <section id="support" aria-labelledby="sponsor-ways-title" className="y-band scroll-mt-20">
          <div className="y-container flex flex-col gap-10 py-16 sm:py-20">
            <div className="flex max-w-[680px] flex-col gap-3">
              <p className="y-eyebrow m-0">{t('sponsor.waysEyebrow')}</p>
              <Message
                id="sponsor-ways-title"
                keypath="sponsor.waysTitle"
                tag="h2"
                className="y-title m-0"
                accent={
                  <>
                    <em>{t('sponsor.waysAccent')}</em>
                  </>
                }
              />
              <p className="m-0 text-y-muted">{t('sponsor.waysLead')}</p>
            </div>
            <div className={clsx('grid items-stretch gap-4', waysGridClass.value)}>
              {loading.value ? (
                <div aria-hidden="true" className="y-card flex flex-col gap-4 p-6">
                  <div className="h-10 w-10 animate-pulse rounded-md bg-y-surface-2" />
                  <div className="h-4 w-1/3 animate-pulse rounded bg-y-surface-2" />
                  <div className="h-12 w-full animate-pulse rounded-md bg-y-surface-2" />
                  <div className="h-3 w-3/4 animate-pulse rounded bg-y-surface-2" />
                </div>
              ) : null}
              {usdtAddress.value ? (
                <article className="y-card flex min-w-0 flex-col gap-4 p-6">
                  <div className="flex flex-wrap items-center gap-3">
                    <span aria-hidden="true" className="y-icon-tile">
                      <Coins size={20} strokeWidth={1.5} />
                    </span>
                    <h3 className="m-0 text-lg font-bold text-y-text">{t('sponsor.usdtTitle')}</h3>
                    <span className="y-chip-warn ml-auto font-mono">{t('sponsor.usdtNetwork')}</span>
                  </div>
                  <p className="m-0 text-sm leading-6 text-y-muted">{t('sponsor.usdtDesc')}</p>
                  <div className="flex flex-col gap-2">
                    <span id="sponsor-usdt-label" className="y-label">
                      {t('sponsor.usdtAddressLabel')}
                    </span>
                    <div
                      aria-labelledby="sponsor-usdt-label"
                      className={
                        'y-inset select-all break-all px-4 py-3 font-mono text-[14px] leading-6 text-y-text'
                      }
                    >
                      {usdtAddress.value}
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={copyAddress}
                    className="btn btn-outline btn-sm gap-1.5 self-start"
                  >
                    {copiedAddress.value ? (
                      <Check size={14} strokeWidth={2} aria-hidden="true" className="text-y-mint-text" />
                    ) : (
                      <Copy size={14} strokeWidth={1.5} aria-hidden="true" />
                    )}{' '}
                    {copiedAddress.value ? t('sponsor.copied') : t('sponsor.copy')}
                  </button>
                  <div
                    role="note"
                    className={
                      'y-warn-soft mt-auto flex items-start gap-2.5 rounded-md border px-3.5 py-3 text-[13px] leading-5 text-y-text'
                    }
                  >
                    <TriangleAlert
                      size={16}
                      strokeWidth={1.75}
                      aria-hidden="true"
                      className="mt-0.5 shrink-0 text-y-warn"
                    />
                    <span>{t('sponsor.usdtWarning')}</span>
                  </div>
                </article>
              ) : null}
              {githubSponsorsUrl.value ? (
                <article className="y-card flex min-w-0 flex-col gap-4 p-6">
                  <div className="flex items-center gap-3">
                    <span aria-hidden="true" className="y-icon-tile">
                      <Github size={20} strokeWidth={1.5} />
                    </span>
                    <h3 className="m-0 text-lg font-bold text-y-text">{t('sponsor.githubTitle')}</h3>
                  </div>
                  <p className="m-0 text-sm leading-6 text-y-muted">{t('sponsor.githubDesc')}</p>
                  <div className="mt-auto pt-2">
                    <a href={githubSponsorsUrl.value} target="_blank" rel="noopener" className="y-btn-ink">
                      <Heart size={15} strokeWidth={2} aria-hidden="true" /> {t('sponsor.githubButton')}
                    </a>
                  </div>
                </article>
              ) : null}
              <article className="y-card flex min-w-0 flex-col gap-4 p-6">
                <div className="flex items-center gap-3">
                  <span aria-hidden="true" className="y-icon-tile">
                    <Handshake size={20} strokeWidth={1.5} />
                  </span>
                  <h3 className="m-0 text-lg font-bold leading-6 text-y-text">
                    {t('sponsor.businessTitle')}
                  </h3>
                </div>
                <p className="m-0 text-sm leading-6 text-y-muted">{t('sponsor.businessDesc')}</p>
                <ul className="m-0 flex list-none flex-wrap gap-2 p-0">
                  {(['servers', 'bandwidth', 'domains', 'longTerm'] ?? []).map((key) => (
                    <li key={key} className="y-chip">
                      {t(`sponsor.businessItems.${key}`)}
                    </li>
                  ))}
                </ul>
                <div className="mt-auto pt-2">
                  <a
                    href="#become-partner"
                    onClick={($event) => {
                      $event.preventDefault()
                      scrollToPartner('resources')
                    }}
                    className="btn btn-outline btn-sm h-auto min-h-[2.125rem] max-w-full gap-1.5 py-1.5"
                  >
                    <ArrowDown size={14} strokeWidth={1.75} aria-hidden="true" className="shrink-0" />
                    <span className="text-left font-medium">{t('partner.resourcesCta')}</span>
                  </a>
                </div>
              </article>
            </div>
            {!loading.value && !usdtAddress.value && !githubSponsorsUrl.value ? (
              <p className="m-0 flex items-start gap-2 text-sm text-y-faint">
                <Sparkles
                  size={16}
                  strokeWidth={1.5}
                  aria-hidden="true"
                  className="mt-0.5 shrink-0 text-y-mint-text"
                />
                <span>{t('sponsor.moreComing')}</span>
              </p>
            ) : null}
          </div>
        </section>
        <section id="become-partner" aria-labelledby="partner-title" className="y-band scroll-mt-20">
          <div
            className={
              'y-container grid gap-10 py-16 sm:py-20 lg:grid-cols-[minmax(0,380px)_minmax(0,1fr)] lg:grid-rows-[auto_1fr] lg:gap-x-12 lg:gap-y-8'
            }
          >
            <div className="flex min-w-0 flex-col gap-3 lg:col-start-1 lg:row-start-1">
              <p className="y-eyebrow m-0 flex items-center gap-2">
                <Handshake size={14} strokeWidth={2} aria-hidden="true" /> {t('partner.eyebrow')}
              </p>
              <Message
                id="partner-title"
                keypath="partner.title"
                tag="h2"
                tabIndex="-1"
                className="y-title m-0 outline-none"
                accent={
                  <>
                    <em>{t('partner.titleAccent')}</em>
                  </>
                }
              />
              <p className="m-0 text-y-muted">{t('partner.lead')}</p>
            </div>
            <div className="min-w-0 lg:col-start-2 lg:row-span-2 lg:row-start-1">
              <PartnerApplicationForm ref={partnerFormRef} />
            </div>
            <div className="flex min-w-0 flex-col gap-8 lg:col-start-1 lg:row-start-2">
              <div className="flex flex-col gap-3.5">
                <span className="y-label">{t('partner.perksTitle')}</span>
                <ul className="m-0 flex list-none flex-col gap-3 p-0">
                  {(['logo', 'reach', 'team'] ?? []).map((key) => (
                    <li key={key} className="flex items-start gap-3 text-sm leading-6 text-y-text">
                      <Check
                        size={16}
                        strokeWidth={2}
                        aria-hidden="true"
                        className="mt-1 shrink-0 text-y-mint-text"
                      />
                      <span>{t(`partner.perks.${key}`)}</span>
                    </li>
                  ))}
                </ul>
              </div>
              <div className="flex flex-col gap-3.5">
                <span className="y-label">{t('partner.nextTitle')}</span>
                <ol className="m-0 flex list-none flex-col gap-4 p-0">
                  {(['read', 'reply', 'plan'] ?? []).map((key, i) => (
                    <li key={key} className="flex gap-3.5">
                      <span aria-hidden="true" className={clsx(i === 0 ? 'y-step-num' : 'y-step-num-muted')}>
                        {i + 1}
                      </span>
                      <div>
                        <div className="font-semibold text-y-text">{t(`partner.next.${key}Title`)}</div>
                        <div className="mt-0.5 text-sm leading-[22px] text-y-muted">
                          {t(`partner.next.${key}Desc`)}
                        </div>
                      </div>
                    </li>
                  ))}
                </ol>
              </div>
              <Message
                keypath="partner.fallback"
                tag="p"
                className="m-0 text-sm leading-6 text-y-muted"
                email={
                  <>
                    <a
                      href={partnerMailto.value}
                      className="break-all font-medium text-y-mint-text hover:text-y-mint-hover"
                    >
                      {supportEmail}
                    </a>
                  </>
                }
              />
            </div>
          </div>
        </section>
        <section aria-labelledby="sponsor-sustains-title" className="y-band">
          <div className="y-container flex flex-col gap-10 py-16 sm:py-20">
            <div className="flex max-w-[680px] flex-col gap-3">
              <p className="y-eyebrow m-0">{t('sponsor.sustainsEyebrow')}</p>
              <Message
                id="sponsor-sustains-title"
                keypath="sponsor.sustainsTitle"
                tag="h2"
                className="y-title m-0"
                accent={
                  <>
                    <em>{t('sponsor.sustainsAccent')}</em>
                  </>
                }
              />
            </div>
            <ol className="m-0 grid list-none gap-x-8 gap-y-10 p-0 md:grid-cols-3">
              {(sustains.value ?? []).map((item, i) => (
                <li key={item.key} className="flex flex-col gap-3 border-t border-y-line-strong pt-5">
                  <div className="flex items-center justify-between">
                    <span className="font-mono text-sm font-medium text-y-mint-text">
                      {String(i + 1).padStart(2, '0')}
                    </span>
                    <Dynamic
                      as={item.icon}
                      size={20}
                      strokeWidth={1.5}
                      aria-hidden="true"
                      className="text-y-faint"
                    />
                  </div>
                  <h3 className="m-0 text-xl font-bold tracking-[-0.02em] text-y-text">{item.title}</h3>
                  <p className="m-0 text-sm leading-6 text-y-muted">{item.desc}</p>
                </li>
              ))}
            </ol>
          </div>
        </section>
        <section aria-labelledby="sponsor-help-title" className="y-band">
          <div className="y-container flex flex-col gap-10 py-16 sm:py-20">
            <div className="flex max-w-[680px] flex-col gap-3">
              <p className="y-eyebrow m-0">{t('sponsor.helpEyebrow')}</p>
              <h2 id="sponsor-help-title" className="y-title m-0">
                {t('sponsor.helpTitle')}
              </h2>
            </div>
            <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
              {(helpItems.value ?? []).map((item) => (
                <Dynamic
                  as={item.href ? 'a' : 'button'}
                  key={item.key}
                  href={item.href}
                  target={item.href ? '_blank' : undefined}
                  rel={item.href ? 'noopener' : undefined}
                  type={item.href ? undefined : 'button'}
                  onClick={($event) => {
                    item.action ? item.action() : undefined
                  }}
                  className="y-card group flex flex-col gap-3 p-5 text-left"
                >
                  <span aria-hidden="true" className="y-icon-tile">
                    <Dynamic as={item.icon} size={18} strokeWidth={1.5} />
                  </span>
                  <span className="flex items-center gap-1.5 font-semibold text-y-text">
                    {item.title}{' '}
                    {item.href ? (
                      <ArrowUpRight
                        size={15}
                        strokeWidth={1.75}
                        aria-hidden="true"
                        className="shrink-0 text-y-faint transition-colors group-hover:text-y-mint-text"
                      />
                    ) : null}
                  </span>
                  <span className="text-sm leading-6 text-y-muted">{item.desc}</span>
                </Dynamic>
              ))}
            </div>
          </div>
        </section>
        <section className="y-container pb-20">
          <div
            className={
              'y-mint-soft relative flex flex-wrap items-center gap-x-8 gap-y-5 overflow-hidden rounded-xl border p-7 sm:p-9'
            }
          >
            <div
              aria-hidden="true"
              className="y-glow pointer-events-none absolute -bottom-40 -left-24 h-[360px] w-[360px]"
            />
            <div
              style={{
                flexBasis: '420px',
              }}
              className="relative min-w-0 flex-1"
            >
              <h2
                className={
                  'm-0 text-2xl font-extrabold tracking-[-0.03em] text-y-text sm:text-[28px] sm:leading-[34px]'
                }
              >
                {t('sponsor.thanksTitle')}
              </h2>
              <Message
                keypath="sponsor.thanksDesc"
                tag="p"
                className="m-0 mt-2 text-y-muted"
                email={
                  <>
                    <a
                      href={partnerMailto.value}
                      className="break-all font-medium text-y-mint-text hover:text-y-mint-hover"
                    >
                      {supportEmail}
                    </a>
                  </>
                }
              />
            </div>
            <a
              href="#become-partner"
              onClick={($event) => {
                $event.preventDefault()
                scrollToPartner()
              }}
              className="y-btn-ink relative shrink-0"
            >
              {t('sponsor.becomePartner')}
            </a>
          </div>
        </section>
      </div>
    </>
  )
})
