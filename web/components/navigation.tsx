'use client'

import Link from '@/components/route-link'
import { usePathname } from 'next/navigation'
import {
  Activity, ArrowLeft, ArrowUpRight, BadgePercent, BookOpen, CalendarCheck, ChevronRight, Clock, FileText, Flag, Gauge, Gift, Globe2, Handshake, Heart, HeartHandshake, Home, KeyRound,
  LayoutDashboard, ListTree, Megaphone, Network, Puzzle, Radio, Receipt, Server, Settings, ShieldCheck,
  ShoppingCart, Ticket, User, Users, type LucideIcon,
} from 'lucide-react'
import { useUi } from './providers'
import { dashboardHref } from '@/lib/api'

type Item = [string, string, string, LucideIcon]

const workspace: Item[] = [
  ['/dashboard', '仪表盘', 'Dashboard', LayoutDashboard],
  ['/domains', '域名管理', 'Domains', Globe2],
  ['/orders', '订单', 'Orders', Receipt],
  ['/coupons', '优惠券', 'Coupons', Ticket],
  ['/activity', '活动中心', 'Activities', CalendarCheck],
  ['/invitations', '邀请', 'Invitations', Gift],
  ['/plugins', '我的插件', 'My plugins', Puzzle],
  ['/dns-keys', 'DNS API 密钥', 'DNS API keys', KeyRound],
  ['/profile', '个人资料', 'Profile', User],
]
const admin: Item[] = [
  ['/admin', '概览', 'Overview', Gauge],
  ['/admin/root-domains', '根域名', 'Root domains', Network],
  ['/admin/domains', '域名', 'Domains', ListTree],
  ['/admin/pending-domains', '待激活域名', 'Pending domains', Clock],
  ['/admin/users', '用户', 'Users', Users],
  ['/admin/orders', '订单', 'Orders', ShoppingCart],
  ['/admin/coupons', '优惠券', 'Coupons', BadgePercent],
  ['/admin/activity', '活动管理', 'Activities', CalendarCheck],
  ['/admin/announcements', '公告', 'Announcements', Megaphone],
  ['/admin/pages', '页面', 'Pages', FileText],
  ['/admin/abuse-reports', '滥用举报', 'Abuse reports', Flag],
  ['/admin/sponsors', '赞助者', 'Sponsors', HeartHandshake],
  ['/admin/partner-applications', '合作申请', 'Applications', Handshake],
  ['/admin/plugins', '插件中心', 'Plugins', Puzzle],
  ['/admin/oauth-applications', 'OAuth 应用', 'OAuth apps', ShieldCheck],
  ['/admin/partner-api', '合作方 API', 'Partner API', KeyRound],
  ['/admin/scan-status', '扫描状态', 'Scans', Activity],
  ['/admin/cyberpanel', '托管面板', 'CyberPanel', Server],
  ['/admin/settings', '系统设置', 'Settings', Settings],
]

const resources: Item[] = [
  ['/pages/documentation', '文档', 'Docs', BookOpen],
  ['/status', '状态', 'Status', Radio],
  ['/announcements', '公告', 'News', Megaphone],
  ['/domain-health', '域名健康', 'Domain health', Activity],
  ['/sponsor', '赞助', 'Sponsors', Heart],
]

export const repository = 'https://github.com/lezi-fun/lezi-domains'

function isCurrent(path: string, url: string) {
  if (url === '/pages/documentation') return path === '/docs' || path.startsWith('/pages/')
  if (url === '/domains' && path === '/pending-domains') return true
  return path === url || (url !== '/' && url !== '/admin' && path.startsWith(url + '/'))
}

// Both layouts use the same destinations, role checks and versioned dashboard URL.
export function Navigation({ mobile = false }: { mobile?: boolean }) {
  const { t, session } = useUi()
  const path = usePathname()
  const isAdmin = session?.user?.is_admin
  const inAdmin = isAdmin && (path === '/admin' || path.startsWith('/admin/'))
  const items = (list: Item[]) => list.map(([url, zh, en, Icon]) => {
    const dashboard = url === '/dashboard'
    const label = t(zh, en)
    return <Link key={url} href={dashboard ? dashboardHref : url} prefetch={dashboard ? false : null}
      aria-current={isCurrent(path, url) ? 'page' : undefined} title={label} className="sheet-link">
      <Icon size={18} strokeWidth={1.7} aria-hidden /><span>{label}</span>
    </Link>
  })
  return <>
    {!mobile && items([['/', '首页', 'Home', Home]])}
    {session?.signedIn && (mobile || !inAdmin) && <>
      <h2 className="sheet-heading">{t('工作区', 'Workspace')}</h2>
      {items(workspace)}
      {isAdmin && !mobile && <Link href="/admin" className="sheet-link" title={t('管理后台', 'Administration')}>
        <ShieldCheck size={18} strokeWidth={1.7} aria-hidden /><span>{t('管理后台', 'Administration')}</span>
        <ChevronRight className="nav-arrow" size={15} aria-hidden />
      </Link>}
    </>}
    {isAdmin && (mobile || inAdmin) && <>
      {!mobile && items([['/dashboard', '返回工作区', 'Back to workspace', ArrowLeft]])}
      <h2 className="sheet-heading">{t('管理后台', 'Administration')}</h2>
      {items(admin)}
    </>}
    <h2 className="sheet-heading">{mobile ? t('主导航', 'Main navigation') : t('站点', 'Site')}</h2>
    {mobile && items([['/', '返回首页', 'Home', Home]])}
    {items(resources)}
    <a href={repository} className="sheet-link" title="GitHub">
      <ArrowUpRight size={18} aria-hidden /><span>GitHub</span>
    </a>
  </>
}
