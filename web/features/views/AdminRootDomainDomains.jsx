'use client'

import { confirmDialog } from '@/features/confirm'

import { SharedText, usePreview } from '@/components/shared-element'
import { ChoiceSelect } from '@/components/choice-select'
import { isLifetime } from '@/lib/api'
import { LifetimeLabel } from '@/components/lifetime-label'

import { Fragment, useRef } from 'react'
import Link from '@/components/route-link'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useRoute, useI18n, useToast, Message } from '@/features/hooks'
import axios from '../utils/axios'
import { ArrowLeft, Search, UserRound, Ban, CircleCheck, Trash2, ChevronLeft, ChevronRight } from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import StatusDot from '../components/ui/StatusDot'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function AdminRootDomainDomains(props) {
  const { t, locale } = useI18n()
  const route = useRoute()
  const toast = useToast()
  const rootDomainId = route.params.id
  const rootDomain = useBox(null)
  const previous = usePreview('roots')?.find(item => String(item.id) === rootDomainId)
  const domains = useBox([])
  const loading = useBox(true)
  const label = rootDomain.value?.domain ?? (loading.value ? previous?.domain : null)
  const searchQuery = useBox('')
  const showUserModal = useBox(false)
  const selectedUser = useBox(null)
  const pageSizeOptions = [20, 50, 100, 200]
  const pageSizeStorageKey = 'admin.rootDomainDomains.pageSize'
  const storedPageSize = Number(localStorage.getItem(pageSizeStorageKey))
  const pagination = useBox({
    page: 1,
    page_size: pageSizeOptions.includes(storedPageSize) ? storedPageSize : 50,
    total: 0,
    total_pages: 0,
  })
  const pageRange = derived(() => {
    const { page, page_size: size, total } = pagination.value
    const from = total === 0 ? 0 : (page - 1) * size + 1
    return {
      from,
      to: Math.min(page * size, total),
      total,
    }
  })
  const changePageSize = (size) => {
    if (!pageSizeOptions.includes(size) || size === pagination.value.page_size) return
    localStorage.setItem(pageSizeStorageKey, String(size))
    pagination.value.page_size = size
    pagination.value.page = 1
    fetchDomains()
  }
  const searchTimeout = useRef(null)
  useMount(async () => {
    await fetchDomains()
  })
  const fetchDomains = async () => {
    loading.value = true
    try {
      const params = {
        page: pagination.value.page,
        page_size: pagination.value.page_size,
      }
      if (searchQuery.value) {
        params.search = searchQuery.value
      }
      const response = await axios.get(`/api/admin/root-domains/${rootDomainId}/domains`, {
        params,
      })
      domains.value = response.data.domains || []
      rootDomain.value = response.data.root_domain
      if (response.data.pagination) {
        pagination.value = {
          ...pagination.value,
          ...response.data.pagination,
        }
      }
    } catch (error) {
      toast.error(error.response?.data?.error || t('admin.operationFailed'))
    } finally {
      loading.value = false
    }
  }
  const debouncedSearch = () => {
    clearTimeout(searchTimeout.current)
    searchTimeout.current = setTimeout(() => {
      pagination.value.page = 1
      fetchDomains()
    }, 300)
  }
  const goToPage = (page) => {
    if (page >= 1 && page <= pagination.value.total_pages && page !== pagination.value.page) {
      pagination.value.page = page
      fetchDomains()
    }
  }
  const visiblePages = derived(() => {
    const current = pagination.value.page
    const total = pagination.value.total_pages
    if (total <= 7)
      return Array.from(
        {
          length: total,
        },
        (_, i) => i + 1,
      )
    if (current <= 4) return [1, 2, 3, 4, 5, '…', total]
    if (current >= total - 3) return [1, '…', total - 4, total - 3, total - 2, total - 1, total]
    return [1, '…', current - 1, current, current + 1, '…', total]
  })
  const updateDomainStatus = async (domain, status) => {
    const msg = status === 'suspended' ? t('admin.confirmSuspendDomain') : t('admin.confirmActivateDomain')
    if (!await confirmDialog(msg)) return
    try {
      await axios.put(`/api/admin/domains/${domain.id}/status`, {
        status,
      })
      toast.success(status === 'suspended' ? t('admin.domainSuspended') : t('admin.domainActivated'))
      await fetchDomains()
    } catch (error) {
      toast.error(error.response?.data?.error || t('admin.operationFailed'))
    }
  }
  const deleteDomain = async (domain) => {
    if (!await confirmDialog(t('admin.confirmDeleteDomain'))) return
    try {
      await axios.delete(`/api/admin/domains/${domain.id}`)
      toast.success(t('admin.domainDeleted'))
      await fetchDomains()
    } catch (error) {
      toast.error(error.response?.data?.error || t('admin.operationFailed'))
    }
  }
  const viewUser = (user) => {
    selectedUser.value = {
      ...user,
    }
    showUserModal.value = true
  }
  const updateUserStatus = async (user, status) => {
    const msg = status === 'banned' ? t('admin.confirmSuspendUser') : t('admin.confirmActivateUser')
    if (!await confirmDialog(msg)) return
    try {
      const response = await axios.put(`/api/admin/users/${user.id}/status`, {
        status,
      })
      toast.success(status === 'banned' ? t('admin.userSuspended') : t('admin.userActivated'))
      selectedUser.value = response.data.user
      // Update user status in domain list too
      domains.value.forEach((d) => {
        if (d.user && d.user.id === user.id) {
          d.user.status = status
        }
      })
    } catch (error) {
      toast.error(error.response?.data?.error || t('admin.operationFailed'))
    }
  }
  const statusTone = (status) => {
    const tones = {
      active: 'ok',
      suspended: 'warn',
      expired: 'danger',
    }
    return tones[status] || 'muted'
  }
  const getStatusLabel = (status) => {
    const labels = {
      active: t('admin.active'),
      suspended: t('admin.suspended'),
      expired: t('admin.expired'),
    }
    return labels[status] || status
  }
  const getUserStatusClass = (status) => {
    const classes = {
      active: 'y-chip-mint',
      frozen: 'y-chip-warn',
      banned: 'y-chip-danger',
    }
    return classes[status] || 'y-chip'
  }
  const getUserStatusLabel = (status) => {
    const labels = {
      active: t('uiAdmin1.userStatus.active'),
      frozen: t('uiAdmin1.userStatus.frozen'),
      banned: t('uiAdmin1.userStatus.banned'),
    }
    return labels[status] || status
  }
  const formatDate = (date) => {
    if (!date) return '-'
    return new Date(date).toLocaleDateString(locale.value)
  }
  return (
    <>
      <div className="y-page">
        <div className="space-y-4">
          <Link href="/admin/root-domains" className="btn btn-ghost btn-sm -ml-3 gap-1.5 text-y-muted">
            <ArrowLeft size={16} strokeWidth={1.5} /> {t('admin.backToRootDomains')}
          </Link>
          <PageHeader
            eyebrow={t('shell.adminArea')}
            description={t('uiAdmin1.rootDomainDomains.description')}
            title={label ? (
              <Message className="shared-inline" keypath="admin.domainsUnder"
                domain={<SharedText name={`root-${rootDomainId}`}>{label}</SharedText>} />
            ) : <span className="text-y-faint">…</span>}
            actions={
              <>
                <span className="y-chip font-mono">
                  {t('uiAdmin1.domainCount', {
                    count: loading.value && !rootDomain.value ? previous?.registration_count ?? 0 : pagination.value.total,
                  })}
                </span>
              </>
            }
          />
        </div>
        <section className="y-panel overflow-hidden">
          <div className="y-panel-header">
            <label className="relative block w-full sm:max-w-sm">
              <span className="sr-only">{t('common.search')}</span>
              <Search
                size={16}
                strokeWidth={1.5}
                className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-y-faint"
              />
              <input
                type="text"
                placeholder={t('admin.searchDomains')}
                value={searchQuery.value ?? ''}
                onChange={($event) => {
                  searchQuery.value = $event.currentTarget.value
                  debouncedSearch($event)
                }}
                className="input input-bordered h-10 min-h-0 w-full pl-9 font-mono text-sm"
              />
            </label>
          </div>
          {loading.value ? (
            <YLoader label={t('common.loading')} />
          ) : domains.value.length === 0 ? (
            <EmptyState title={t('admin.noDomains')} description={t('admin.noDomainsDesc')} />
          ) : (
            <div className="overflow-x-auto">
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>{t('adminDomains.domain')}</th>
                    <th>{t('admin.owner')}</th>
                    <th>{t('admin.status')}</th>
                    <th>{t('admin.dnsSynced')}</th>
                    <th>{t('admin.registeredAt')}</th>
                    <th>{t('admin.expiresAt')}</th>
                    <th className="text-right">{t('admin.actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(domains.value ?? []).map((domain) => (
                    <tr key={domain.id}>
                      <td data-label={t('adminDomains.domain')}>
                        <span className="y-domain block">{domain.full_domain}</span>
                        <span className="font-mono text-xs text-y-faint">ID {domain.id}</span>
                      </td>
                      <td data-label={t('admin.owner')}>
                        {domain.user ? (
                          <div className="min-w-0">
                            <span className="block text-sm font-medium text-y-text">{domain.user.username}</span>
                            <span className="block text-xs text-y-faint">{domain.user.email}</span>
                          </div>
                        ) : (
                          <span className="text-y-faint">—</span>
                        )}
                      </td>
                      <td data-label={t('admin.status')}>
                        <StatusDot tone={statusTone(domain.status)} label={getStatusLabel(domain.status)} />
                      </td>
                      <td data-label={t('admin.dnsSynced')}>
                        <StatusDot
                          tone={domain.dns_synced ? 'ok' : 'warn'}
                          label={domain.dns_reconciliation ? t('uiDomains.dnsReview') : (domain.dns_synced ? t('admin.yes') : t('admin.no'))}
                        />
                      </td>
                      <td data-label={t('admin.registeredAt')} className="whitespace-nowrap text-sm text-y-muted">
                        {formatDate(domain.registered_at)}
                      </td>
                      <td data-label={t('admin.expiresAt')} className="whitespace-nowrap text-sm text-y-muted">{isLifetime(domain) ? <LifetimeLabel /> : formatDate(domain.expires_at)}</td>
                      <td data-label={t('admin.actions')}>
                        <div className="flex justify-end gap-1">
                          {domain.user ? (
                            <button
                              type="button"
                              title={t('admin.viewUser')}
                              aria-label={t('admin.viewUser')}
                              onClick={($event) => {
                                viewUser(domain.user)
                              }}
                              className="btn btn-ghost btn-sm btn-square"
                            >
                              <UserRound size={16} strokeWidth={1.5} />
                            </button>
                          ) : null}
                          {domain.status === 'active' ? (
                            <button
                              type="button"
                              title={t('admin.suspend')}
                              aria-label={t('admin.suspend')}
                              onClick={($event) => {
                                updateDomainStatus(domain, 'suspended')
                              }}
                              className="btn btn-ghost btn-sm btn-square text-y-warn"
                            >
                              <Ban size={16} strokeWidth={1.5} />
                            </button>
                          ) : domain.status === 'suspended' ? (
                            <button
                              type="button"
                              title={t('admin.activate')}
                              aria-label={t('admin.activate')}
                              onClick={($event) => {
                                updateDomainStatus(domain, 'active')
                              }}
                              className="btn btn-ghost btn-sm btn-square text-y-mint-text"
                            >
                              <CircleCheck size={16} strokeWidth={1.5} />
                            </button>
                          ) : null}
                          <button
                            type="button"
                            title={t('admin.delete')}
                            aria-label={t('admin.delete')}
                            onClick={($event) => {
                              deleteDomain(domain)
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
          {!loading.value && pagination.value.total > 0 ? (
            <div
              className={
                'flex flex-col items-center justify-between gap-3 border-t border-y-line px-5 py-3 sm:flex-row'
              }
            >
              <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                <p className="font-mono text-xs text-y-faint">
                  {t('pagination.showing', pageRange.value)}
                </p>
                <label className="flex items-center gap-2 text-xs text-y-muted">
                  <span>{t('pagination.perPage')}</span>
                  <ChoiceSelect
                    value={pagination.value.page_size}
                    onValueChange={value => {
                      changePageSize(Number(value))
                    }}
                    className="select select-bordered select-sm h-8 min-h-0 font-mono text-xs"
                    options={pageSizeOptions.map(n => ({ value: n, label: t('pagination.perPageOption', { n }) }))}
                  />
                </label>
              </div>
              {pagination.value.total_pages > 1 ? (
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
                          className={
                            'join-item flex h-[2.125rem] items-center px-2 font-mono text-xs text-y-faint'
                          }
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
              ) : null}
            </div>
          ) : null}
        </section>
        <dialog
          className={clsx({
            modal: true,
            'modal-open': showUserModal.value,
          })}
        >
          <div className="modal-box w-11/12 max-w-2xl">
            <h3 className="text-lg font-semibold text-y-text">{t('admin.userInfo')}</h3>
            {selectedUser.value ? (
              <div className="mt-5 space-y-5">
                <dl className="grid grid-cols-1 gap-x-6 gap-y-4 sm:grid-cols-2">
                  <div>
                    <dt className="y-label">{t('uiAdmin1.id')}</dt>
                    <dd className="mt-1 font-mono text-sm text-y-text">{selectedUser.value.id}</dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('uiAdmin1.username')}</dt>
                    <dd className="mt-1 text-sm font-medium text-y-text">{selectedUser.value.username}</dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('uiAdmin1.email')}</dt>
                    <dd className="mt-1 break-all text-sm text-y-text">{selectedUser.value.email}</dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('admin.status')}</dt>
                    <dd className="mt-1">
                      <span className={clsx(getUserStatusClass(selectedUser.value.status))}>
                        {getUserStatusLabel(selectedUser.value.status)}
                      </span>
                    </dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('admin.registeredAt')}</dt>
                    <dd className="mt-1 text-sm text-y-text">{formatDate(selectedUser.value.created_at)}</dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('uiAdmin1.domainQuota')}</dt>
                    <dd className="mt-1 font-mono text-sm text-y-text">{selectedUser.value.domain_quota}</dd>
                  </div>
                </dl>
                {selectedUser.value.status === 'active' ||
                selectedUser.value.status === 'banned' ||
                selectedUser.value.status === 'frozen' ? (
                  <div className="y-divider pt-5">
                    {selectedUser.value.status === 'active' ? (
                      <button
                        type="button"
                        onClick={($event) => {
                          updateUserStatus(selectedUser.value, 'banned')
                        }}
                        className="btn btn-outline btn-sm gap-1.5 text-y-danger-text"
                      >
                        <Ban size={16} strokeWidth={1.5} /> {t('admin.suspend')}
                      </button>
                    ) : (
                      <button
                        type="button"
                        onClick={($event) => {
                          updateUserStatus(selectedUser.value, 'active')
                        }}
                        className="btn btn-primary btn-sm gap-1.5"
                      >
                        <CircleCheck size={16} strokeWidth={1.5} /> {t('admin.activate')}
                      </button>
                    )}
                  </div>
                ) : null}
              </div>
            ) : null}
            <div className="modal-action">
              <button
                type="button"
                onClick={($event) => {
                  showUserModal.value = false
                }}
                className="btn btn-ghost"
              >
                {t('admin.close')}
              </button>
            </div>
          </div>
          <form method="dialog" className="modal-backdrop">
            <button
              type="button"
              onClick={($event) => {
                showUserModal.value = false
              }}
            >
              {t('common.close')}
            </button>
          </form>
        </dialog>
      </div>
    </>
  )
})
