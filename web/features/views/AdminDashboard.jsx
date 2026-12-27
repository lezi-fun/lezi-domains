'use client'

import { adminTitleName, SharedText } from '@/components/shared-element'
import Link from '@/components/route-link'
import { observer } from 'mobx-react-lite'
import { useBox, derived, useMount, useI18n, useCurrency, useSiteConfigStore, Dynamic } from '@/features/hooks'
import {
  Users,
  Globe,
  Wallet,
  ChevronRight,
  Network,
  ListTree,
  Clock,
  ShoppingCart,
  BadgePercent,
  Megaphone,
  FileText,
  Activity,
  Server,
  Settings,
} from 'lucide-react'
import axios from '../utils/axios'
import PageHeader from '../components/ui/PageHeader'
import LoadFailure from '../components/ui/LoadFailure'
import styles from '../components/ui/workspace-polish.module.css'
export default observer(function AdminDashboard(props) {
  const { t } = useI18n()
  const siteConfigStore = useSiteConfigStore()
  const { formatPrice } = useCurrency()
  const siteName = derived(() => siteConfigStore.siteName || '乐子Domain')
  const stats = useBox(null)
  const loading = useBox(true)
  const failed = useBox(false)
  const statCells = derived(() => [
    {
      key: 'users',
      icon: Users,
      label: t('admin.totalUsers'),
      value: stats.value?.total_users ?? '—',
      hint: t('admin.platformUsers'),
    },
    {
      key: 'domains',
      icon: Globe,
      label: t('admin.totalDomains'),
      value: stats.value?.total_domains ?? '—',
      hint: t('admin.registeredDomains'),
    },
    {
      key: 'revenue',
      icon: Wallet,
      label: t('admin.totalRevenue'),
      value: formatPrice(stats.value?.total_revenue),
      hint: t('admin.fromPaidDomains'),
    },
  ])
  const sections = derived(() => [
    {
      to: '/admin/root-domains',
      icon: Network,
      title: t('admin.rootDomains'),
      description: t('admin.rootDomainsDesc'),
    },
    {
      to: '/admin/domains',
      icon: ListTree,
      title: t('admin.domains'),
      description: t('admin.domainsDesc'),
    },
    {
      to: '/admin/pending-domains',
      icon: Clock,
      title: t('admin.pendingDomains'),
      description: t('admin.pendingDomainsDesc'),
    },
    {
      to: '/admin/users',
      icon: Users,
      title: t('admin.users'),
      description: t('admin.usersDesc'),
    },
    {
      to: '/admin/orders',
      icon: ShoppingCart,
      title: t('admin.orders'),
      description: t('admin.ordersDesc'),
    },
    {
      to: '/admin/coupons',
      icon: BadgePercent,
      title: t('admin.coupons'),
      description: t('admin.couponsDesc'),
    },
    {
      to: '/admin/announcements',
      icon: Megaphone,
      title: t('admin.announcements'),
      description: t('admin.announcementsDesc'),
    },
    {
      to: '/admin/pages',
      icon: FileText,
      title: t('admin.pages'),
      description: t('admin.pagesDesc'),
    },
    {
      to: '/admin/scan-status',
      icon: Activity,
      title: t('admin.scanStatus'),
      description: t('admin.scanStatusDesc'),
    },
    {
      to: '/admin/cyberpanel',
      icon: Server,
      title: t('admin.cyberPanel'),
      description: t('admin.cyberPanelDesc'),
    },
    {
      to: '/admin/settings',
      icon: Settings,
      title: t('admin.settings'),
      description: t('admin.settingsDesc'),
    },
  ])
  const fetchStats = async () => {
    loading.value = true
    failed.value = false
    try {
      const response = await axios.get('/api/admin/dashboard-stats')
      stats.value = response.data
    } catch (error) {
      stats.value = null
      failed.value = true
    } finally { loading.value = false }
  }
  useMount(async () => {
    await fetchStats()
  })
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('shell.adminArea')}
          title={t('uiAdmin1.dashboard.title')}
          description={t('admin.subtitle', {
            siteName: siteName.value,
          })}
        />
        <section
          className="admin-metrics" aria-busy={loading.value}
        >
          {(statCells.value ?? []).map((stat) => (
            <div key={stat.key} className="metric-card">
              <div className="flex items-center justify-between gap-3">
                <p className="y-label">{stat.label}</p>
                <Dynamic as={stat.icon} size={16} strokeWidth={1.5} className="text-y-faint" />
              </div>
              <p className={'font-mono text-3xl font-medium tracking-tight text-y-text ' + styles.metricValue} data-loading={loading.value || undefined} aria-hidden={loading.value || undefined}>{stat.value}</p>
              <p className="text-xs text-y-faint">{stat.hint}</p>
            </div>
          ))}
        </section>
        {failed.value && <div className="y-panel"><LoadFailure compact retry={fetchStats} /></div>}
        <section className="space-y-3">
          <h2 className="y-label">{t('uiAdmin1.dashboard.sections')}</h2>
          <div className="admin-grid">
            {(sections.value ?? []).map((item) => (
              <Link key={item.to} href={item.to} className={'y-link-tile group flex items-center gap-3 p-4 ' + styles.adminTile}>
                <span className="y-icon-tile h-9 w-9">
                  <Dynamic as={item.icon} size={18} strokeWidth={1.5} />
                </span>
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-sm font-medium text-y-text">
                    <SharedText name={adminTitleName(item.to)}>{item.title}</SharedText>
                  </span>
                  <span className="mt-0.5 block truncate text-xs text-y-muted">{item.description}</span>
                </span>
                <ChevronRight
                  size={16}
                  strokeWidth={1.5}
                  className="shrink-0 text-y-faint transition-colors group-hover:text-y-muted"
                />
              </Link>
            ))}
          </div>
        </section>
      </div>
    </>
  )
})
