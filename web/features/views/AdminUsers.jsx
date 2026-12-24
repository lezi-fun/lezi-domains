'use client'

import { confirmDialog } from '@/features/confirm'

import { ChoiceSelect } from '@/components/choice-select'
import { Fragment, useRef } from 'react'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useI18n, useToast } from '@/features/hooks'
import axios from '../utils/axios'
import { Search, X, Pencil, Eye, Trash2, ShieldCheck, ChevronLeft, ChevronRight } from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import StatusDot from '../components/ui/StatusDot'
import EmptyState from '../components/ui/EmptyState'
import UserAvatar from '../components/ui/UserAvatar'
import YLoader from '../components/brand/YLoader'
export default observer(function AdminUsers(props) {
  const { t, locale } = useI18n()
  const toast = useToast()
  const users = useBox([])
  const loading = useBox(true)
  const searchQuery = useBox('')
  const showDetailsModal = useBox(false)
  const showEditModal = useBox(false)
  const submitting = useBox(false)
  const selectedUser = useBox(null)
  const editingUser = useBox(null)
  const pagination = useBox({
    page: 1,
    page_size: 20,
    total: 0,
    total_pages: 0,
  })
  const searchTimeout = useRef(null)
  const editForm = useBox({
    username: '',
    email: '',
    password: '',
    status: 'active',
    is_admin: false,
  })
  const activeUsers = derived(() => {
    return users.value.filter((u) => u.status === 'active').length
  })
  const adminUsers = derived(() => {
    return users.value.filter((u) => u.is_admin).length
  })
  const bannedUsers = derived(() => {
    return users.value.filter((u) => u.status === 'banned').length
  })
  const fetchUsers = async (search = '') => {
    try {
      const params = {
        page: pagination.value.page,
        page_size: pagination.value.page_size,
      }
      if (search) {
        params.search = search
      }
      const response = await axios.get('/api/admin/users', {
        params,
      })
      users.value = response.data.users || []
      if (response.data.pagination) {
        pagination.value = response.data.pagination
      }
    } catch (error) {
      toast.error(t('adminUsers.fetchFailed'))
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
      fetchUsers(searchQuery.value)
    }, 500)
  }
  const clearSearch = () => {
    searchQuery.value = ''
    pagination.value.page = 1
    fetchUsers()
  }
  const goToPage = (page) => {
    if (page >= 1 && page <= pagination.value.total_pages) {
      pagination.value.page = page
      fetchUsers(searchQuery.value)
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
  const viewUserDetails = (user) => {
    selectedUser.value = user
    showDetailsModal.value = true
  }
  const openEditModal = (user) => {
    editingUser.value = user
    editForm.value = {
      username: user.username,
      email: user.email,
      password: '',
      status: user.status,
      is_admin: user.is_admin,
    }
    showEditModal.value = true
  }
  const closeEditModal = () => {
    showEditModal.value = false
    editingUser.value = null
    editForm.value = {
      username: '',
      email: '',
      password: '',
      status: 'active',
      is_admin: false,
    }
  }
  const handleUpdateUser = async () => {
    submitting.value = true
    try {
      const payload = {
        username: editForm.value.username,
        email: editForm.value.email,
        is_admin: editForm.value.is_admin,
        status: editForm.value.status,
      }
      if (editForm.value.password) {
        payload.password = editForm.value.password
      }
      await axios.put(`/api/admin/users/${editingUser.value.id}`, payload)
      toast.success(t('adminUsers.updateSuccess'))
      closeEditModal()
      await fetchUsers()
    } catch (error) {
      toast.error(error.response?.data?.error || t('adminUsers.updateFailed'))
    } finally {
      submitting.value = false
    }
  }
  const confirmDelete = async (user) => {
    if (user.is_admin) {
      toast.error(t('adminUsers.cannotDeleteAdmin'))
      return
    }
    if (
      await confirmDialog(
        t('adminUsers.confirmDelete', {
          username: user.username,
        }),
      )
    ) {
      deleteUser(user)
    }
  }
  const deleteUser = async (user) => {
    try {
      await axios.delete(`/api/admin/users/${user.id}`)
      toast.success(t('adminUsers.deleteSuccess'))
      await fetchUsers(searchQuery.value)
    } catch (error) {
      toast.error(t('adminUsers.deleteFailed') + ': ' + (error.response?.data?.error || error.message))
    }
  }
  const userStatusTone = (status) =>
    ({
      active: 'ok',
      frozen: 'warn',
      banned: 'danger',
    })[status] || 'muted'
  const userStatusLabel = (status) =>
    ['active', 'frozen', 'banned'].includes(status) ? t(`uiAdmin2.users.status.${status}`) : status
  const formatDate = (date) => {
    return new Date(date).toLocaleString(locale.value)
  }
  useMount(() => {
    fetchUsers()
  })
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('uiAdmin2.eyebrow')}
          title={t('uiAdmin2.users.title')}
          description={t('uiAdmin2.users.description')}
          actions={
            <>
              <span className="font-mono text-sm text-y-faint">
                {t('uiAdmin2.users.totalCount', {
                  count: pagination.value.total,
                })}
              </span>
            </>
          }
        />
        <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <div className="y-panel p-5">
            <p className="y-label">{t('uiAdmin2.users.stats.total')}</p>
            <p className="mt-2 font-mono text-3xl font-medium tracking-tight text-y-text">
              {pagination.value.total}
            </p>
          </div>
          <div className="y-panel p-5">
            <p className="y-label">{t('uiAdmin2.users.stats.active')}</p>
            <p className="mt-2 font-mono text-3xl font-medium tracking-tight text-y-text">{activeUsers.value}</p>
            <p className="y-field-hint mt-1">{t('uiAdmin2.onThisPage')}</p>
          </div>
          <div className="y-panel p-5">
            <p className="y-label">{t('uiAdmin2.users.stats.admins')}</p>
            <p className="mt-2 font-mono text-3xl font-medium tracking-tight text-y-text">{adminUsers.value}</p>
            <p className="y-field-hint mt-1">{t('uiAdmin2.onThisPage')}</p>
          </div>
          <div className="y-panel p-5">
            <p className="y-label">{t('uiAdmin2.users.stats.banned')}</p>
            <p
              className={clsx(
                'mt-2 font-mono text-3xl font-medium tracking-tight',
                bannedUsers.value ? 'text-y-danger-text' : 'text-y-text',
              )}
            >
              {bannedUsers.value}
            </p>
            <p className="y-field-hint mt-1">{t('uiAdmin2.onThisPage')}</p>
          </div>
        </div>
        <section className="y-panel">
          <div className="y-panel-header">
            <label className="input input-bordered input-sm flex h-10 w-full items-center gap-2 sm:max-w-sm">
              <Search size={16} strokeWidth={1.5} className="shrink-0 text-y-faint" />
              <input
                type="text"
                placeholder={t('adminUsers.searchPlaceholder')}
                value={searchQuery.value ?? ''}
                onChange={($event) => {
                  searchQuery.value = $event.currentTarget.value
                  debouncedSearch($event)
                }}
                className="min-w-0 grow bg-transparent text-sm"
              />
              {searchQuery.value ? (
                <button
                  type="button"
                  aria-label={t('uiAdmin2.clearSearch')}
                  title={t('uiAdmin2.clearSearch')}
                  onClick={clearSearch}
                  className="btn btn-ghost btn-xs btn-square"
                >
                  <X size={14} strokeWidth={1.5} />
                </button>
              ) : null}
            </label>
            {searchQuery.value ? (
              <p className="text-sm text-y-muted">
                {t('adminUsers.searchResults', {
                  count: users.value.length,
                  query: searchQuery.value,
                })}
              </p>
            ) : null}
          </div>
          {loading.value && users.value.length === 0 ? (
            <YLoader label={t('uiAdmin2.loading')} />
          ) : users.value.length === 0 ? (
            <EmptyState
              title={t('uiAdmin2.users.emptyTitle')}
              description={
                searchQuery.value
                  ? t('uiAdmin2.users.emptySearchDescription')
                  : t('uiAdmin2.users.emptyDescription')
              }
            >
              {searchQuery.value ? (
                <button
                  type="button"
                  onClick={clearSearch}
                  className="btn btn-outline btn-sm"
                >
                  {t('uiAdmin2.clearSearch')}
                </button>
              ) : null}
            </EmptyState>
          ) : (
            <div className="overflow-x-auto">
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>ID</th>
                    <th>{t('adminUsers.username')}</th>
                    <th>{t('adminUsers.email')}</th>
                    <th>{t('adminUsers.level')}</th>
                    <th>{t('adminUsers.domainQuota')}</th>
                    <th>{t('adminUsers.status')}</th>
                    <th>{t('adminUsers.isAdmin')}</th>
                    <th>{t('adminUsers.registeredAt')}</th>
                    <th className="text-right">{t('adminUsers.actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(users.value ?? []).map((user) => (
                    <tr key={user.id}>
                      <td data-label={"ID"} className="font-mono text-xs text-y-faint">{user.id}</td>
                      <td data-label={t('adminUsers.username')}>
                        <div className="flex items-center gap-3">
                          <UserAvatar src={user.avatar} name={user.username} size={32} />
                          <div className="min-w-0">
                            <p className="truncate font-medium text-y-text">{user.username}</p>
                            <p className="truncate font-mono text-xs text-y-faint">{user.invite_code}</p>
                          </div>
                        </div>
                      </td>
                      <td data-label={t('adminUsers.email')} className="text-y-muted">{user.email}</td>
                      <td data-label={t('adminUsers.level')}>
                        <span className={clsx(user.user_level === 'vip' ? 'y-chip-mint' : 'y-chip')}>
                          {user.user_level}
                        </span>
                      </td>
                      <td data-label={t('adminUsers.domainQuota')} className="font-mono">{user.domain_quota}</td>
                      <td data-label={t('adminUsers.status')} className="whitespace-nowrap">
                        <StatusDot tone={userStatusTone(user.status)} label={userStatusLabel(user.status)} />
                      </td>
                      <td data-label={t('adminUsers.isAdmin')}>
                        {user.is_admin ? (
                          <span className="y-chip-mint">
                            <ShieldCheck size={12} strokeWidth={2} /> {t('uiAdmin2.users.admin')}
                          </span>
                        ) : (
                          <span className="text-y-faint">—</span>
                        )}
                      </td>
                      <td data-label={t('adminUsers.registeredAt')} className="min-w-[7.5rem] text-xs leading-5 text-y-muted">
                        {formatDate(user.created_at)}
                      </td>
                      <td data-label={t('adminUsers.actions')}>
                        <div className="flex justify-end gap-1">
                          <button
                            type="button"
                            title={t('adminUsers.editTooltip')}
                            aria-label={t('adminUsers.editTooltip')}
                            onClick={($event) => {
                              openEditModal(user)
                            }}
                            className="btn btn-ghost btn-sm btn-square"
                          >
                            <Pencil size={16} strokeWidth={1.5} />
                          </button>
                          <button
                            type="button"
                            title={t('adminUsers.detailsTooltip')}
                            aria-label={t('adminUsers.detailsTooltip')}
                            onClick={($event) => {
                              viewUserDetails(user)
                            }}
                            className="btn btn-ghost btn-sm btn-square"
                          >
                            <Eye size={16} strokeWidth={1.5} />
                          </button>
                          <button
                            type="button"
                            title={t('adminUsers.deleteTooltip')}
                            aria-label={t('adminUsers.deleteTooltip')}
                            disabled={user.is_admin}
                            onClick={($event) => {
                              confirmDelete(user)
                            }}
                            className={
                              'btn btn-ghost btn-sm btn-square text-y-danger-text disabled:bg-transparent disabled:text-y-faint'
                            }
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
        </section>
        {pagination.value.total_pages > 1 ? (
          <div className="flex flex-col items-center justify-between gap-3 sm:flex-row">
            <p className="font-mono text-xs text-y-faint">
              {t('uiAdmin2.pageOf', {
                page: pagination.value.page,
                total: pagination.value.total_pages,
              })}
            </p>
            <div className="join">
              <button
                type="button"
                disabled={pagination.value.page === 1}
                aria-label={t('uiAdmin2.previousPage')}
                onClick={($event) => {
                  goToPage(pagination.value.page - 1)
                }}
                className={
                  'join-item btn btn-outline btn-sm disabled:border-y-line disabled:bg-transparent disabled:text-y-faint'
                }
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
                      className={clsx('join-item btn btn-outline btn-sm font-mono', {
                        'bg-y-surface-2 !text-y-mint-text': page === pagination.value.page,
                      })}
                    >
                      {page}
                    </button>
                  ) : (
                    <button
                      type="button"
                      tabIndex="-1"
                      className="join-item btn btn-outline btn-sm btn-disabled font-mono"
                    >
                      …
                    </button>
                  )}
                </Fragment>
              ))}
              <button
                type="button"
                disabled={pagination.value.page === pagination.value.total_pages}
                aria-label={t('uiAdmin2.nextPage')}
                onClick={($event) => {
                  goToPage(pagination.value.page + 1)
                }}
                className={
                  'join-item btn btn-outline btn-sm disabled:border-y-line disabled:bg-transparent disabled:text-y-faint'
                }
              >
                <ChevronRight size={16} strokeWidth={1.5} />
              </button>
            </div>
          </div>
        ) : null}
        <dialog
          className={clsx('modal', {
            'modal-open': showEditModal.value,
          })}
        >
          <div className="modal-box relative">
            <button
              type="button"
              aria-label={t('uiAdmin2.close')}
              onClick={closeEditModal}
              className="btn btn-ghost btn-sm btn-square absolute right-3 top-3"
            >
              <X size={16} strokeWidth={1.5} />
            </button>
            <h3 className="text-lg font-semibold text-y-text">{t('uiAdmin2.users.editTitle')}</h3>
            <p className="mt-1 text-sm text-y-muted">{t('uiAdmin2.users.editDescription')}</p>
            <form
              onSubmit={($event) => {
                $event.preventDefault()
                handleUpdateUser($event)
              }}
              className="mt-6 space-y-4"
            >
              <label className="y-field">
                <span className="y-field-label">{t('uiAdmin2.users.fields.username')}</span>
                <input
                  type="text"
                  required={true}
                  minLength="3"
                  value={editForm.value.username ?? ''}
                  onChange={($event) => {
                    editForm.value.username = $event.currentTarget.value
                  }}
                  className="input input-bordered w-full"
                />
              </label>
              <label className="y-field">
                <span className="y-field-label">{t('uiAdmin2.users.fields.email')}</span>
                <input
                  type="email"
                  required={true}
                  value={editForm.value.email ?? ''}
                  onChange={($event) => {
                    editForm.value.email = $event.currentTarget.value
                  }}
                  className="input input-bordered w-full"
                />
              </label>
              <label className="y-field">
                <span className="y-field-label">{t('uiAdmin2.users.fields.newPassword')}</span>
                <input
                  type="password"
                  placeholder={t('adminUsers.passwordPlaceholder')}
                  minLength="6"
                  autoComplete="new-password"
                  value={editForm.value.password ?? ''}
                  onChange={($event) => {
                    editForm.value.password = $event.currentTarget.value
                  }}
                  className="input input-bordered w-full"
                />
                <span className="y-field-hint">{t('uiAdmin2.users.fields.passwordHint')}</span>
              </label>
              <label className="y-field">
                <span className="y-field-label">{t('uiAdmin2.users.fields.status')}</span>
                <ChoiceSelect
                  value={editForm.value.status ?? ''}
                  onValueChange={value => {
                    editForm.value.status = value
                  }}
                  className="select select-bordered w-full"
                  options={[
                    { value: 'active', label: t('uiAdmin2.users.status.active') },
                    { value: 'frozen', label: t('uiAdmin2.users.status.frozen') },
                    { value: 'banned', label: t('uiAdmin2.users.status.banned') },
                  ]}
                />
              </label>
              <label className="flex cursor-pointer items-start gap-3 rounded-md border border-y-line px-4 py-3">
                <input
                  type="checkbox"
                  checked={Boolean(editForm.value.is_admin)}
                  onChange={($event) => {
                    editForm.value.is_admin = $event.currentTarget.checked
                  }}
                  className="checkbox checkbox-sm mt-0.5"
                />
                <span className="flex flex-col gap-0.5">
                  <span className="y-field-label">{t('uiAdmin2.users.fields.isAdmin')}</span>
                  <span className="y-field-hint">{t('uiAdmin2.users.fields.isAdminHint')}</span>
                </span>
              </label>
              <div className="modal-action">
                <button
                  type="button"
                  onClick={closeEditModal}
                  className="btn btn-ghost"
                >
                  {t('uiAdmin2.cancel')}
                </button>
                <button type="submit" disabled={submitting.value} className="btn btn-primary">
                  {submitting.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                  {t('uiAdmin2.saveChanges')}
                </button>
              </div>
            </form>
          </div>
          <form
            method="dialog"
            onClick={closeEditModal}
            className="modal-backdrop"
          >
            <button>{t('uiAdmin2.close')}</button>
          </form>
        </dialog>
        <dialog
          className={clsx('modal', {
            'modal-open': showDetailsModal.value,
          })}
        >
          <div className="modal-box relative max-w-2xl">
            <button
              type="button"
              aria-label={t('uiAdmin2.close')}
              onClick={($event) => {
                showDetailsModal.value = false
              }}
              className="btn btn-ghost btn-sm btn-square absolute right-3 top-3"
            >
              <X size={16} strokeWidth={1.5} />
            </button>
            <h3 className="text-lg font-semibold text-y-text">{t('uiAdmin2.users.detailsTitle')}</h3>
            {selectedUser.value ? (
              <div className="mt-6 space-y-5">
                <div className="flex items-center gap-4">
                  <UserAvatar src={selectedUser.value.avatar} name={selectedUser.value.username} size={48} />
                  <div className="min-w-0">
                    <p className="truncate text-base font-semibold text-y-text">{selectedUser.value.username}</p>
                    <p className="truncate text-sm text-y-muted">{selectedUser.value.email}</p>
                  </div>
                </div>
                <dl
                  className="grid grid-cols-1 gap-x-6 gap-y-4 rounded-md border border-y-line p-4 sm:grid-cols-2"
                >
                  <div>
                    <dt className="y-label">{t('adminUsers.userId')}</dt>
                    <dd className="mt-1 font-mono text-sm text-y-text">{selectedUser.value.id}</dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('adminUsers.inviteCode')}</dt>
                    <dd className="mt-1 font-mono text-sm text-y-text">{selectedUser.value.invite_code}</dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('adminUsers.userLevel')}</dt>
                    <dd className="mt-1">
                      <span className={clsx(selectedUser.value.user_level === 'vip' ? 'y-chip-mint' : 'y-chip')}>
                        {selectedUser.value.user_level}
                      </span>
                    </dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('adminUsers.domainQuota')}</dt>
                    <dd className="mt-1 font-mono text-sm text-y-text">{selectedUser.value.domain_quota}</dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('adminUsers.status')}</dt>
                    <dd className="mt-1">
                      <StatusDot
                        tone={userStatusTone(selectedUser.value.status)}
                        label={userStatusLabel(selectedUser.value.status)}
                      />
                    </dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('adminUsers.isAdmin')}</dt>
                    <dd className="mt-1 text-sm text-y-text">
                      {selectedUser.value.is_admin ? t('uiAdmin2.yes') : t('uiAdmin2.no')}
                    </dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('adminUsers.registeredAt')}</dt>
                    <dd className="mt-1 text-sm text-y-text">{formatDate(selectedUser.value.created_at)}</dd>
                  </div>
                  <div>
                    <dt className="y-label">{t('adminUsers.lastLogin')}</dt>
                    <dd className="mt-1 text-sm text-y-text">
                      {selectedUser.value.last_login_at
                        ? formatDate(selectedUser.value.last_login_at)
                        : t('adminUsers.never')}
                    </dd>
                  </div>
                </dl>
              </div>
            ) : null}
            <div className="modal-action">
              <button
                type="button"
                onClick={($event) => {
                  showDetailsModal.value = false
                }}
                className="btn btn-ghost"
              >
                {t('uiAdmin2.close')}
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
            <button>{t('uiAdmin2.close')}</button>
          </form>
        </dialog>
      </div>
    </>
  )
})
