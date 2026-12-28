'use client'

import { SharedText, usePreview } from './shared-element'
import { ChoiceSelect } from '@/components/choice-select'
import { HomeSkyAnchor } from './home-sky-anchor'
import Link from '@/components/route-link'
import { useRouter } from 'next/navigation'
import { ArrowRight, ArrowUpRight, Globe2, Search, ShieldCheck, SlidersHorizontal } from 'lucide-react'
import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react'
import { api, ApiError, errorText, type RootDomain } from '@/lib/api'
import { useJson } from '@/lib/client'
import { useUi } from './providers'

const examples = ['hello-world', 'my-app', 'portfolio']
const levels = ['normal', 'basic', 'member', 'regular', 'leader']

interface DomainResult {
  available: boolean
  full_domain: string
  domain_info?: unknown
}

interface Stats {
  total_domains: number
  total_users: number
}

export function Home({ initialName, initialRoot }: { initialName: string; initialRoot: string }) {
  const { t, language, session, currency } = useUi()
  const { data: roots, error: rootsError, reload: reloadRoots } = useJson<{ root_domains: RootDomain[] }>('/public/root-domains')
  const { data: stats } = useJson<Stats>('/public/stats')
  const input = useRef<HTMLInputElement>(null)
  const resumed = useRef(false)
  const router = useRouter()
  const [name, setName] = useState(initialName)
  const [rootId, setRootId] = useState(initialRoot)
  const [result, setResult] = useState<DomainResult>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [claiming, setClaiming] = useState(false)
  const [showLogin, setShowLogin] = useState(false)
  const rootDomains = roots?.root_domains ?? []
  const root = rootDomains.find(item => String(item.id) === rootId) ?? rootDomains[0]
  const parameters = new URLSearchParams({
    subdomain: name.trim().toLowerCase(),
    root_domain_id: root ? String(root.id) : '',
  })
  usePreview('search', result && root ? {
    label: name.trim().toLowerCase(), rootId: root.id, fullDomain: result.full_domain,
  } : undefined)
  const returnUrl = '/?' + parameters
  const login = '/login?next=' + encodeURIComponent(returnUrl)
  const levelLocked = root?.min_user_level && session?.user &&
    levels.indexOf(root.min_user_level) > Math.max(0, levels.indexOf(session.user.user_level))

  const check = useCallback(async (label: string, suffixId: number) => {
    setError('')
    setResult(undefined)
    setShowLogin(false)
    setBusy(true)
    try {
      const query = new URLSearchParams({ subdomain: label, root_domain_id: String(suffixId) })
      setResult(await api<DomainResult>('/domains/search?' + query, { authenticated: true }))
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) setShowLogin(true)
      else setError(errorText(failure, language === 'zh-CN' ? '暂时无法查询域名。请重试。' : 'Could not check the domain. Try again.'))
    } finally {
      setBusy(false)
    }
  }, [language])

  useEffect(() => {
    if (!session?.signedIn || !initialName || name !== initialName || !root || resumed.current) return
    if (initialRoot && String(root.id) !== initialRoot) return
    resumed.current = true
    void check(initialName, root.id)
  }, [check, initialName, initialRoot, name, root, session?.signedIn])

  function updateName(value: string) {
    setName(value)
    setError('')
    setResult(undefined)
    setShowLogin(false)
  }

  function fill(value: string) {
    updateName(value)
    input.current?.focus()
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!root || busy || claiming) return
    const label = name.trim().toLowerCase()
    setName(label)
    setError('')
    setResult(undefined)
    setShowLogin(false)
    if (label.length < root.min_length || label.length > root.max_length || !/^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/.test(label)) {
      setError(t(
        `请输入 ${root.min_length}–${root.max_length} 个字母、数字或连字符，首尾不能是连字符。`,
        `Use ${root.min_length}–${root.max_length} letters, numbers or hyphens, with no leading or trailing hyphen.`,
      ))
      return
    }
    if (!session?.signedIn) {
      setShowLogin(true)
      return
    }
    await check(label, root.id)
  }

  async function claim() {
    if (!root || !result?.available || claiming) return
    if (!root.is_free) {
      router.push('/checkout?' + parameters)
      return
    }
    setClaiming(true)
    setError('')
    try {
      await api('/domains', {
        method: 'POST',
        authenticated: true,
        body: { subdomain: name.trim().toLowerCase(), root_domain_id: root.id },
      })
      router.push('/domains')
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 401) {
        setResult(undefined)
        setShowLogin(true)
      } else if (failure instanceof ApiError && failure.data.requires_payment) {
        router.push('/checkout?' + parameters)
      } else {
        setError(errorText(failure, t('领取失败。请重试。', 'Could not claim the domain. Try again.')))
      }
    } finally {
      setClaiming(false)
    }
  }

  return <>
    <section className="home-hero">
      <div className="container hero-grid">
        <div className="hero-copy">
          <p className="kicker"><Globe2 size={16} aria-hidden />{t('二级域名服务', 'Subdomains for your projects')}</p>
          <h1>{t('给你的项目', 'Give your project')}<br /><em>{t('一个专属域名。', 'a home online.')}</em></h1>
          <p className="intro">{t(
            '为个人网站、演示或开源项目选一个名字，自助管理 DNS，连接你已经在用的主机。',
            'Find a name for your site, demo or open-source project. Manage DNS and connect it to the host you already use.',
          )}</p>
          <form className="domain-search form-stack" onSubmit={submit}>
            <label htmlFor="home-domain">{t('查找你的域名', 'Find a subdomain')}</label>
            <div className="search-frame">
              <Search size={19} className="search-icon" aria-hidden />
              <input ref={input} id="home-domain" value={name} maxLength={253} placeholder="yourname"
                autoComplete="off" autoCapitalize="none" spellCheck={false} disabled={busy || claiming}
                onChange={event => updateName(event.target.value)} />
              <ChoiceSelect aria-label={t('域名后缀', 'Domain suffix')} value={root?.id ?? ''}
                placeholder=".feok.uk" options={rootDomains.map(item => ({ value: item.id, label: '.' + item.domain + (item.provider && item.provider !== 'local' ? ' · ' + (item.provider_name || item.provider) : '') }))}
                disabled={!root || busy || claiming} onValueChange={value => {
                  setRootId(value)
                  setResult(undefined)
                  setError('')
                  setShowLogin(false)
                }} />
              <button type="submit" className="button button-primary" disabled={!root || busy || claiming || !session}>
                {busy ? t('查询中', 'Checking') : t('查询域名', 'Check name')} <ArrowRight size={17} aria-hidden />
              </button>
            </div>
            <div className="examples">
              <span>{t('试试', 'Try')}</span>
              {examples.map(value => <button key={value} type="button" disabled={busy || claiming} onClick={() => fill(value)}>{value} <ArrowUpRight size={12} aria-hidden /></button>)}
            </div>
            {rootsError ? (
              <p className="feedback error" role="alert">{t('暂时无法加载域名后缀。', 'Could not load domain suffixes.')} <button type="button" className="text-button" onClick={reloadRoots}>{t('重试', 'Retry')}</button></p>
            ) : roots && !root ? <p className="muted">{t('目前没有可注册的后缀。', 'No suffixes are open for registration.')}</p> : null}
            {error && <p role="alert" className="feedback error">{error}</p>}
            {showLogin && (
              <div className="feedback search-result" role="status">
                <span>{t('登录后可查询可用性，你输入的名字会保留。', 'Sign in to check availability. Your name will be kept.')}</span>
                <Link className="button button-primary" href={login}>{t('登录并查询', 'Sign in and check')}</Link>
              </div>
            )}
            {result && (
              <div className="feedback search-result" role="status">
                <div><strong className="mono break-word"><SharedText name="search-domain">{result.full_domain}</SharedText></strong>
                  <p className={result.available ? 'positive' : 'muted'}>{result.available ? t('可以注册', 'Available') : t('已被注册', 'Taken')}</p>
                  {result.available && !root?.is_free && root?.price_per_year != null && (
                    <p className="muted">{root.price_per_year} {currency}{t(' / 年', ' / year')}</p>
                  )}
                  {result.available && levelLocked && <p className="muted">{t('此后缀需要更高账户等级。', 'This suffix requires a higher account level.')}</p>}
                </div>
                {result.available && !levelLocked &&
                  <button type="button" className="button button-primary" disabled={claiming} onClick={claim}>
                    {claiming ? t('正在领取', 'Claiming') : root?.is_free ? t('领取域名', 'Claim domain') : t('前往结账', 'Continue to checkout')}
                  </button>}
                {result.available && !levelLocked && root?.is_free && <button type="button" className="button button-quiet" disabled={claiming} onClick={()=>router.push('/checkout?'+parameters)}>{t('配置 NS 后领取','Configure NS before claiming')}</button>}
                {!result.available && Boolean(result.domain_info) &&
                  <Link href={'/whois/' + encodeURIComponent(result.full_domain)}>{t('查看详情', 'View details')}</Link>}
              </div>
            )}
          </form>
          <Link className="muted docs-link" href="/pages/documentation">{t('阅读文档', 'Read the docs')} <ArrowUpRight size={15} aria-hidden /></Link>
        </div>
        <figure className="hero-visual">
          <HomeSkyAnchor />
          <figcaption>
            <button type="button" disabled={busy || claiming} onClick={() => fill(examples[0])}>
              <Globe2 size={19} aria-hidden />
              <span><small>{t('域名预览', 'Domain preview')}</small>{examples[0]}<em>.{root?.domain || 'feok.uk'}</em></span>
              <ArrowUpRight size={17} aria-hidden />
            </button>
          </figcaption>
        </figure>
      </div>
    </section>
    <section className="capabilities" aria-label={t('服务信息', 'Service details')}>
      <ul className="container">
        {stats && <><li><b>{stats.total_domains.toLocaleString(language)}</b> {t('个已领取的域名', 'names claimed')}</li>
          <li><b>{stats.total_users.toLocaleString(language)}</b> {t('位开发者', 'builders')}</li></>}
        {rootDomains.length > 0 && <li><b>{rootDomains.length}</b> {t('个后缀', 'suffixes')}</li>}
        <li><b>9</b> {t('种 DNS 记录类型', 'DNS record types')}</li>
        <li>DNSSEC</li>
        <li>{t('自定义 NS', 'Custom nameservers')}</li>
      </ul>
    </section>
    <section className="container home-features">
      <h2>{t('让项目持续运转的一切。', 'Everything that keeps a project running.')}</h2>
      <div className="feature-grid">
        <article className="panel feature"><SlidersHorizontal aria-hidden /><h3>{t('自助管理 DNS', 'Manage DNS records')}</h3><p>{t('从控制台添加 A、AAAA、CNAME、MX、TXT 等记录。', 'Add A, AAAA, CNAME, MX, TXT and more from the dashboard.')}</p></article>
        <article className="panel feature"><Globe2 aria-hidden /><h3>{t('连接你的主机', 'Connect your host')}</h3><p>{t('将域名指向自己的服务器，或委派给其他 DNS 服务商。', 'Point a domain at your server or delegate it to another DNS provider.')}</p></article>
        <article className="panel feature"><ShieldCheck aria-hidden /><h3>DNSSEC</h3><p>{t('为支持的域名启用 DNSSEC，并查看 DS 记录。', 'Enable DNSSEC for supported domains and view DS records.')}</p></article>
      </div>
    </section>
  </>
}
