'use client'

import { confirmDialog } from '@/features/confirm'

import { isLifetime } from '@/lib/api'
import { LifetimeLabel } from '@/components/lifetime-label'

import { AdminDomainDialog } from '@/components/admin-domain-dialog'
import { Fragment, useRef } from 'react'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useI18n, useToast, useSiteConfigStore } from '@/features/hooks'
import axios from '../utils/axios'
import {
  Plus,
  RefreshCw,
  Search,
  X,
  Check,
  Eye,
  CirclePlay,
  CirclePause,
  Trash2,
  ChevronLeft,
  ChevronRight,
} from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import StatusDot from '../components/ui/StatusDot'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function AdminDomains(props) {
  const { t, locale } = useI18n()
  const toast = useToast()
  const siteConfig = useSiteConfigStore()
  const allDomains = useBox([]) // 存储所有域名
  // 存储所有域名
  const domains = useBox([]) // 显示的域名（可能经过过滤）
  // 显示的域名（可能经过过滤）
  const searchQuery = useBox('')
  const statusFilter = useBox('') // 状态筛选：''=全部, 'active', 'expired', 'suspended'
  // 状态筛选：''=全部, 'active', 'expired', 'suspended'
  const loading = useBox(true)
  const showDetailsModal = useBox(false)
  const showDeleteModal = useBox(false)
  const showSuspendModal = useBox(false)
  const showCreateModal = useBox(false)
  const selectedDomain = useBox(null)
  const domainToDelete = useBox(null)
  const domainToSuspend = useBox(null)
  const suspendReason = useBox('')
  const deleting = useBox(false)
  const suspending = useBox(false)
  const syncing = useBox(false) // FOSSBilling同步状态
  // FOSSBilling同步状态
  const stats = useBox({
    total: 0,
    active: 0,
    expired: 0,
    suspended: 0,
    abuse: 0,
  })
  const pagination = useBox({
    page: 1,
    page_size: 20,
    total: 0,
    total_pages: 0,
  })
  const searchTimeout = useRef(null)
  const fossbillingEnabled = derived(() => siteConfig.fossbilling.enabled)
  const statusFilters = derived(() => [
    {
      key: '',
      dot: '',
      label: t('uiAdmin1.filters.all'),
      value: stats.value.total,
    },
    {
      key: 'active',
      dot: 'bg-y-mint',
      label: t('uiAdmin1.filters.active'),
      value: stats.value.active,
    },
    {
      key: 'expired',
      dot: 'bg-y-danger',
      label: t('uiAdmin1.filters.expired'),
      value: stats.value.expired,
    },
    {
      key: 'suspended',
      dot: 'bg-y-warn',
      label: t('uiAdmin1.filters.suspended'),
      value: stats.value.suspended,
    },
    {
      key: 'abuse',
      dot: 'bg-y-danger',
      label: t('uiAdmin1.filters.abuse'),
      value: stats.value.abuse,
    },
  ])
  const domainStatusTone = (status) =>
    ({
      active: 'ok',
      suspended: 'warn',
      expired: 'danger',
      abuse: 'danger',
    })[status] || 'muted'
  const domainStatusLabel = (status) => {
    const labels = {
      active: t('uiAdmin1.status.active'),
      suspended: t('uiAdmin1.status.suspended'),
      expired: t('uiAdmin1.status.expired'),
      abuse: t('uiAdmin1.status.abuse'),
    }
    return labels[status] || status
  }
  const fetchStats = async () => {
    try {
      const response = await axios.get('/api/admin/domains/stats')
      stats.value = response.data
    } catch (error) {
      console.error('Failed to fetch domain stats:', error)
    }
  }
  const fetchDomains = async (search = '') => {
    loading.value = true
    try {
      const params = {
        page: pagination.value.page,
        page_size: pagination.value.page_size,
      }
      if (search) {
        params.search = search
      }
      if (statusFilter.value) {
        params.status = statusFilter.value
      }
      const response = await axios.get('/api/admin/domains', {
        params,
      })
      domains.value = response.data.domains || []
      if (response.data.pagination) {
        pagination.value = response.data.pagination
      }
      // 首次加载时也获取所有域名用于统计（只在第一页时）
      if (pagination.value.page === 1 && !search) {
        allDomains.value = domains.value
      }
    } catch (error) {
      toast.error(t('adminDomains.fetchFailed'))
    } finally {
      loading.value = false
    }
  }
  const debouncedSearch = () => {
    if (searchTimeout.current) {
      clearTimeout(searchTimeout.current)
    }
    searchTimeout.current = setTimeout(() => {
      pagination.value.page = 1
      fetchDomains(searchQuery.value)
    }, 500)
  }
  const clearSearch = () => {
    searchQuery.value = ''
    pagination.value.page = 1
    fetchDomains()
  }
  const filterByStatus = (status) => {
    statusFilter.value = status
    pagination.value.page = 1
    searchQuery.value = '' // 清空搜索
    fetchDomains()
  }
  const goToPage = (page) => {
    if (page >= 1 && page <= pagination.value.total_pages) {
      pagination.value.page = page
      fetchDomains(searchQuery.value)
      window.scrollTo({
        top: 0,
        behavior: 'smooth',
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
  const viewDomainDetails = (domain) => {
    selectedDomain.value = domain
    showDetailsModal.value = true
  }
  const confirmDelete = (domain) => {
    domainToDelete.value = domain
    showDeleteModal.value = true
  }
  const handleDelete = async () => {
    deleting.value = true
    try {
      await axios.delete(`/api/admin/domains/${domainToDelete.value.id}`)
      toast.success(t('adminDomains.deleteSuccess'))
      showDeleteModal.value = false
      await fetchStats() // 刷新统计
      await fetchDomains(searchQuery.value)
    } catch (error) {
      toast.error(error.response?.data?.error || t('adminDomains.deleteFailed'))
    } finally {
      deleting.value = false
    }
  }
  const toggleDomainStatus = async (domain) => {
    const newStatus = domain.status === 'suspended' ? 'active' : 'suspended'

    // If suspending, show modal to get reason
    if (newStatus === 'suspended') {
      domainToSuspend.value = domain
      suspendReason.value = ''
      showSuspendModal.value = true
      return
    }

    // If activating, proceed directly
    try {
      await axios.put(`/api/admin/domains/${domain.id}/status`, {
        status: newStatus,
      })
      toast.success(t('adminDomains.statusUpdateSuccess'))
      await fetchStats() // 刷新统计
      await fetchDomains(searchQuery.value)
    } catch (error) {
      toast.error(error.response?.data?.error || t('adminDomains.statusUpdateFailed'))
    }
  }
  const closeSuspendModal = () => {
    showSuspendModal.value = false
    domainToSuspend.value = null
    suspendReason.value = ''
  }
  const handleSuspend = async () => {
    if (!suspendReason.value.trim()) {
      toast.error(t('adminDomains.reasonRequired'))
      return
    }
    suspending.value = true
    try {
      await axios.put(`/api/admin/domains/${domainToSuspend.value.id}/status`, {
        status: 'suspended',
        reason: suspendReason.value.trim(),
      })
      toast.success(t('adminDomains.statusUpdateSuccess'))
      closeSuspendModal()
      await fetchStats() // 刷新统计
      await fetchDomains(searchQuery.value)
    } catch (error) {
      toast.error(error.response?.data?.error || t('adminDomains.statusUpdateFailed'))
    } finally {
      suspending.value = false
    }
  }
  const syncFOSSBilling = async () => {
    if (!await confirmDialog(t('adminDomains.confirmSync'))) {
      return
    }
    syncing.value = true
    try {
      // 设置5分钟超时，因为同步大量域名需要时间
      const res = await axios.post(
        '/api/admin/sync-fossbilling-domains',
        {},
        {
          timeout: 300000, // 5分钟
        },
      )
      const data = res.data

      // 显示同步结果
      const details = data.details || []
      const summary =
        `${t('adminDomains.syncComplete')}\n` +
        `${t('adminDomains.synced')}: ${data.synced_count}\n` +
        `${t('adminDomains.skipped')}: ${data.skipped_count}\n` +
        `${t('adminDomains.existing')}: ${data.existing_count}\n` +
        `${t('adminDomains.errors')}: ${data.error_count}`
      if (data.synced_count > 0 || data.skipped_count > 0) {
        toast.success(summary)
        // 刷新域名列表和统计
        await fetchStats()
        await fetchDomains(searchQuery.value)
      } else {
        toast.info(summary)
      }

      // 如果有详细信息，显示在控制台
      if (details.length > 0) {
        console.log('FOSSBilling Sync Details:', details)
      }
    } catch (error) {
      console.error('Sync error:', error)
      toast.error(error.response?.data?.error || t('adminDomains.syncFailed'))
    } finally {
      syncing.value = false
    }
  }
  const isExpiringSoon = (expiresAt) => {
    const now = new Date()
    const thirtyDaysFromNow = new Date(now.getTime() + 30 * 24 * 60 * 60 * 1000)
    const expiryDate = new Date(expiresAt)
    return expiryDate <= thirtyDaysFromNow && expiryDate > now
  }

  // 获取过期状态文本
  const getExpiryStatus = (expiresAt) => {
    const now = new Date()
    const expiryDate = new Date(expiresAt)
    const daysUntilExpiry = Math.ceil((expiryDate - now) / (1000 * 60 * 60 * 24))
    if (daysUntilExpiry > 30) {
      return null // 超过 30 天不显示状态
    } else if (daysUntilExpiry > 0 && daysUntilExpiry <= 7) {
      return t('adminDomains.expiringInDays', {
        days: daysUntilExpiry,
      })
    } else if (daysUntilExpiry > 7 && daysUntilExpiry <= 30) {
      return t('adminDomains.expiringSoon')
    } else if (daysUntilExpiry <= 0 && daysUntilExpiry >= -20) {
      return t('adminDomains.expired', {
        days: Math.abs(daysUntilExpiry),
      })
    } else if (daysUntilExpiry < -20) {
      return t('adminDomains.willBeDeleted', {
        days: 30 - Math.abs(daysUntilExpiry),
      })
    }
    return null
  }

  // 获取过期状态样式类
  const getExpiryBadgeClass = (expiresAt) => {
    const now = new Date()
    const expiryDate = new Date(expiresAt)
    const daysUntilExpiry = Math.ceil((expiryDate - now) / (1000 * 60 * 60 * 24))
    if (daysUntilExpiry > 7 && daysUntilExpiry <= 30) {
      return 'y-chip-warn' // 即将过期 (7-30 天)
    } else if (daysUntilExpiry > 0 && daysUntilExpiry <= 7) {
      return 'y-chip-danger' // 即将过期 (0-7 天)
    } else if (daysUntilExpiry <= 0 && daysUntilExpiry >= -20) {
      return 'y-chip-danger' // 已过期 (0-20 天)
    } else if (daysUntilExpiry < -20) {
      return 'y-chip-danger' // 即将删除 (>20 天)
    }
    return ''
  }

  // 获取过期日期文本样式
  const getExpiryClass = (expiresAt) => {
    const now = new Date()
    const expiryDate = new Date(expiresAt)
    const daysUntilExpiry = Math.ceil((expiryDate - now) / (1000 * 60 * 60 * 24))
    if (daysUntilExpiry <= 7 && daysUntilExpiry > 0) {
      return '!text-y-danger-text font-medium' // 7 天内过期
    } else if (daysUntilExpiry <= 30 && daysUntilExpiry > 7) {
      return '!text-y-warn font-medium' // 30 天内过期
    } else if (daysUntilExpiry <= 0) {
      return '!text-y-danger-text font-medium' // 已过期
    }
    return ''
  }
  const formatDate = (date) => {
    return new Date(date).toLocaleString(locale.value, {
      year: 'numeric',
      month: 'short',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
    })
  }
  const formatNameservers = (nameservers) => {
    try {
      const ns = JSON.parse(nameservers)
      return Array.isArray(ns) ? ns.join(', ') : nameservers
    } catch {
      return nameservers
    }
  }
  const created = (domain, lifetime) => {
    showCreateModal.value = false
    if (lifetime && !isLifetime(domain)) {
      toast.warning(t('adminDomains.checkLifetime'), 8500)
    } else {
      toast.success(t('adminDomains.createSuccess') + ' · ' + domain.full_domain)
    }
    clearTimeout(searchTimeout.current)
    pagination.value.page = 1
    statusFilter.value = ''
    searchQuery.value = ''
    void fetchStats()
    void fetchDomains()
  }
  useMount(() => {
    fetchStats()
    fetchDomains()
  })
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('shell.adminArea')}
          title={t('uiAdmin1.domains.title')}
          description={t('uiAdmin1.domains.description')}
          actions={
            <>
              {fossbillingEnabled.value ? (
                <button
                  type="button"
                  disabled={syncing.value}
                  onClick={syncFOSSBilling}
                  className="btn btn-outline gap-2"
                >
                  {syncing.value ? (
                    <span className="loading loading-spinner loading-sm" />
                  ) : (
                    <RefreshCw size={16} strokeWidth={1.5} />
                  )}{' '}
                  {syncing.value ? t('adminDomains.syncing') : t('adminDomains.syncFOSSBilling')}
                </button>
              ) : null}
              <button
                type="button"
                onClick={() => { showCreateModal.value = true }}
                className="btn btn-primary gap-2"
              >
                <Plus size={16} strokeWidth={1.5} /> {t('adminDomains.addDomain')}
              </button>
            </>
          }
        />
        <section className="domain-filters grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
          {(statusFilters.value ?? []).map((item) => (
            <button
              key={item.key || 'all'}
              type="button"
              aria-pressed={statusFilter.value === item.key}
              onClick={($event) => {
                filterByStatus(item.key)
              }}
              className={clsx(
                'y-panel p-4 text-left transition-colors hover:border-y-line-strong hover:bg-y-surface-2',
                statusFilter.value === item.key ? '!border-y-mint/60 bg-y-surface-2' : '',
              )}
            >
              <span className="y-label flex items-center gap-2">
                {item.dot ? <span aria-hidden="true" className={clsx('y-dot', item.dot)} /> : null} {item.label}
              </span>
              <span className="mt-2 block font-mono text-3xl font-medium tracking-tight text-y-text">
                {item.value || 0}
              </span>
            </button>
          ))}
        </section>
        <section className="y-panel overflow-hidden">
          <div className="y-panel-header">
            <label className="relative block w-full sm:max-w-md">
              <span className="sr-only">{t('common.search')}</span>
              <Search
                size={16}
                strokeWidth={1.5}
                className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-y-faint"
              />
              <input
                type="text"
                placeholder={t('adminDomains.searchPlaceholder')}
                value={searchQuery.value ?? ''}
                onChange={($event) => {
                  searchQuery.value = $event.currentTarget.value
                  debouncedSearch($event)
                }}
                className="input input-bordered h-10 min-h-0 w-full pl-9 pr-10 text-sm"
              />
              {searchQuery.value ? (
                <button
                  type="button"
                  aria-label={t('uiAdmin1.clearSearch')}
                  onClick={clearSearch}
                  className={
                    'btn btn-ghost btn-xs btn-square absolute right-2 top-1/2 -translate-y-1/2 text-y-faint'
                  }
                >
                  <X size={14} strokeWidth={1.5} />
                </button>
              ) : null}
            </label>
            <div className="flex flex-wrap items-center gap-2 text-sm text-y-muted">
              {statusFilter.value ? (
                <button
                  type="button"
                  aria-label={t('uiAdmin1.clearFilter')}
                  onClick={($event) => {
                    filterByStatus('')
                  }}
                  className="y-chip-mint"
                >
                  {t('adminDomains.filtering')}: {domainStatusLabel(statusFilter.value)}{' '}
                  <X size={12} strokeWidth={1.5} />
                </button>
              ) : null}
              {searchQuery.value ? (
                <span className="text-xs text-y-faint">
                  {t('adminDomains.searchResults', {
                    count: domains.value.length,
                    query: searchQuery.value,
                  })}
                </span>
              ) : (
                <span className="font-mono text-xs text-y-faint">
                  {t('adminDomains.totalCount', {
                    count: pagination.value.total,
                  })}
                </span>
              )}
            </div>
          </div>
          {loading.value ? (
            <YLoader label={t('common.loading')} />
          ) : domains.value.length === 0 ? (
            <EmptyState
              title={
                searchQuery.value ? t('adminDomains.noSearchResults') : t('adminDomains.noData')
              }
            >
              {searchQuery.value ? (
                <button
                  type="button"
                  onClick={clearSearch}
                  className="btn btn-outline btn-sm"
                >
                  {t('uiAdmin1.clearSearch')}
                </button>
              ) : null}
            </EmptyState>
          ) : (
            <div className="overflow-x-auto">
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>ID</th>
                    <th>{t('adminDomains.domain')}</th>
                    <th>{t('adminDomains.owner')}</th>
                    <th>{t('adminDomains.rootDomain')}</th>
                    <th>{t('adminDomains.status')}</th>
                    <th>{t('adminDomains.registeredAt')}</th>
                    <th>{t('adminDomains.expiresAt')}</th>
                    <th>{t('adminDomains.autoRenew')}</th>
                    <th className="text-right">{t('adminDomains.actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(domains.value ?? []).map((domain) => (
                    <tr key={domain.id}>
                      <td data-label={"ID"} className="font-mono text-xs text-y-faint">{domain.id}</td>
                      <td data-label={t('adminDomains.domain')}>
                        <span className="y-domain block">{domain.full_domain}</span>
                        {!domain.use_default_nameservers ? (
                          <span className="y-tag mt-1">{t('adminDomains.customNS')}</span>
                        ) : null}
                      </td>
                      <td data-label={t('adminDomains.owner')}>
                        {domain.user ? (
                          <div className="min-w-0">
                            <span className="block text-sm font-medium text-y-text">{domain.user.username}</span>
                            <span className="block text-xs text-y-faint">{domain.user.email}</span>
                          </div>
                        ) : (
                          <span className="text-y-faint">—</span>
                        )}
                      </td>
                      <td data-label={t('adminDomains.rootDomain')}>
                        {domain.root_domain ? (
                          <span className="font-mono text-sm text-y-muted">{domain.root_domain.domain}</span>
                        ) : (
                          <span className="text-y-faint">—</span>
                        )}
                      </td>
                      <td data-label={t('adminDomains.status')} className="whitespace-nowrap">
                        <StatusDot
                          tone={domainStatusTone(domain.status)}
                          label={domainStatusLabel(domain.status)}
                        />
                      </td>
                      <td data-label={t('adminDomains.registeredAt')} className="whitespace-nowrap text-sm text-y-muted">
                        {formatDate(domain.registered_at)}
                      </td>
                      <td data-label={t('adminDomains.expiresAt')} className="whitespace-nowrap">
                        <div className="flex flex-col items-start gap-1">
                          {isLifetime(domain) ? <LifetimeLabel /> : <span className={clsx('text-sm text-y-muted', getExpiryClass(domain.expires_at))}>
                            {formatDate(domain.expires_at)}
                          </span>}
                          {!isLifetime(domain) && getExpiryStatus(domain.expires_at) ? (
                            <span className={clsx(getExpiryBadgeClass(domain.expires_at))}>
                              {getExpiryStatus(domain.expires_at)}
                            </span>
                          ) : null}
                        </div>
                      </td>
                      <td data-label={t('adminDomains.autoRenew')}>
                        {domain.auto_renew ? (
                          <span title={t('common.yes')} className="inline-flex text-y-mint-text">
                            <Check size={16} strokeWidth={1.5} />
                            <span className="sr-only">{t('common.yes')}</span>
                          </span>
                        ) : (
                          <span className="text-y-faint">—</span>
                        )}
                      </td>
                      <td data-label={t('adminDomains.actions')}>
                        <div className="flex justify-end gap-1">
                          <button
                            type="button"
                            title={t('adminDomains.detailsTooltip')}
                            aria-label={t('adminDomains.detailsTooltip')}
                            onClick={($event) => {
                              viewDomainDetails(domain)
                            }}
                            className="btn btn-ghost btn-sm btn-square"
                          >
                            <Eye size={16} strokeWidth={1.5} />
                          </button>
                          <button
                            type="button"
                            title={
                              domain.status === 'suspended'
                                ? t('adminDomains.activateTooltip')
                                : t('adminDomains.suspendTooltip')
                            }
                            aria-label={
                              domain.status === 'suspended'
                                ? t('adminDomains.activateTooltip')
                                : t('adminDomains.suspendTooltip')
                            }
                            onClick={($event) => {
                              toggleDomainStatus(domain)
                            }}
                            className={clsx(
                              'btn btn-ghost btn-sm btn-square',
                              domain.status === 'suspended' ? 'text-y-mint-text' : 'text-y-warn',
                            )}
                          >
                            {domain.status === 'suspended' ? (
                              <CirclePlay size={16} strokeWidth={1.5} />
                            ) : (
                              <CirclePause size={16} strokeWidth={1.5} />
                            )}
                          </button>
                          <button
                            type="button"
                            title={t('adminDomains.deleteTooltip')}
                            aria-label={t('adminDomains.deleteTooltip')}
                            onClick={($event) => {
                              confirmDelete(domain)
                            }}
                            className="btn btn-ghost btn-sm btn-square text-y-danger-text"
                          >
                            <Trash2 size={16} strokeWidth={1.5} />
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {!loading.value && pagination.value.total_pages > 1 ? (
            <div
              className={
                'flex flex-col items-center justify-between gap-3 border-t border-y-line px-5 py-3 sm:flex-row'
              }
            >
              <p className="font-mono text-xs text-y-faint">
                {t('uiAdmin1.pageOf', {
                  page: pagination.value.page,
                  total: pagination.value.total_pages,
                })}
              </p>
              <div className="join">
                <button
                  type="button"
                  disabled={pagination.value.page === 1}
                  aria-label={t('common.previous')}
                  onClick={($event) => {
                    goToPage(pagination.value.page - 1)
                  }}
                  className="join-item btn btn-ghost btn-sm btn-square"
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
                          'join-item btn btn-ghost btn-sm min-w-[2.125rem] px-2 font-mono font-medium',
                          page === pagination.value.page ? 'bg-y-surface-2 text-y-mint-text' : 'text-y-muted',
                        )}
                      >
                        {page}
                      </button>
                    ) : (
                      <span
                        className="join-item flex h-[2.125rem] items-center px-2 font-mono text-xs text-y-faint"
                      >
                        …
                      </span>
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
                  className="join-item btn btn-ghost btn-sm btn-square"
                >
                  <ChevronRight size={16} strokeWidth={1.5} />
                </button>
              </div>
            </div>
          ) : null}
        </section>
        <dialog
          className={clsx('modal', {
            'modal-open': showDetailsModal.value,
          })}
        >
          <div className="modal-box w-11/12 max-w-3xl">
            <h3 className="text-lg font-semibold text-y-text">{t('adminDomains.domainDetails')}</h3>
            {selectedDomain.value ? (
              <dl className="mt-5 grid grid-cols-1 gap-x-6 gap-y-4 sm:grid-cols-2">
                <div>
                  <dt className="y-label">{t('adminDomains.domainId')}</dt>
                  <dd className="mt-1 font-mono text-sm text-y-text">{selectedDomain.value.id}</dd>
                </div>
                <div>
                  <dt className="y-label">{t('adminDomains.fullDomain')}</dt>
                  <dd className="y-domain mt-1 text-sm">{selectedDomain.value.full_domain}</dd>
                </div>
                <div>
                  <dt className="y-label">{t('adminDomains.subdomain')}</dt>
                  <dd className="mt-1 break-all font-mono text-sm text-y-text">
                    {selectedDomain.value.subdomain}
                  </dd>
                </div>
                <div>
                  <dt className="y-label">{t('adminDomains.rootDomain')}</dt>
                  <dd className="mt-1 break-all font-mono text-sm text-y-text">
                    {selectedDomain.value.root_domain?.domain}
                  </dd>
                </div>
                <div>
                  <dt className="y-label">{t('adminDomains.status')}</dt>
                  <dd className="mt-1">
                    <StatusDot
                      tone={domainStatusTone(selectedDomain.value.status)}
                      label={domainStatusLabel(selectedDomain.value.status)}
                    />
                  </dd>
                </div>
                <div>
                  <dt className="y-label">{t('adminDomains.owner')}</dt>
                  <dd className="mt-1 text-sm text-y-text">
                    {selectedDomain.value.user?.username}{' '}
                    <span className="break-all text-y-muted">({selectedDomain.value.user?.email})</span>
                  </dd>
                </div>
                <div>
                  <dt className="y-label">{t('adminDomains.registeredAt')}</dt>
                  <dd className="mt-1 text-sm text-y-text">{formatDate(selectedDomain.value.registered_at)}</dd>
                </div>
                <div>
                  <dt className="y-label">{t('adminDomains.expiresAt')}</dt>
                  <dd className="mt-1 text-sm text-y-text">{isLifetime(selectedDomain.value) ? <LifetimeLabel /> : formatDate(selectedDomain.value.expires_at)}</dd>
                </div>
                <div>
                  <dt className="y-label">{t('adminDomains.autoRenew')}</dt>
                  <dd className="mt-1 text-sm text-y-text">
                    {selectedDomain.value.auto_renew ? t('common.yes') : t('common.no')}
                  </dd>
                </div>
                <div>
                  <dt className="y-label">{t('adminDomains.dnsSynced')}</dt>
                  <dd className="mt-1">
                    <StatusDot
                      tone={selectedDomain.value.dns_synced ? 'ok' : 'warn'}
                      label={selectedDomain.value.dns_reconciliation ? t(`uiDomains.${selectedDomain.value.dns_reconciliation}`) : (selectedDomain.value.dns_synced ? t('common.yes') : t('common.no'))}
                    />
                  </dd>
                </div>
                {selectedDomain.value.nameservers ? (
                  <div className="sm:col-span-2">
                    <dt className="y-label">{t('adminDomains.nameservers')}</dt>
                    <dd className="y-inset mt-1.5 break-all px-3 py-2 font-mono text-xs text-y-text">
                      {formatNameservers(selectedDomain.value.nameservers)}
                    </dd>
                  </div>
                ) : null}
              </dl>
            ) : null}
            <div className="modal-action">
              <button
                type="button"
                onClick={($event) => {
                  showDetailsModal.value = false
                }}
                className="btn btn-ghost"
              >
                {t('common.close')}
              </button>
            </div>
          </div>
          <form
            method="dialog"
            onClick={($event) => {
              showDetailsModal.value = false
            }}
            className="modal-backdrop"
          >
            <button>{t('common.close')}</button>
          </form>
        </dialog>
        <dialog
          className={clsx('modal', {
            'modal-open': showDeleteModal.value,
          })}
        >
          <div className="modal-box">
            <h3 className="text-lg font-semibold text-y-text">{t('adminDomains.confirmDelete')}</h3>
            <p className="mt-3 text-sm leading-6 text-y-muted">
              {t('adminDomains.confirmDeleteMessage', {
                domain: domainToDelete.value?.full_domain,
              })}
            </p>
            <div className="modal-action">
              <button
                type="button"
                onClick={($event) => {
                  showDeleteModal.value = false
                }}
                className="btn btn-ghost"
              >
                {t('common.cancel')}
              </button>
              <button
                type="button"
                disabled={deleting.value}
                onClick={handleDelete}
                className="btn btn-error"
              >
                {deleting.value ? (
                  <span className="loading loading-spinner loading-sm" />
                ) : (
                  <span>{t('common.delete')}</span>
                )}
              </button>
            </div>
          </div>
          <form
            method="dialog"
            onClick={($event) => {
              showDeleteModal.value = false
            }}
            className="modal-backdrop"
          >
            <button>{t('common.close')}</button>
          </form>
        </dialog>
        {showCreateModal.value && <AdminDomainDialog
          onCreated={created} onCancel={() => { showCreateModal.value = false }}
        />}
        <dialog
          className={clsx('modal', {
            'modal-open': showSuspendModal.value,
          })}
        >
          <div className="modal-box">
            <h3 className="text-lg font-semibold text-y-text">{t('adminDomains.suspendDomain')}</h3>
            <p className="mt-3 text-sm leading-6 text-y-muted">
              {t('adminDomains.suspendDomainMessage', {
                domain: domainToSuspend.value?.full_domain,
              })}
            </p>
            <div className="y-field mt-4">
              <label htmlFor="admin-domain-suspend-reason" className="y-field-label">
                {t('adminDomains.suspendReason')}
              </label>
              <textarea
                id="admin-domain-suspend-reason"
                placeholder={t('adminDomains.suspendReasonPlaceholder')}
                value={suspendReason.value ?? ''}
                onChange={($event) => {
                  suspendReason.value = $event.currentTarget.value
                }}
                className="textarea textarea-bordered h-24 w-full"
              />
            </div>
            <div className="modal-action">
              <button
                type="button"
                onClick={closeSuspendModal}
                className="btn btn-ghost"
              >
                {t('common.cancel')}
              </button>
              <button
                type="button"
                disabled={suspending.value || !suspendReason.value.trim()}
                onClick={handleSuspend}
                className="btn btn-error"
              >
                {suspending.value ? (
                  <span className="loading loading-spinner loading-sm" />
                ) : (
                  <span>{t('adminDomains.suspend')}</span>
                )}
              </button>
            </div>
          </div>
          <form
            method="dialog"
            onClick={closeSuspendModal}
            className="modal-backdrop"
          >
            <button>{t('common.close')}</button>
          </form>
        </dialog>
      </div>
    </>
  )
})
