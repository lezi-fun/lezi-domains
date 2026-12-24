'use client'

import { ChoiceSelect } from '@/components/choice-select'
import { useRef } from 'react'
import Link from '@/components/route-link'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, useModel, derived, useMount, useI18n, useToast } from '@/features/hooks'
import axios from '../utils/axios'
import { formatDateTime } from '../utils/time'
import {
  RefreshCw,
  Search,
  X,
  Trash2,
  ChevronLeft,
  ChevronRight,
  ChevronDown,
  ArrowUpRight,
  Mail,
  MessageCircle,
  Globe,
  Info,
  Save,
  Reply,
} from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function AdminPartnerApplications(props) {
  const { t } = useI18n()
  const toast = useToast()
  const statusKeys = ['new', 'contacted', 'accepted', 'declined']
  const typeKeys = ['sponsorship', 'resources', 'business', 'community', 'other']
  const LONG_MESSAGE_CHARS = 360
  const LONG_MESSAGE_LINES = 6
  const loading = useBox(false)
  const applications = useBox([])
  const counts = useBox({
    new: 0,
    contacted: 0,
    accepted: 0,
    declined: 0,
  })
  const total = useBox(0)
  const page = useBox(1)
  const pageSize = 20
  const statusFilter = useBox('')
  const searchQuery = useBox('')
  const notes = useModel({})
  const savedNotes = {}
  const expanded = useModel({})
  const busy = useModel({})
  const showDelete = useBox(false)
  const deleteTarget = useBox(null)
  const deleting = useBox(false)
  const statusTabs = derived(() => {
    const allCount = statusKeys.reduce((sum, k) => sum + (counts.value[k] || 0), 0)
    return [
      {
        key: '',
        label: t('partnerAdmin.tabs.all'),
        count: allCount,
      },
      ...statusKeys.map((k) => ({
        key: k,
        label: t(`partnerAdmin.tabs.${k}`),
        count: counts.value[k] || 0,
      })),
    ]
  })
  const totalPages = derived(() => Math.max(1, Math.ceil(total.value / pageSize)))
  const syncNote = (app) => {
    notes[app.id] = app.admin_note || ''
    savedNotes[app.id] = notes[app.id]
  }
  const fetchApplications = async () => {
    loading.value = true
    try {
      const params = {
        page: page.value,
        page_size: pageSize,
      }
      if (statusFilter.value) params.status = statusFilter.value
      if (searchQuery.value.trim()) params.search = searchQuery.value.trim()
      const { data } = await axios.get('/api/admin/partner-applications', {
        params,
      })
      applications.value = data.applications || []
      total.value = data.total || 0
      counts.value = {
        new: 0,
        contacted: 0,
        accepted: 0,
        declined: 0,
        ...(data.counts || {}),
      }
      // Keep a note the admin is still typing; refresh untouched ones from the server.
      for (const app of applications.value) {
        if (notes[app.id] === undefined || notes[app.id] === savedNotes[app.id]) syncNote(app)
      }
    } catch (error) {
      toast.error(error.response?.data?.error || t('partnerAdmin.toasts.fetchFailed'))
    } finally {
      loading.value = false
    }
  }
  const searchTimeout = useRef(null)
  const debouncedSearch = () => {
    if (searchTimeout.current) clearTimeout(searchTimeout.current)
    searchTimeout.current = setTimeout(() => {
      page.value = 1
      fetchApplications()
    }, 400)
  }
  const clearSearch = () => {
    searchQuery.value = ''
    page.value = 1
    fetchApplications()
  }
  const filterByStatus = (key) => {
    statusFilter.value = key
    page.value = 1
    fetchApplications()
  }
  const goToPage = (p) => {
    if (p < 1 || p > totalPages.value) return
    page.value = p
    fetchApplications()
  }
  const replaceApp = (updated) => {
    const idx = applications.value.findIndex((a) => a.id === updated.id)
    if (idx !== -1) applications.value[idx] = updated
  }
  const update = async (app, body, kind) => {
    busy[app.id] = kind
    try {
      const { data } = await axios.put(`/api/admin/partner-applications/${app.id}`, body)
      const updated = data.application
      replaceApp(updated)
      return updated
    } catch (error) {
      toast.error(error.response?.data?.error || t('partnerAdmin.toasts.saveFailed'))
      return null
    } finally {
      delete busy[app.id]
    }
  }
  const changeStatus = async (app, status) => {
    if (status === app.status) return
    const previous = app.status
    const updated = await update(
      app,
      {
        status,
      },
      'status',
    )
    if (!updated) {
      // Put the select back to the saved value.
      replaceApp({
        ...app,
        status: previous,
      })
      return
    }
    toast.success(
      t('partnerAdmin.toasts.statusUpdated', {
        status: statusLabel(updated.status),
      }),
    )
    // Counts change and the row may no longer match the active tab.
    fetchApplications()
  }
  const noteDirty = (app) => (notes[app.id] ?? '') !== (app.admin_note || '')
  const saveNote = async (app) => {
    const updated = await update(
      app,
      {
        admin_note: notes[app.id] ?? '',
      },
      'note',
    )
    if (!updated) return
    syncNote(updated)
    toast.success(t('partnerAdmin.noteSaved'))
  }
  const confirmDelete = (app) => {
    deleteTarget.value = app
    showDelete.value = true
  }
  const handleDelete = async () => {
    if (!deleteTarget.value) return
    deleting.value = true
    try {
      await axios.delete(`/api/admin/partner-applications/${deleteTarget.value.id}`)
      toast.success(t('partnerAdmin.toasts.deleteSuccess'))
      showDelete.value = false
      delete notes[deleteTarget.value.id]
      delete savedNotes[deleteTarget.value.id]
      deleteTarget.value = null
      if (applications.value.length === 1 && page.value > 1) page.value -= 1
      fetchApplications()
    } catch (error) {
      toast.error(error.response?.data?.error || t('partnerAdmin.toasts.deleteFailed'))
    } finally {
      deleting.value = false
    }
  }
  const isHttpUrl = (value) => {
    try {
      const u = new URL(value)
      return u.protocol === 'http:' || u.protocol === 'https:'
    } catch {
      return false
    }
  }
  const displayUrl = (value) => value.replace(/^https?:\/\//i, '').replace(/\/$/, '')
  const isLong = (text) =>
    !!text && (text.length > LONG_MESSAGE_CHARS || text.split('\n').length > LONG_MESSAGE_LINES)
  const replyMailto = (app) => `mailto:${app.email}?subject=${encodeURIComponent(t('partnerAdmin.replySubject'))}`
  const statusLabel = (s) => (statusKeys.includes(s) ? t(`partnerAdmin.status.${s}`) : s)
  const typeLabel = (type) => (typeKeys.includes(type) ? t(`partnerAdmin.types.${type}`) : type)
  const statusChipClass = (s) =>
    ({
      new: 'y-chip-info',
      contacted: 'y-chip-warn',
      accepted: 'y-chip-mint',
      declined: 'y-chip',
    })[s] || 'y-chip'
  const typeChipClass = () => 'y-tag'
  useMount(fetchApplications)
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('shell.adminArea')}
          title={t('partnerAdmin.title')}
          description={t('partnerAdmin.description')}
          actions={
            <>
              <Link href="/sponsor#become-partner" className="btn btn-ghost gap-2">
                <ArrowUpRight size={16} strokeWidth={1.5} /> {t('partnerAdmin.viewPage')}
              </Link>
              <button
                type="button"
                disabled={loading.value}
                onClick={fetchApplications}
                className="btn btn-outline gap-2"
              >
                {loading.value ? (
                  <span className="loading loading-spinner loading-sm" />
                ) : (
                  <RefreshCw size={16} strokeWidth={1.5} />
                )}{' '}
                {t('partnerAdmin.refresh')}
              </button>
            </>
          }
        />
        <div
          role="group"
          aria-label={t('partnerAdmin.fields.status')}
          className="y-seg w-fit max-w-full overflow-x-auto"
        >
          {(statusTabs.value ?? []).map((tab) => (
            <button
              key={tab.key}
              type="button"
              aria-pressed={statusFilter.value === tab.key}
              onClick={($event) => {
                filterByStatus(tab.key)
              }}
              className="whitespace-nowrap"
            >
              {tab.label} <span className="ml-1.5 font-mono text-xs opacity-80">{tab.count}</span>
            </button>
          ))}
        </div>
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
                placeholder={t('partnerAdmin.searchPlaceholder')}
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
            <span className="font-mono text-xs text-y-faint">
              {t('partnerAdmin.totalCount', {
                count: total.value,
              })}
            </span>
          </div>
          {loading.value && applications.value.length === 0 ? (
            <YLoader label={t('common.loading')} />
          ) : applications.value.length === 0 ? (
            <EmptyState
              title={
                searchQuery.value || statusFilter.value
                  ? t('partnerAdmin.noResults')
                  : t('partnerAdmin.noApplications')
              }
              description={
                searchQuery.value || statusFilter.value ? '' : t('partnerAdmin.noApplicationsDesc')
              }
            />
          ) : (
            <ul
              className={clsx('m-0 list-none divide-y divide-y-line p-0', {
                'opacity-60': loading.value,
              })}
            >
              {(applications.value ?? []).map((app) => (
                <li key={app.id} className="flex flex-col gap-4 px-5 py-5">
                  <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
                    <div className="flex min-w-0 flex-col gap-1">
                      <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1.5">
                        <h3 className="m-0 break-words text-base font-semibold text-y-text">{app.name}</h3>
                        {app.organization ? (
                          <span className="break-words text-sm text-y-muted">· {app.organization}</span>
                        ) : null}
                      </div>
                      <div className="flex flex-wrap items-center gap-2">
                        <span className={clsx(typeChipClass(app.partnership_type))}>
                          {typeLabel(app.partnership_type)}
                        </span>
                        <span className={clsx(statusChipClass(app.status))}>{statusLabel(app.status)}</span>
                        <span className="font-mono text-xs text-y-faint">#{app.id}</span>
                      </div>
                    </div>
                    <time
                      dateTime={app.created_at}
                      title={t('partnerAdmin.fields.submitted')}
                      className="whitespace-nowrap font-mono text-xs text-y-faint"
                    >
                      {formatDateTime(app.created_at)}
                    </time>
                  </div>
                  <dl className="m-0 grid grid-cols-1 gap-x-6 gap-y-2 text-sm sm:grid-cols-2 xl:grid-cols-4">
                    <div className="flex min-w-0 items-start gap-2">
                      <dt className="shrink-0 text-y-faint">
                        <Mail size={15} strokeWidth={1.5} className="mt-0.5" />
                        <span className="sr-only">{t('partnerAdmin.fields.email')}</span>
                      </dt>
                      <dd className="m-0 min-w-0 break-all">
                        <a href={`mailto:${app.email}`} className="text-y-mint-text hover:text-y-mint-hover">
                          {app.email}
                        </a>
                      </dd>
                    </div>
                    {app.contact ? (
                      <div className="flex min-w-0 items-start gap-2">
                        <dt className="shrink-0 text-y-faint">
                          <MessageCircle size={15} strokeWidth={1.5} className="mt-0.5" />
                          <span className="sr-only">{t('partnerAdmin.fields.contact')}</span>
                        </dt>
                        <dd className="m-0 min-w-0 break-all text-y-text">{app.contact}</dd>
                      </div>
                    ) : null}
                    {app.website ? (
                      <div className="flex min-w-0 items-start gap-2">
                        <dt className="shrink-0 text-y-faint">
                          <Globe size={15} strokeWidth={1.5} className="mt-0.5" />
                          <span className="sr-only">{t('partnerAdmin.fields.website')}</span>
                        </dt>
                        <dd className="m-0 min-w-0 break-all">
                          {isHttpUrl(app.website) ? (
                            <a
                              href={app.website}
                              target="_blank"
                              rel="noopener noreferrer"
                              className="inline-flex items-center gap-1 text-y-mint-text hover:text-y-mint-hover"
                            >
                              <span className="break-all">{displayUrl(app.website)}</span>
                              <ArrowUpRight size={13} strokeWidth={1.75} className="shrink-0" />
                            </a>
                          ) : (
                            <span className="text-y-muted">{app.website}</span>
                          )}
                        </dd>
                      </div>
                    ) : null}
                    {app.ip || app.locale ? (
                      <div className="flex min-w-0 items-start gap-2">
                        <dt className="shrink-0 text-y-faint">
                          <Info size={15} strokeWidth={1.5} className="mt-0.5" />
                          <span className="sr-only">{t('partnerAdmin.fields.ip')}</span>
                        </dt>
                        <dd className="m-0 min-w-0 break-all font-mono text-xs leading-5 text-y-muted">
                          {[app.ip, app.locale].filter(Boolean).join(' · ')}
                        </dd>
                      </div>
                    ) : null}
                  </dl>
                  <div>
                    <p className="y-label m-0">{t('partnerAdmin.fields.message')}</p>
                    <div
                      id={`partner-msg-${app.id}`}
                      className={clsx(
                        'y-inset mt-1.5 whitespace-pre-wrap break-words px-3.5 py-2.5 text-sm leading-6 text-y-text',
                        {
                          'partner-msg-collapsed': isLong(app.message) && !expanded[app.id],
                        },
                      )}
                    >
                      {app.message}
                    </div>
                    {isLong(app.message) ? (
                      <button
                        type="button"
                        aria-expanded={expanded[app.id] ? 'true' : 'false'}
                        aria-controls={`partner-msg-${app.id}`}
                        onClick={($event) => {
                          expanded[app.id] = !expanded[app.id]
                        }}
                        className="btn btn-ghost btn-xs mt-1.5 gap-1 text-y-muted"
                      >
                        <ChevronDown
                          size={14}
                          strokeWidth={1.5}
                          className={clsx('transition-transform', {
                            'rotate-180': expanded[app.id],
                          })}
                        />{' '}
                        {expanded[app.id]
                          ? t('partnerAdmin.showLess')
                          : t('partnerAdmin.showMore')}
                      </button>
                    ) : null}
                  </div>
                  <div className="y-field">
                    <label htmlFor={`partner-note-${app.id}`} className="y-field-label">
                      {t('partnerAdmin.fields.adminNote')}
                    </label>
                    <textarea
                      id={`partner-note-${app.id}`}
                      rows="2"
                      maxLength="5000"
                      placeholder={t('partnerAdmin.adminNotePlaceholder')}
                      value={notes[app.id] ?? ''}
                      onChange={($event) => {
                        notes[app.id] = $event.currentTarget.value
                      }}
                      className="textarea textarea-bordered w-full text-sm"
                    />
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <label className="flex items-center gap-2">
                      <span className="sr-only">{t('partnerAdmin.fields.status')}</span>
                      <ChoiceSelect
                        value={app.status}
                        disabled={busy[app.id]}
                        aria-label={t('partnerAdmin.fields.status')}
                        onValueChange={value => {
                          changeStatus(app, value)
                        }}
                        className="select select-bordered select-sm"
                        options={statusKeys.map(key => ({ value: key, label: statusLabel(key) }))}
                      />
                    </label>
                    <button
                      type="button"
                      disabled={busy[app.id] || !noteDirty(app)}
                      onClick={($event) => {
                        saveNote(app)
                      }}
                      className="btn btn-outline btn-sm"
                    >
                      {busy[app.id] === 'note' ? (
                        <span className="loading loading-spinner loading-xs" />
                      ) : (
                        <Save size={14} strokeWidth={1.5} />
                      )}{' '}
                      {t('partnerAdmin.saveNote')}
                    </button>
                    <a href={replyMailto(app)} className="btn btn-ghost btn-sm gap-1.5">
                      <Reply size={14} strokeWidth={1.5} /> {t('partnerAdmin.reply')}
                    </a>
                    <button
                      type="button"
                      disabled={!!busy[app.id]}
                      onClick={($event) => {
                        confirmDelete(app)
                      }}
                      className="btn btn-ghost btn-sm ml-auto gap-1.5 text-y-danger-text"
                    >
                      <Trash2 size={14} strokeWidth={1.5} /> {t('partnerAdmin.delete')}
                    </button>
                  </div>
                </li>
              ))}
            </ul>
          )}
          {!loading.value && totalPages.value > 1 ? (
            <div
              className={
                'flex flex-col items-center justify-between gap-3 border-t border-y-line px-5 py-3 sm:flex-row'
              }
            >
              <p className="font-mono text-xs text-y-faint">
                {t('uiAdmin1.pageOf', {
                  page: page.value,
                  total: totalPages.value,
                })}
              </p>
              <div className="join">
                <button
                  type="button"
                  disabled={page.value === 1}
                  aria-label={t('common.previous')}
                  onClick={($event) => {
                    goToPage(page.value - 1)
                  }}
                  className="join-item btn btn-ghost btn-sm btn-square"
                >
                  <ChevronLeft size={16} strokeWidth={1.5} />
                </button>
                <span className="join-item flex h-[2.125rem] items-center px-3 font-mono text-xs text-y-muted">
                  {page.value}
                </span>
                <button
                  type="button"
                  disabled={page.value >= totalPages.value}
                  aria-label={t('common.next')}
                  onClick={($event) => {
                    goToPage(page.value + 1)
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
            'modal-open': showDelete.value,
          })}
        >
          <div className="modal-box">
            <h3 className="text-lg font-semibold text-y-text">{t('partnerAdmin.confirmDeleteTitle')}</h3>
            <p className="mt-3 break-words text-sm leading-6 text-y-muted">
              {t('partnerAdmin.confirmDeleteMessage', {
                name: deleteTarget.value ? deleteTarget.value.organization || deleteTarget.value.name : '',
              })}
            </p>
            <div className="modal-action">
              <button
                type="button"
                onClick={($event) => {
                  showDelete.value = false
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
              showDelete.value = false
            }}
            className="modal-backdrop"
          >
            <button>{t('common.close')}</button>
          </form>
        </dialog>
      </div>
    </>
  )
})
