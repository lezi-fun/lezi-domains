'use client'

import { ChoiceSelect } from '@/components/choice-select'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, toNumber, useI18n, useToast } from '@/features/hooks'
import axios from '../utils/axios'
import { Plus, Pencil, Trash2, X, ExternalLink } from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import StatusDot from '../components/ui/StatusDot'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function AdminPages(props) {
  const { t, te, locale } = useI18n()
  const toast = useToast()
  const pages = useBox([])
  const loading = useBox(true)
  const filterCategory = useBox('')
  const showModal = useBox(false)
  const showDeleteModal = useBox(false)
  const isEditing = useBox(false)
  const pageToDelete = useBox(null)
  const formData = useBox({
    title: '',
    slug: '',
    content: '',
    category: 'company',
    is_published: true,
    display_order: 0,
  })
  const categoryFilters = derived(() => [
    {
      value: '',
      label: t('admin.pageManagement.filters.all'),
    },
    {
      value: 'company',
      label: t('admin.pageManagement.filters.company'),
    },
    {
      value: 'resources',
      label: t('admin.pageManagement.filters.resources'),
    },
  ])
  const filteredPages = derived(() => {
    if (!filterCategory.value) return pages.value
    return pages.value.filter((page) => page.category === filterCategory.value)
  })
  const fetchPages = async () => {
    try {
      const response = await axios.get('/api/admin/pages')
      pages.value = response.data.pages || []
    } catch (error) {
      toast.error(t('admin.pageManagement.fetchError'))
    } finally {
      loading.value = false
    }
  }
  const openCreateModal = () => {
    isEditing.value = false
    formData.value = {
      title: '',
      slug: '',
      content: '',
      category: 'company',
      is_published: true,
      display_order: 0,
    }
    showModal.value = true
  }
  const openEditModal = (page) => {
    isEditing.value = true
    formData.value = {
      id: page.id,
      title: page.title,
      slug: page.slug,
      content: page.content,
      category: page.category,
      is_published: page.is_published,
      display_order: page.display_order,
    }
    showModal.value = true
  }
  const closeModal = () => {
    showModal.value = false
  }
  const handleSubmit = async () => {
    try {
      if (isEditing.value) {
        await axios.put(`/api/admin/pages/${formData.value.id}`, formData.value)
        toast.success(t('admin.pageManagement.updateSuccess'))
      } else {
        await axios.post('/api/admin/pages', formData.value)
        toast.success(t('admin.pageManagement.createSuccess'))
      }
      closeModal()
      fetchPages()
    } catch (error) {
      toast.error(error.response?.data?.error || t('admin.pageManagement.operationFailed'))
    }
  }
  const confirmDelete = (page) => {
    pageToDelete.value = page
    showDeleteModal.value = true
  }
  const handleDelete = async () => {
    try {
      await axios.delete(`/api/admin/pages/${pageToDelete.value.id}`)
      toast.success(t('admin.pageManagement.deleteSuccess'))
      showDeleteModal.value = false
      pageToDelete.value = null
      fetchPages()
    } catch (error) {
      toast.error(t('admin.pageManagement.deleteFailed'))
    }
  }
  const formatDate = (date) => {
    return new Date(date).toLocaleString(locale.value)
  }
  useMount(() => {
    fetchPages()
  })
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('uiAdmin2.eyebrow')}
          title={t('uiAdmin2.pages.title')}
          description={t('uiAdmin2.pages.description')}
          actions={
            <>
              <button
                type="button"
                onClick={openCreateModal}
                className="btn btn-primary gap-1.5"
              >
                <Plus size={16} strokeWidth={1.5} /> {t('uiAdmin2.pages.create')}
              </button>
            </>
          }
        />
        <section className="y-panel">
          <div className="y-panel-header">
            <div className="max-w-full overflow-x-auto">
              <div
                role="tablist"
                aria-label={t('uiAdmin2.pages.filterLabel')}
                className="tabs tabs-boxed tabs-sm w-max"
              >
                {(categoryFilters.value ?? []).map((option) => (
                  <button
                    key={option.value || 'all'}
                    type="button"
                    role="tab"
                    aria-selected={filterCategory.value === option.value}
                    onClick={($event) => {
                      filterCategory.value = option.value
                    }}
                    className={clsx('tab', {
                      'tab-active': filterCategory.value === option.value,
                    })}
                  >
                    {option.label}
                  </button>
                ))}
              </div>
            </div>
            <span className="font-mono text-xs text-y-faint">
              {filteredPages.value.length} / {pages.value.length}
            </span>
          </div>
          {loading.value ? (
            <YLoader label={t('uiAdmin2.loading')} />
          ) : filteredPages.value.length === 0 ? (
            <EmptyState
              title={t('uiAdmin2.pages.emptyTitle')}
              description={
                filterCategory.value
                  ? t('uiAdmin2.pages.emptyFilteredDescription')
                  : t('uiAdmin2.pages.emptyDescription')
              }
            >
              <button
                type="button"
                onClick={openCreateModal}
                className="btn btn-outline btn-sm gap-1.5"
              >
                <Plus size={14} strokeWidth={1.5} /> {t('uiAdmin2.pages.create')}
              </button>
            </EmptyState>
          ) : (
            <div className="overflow-x-auto">
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>{t('admin.pageManagement.table.id')}</th>
                    <th>{t('admin.pageManagement.table.title')}</th>
                    <th>{t('admin.pageManagement.table.slug')}</th>
                    <th>{t('admin.pageManagement.table.category')}</th>
                    <th>{t('admin.pageManagement.table.status')}</th>
                    <th className="text-right">{t('admin.pageManagement.table.displayOrder')}</th>
                    <th>{t('admin.pageManagement.table.updatedAt')}</th>
                    <th className="text-right">{t('admin.pageManagement.table.actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(filteredPages.value ?? []).map((page) => (
                    <tr key={page.id}>
                      <td data-label={t('admin.pageManagement.table.id')} className="font-mono text-xs text-y-faint">{page.id}</td>
                      <td data-label={t('admin.pageManagement.table.title')} className="font-medium text-y-text">{page.title}</td>
                      <td data-label={t('admin.pageManagement.table.slug')} className="whitespace-nowrap font-mono text-sm text-y-muted">/pages/{page.slug}</td>
                      <td data-label={t('admin.pageManagement.table.category')} className="whitespace-nowrap">
                        <span className="y-chip">
                          {te(`admin.pageManagement.category.${page.category}`) ? t(`admin.pageManagement.category.${page.category}`) : t(`docs.groups.${page.category}`)}
                        </span>
                      </td>
                      <td data-label={t('admin.pageManagement.table.status')} className="whitespace-nowrap">
                        <StatusDot
                          tone={page.is_published ? 'ok' : 'muted'}
                          label={
                            page.is_published
                              ? t('admin.pageManagement.status.published')
                              : t('admin.pageManagement.status.draft')
                          }
                        />
                      </td>
                      <td data-label={t('admin.pageManagement.table.displayOrder')} className="text-right font-mono">{page.display_order}</td>
                      <td data-label={t('admin.pageManagement.table.updatedAt')} className="whitespace-nowrap text-y-muted">{formatDate(page.updated_at)}</td>
                      <td data-label={t('admin.pageManagement.table.actions')}>
                        <div className="flex justify-end gap-1">
                          {page.is_published ? (
                            <a
                              href={`/pages/${page.slug}`}
                              target="_blank"
                              rel="noopener"
                              title={`/pages/${page.slug}`}
                              aria-label={`/pages/${page.slug}`}
                              className="btn btn-ghost btn-sm btn-square"
                            >
                              <ExternalLink size={16} strokeWidth={1.5} />
                            </a>
                          ) : null}
                          <button
                            type="button"
                            title={t('uiAdmin2.edit')}
                            aria-label={t('uiAdmin2.edit')}
                            onClick={($event) => {
                              openEditModal(page)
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
                              confirmDelete(page)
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
        {showModal.value ? (
          <div className="modal modal-open">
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
                {isEditing.value ? t('uiAdmin2.pages.editTitle') : t('uiAdmin2.pages.createTitle')}
              </h3>
              <form
                onSubmit={($event) => {
                  $event.preventDefault()
                  handleSubmit($event)
                }}
                className="mt-6 space-y-4"
              >
                <label className="y-field">
                  <span className="y-field-label">{t('uiAdmin2.pages.fields.title')}</span>
                  <input
                    type="text"
                    required={true}
                    value={formData.value.title ?? ''}
                    onChange={($event) => {
                      formData.value.title = $event.currentTarget.value
                    }}
                    className="input input-bordered w-full"
                  />
                </label>
                <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  <label className="y-field">
                    <span className="y-field-label">{t('uiAdmin2.pages.fields.slug')}</span>
                    <input
                      type="text"
                      placeholder={t('admin.pageManagement.modal.fields.slugPlaceholder')}
                      autoComplete="off"
                      autoCapitalize="off"
                      spellCheck="false"
                      required={true}
                      value={formData.value.slug ?? ''}
                      onChange={($event) => {
                        formData.value.slug = $event.currentTarget.value
                      }}
                      className="input input-bordered w-full font-mono"
                    />
                    <span className="y-field-hint font-mono">
                      {t('uiAdmin2.pages.fields.slugHint', {
                        slug: formData.value.slug || 'slug',
                      })}
                    </span>
                  </label>
                  <label className="y-field">
                    <span className="y-field-label">{t('uiAdmin2.pages.fields.category')}</span>
                    <ChoiceSelect
                      required
                      value={formData.value.category ?? ''}
                      onValueChange={value => {
                        formData.value.category = value
                      }}
                      className="select select-bordered w-full"
                      options={[
                        { value: 'company', label: t('admin.pageManagement.category.company') },
                        { value: 'resources', label: t('admin.pageManagement.category.resources') },
                      ]}
                    />
                  </label>
                </div>
                <label className="y-field">
                  <span className="y-field-label">{t('uiAdmin2.pages.fields.content')}</span>
                  <textarea
                    placeholder={t('admin.pageManagement.modal.fields.contentPlaceholder')}
                    spellCheck="false"
                    required={true}
                    value={formData.value.content ?? ''}
                    onChange={($event) => {
                      formData.value.content = $event.currentTarget.value
                    }}
                    className="textarea textarea-bordered h-72 w-full font-mono text-sm leading-6"
                  />
                  <span className="y-field-hint">{t('uiAdmin2.pages.fields.contentHint')}</span>
                </label>
                <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  <label className="y-field">
                    <span className="y-field-label">{t('uiAdmin2.pages.fields.displayOrder')}</span>
                    <input
                      type="number"
                      min="0"
                      value={formData.value.display_order ?? ''}
                      onChange={($event) => {
                        formData.value.display_order = toNumber($event.currentTarget.value)
                      }}
                      className="input input-bordered w-full font-mono"
                    />
                    <span className="y-field-hint">{t('uiAdmin2.pages.fields.displayOrderHint')}</span>
                  </label>
                  <label
                    className={
                      'flex cursor-pointer items-start gap-3 self-start rounded-md border border-y-line px-4 py-3 sm:mt-7'
                    }
                  >
                    <input
                      type="checkbox"
                      checked={Boolean(formData.value.is_published)}
                      onChange={($event) => {
                        formData.value.is_published = $event.currentTarget.checked
                      }}
                      className="checkbox checkbox-sm mt-0.5"
                    />
                    <span className="flex flex-col gap-0.5">
                      <span className="y-field-label">{t('uiAdmin2.pages.fields.isPublished')}</span>
                      <span className="y-field-hint">{t('uiAdmin2.pages.fields.isPublishedHint')}</span>
                    </span>
                  </label>
                </div>
                <div className="modal-action">
                  <button
                    type="button"
                    onClick={closeModal}
                    className="btn btn-ghost"
                  >
                    {t('uiAdmin2.cancel')}
                  </button>
                  <button type="submit" className="btn btn-primary">
                    {isEditing.value ? t('uiAdmin2.saveChanges') : t('uiAdmin2.pages.create')}
                  </button>
                </div>
              </form>
            </div>
          </div>
        ) : null}
        {showDeleteModal.value ? (
          <div className="modal modal-open">
            <div className="modal-box">
              <h3 className="text-lg font-semibold text-y-text">{t('uiAdmin2.pages.deleteTitle')}</h3>
              <p className="mt-2 text-sm leading-6 text-y-muted">
                {t('admin.pageManagement.delete.confirmMessage', {
                  title: pageToDelete.value?.title,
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
                  {t('uiAdmin2.cancel')}
                </button>
                <button
                  type="button"
                  onClick={handleDelete}
                  className="btn btn-error"
                >
                  {t('uiAdmin2.delete')}
                </button>
              </div>
            </div>
          </div>
        ) : null}
      </div>
    </>
  )
})
