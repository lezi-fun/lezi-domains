'use client'

import { confirmDialog } from '@/features/confirm'

import { ChoiceSelect } from '@/components/choice-select'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, useMount, toNumber, useI18n, useToast } from '@/features/hooks'
import axios from '../utils/axios'
import { Plus, Pencil, Trash2, X } from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import StatusDot from '../components/ui/StatusDot'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function AdminAnnouncements(props) {
  const { t, locale } = useI18n()
  const toast = useToast()
  const announcements = useBox([])
  const loading = useBox(true)
  const showCreateModal = useBox(false)
  const showEditModal = useBox(false)
  const submitting = useBox(false)
  const editingAnnouncement = useBox(null)
  const form = useBox({
    title: '',
    content: '',
    type: 'general',
    priority: 0,
    is_published: false,
  })
  useMount(async () => {
    await fetchAnnouncements()
  })
  const fetchAnnouncements = async () => {
    loading.value = true
    try {
      const response = await axios.get('/api/admin/announcements')
      announcements.value = response.data.announcements
    } catch (error) {
      console.error('Failed to fetch announcements:', error)
    } finally {
      loading.value = false
    }
  }
  const handleSubmit = async () => {
    submitting.value = true
    try {
      if (showEditModal.value) {
        await axios.put(`/api/admin/announcements/${editingAnnouncement.value.id}`, form.value)
        toast.success(t('uiAdmin2.announcements.updateSuccess'))
      } else {
        await axios.post('/api/admin/announcements', form.value)
        toast.success(t('uiAdmin2.announcements.createSuccess'))
      }
      closeModal()
      await fetchAnnouncements()
    } catch (error) {
      toast.error(error.response?.data?.error || t('uiAdmin2.announcements.operationFailed'))
    } finally {
      submitting.value = false
    }
  }
  const editAnnouncement = (announcement) => {
    editingAnnouncement.value = announcement
    form.value = {
      title: announcement.title,
      content: announcement.content,
      type: announcement.type,
      priority: announcement.priority,
      is_published: announcement.is_published,
    }
    showEditModal.value = true
  }
  const confirmDelete = async (announcement) => {
    if (
      await confirmDialog(
        t('uiAdmin2.announcements.confirmDelete', {
          title: announcement.title,
        }),
      )
    ) {
      try {
        await axios.delete(`/api/admin/announcements/${announcement.id}`)
        toast.success(t('uiAdmin2.announcements.deleteSuccess'))
        await fetchAnnouncements()
      } catch (error) {
        toast.error(error.response?.data?.error || t('uiAdmin2.announcements.deleteFailed'))
      }
    }
  }
  const closeModal = () => {
    showCreateModal.value = false
    showEditModal.value = false
    editingAnnouncement.value = null
    form.value = {
      title: '',
      content: '',
      type: 'general',
      priority: 0,
      is_published: false,
    }
  }
  const getTypeBadgeClass = (type) => {
    const classes = {
      general: 'y-chip',
      maintenance: 'y-chip-warn',
      update: 'y-chip-info',
      important: 'y-chip-danger',
    }
    return classes[type] || 'y-chip'
  }
  const formatType = (type) => {
    const types = {
      general: 'announcement.general',
      maintenance: 'announcement.maintenance',
      update: 'announcement.update',
      important: 'announcement.important',
    }
    return types[type] ? t(types[type]) : type
  }
  const formatDate = (dateString) => {
    return new Date(dateString).toLocaleDateString(locale.value, {
      year: 'numeric',
      month: 'short',
      day: 'numeric',
    })
  }
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('uiAdmin2.eyebrow')}
          title={t('uiAdmin2.announcements.title')}
          description={t('uiAdmin2.announcements.description')}
          actions={
            <>
              <button
                type="button"
                onClick={($event) => {
                  showCreateModal.value = true
                }}
                className="btn btn-primary gap-1.5"
              >
                <Plus size={16} strokeWidth={1.5} /> {t('uiAdmin2.announcements.create')}
              </button>
            </>
          }
        />
        <section className="y-panel">
          {loading.value ? (
            <YLoader label={t('uiAdmin2.loading')} />
          ) : announcements.value.length === 0 ? (
            <EmptyState
              title={t('uiAdmin2.announcements.emptyTitle')}
              description={t('uiAdmin2.announcements.emptyDescription')}
            >
              <button
                type="button"
                onClick={($event) => {
                  showCreateModal.value = true
                }}
                className="btn btn-outline btn-sm gap-1.5"
              >
                <Plus size={14} strokeWidth={1.5} /> {t('uiAdmin2.announcements.create')}
              </button>
            </EmptyState>
          ) : (
            <div className="overflow-x-auto">
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>{t('uiAdmin2.announcements.table.title')}</th>
                    <th>{t('uiAdmin2.announcements.table.type')}</th>
                    <th className="text-right">{t('uiAdmin2.announcements.table.priority')}</th>
                    <th className="text-right">{t('uiAdmin2.announcements.table.views')}</th>
                    <th>{t('uiAdmin2.announcements.table.status')}</th>
                    <th>{t('uiAdmin2.announcements.table.date')}</th>
                    <th className="text-right">{t('uiAdmin2.announcements.table.actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(announcements.value ?? []).map((announcement) => (
                    <tr key={announcement.id}>
                      <td data-label={t('uiAdmin2.announcements.table.title')} className="max-w-md">
                        <p className="truncate font-medium text-y-text">{announcement.title}</p>
                      </td>
                      <td data-label={t('uiAdmin2.announcements.table.type')} className="whitespace-nowrap">
                        <span className={clsx(getTypeBadgeClass(announcement.type))}>
                          {formatType(announcement.type)}
                        </span>
                      </td>
                      <td data-label={t('uiAdmin2.announcements.table.priority')} className="text-right font-mono">{announcement.priority}</td>
                      <td data-label={t('uiAdmin2.announcements.table.views')} className="text-right font-mono text-y-muted">{announcement.views}</td>
                      <td data-label={t('uiAdmin2.announcements.table.status')} className="whitespace-nowrap">
                        <StatusDot
                          tone={announcement.is_published ? 'ok' : 'muted'}
                          label={
                            announcement.is_published
                              ? t('uiAdmin2.announcements.published')
                              : t('uiAdmin2.announcements.draft')
                          }
                        />
                      </td>
                      <td data-label={t('uiAdmin2.announcements.table.date')} className="whitespace-nowrap text-y-muted">{formatDate(announcement.created_at)}</td>
                      <td data-label={t('uiAdmin2.announcements.table.actions')}>
                        <div className="flex justify-end gap-1">
                          <button
                            type="button"
                            title={t('uiAdmin2.edit')}
                            aria-label={t('uiAdmin2.edit')}
                            onClick={($event) => {
                              editAnnouncement(announcement)
                            }}
                            className="btn btn-ghost btn-sm btn-square"
                          >
                            <Pencil size={16} strokeWidth={1.5} />
                          </button>
                          <button
                            type="button"
                            title={t('uiAdmin2.delete')}
                            aria-label={t('uiAdmin2.delete')}
                            onClick={($event) => {
                              confirmDelete(announcement)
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
        </section>
        <dialog
          className={clsx('modal', {
            'modal-open': showCreateModal.value || showEditModal.value,
          })}
        >
          <div className="modal-box relative w-11/12 max-w-3xl">
            <button
              type="button"
              aria-label={t('uiAdmin2.close')}
              onClick={closeModal}
              className="btn btn-ghost btn-sm btn-square absolute right-3 top-3"
            >
              <X size={16} strokeWidth={1.5} />
            </button>
            <h3 className="text-lg font-semibold text-y-text">
              {showEditModal.value
                ? t('uiAdmin2.announcements.editTitle')
                : t('uiAdmin2.announcements.createTitle')}
            </h3>
            {!showEditModal.value ? (
              <p className="mt-1 text-sm text-y-muted">{t('uiAdmin2.announcements.modalDescription')}</p>
            ) : null}
            <form
              onSubmit={($event) => {
                $event.preventDefault()
                handleSubmit($event)
              }}
              className="mt-6 space-y-4"
            >
              <label className="y-field">
                <span className="y-field-label">{t('uiAdmin2.announcements.fields.title')}</span>
                <input
                  type="text"
                  placeholder={t('uiAdmin2.announcements.fields.titlePlaceholder')}
                  required={true}
                  value={form.value.title ?? ''}
                  onChange={($event) => {
                    form.value.title = $event.currentTarget.value
                  }}
                  className="input input-bordered w-full"
                />
              </label>
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <label className="y-field">
                  <span className="y-field-label">{t('uiAdmin2.announcements.fields.type')}</span>
                  <ChoiceSelect
                    required
                    value={form.value.type ?? ''}
                    onValueChange={value => {
                      form.value.type = value
                    }}
                    className="select select-bordered w-full"
                    options={[
                      { value: 'general', label: t('announcement.general') },
                      { value: 'maintenance', label: t('announcement.maintenance') },
                      { value: 'update', label: t('announcement.update') },
                      { value: 'important', label: t('announcement.important') },
                    ]}
                  />
                </label>
                <label className="y-field">
                  <span className="y-field-label">{t('uiAdmin2.announcements.fields.priority')}</span>
                  <input
                    type="number"
                    min="0"
                    max="100"
                    value={form.value.priority ?? ''}
                    onChange={($event) => {
                      form.value.priority = toNumber($event.currentTarget.value)
                    }}
                    className="input input-bordered w-full font-mono"
                  />
                  <span className="y-field-hint">{t('uiAdmin2.announcements.fields.priorityHint')}</span>
                </label>
              </div>
              <label className="y-field">
                <span className="y-field-label">{t('uiAdmin2.announcements.fields.content')}</span>
                <textarea
                  rows="10"
                  placeholder={t('uiAdmin2.announcements.fields.contentPlaceholder')}
                  required={true}
                  value={form.value.content ?? ''}
                  onChange={($event) => {
                    form.value.content = $event.currentTarget.value
                  }}
                  className="textarea textarea-bordered w-full font-mono text-sm leading-6"
                />
                <span className="y-field-hint">{t('uiAdmin2.announcements.fields.contentHint')}</span>
              </label>
              {showEditModal.value ? (
                <label
                  className="flex cursor-pointer items-start gap-3 rounded-md border border-y-line px-4 py-3"
                >
                  <input
                    type="checkbox"
                    checked={Boolean(form.value.is_published)}
                    onChange={($event) => {
                      form.value.is_published = $event.currentTarget.checked
                    }}
                    className="checkbox checkbox-sm mt-0.5"
                  />
                  <span className="flex flex-col gap-0.5">
                    <span className="y-field-label">{t('uiAdmin2.announcements.fields.published')}</span>
                    <span className="y-field-hint">
                      {t('uiAdmin2.announcements.fields.publishedHint')}
                    </span>
                  </span>
                </label>
              ) : null}
              <div className="modal-action">
                <button
                  type="button"
                  onClick={closeModal}
                  className="btn btn-ghost"
                >
                  {t('uiAdmin2.cancel')}
                </button>
                <button type="submit" disabled={submitting.value} className="btn btn-primary">
                  {submitting.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                  {showEditModal.value ? t('uiAdmin2.saveChanges') : t('uiAdmin2.create')}
                </button>
              </div>
            </form>
          </div>
          <form
            method="dialog"
            onClick={closeModal}
            className="modal-backdrop"
          >
            <button>{t('uiAdmin2.close')}</button>
          </form>
        </dialog>
      </div>
    </>
  )
})
