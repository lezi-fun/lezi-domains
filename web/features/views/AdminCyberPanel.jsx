'use client'

import { ChoiceSelect } from '@/components/choice-select'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, useMount, toNumber, useI18n } from '@/features/hooks'
import axios from '../utils/axios'
import {
  Plus,
  Server,
  Users,
  PlugZap,
  ExternalLink,
  Pencil,
  Trash2,
  AlertTriangle,
  PauseCircle,
  PlayCircle,
  Ban,
  ChevronLeft,
  ChevronRight,
  CheckCircle2,
} from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import StatusDot from '../components/ui/StatusDot'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function AdminCyberPanel(props) {
  const { t, locale } = useI18n()

  // ── State ────────────────────────────────────────────────────────────
  const activeTab = useBox('servers')

  // Servers
  const servers = useBox([])
  const serversLoading = useBox(false)
  const showServerModal = useBox(false)
  const editingServer = useBox(null)
  const serverSaving = useBox(false)
  const serverModalError = useBox('')
  const testingId = useBox(null)
  const openingPanelId = useBox(null)
  const showDeleteServerConfirm = useBox(false)
  const deletingServer = useBox(null)
  const defaultServerForm = () => ({
    name: '',
    url: '',
    admin_user: '',
    admin_pass: '',
    package_name: 'Default',
    is_active: true,
    is_default: false,
    max_accounts: 0,
    description: '',
  })
  const serverForm = useBox(defaultServerForm())

  // Accounts
  const accounts = useBox([])
  const accountsLoading = useBox(false)
  const accountTotal = useBox(0)
  const accountPage = useBox(1)
  const accountPageSize = 20
  const accountFilter = useBox({
    status: '',
    server_id: '',
  })
  const showTerminateConfirm = useBox(false)
  const terminatingAccount = useBox(null)
  const accountActionLoading = useBox(false)

  // Toast
  const toast = useBox({
    show: false,
    type: 'success',
    message: '',
  })

  // ── Toast ────────────────────────────────────────────────────────────
  const showToast = (message, type = 'success') => {
    toast.value = {
      show: true,
      type,
      message,
    }
    setTimeout(() => (toast.value.show = false), 3000)
  }

  // ── Servers ──────────────────────────────────────────────────────────
  const fetchServers = async () => {
    serversLoading.value = true
    try {
      const res = await axios.get('/api/admin/cyberpanel/servers')
      servers.value = res.data.servers || []
    } catch (e) {
      showToast(e.response?.data?.error || 'Failed to load servers', 'error')
    } finally {
      serversLoading.value = false
    }
  }
  const openCreateServer = () => {
    editingServer.value = null
    serverForm.value = defaultServerForm()
    serverModalError.value = ''
    showServerModal.value = true
  }
  const openEditServer = (server) => {
    editingServer.value = server
    serverForm.value = {
      name: server.name,
      url: server.url,
      admin_user: server.admin_user,
      admin_pass: '',
      package_name: server.package_name,
      is_active: server.is_active,
      is_default: server.is_default,
      max_accounts: server.max_accounts,
      description: server.description || '',
    }
    serverModalError.value = ''
    showServerModal.value = true
  }
  const saveServer = async () => {
    serverModalError.value = ''
    if (
      !serverForm.value.name ||
      !serverForm.value.url ||
      !serverForm.value.admin_user ||
      !serverForm.value.package_name
    ) {
      serverModalError.value = t('admin.cpRequiredFields')
      return
    }
    if (!editingServer.value && !serverForm.value.admin_pass) {
      serverModalError.value = t('admin.cpPassRequired')
      return
    }
    serverSaving.value = true
    try {
      const payload = {
        ...serverForm.value,
      }
      if (!payload.admin_pass) delete payload.admin_pass
      if (editingServer.value) {
        await axios.put(`/api/admin/cyberpanel/servers/${editingServer.value.id}`, payload)
        showToast(t('admin.cpServerUpdated'))
      } else {
        await axios.post('/api/admin/cyberpanel/servers', payload)
        showToast(t('admin.cpServerCreated'))
      }
      showServerModal.value = false
      await fetchServers()
    } catch (e) {
      serverModalError.value = e.response?.data?.error || 'Operation failed'
    } finally {
      serverSaving.value = false
    }
  }
  const confirmDeleteServer = (server) => {
    deletingServer.value = server
    showDeleteServerConfirm.value = true
  }
  const deleteServer = async () => {
    if (!deletingServer.value) return
    serverSaving.value = true
    try {
      await axios.delete(`/api/admin/cyberpanel/servers/${deletingServer.value.id}`)
      showToast(t('admin.cpServerDeleted'))
      showDeleteServerConfirm.value = false
      await fetchServers()
    } catch (e) {
      showToast(e.response?.data?.error || 'Delete failed', 'error')
    } finally {
      serverSaving.value = false
    }
  }
  const testServer = async (server) => {
    testingId.value = server.id
    try {
      const res = await axios.post(`/api/admin/cyberpanel/servers/${server.id}/test`)
      if (res.data.success) {
        showToast(t('admin.cpTestSuccess'))
      } else {
        showToast(res.data.error || 'Connection failed', 'error')
      }
    } catch (e) {
      showToast(e.response?.data?.error || 'Test failed', 'error')
    } finally {
      testingId.value = null
    }
  }
  const cpFormLogin = (username, password, loginUrl) => {
    // 打开命名窗口，先 POST 到 /api/loginAPI（免 CSRF）建立 session cookie，
    // 再导航到 /dashboard/，浏览器会携带已设置的 cookie
    const winName = 'cpanel_' + Date.now()
    const cpWindow = window.open('about:blank', winName)
    const form = document.createElement('form')
    form.method = 'POST'
    form.action = `${loginUrl}/api/loginAPI`
    form.target = winName
    ;[
      ['username', username],
      ['password', password],
    ].forEach(([name, value]) => {
      const input = document.createElement('input')
      input.type = 'hidden'
      input.name = name
      input.value = value
      form.appendChild(input)
    })
    document.body.appendChild(form)
    form.submit()
    document.body.removeChild(form)
    // 等待 loginAPI 响应后（cookie 已写入浏览器），跳转到面板
    setTimeout(() => {
      if (cpWindow && !cpWindow.closed) {
        cpWindow.location.href = `${loginUrl}/dashboard/`
      }
    }, 1500)
  }
  const openServerPanel = async (server) => {
    openingPanelId.value = server.id
    try {
      const res = await axios.get(`/api/admin/cyberpanel/servers/${server.id}/autologin`)
      const { username, password, login_url } = res.data
      cpFormLogin(username, password, login_url)
    } catch (e) {
      showToast(e.response?.data?.error || 'Login failed', 'error')
    } finally {
      openingPanelId.value = null
    }
  }

  // ── Accounts ─────────────────────────────────────────────────────────
  const fetchAccounts = async () => {
    accountsLoading.value = true
    try {
      const params = {
        page: accountPage.value,
        page_size: accountPageSize,
      }
      if (accountFilter.value.status) params.status = accountFilter.value.status
      if (accountFilter.value.server_id) params.server_id = accountFilter.value.server_id
      const res = await axios.get('/api/admin/cyberpanel/accounts', {
        params,
      })
      accounts.value = res.data.accounts || []
      accountTotal.value = res.data.total || 0
    } catch (e) {
      showToast(e.response?.data?.error || 'Failed to load accounts', 'error')
    } finally {
      accountsLoading.value = false
    }
  }
  const adminSuspend = async (acc) => {
    accountActionLoading.value = true
    try {
      await axios.post(`/api/admin/cyberpanel/accounts/${acc.id}/suspend`)
      showToast(t('admin.cpSuspended'))
      await fetchAccounts()
    } catch (e) {
      showToast(e.response?.data?.error || 'Failed', 'error')
    } finally {
      accountActionLoading.value = false
    }
  }
  const adminUnsuspend = async (acc) => {
    accountActionLoading.value = true
    try {
      await axios.post(`/api/admin/cyberpanel/accounts/${acc.id}/unsuspend`)
      showToast(t('admin.cpUnsuspended'))
      await fetchAccounts()
    } catch (e) {
      showToast(e.response?.data?.error || 'Failed', 'error')
    } finally {
      accountActionLoading.value = false
    }
  }
  const confirmTerminateAccount = (acc) => {
    terminatingAccount.value = acc
    showTerminateConfirm.value = true
  }
  const terminateAccount = async () => {
    if (!terminatingAccount.value) return
    accountActionLoading.value = true
    try {
      await axios.delete(`/api/admin/cyberpanel/accounts/${terminatingAccount.value.id}`)
      showToast(t('admin.cpTerminated'))
      showTerminateConfirm.value = false
      await fetchAccounts()
    } catch (e) {
      showToast(e.response?.data?.error || 'Failed', 'error')
    } finally {
      accountActionLoading.value = false
    }
  }

  // ── Helpers ───────────────────────────────────────────────────────────
  const accountStatuses = ['pending', 'active', 'suspended', 'terminated']
  const accountStatusLabel = (status) =>
    ({
      pending: t('domains.cpHostingPending'),
      active: t('domains.cpHostingActive'),
      suspended: t('domains.cpHostingSuspended'),
      terminated: t('domains.cpHostingTerminated'),
    })[status] || status
  const statusTone = (status) =>
    ({
      pending: 'info',
      active: 'ok',
      suspended: 'warn',
      terminated: 'danger',
    })[status] || 'muted'
  const usagePercent = (server) => {
    if (!server.max_accounts) return 0
    return Math.min(100, Math.round((server.current_accounts / server.max_accounts) * 100))
  }
  const usageBarClass = (server) => {
    const pct = usagePercent(server)
    if (pct >= 100) return 'bg-y-danger'
    if (pct >= 85) return 'bg-y-warn'
    return 'bg-y-mint'
  }
  const formatDate = (d) => {
    if (!d) return '-'
    return new Date(d).toLocaleDateString(locale.value)
  }
  useMount(async () => {
    await fetchServers()
  })
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('shell.adminArea')}
          title={t('admin.cyberPanel')}
          description={t('uiAdmin3.cp.description')}
          actions={
            <>
              <button
                type="button"
                onClick={openCreateServer}
                className="btn btn-primary btn-sm gap-1.5"
              >
                <Plus size={16} strokeWidth={1.5} /> {t('admin.cpAddServer')}
              </button>
            </>
          }
        />
        <div role="tablist" className="tabs tabs-boxed w-full sm:w-fit">
          <button
            type="button"
            role="tab"
            aria-selected={activeTab.value === 'servers'}
            onClick={($event) => {
              activeTab.value = 'servers'
            }}
            className={clsx('tab flex-1 gap-2 sm:flex-none', {
              'tab-active': activeTab.value === 'servers',
            })}
          >
            <Server size={16} strokeWidth={1.5} /> {t('admin.cpServers')}{' '}
            <span className="font-mono text-xs text-y-faint">{servers.value.length}</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab.value === 'accounts'}
            onClick={($event) => {
              activeTab.value = 'accounts'
              fetchAccounts()
            }}
            className={clsx('tab flex-1 gap-2 sm:flex-none', {
              'tab-active': activeTab.value === 'accounts',
            })}
          >
            <Users size={16} strokeWidth={1.5} /> {t('admin.cpAccounts')}{' '}
            <span className="font-mono text-xs text-y-faint">{accountTotal.value}</span>
          </button>
        </div>
        {activeTab.value === 'servers' ? (
          <section className="y-panel">
            {serversLoading.value ? (
              <YLoader label={t('common.loading')} />
            ) : servers.value.length === 0 ? (
              <EmptyState title={t('admin.cpNoServers')} description={t('admin.cpNoServersDesc')}>
                <button
                  type="button"
                  onClick={openCreateServer}
                  className="btn btn-primary btn-sm gap-1.5"
                >
                  <Plus size={16} strokeWidth={1.5} /> {t('admin.cpAddServer')}
                </button>
              </EmptyState>
            ) : (
              <div className="overflow-x-auto">
                <table data-responsive="rows" className="y-table">
                  <thead>
                    <tr>
                      <th>{t('admin.cpServerName')}</th>
                      <th>{t('admin.cpServerUrl')}</th>
                      <th>{t('admin.cpAdminUser')}</th>
                      <th>{t('admin.cpPackage')}</th>
                      <th>{t('admin.cpAccUsage')}</th>
                      <th>{t('admin.status')}</th>
                      <th className="text-right">{t('admin.actions')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {(servers.value ?? []).map((server) => (
                      <tr key={server.id}>
                        <td data-label={t('admin.cpServerName')}>
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="whitespace-nowrap font-medium text-y-text">{server.name}</span>
                            {server.is_default ? (
                              <span className="y-chip-mint">{t('uiAdmin3.cp.defaultBadge')}</span>
                            ) : null}
                          </div>
                        </td>
                        <td data-label={t('admin.cpServerUrl')} className="whitespace-nowrap font-mono text-sm text-y-muted">{server.url}</td>
                        <td data-label={t('admin.cpAdminUser')} className="whitespace-nowrap font-mono text-sm">{server.admin_user}</td>
                        <td data-label={t('admin.cpPackage')} className="whitespace-nowrap font-mono text-sm">{server.package_name}</td>
                        <td data-label={t('admin.cpAccUsage')}>
                          <div className="flex min-w-[7rem] flex-col gap-1.5">
                            <span className="whitespace-nowrap font-mono text-sm">
                              {server.current_accounts}
                              <span className="text-y-faint">
                                {' '}
                                / {server.max_accounts === 0 ? '∞' : server.max_accounts}
                              </span>
                            </span>
                            {server.max_accounts > 0 ? (
                              <div
                                role="progressbar"
                                aria-valuenow={server.current_accounts}
                                aria-valuemin="0"
                                aria-valuemax={server.max_accounts}
                                className="h-1 w-20 overflow-hidden rounded-full bg-y-surface-2"
                              >
                                <div
                                  style={{
                                    width: usagePercent(server) + '%',
                                  }}
                                  className={clsx('h-full rounded-full', usageBarClass(server))}
                                />
                              </div>
                            ) : null}
                          </div>
                        </td>
                        <td data-label={t('admin.status')} className="whitespace-nowrap">
                          <StatusDot
                            tone={server.is_active ? 'ok' : 'muted'}
                            label={server.is_active ? t('admin.active') : t('admin.inactive')}
                          />
                        </td>
                        <td data-label={t('admin.actions')} className="whitespace-nowrap">
                          <div className="flex justify-end gap-1">
                            <button
                              type="button"
                              disabled={testingId.value === server.id}
                              onClick={($event) => {
                                testServer(server)
                              }}
                              className="btn btn-ghost btn-xs gap-1"
                            >
                              {testingId.value === server.id ? (
                                <span className="loading loading-spinner loading-xs" />
                              ) : (
                                <PlugZap size={14} strokeWidth={1.5} />
                              )}{' '}
                              {t('admin.cpTest')}
                            </button>
                            <button
                              type="button"
                              disabled={openingPanelId.value === server.id}
                              onClick={($event) => {
                                openServerPanel(server)
                              }}
                              className="btn btn-outline btn-xs gap-1"
                            >
                              {openingPanelId.value === server.id ? (
                                <span className="loading loading-spinner loading-xs" />
                              ) : (
                                <ExternalLink size={14} strokeWidth={1.5} />
                              )}{' '}
                              {t('admin.cpOpenPanel')}
                            </button>
                            <button
                              type="button"
                              title={t('admin.edit')}
                              aria-label={t('admin.edit')}
                              onClick={($event) => {
                                openEditServer(server)
                              }}
                              className="btn btn-ghost btn-xs btn-square"
                            >
                              <Pencil size={14} strokeWidth={1.5} />
                            </button>
                            <button
                              type="button"
                              title={t('admin.delete')}
                              aria-label={t('admin.delete')}
                              onClick={($event) => {
                                confirmDeleteServer(server)
                              }}
                              className="btn btn-ghost btn-xs btn-square text-y-danger-text"
                            >
                              <Trash2 size={14} strokeWidth={1.5} />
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
        ) : null}
        {activeTab.value === 'accounts' ? (
          <section className="y-panel">
            <div className="y-panel-header">
              <h2 className="text-base font-semibold text-y-text">{t('admin.cpAccounts')}</h2>
              <div className="flex w-full flex-col gap-2 sm:w-auto sm:flex-row">
                <ChoiceSelect
                  aria-label={t('admin.status')}
                  value={accountFilter.value.status ?? ''}
                  onValueChange={value => {
                    accountFilter.value.status = value
                    fetchAccounts()
                  }}
                  className="select select-bordered select-sm"
                  options={[
                    { value: '', label: t('admin.cpAllStatuses') },
                    ...accountStatuses.map(status => ({ value: status, label: accountStatusLabel(status) })),
                  ]}
                />
                <ChoiceSelect
                  aria-label={t('admin.cpServer')}
                  value={accountFilter.value.server_id ?? ''}
                  onValueChange={value => {
                    accountFilter.value.server_id = value
                    fetchAccounts()
                  }}
                  className="select select-bordered select-sm"
                  options={[
                    { value: '', label: t('admin.cpAllServers') },
                    ...(servers.value ?? []).map(server => ({ value: server.id, label: server.name })),
                  ]}
                />
              </div>
            </div>
            {accountsLoading.value ? (
              <YLoader label={t('common.loading')} />
            ) : accounts.value.length === 0 ? (
              <EmptyState
                title={t('admin.cpNoAccounts')}
                description={t('uiAdmin3.cp.noAccountsDesc')}
              />
            ) : (
              <div>
                <div className="overflow-x-auto">
                  <table data-responsive="rows" className="y-table">
                    <thead>
                      <tr>
                        <th>{t('admin.cpDomain')}</th>
                        <th>{t('admin.cpCpUser')}</th>
                        <th>{t('admin.cpServer')}</th>
                        <th>{t('admin.cpOwner')}</th>
                        <th>{t('admin.status')}</th>
                        <th>{t('admin.cpCreatedAt')}</th>
                        <th className="text-right">{t('admin.actions')}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {(accounts.value ?? []).map((acc) => (
                        <tr key={acc.id}>
                          <td data-label={t('admin.cpDomain')}>
                            <span className="y-domain whitespace-nowrap">
                              {acc.domain?.full_domain || acc.domain_id}
                            </span>
                          </td>
                          <td data-label={t('admin.cpCpUser')} className="whitespace-nowrap font-mono text-sm">{acc.cp_username}</td>
                          <td data-label={t('admin.cpServer')} className="whitespace-nowrap">{acc.server?.name || acc.server_id}</td>
                          <td data-label={t('admin.cpOwner')} className="whitespace-nowrap text-y-muted">{acc.user?.username || acc.user_id}</td>
                          <td data-label={t('admin.status')} className="whitespace-nowrap">
                            <div className="flex items-center gap-2">
                              <StatusDot tone={statusTone(acc.status)} label={accountStatusLabel(acc.status)} />
                              {acc.error_msg ? (
                                <span data-tip={acc.error_msg} className="tooltip tooltip-left">
                                  <AlertTriangle
                                    size={14}
                                    strokeWidth={1.5}
                                    aria-label={t('uiAdmin3.cp.lastError')}
                                    className="text-y-danger-text"
                                  />
                                </span>
                              ) : null}
                            </div>
                          </td>
                          <td data-label={t('admin.cpCreatedAt')} className="whitespace-nowrap font-mono text-xs text-y-muted">
                            {formatDate(acc.created_at)}
                          </td>
                          <td data-label={t('admin.actions')} className="whitespace-nowrap">
                            <div className="flex justify-end gap-1">
                              {acc.status === 'active' ? (
                                <button
                                  type="button"
                                  onClick={($event) => {
                                    adminSuspend(acc)
                                  }}
                                  className="btn btn-ghost btn-xs gap-1"
                                >
                                  <PauseCircle size={14} strokeWidth={1.5} /> {t('admin.suspend')}
                                </button>
                              ) : null}
                              {acc.status === 'suspended' ? (
                                <button
                                  type="button"
                                  onClick={($event) => {
                                    adminUnsuspend(acc)
                                  }}
                                  className="btn btn-ghost btn-xs gap-1"
                                >
                                  <PlayCircle size={14} strokeWidth={1.5} /> {t('admin.unsuspend')}
                                </button>
                              ) : null}
                              {acc.status !== 'terminated' ? (
                                <button
                                  type="button"
                                  onClick={($event) => {
                                    confirmTerminateAccount(acc)
                                  }}
                                  className="btn btn-ghost btn-xs gap-1 text-y-danger-text"
                                >
                                  <Ban size={14} strokeWidth={1.5} /> {t('admin.cpTerminate')}
                                </button>
                              ) : null}
                            </div>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
                {accountTotal.value > accountPageSize ? (
                  <div className="flex items-center justify-between gap-3 border-t border-y-line px-5 py-3">
                    <span className="font-mono text-xs text-y-faint">
                      {t('uiAdmin3.pageOf', {
                        page: accountPage.value,
                        total: Math.ceil(accountTotal.value / accountPageSize),
                      })}
                    </span>
                    <div className="flex items-center gap-1">
                      <button
                        type="button"
                        disabled={accountPage.value === 1}
                        aria-label={t('uiAdmin3.prevPage')}
                        onClick={($event) => {
                          accountPage.value--
                          fetchAccounts()
                        }}
                        className="btn btn-ghost btn-sm btn-square"
                      >
                        <ChevronLeft size={16} strokeWidth={1.5} />
                      </button>
                      <button
                        type="button"
                        disabled={accountPage.value >= Math.ceil(accountTotal.value / accountPageSize)}
                        aria-label={t('uiAdmin3.nextPage')}
                        onClick={($event) => {
                          accountPage.value++
                          fetchAccounts()
                        }}
                        className="btn btn-ghost btn-sm btn-square"
                      >
                        <ChevronRight size={16} strokeWidth={1.5} />
                      </button>
                    </div>
                  </div>
                ) : null}
              </div>
            )}
          </section>
        ) : null}
        {showServerModal.value ? (
          <dialog className="modal modal-open">
            <div className="modal-box w-11/12 max-w-2xl">
              <h3 className="text-lg font-semibold text-y-text">
                {editingServer.value ? t('admin.cpEditServer') : t('admin.cpAddServer')}
              </h3>
              {editingServer.value ? (
                <p className="mt-1 text-sm text-y-muted">{editingServer.value.name}</p>
              ) : null}
              <div className="mt-5 grid grid-cols-1 gap-4 md:grid-cols-2">
                <label className="y-field">
                  <span className="y-field-label">
                    {t('admin.cpServerName')}{' '}
                    <span title={t('uiAdmin3.cp.required')} className="text-y-faint">
                      *
                    </span>
                  </span>
                  <input
                    type="text"
                    placeholder={t('admin.cpServerNamePlaceholder')}
                    value={serverForm.value.name ?? ''}
                    onChange={($event) => {
                      serverForm.value.name = $event.currentTarget.value
                    }}
                    className="input input-bordered w-full"
                  />
                </label>
                <label className="y-field">
                  <span className="y-field-label">
                    {t('admin.cpServerUrl')}{' '}
                    <span title={t('uiAdmin3.cp.required')} className="text-y-faint">
                      *
                    </span>
                  </span>
                  <input
                    type="text"
                    placeholder="http://1.2.3.4:8090"
                    autoComplete="off"
                    spellCheck="false"
                    value={serverForm.value.url ?? ''}
                    onChange={($event) => {
                      serverForm.value.url = $event.currentTarget.value
                    }}
                    className="input input-bordered w-full font-mono"
                  />
                </label>
                <label className="y-field">
                  <span className="y-field-label">
                    {t('admin.cpAdminUser')}{' '}
                    <span title={t('uiAdmin3.cp.required')} className="text-y-faint">
                      *
                    </span>
                  </span>
                  <input
                    type="text"
                    placeholder="admin"
                    autoComplete="off"
                    spellCheck="false"
                    value={serverForm.value.admin_user ?? ''}
                    onChange={($event) => {
                      serverForm.value.admin_user = $event.currentTarget.value
                    }}
                    className="input input-bordered w-full font-mono"
                  />
                </label>
                <label className="y-field">
                  <span className="y-field-label">
                    {t('admin.cpAdminPass')}{' '}
                    <span title={t('uiAdmin3.cp.required')} className="text-y-faint">
                      *
                    </span>
                  </span>
                  <input
                    type="password"
                    placeholder="••••••••"
                    autoComplete="new-password"
                    value={serverForm.value.admin_pass ?? ''}
                    onChange={($event) => {
                      serverForm.value.admin_pass = $event.currentTarget.value
                    }}
                    className="input input-bordered w-full font-mono"
                  />
                  {editingServer.value ? (
                    <span className="y-field-hint">{t('admin.cpPassHint')}</span>
                  ) : null}
                </label>
                <label className="y-field">
                  <span className="y-field-label">
                    {t('admin.cpPackage')}{' '}
                    <span title={t('uiAdmin3.cp.required')} className="text-y-faint">
                      *
                    </span>
                  </span>
                  <input
                    type="text"
                    placeholder="Default"
                    spellCheck="false"
                    value={serverForm.value.package_name ?? ''}
                    onChange={($event) => {
                      serverForm.value.package_name = $event.currentTarget.value
                    }}
                    className="input input-bordered w-full font-mono"
                  />
                </label>
                <label className="y-field">
                  <span className="y-field-label">{t('admin.cpMaxAccounts')}</span>
                  <input
                    type="number"
                    min="0"
                    placeholder={t('uiAdmin3.cp.unlimitedPlaceholder')}
                    value={serverForm.value.max_accounts ?? ''}
                    onChange={($event) => {
                      serverForm.value.max_accounts = toNumber($event.currentTarget.value)
                    }}
                    className="input input-bordered w-full font-mono"
                  />
                </label>
                <label className="y-field md:col-span-2">
                  <span className="y-field-label">{t('admin.description')}</span>
                  <input
                    type="text"
                    value={serverForm.value.description ?? ''}
                    onChange={($event) => {
                      serverForm.value.description = $event.currentTarget.value
                    }}
                    className="input input-bordered w-full"
                  />
                </label>
                <label
                  className={
                    'flex cursor-pointer items-center justify-between gap-4 rounded-md border border-y-line bg-y-surface-2 px-4 py-3'
                  }
                >
                  <span className="text-sm font-medium text-y-text">{t('admin.active')}</span>
                  <input
                    type="checkbox"
                    checked={Boolean(serverForm.value.is_active)}
                    onChange={($event) => {
                      serverForm.value.is_active = $event.currentTarget.checked
                    }}
                    className="toggle toggle-primary"
                  />
                </label>
                <label
                  className={
                    'flex cursor-pointer items-center justify-between gap-4 rounded-md border border-y-line bg-y-surface-2 px-4 py-3'
                  }
                >
                  <span className="text-sm font-medium text-y-text">{t('admin.cpDefault')}</span>
                  <input
                    type="checkbox"
                    checked={Boolean(serverForm.value.is_default)}
                    onChange={($event) => {
                      serverForm.value.is_default = $event.currentTarget.checked
                    }}
                    className="toggle toggle-primary"
                  />
                </label>
              </div>
              {serverModalError.value ? (
                <div role="alert" className="alert alert-error mt-4 text-sm">
                  <AlertTriangle size={16} strokeWidth={1.5} />
                  <span>{serverModalError.value}</span>
                </div>
              ) : null}
              <div className="modal-action">
                <button
                  type="button"
                  onClick={($event) => {
                    showServerModal.value = false
                  }}
                  className="btn btn-ghost"
                >
                  {t('common.cancel')}
                </button>
                <button
                  type="button"
                  disabled={serverSaving.value}
                  onClick={saveServer}
                  className="btn btn-primary"
                >
                  {serverSaving.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                  {t('common.save')}
                </button>
              </div>
            </div>
            <form
              method="dialog"
              onClick={($event) => {
                showServerModal.value = false
              }}
              className="modal-backdrop"
            />
          </dialog>
        ) : null}
        {showDeleteServerConfirm.value ? (
          <dialog className="modal modal-open">
            <div className="modal-box">
              <h3 className="text-lg font-semibold text-y-text">{t('admin.cpDeleteServerTitle')}</h3>
              <p className="mt-2 text-sm leading-6 text-y-muted">
                {t('admin.cpDeleteServerConfirm', {
                  name: deletingServer.value?.name,
                })}
              </p>
              <div className="modal-action">
                <button
                  type="button"
                  onClick={($event) => {
                    showDeleteServerConfirm.value = false
                  }}
                  className="btn btn-ghost"
                >
                  {t('common.cancel')}
                </button>
                <button
                  type="button"
                  disabled={serverSaving.value}
                  onClick={deleteServer}
                  className="btn btn-error"
                >
                  {serverSaving.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                  {t('admin.delete')}
                </button>
              </div>
            </div>
          </dialog>
        ) : null}
        {showTerminateConfirm.value ? (
          <dialog className="modal modal-open">
            <div className="modal-box">
              <h3 className="text-lg font-semibold text-y-text">{t('admin.cpTerminateTitle')}</h3>
              <p className="mt-2 text-sm leading-6 text-y-muted">
                {t('admin.cpTerminateConfirm', {
                  domain: terminatingAccount.value?.domain?.full_domain,
                })}
              </p>
              <div className="modal-action">
                <button
                  type="button"
                  onClick={($event) => {
                    showTerminateConfirm.value = false
                  }}
                  className="btn btn-ghost"
                >
                  {t('common.cancel')}
                </button>
                <button
                  type="button"
                  disabled={accountActionLoading.value}
                  onClick={terminateAccount}
                  className="btn btn-error"
                >
                  {accountActionLoading.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                  {t('admin.cpTerminate')}
                </button>
              </div>
            </div>
          </dialog>
        ) : null}
        {toast.value.show ? (
          <div className="toast toast-top toast-end z-50">
            <div
              role="status"
              className={clsx('alert text-sm', toast.value.type === 'success' ? 'alert-success' : 'alert-error')}
            >
              {toast.value.type === 'success' ? (
                <CheckCircle2 size={16} strokeWidth={1.5} className="text-y-mint-text" />
              ) : (
                <AlertTriangle size={16} strokeWidth={1.5} />
              )}
              <span>{toast.value.message}</span>
            </div>
          </div>
        ) : null}
      </div>
    </>
  )
})
