'use client'

import { SharedText, useDomainPreview } from '@/components/shared-element'
import Link from '@/components/route-link'
import { useRouter } from 'next/navigation'
import { Activity, CalendarCheck, Gauge, Globe2, Plus } from 'lucide-react'
import { useEffect, type ReactNode } from 'react'
import { LifetimeLabel } from './lifetime-label'
import { WorkspaceDirection } from './workspace-direction'
import { WorkspaceLoading } from './workspace-loading'
import { errorText, isLifetime, type Domain } from '@/lib/api'
import { useJson } from '@/lib/client'
import { useHostedInventory } from '@/lib/hosted-domains'
import { useUi } from './providers'

export function Workspace({ children }: { children: ReactNode }) {
  const { t, session } = useUi()
  const router = useRouter()

  useEffect(() => {
    if (session?.signedIn === false) {
      router.replace('/login?next=' + encodeURIComponent(window.location.pathname + window.location.search))
    }
  }, [router, session?.signedIn])

  if (!session?.signedIn) {
    return <WorkspaceLoading label={session ? t('正在前往登录', 'Opening sign-in') : t('正在加载工作区', 'Loading workspace')} />
  }

  return <div className="container workspace-page">
    {children}
  </div>
}

function useDomains() {
  const { session } = useUi()
  return useJson<{ domains: Domain[] }>(session?.signedIn ? '/domains' : null, true)
}

function DomainState({ status }: { status: string }) {
  const { t } = useUi()
  const labels: Record<string, string> = {
    active: t('正常', 'Active'),
    expired: t('过期', 'Expired'),
    suspended: t('停用', 'Suspended'),
    abuse: t('滥用标记', 'Flagged abuse'),
    pending: t('待激活', 'Pending'),
    hosted_ready: t('外部托管', 'Hosted DNS'),
    hosted_pending: t('待确认', 'Pending import'),
    hosted_deleting: t('删除待确认','Removal pending'),
  }
  return <span className={(status === 'active' || status === 'hosted_ready') ? 'status positive' : 'status muted'}>{labels[status] ?? status}</span>
}

function LoadError({ error, retry }: { error: unknown; retry: () => void }) {
  const { t } = useUi()
  return <div className="feedback error" role="alert">
    {errorText(error, t('暂时无法加载你的域名。', 'Could not load your domains.'))} <button type="button" className="text-button" onClick={retry}>{t('重试', 'Retry')}</button>
  </div>
}

function EmptyDomains() {
  const { t } = useUi()
  return <div className="panel empty-state">
    <Globe2 size={28} className="accent" aria-hidden />
    <h2>{t('你还没有域名', 'No domains yet')}</h2>
    <Link href="/" className="button button-primary"><Plus size={17} aria-hidden />{t('查找新域名', 'Find a domain')}</Link>
  </div>
}

export function Dashboard() {
  const { session } = useUi()
  return <DashboardInventory key={session?.user?.id ?? 'guest'} />
}

function DashboardInventory() {
  const { t, session, config } = useUi()
  const { data, error, loading, reload } = useDomains()
  const hosted = useHostedInventory(!!session?.signedIn)
  const connectEnabled = hosted.data?.enabled ?? config?.allow_external_domains
  const previous = useDomainPreview(data?.domains)
  const registered = data?.domains ?? (loading ? previous : undefined) ?? []
  const domains = [...registered.map(d => ({id: String(d.id), full_domain:d.full_domain, status:d.status,
    created: ('registered_at' in d && typeof d.registered_at === 'string' ? Date.parse(d.registered_at) : 0) || 0, lifetime: isLifetime(d)})),
    ...hosted.rows.map(d => ({id:d.id, full_domain:d.full_domain, status:d.status, created:Date.parse(d.registered_at || '') || 0, lifetime:false}))]
    .sort((a,b)=> b.created-a.created)
  const totalKnown = !!data && !!hosted.data
  const waiting = loading || hosted.loading
  return <Workspace>
    <div className="page-title dashboard-welcome">
      <div><h1>{session?.user ? t(`你好，${session.user.username}`, `Hello, ${session.user.username}`) : t('域名概览', 'Domain overview')}</h1>
        <p className="muted">{t('在这里查看你的注册域名、托管区域和可用配额。', 'See your registered names, hosted zones and available registration slots.')}</p></div>
      <div className="action-row" style={{display:"flex",gap:8,flexWrap:"wrap"}}>{(connectEnabled || hosted.rows.length > 0) && <Link className="button" href={connectEnabled ? "/external-domains" : "/domains?d=" + hosted.rows[0]?.id}><Globe2 size={17} aria-hidden />{connectEnabled ? t("接入外部域名", "Connect an external domain") : t("管理外部域名","Manage external zones")}</Link>}
      <Link className="button" href="/activity"><CalendarCheck size={17} aria-hidden />{t('活动中心', 'Activities')}</Link>
      <Link className="button button-primary" href="/"><Plus size={17} aria-hidden />{t('查找新域名', 'Find a domain')}</Link></div>
    </div>
    {error ? <LoadError error={error} retry={reload} /> : null}
    {hosted.error ? <div className="feedback error" role="alert">{t('托管域名暂时无法加载。','Hosted domains could not be loaded.')} <button type="button" className="text-button" onClick={hosted.reload}>{t('重试','Retry')}</button></div> : null}
    {(waiting || data || hosted.data) && <div className="stat-grid" aria-busy={waiting}>
      <div className="panel stat"><span><Globe2 size={16} aria-hidden />{t('我的域名', 'My domains')}</span><strong>{totalKnown ? domains.length : '—'}</strong></div>
      <div className="panel stat"><span><Activity size={16} aria-hidden />{(hosted.rows.length ? t('正常或托管就绪','Active or hosted-ready') : t('正常域名', 'Active domains'))}</span><strong>{totalKnown ? domains.filter(domain => domain.status === 'active' || domain.status === 'hosted_ready').length : '—'}</strong></div>
      <div className="panel stat"><span><Gauge size={16} aria-hidden />{t('剩余注册配额', 'Registration slots left')}</span><strong>{data && (session?.user ? Math.max(0, session.user.domain_quota - registered.length) : '—')}</strong></div>
    </div>}
    {(waiting || domains.length > 0) && <section className="panel stack recent-domains">
      <div className="section-heading">
        <h2>{t('最近的域名', 'Recent domains')}</h2>
        <Link href="/domains" className="ws-forward"><span>{t('查看全部', 'View all')}</span><WorkspaceDirection/></Link>
      </div>
      {waiting && !domains.length && <div className="pending-rows" role="status" aria-label={t('正在加载域名', 'Loading domains')} />}
      {domains.slice(0, 5).map(domain => <Link className="recent-domain" key={domain.id} href={'/domains?d=' + domain.id}>
        <span className="domain-symbol"><Globe2 size={18} aria-hidden /></span>
        <strong className="mono break-word">
          <SharedText name={`domain-${domain.id}`}>{domain.full_domain}</SharedText>
        </strong>
        {domain.lifetime && <LifetimeLabel />}<DomainState status={domain.status} />
        <WorkspaceDirection/>
      </Link>)}
    </section>}
    {totalKnown && !hosted.error && !error && !domains.length && <EmptyDomains />}
  </Workspace>
}
