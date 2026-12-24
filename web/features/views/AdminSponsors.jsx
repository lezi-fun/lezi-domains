'use client'

import { ChoiceSelect } from '@/components/choice-select'
import Link from '@/components/route-link'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, toNumber, useI18n, useTheme, useToast } from '@/features/hooks'
import { Plus, Pencil, Trash2, X, Save, CircleAlert, ArrowUpRight } from 'lucide-react'
import axios from '../utils/axios'
import PageHeader from '../components/ui/PageHeader'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
import SponsorLogo from '../components/sponsor/SponsorLogo'
export default observer(function AdminSponsors(props) {
  const { t } = useI18n()
  const toast = useToast()
  const { isDark } = useTheme()
  const TIERS = ['partner', 'sponsor', 'backer']
  // Mirrors the server-side checks so admins see problems before saving.
  const TRC20_RE = /^T[1-9A-HJ-NP-Za-km-z]{33}$/
  const emptyForm = () => ({
    name: '',
    website_url: '',
    logo_url: '',
    logo_dark_url: '',
    description_zh: '',
    description_en: '',
    tier: 'sponsor',
    display_order: 0,
    is_active: true,
  })
  const sponsors = useBox([])
  const loading = useBox(true)
  const settings = useBox({
    usdt_trc20_address: '',
    github_sponsors_url: '',
  })
  const settingsLoading = useBox(true)
  const settingsSaving = useBox(false)
  const settingsError = useBox('')
  const settingsErrorField = useBox('')
  const showModal = useBox(false)
  const editingId = useBox(null)
  const form = useBox(emptyForm())
  const submitting = useBox(false)
  const formError = useBox('')
  const fieldError = useBox('')
  const togglingId = useBox(null)
  const deleteTarget = useBox(null)
  const deleting = useBox(false)
  const isHttpUrl = (value) => {
    if (!value) return true
    try {
      const u = new URL(value)
      return u.protocol === 'http:' || u.protocol === 'https:'
    } catch {
      return false
    }
  }
  const isGithubUrl = (value) => {
    try {
      const u = new URL(value)
      return u.protocol === 'https:' && u.hostname === 'github.com'
    } catch {
      return false
    }
  }
  const usdtInvalid = derived(
    () => !!settings.value.usdt_trc20_address && !TRC20_RE.test(settings.value.usdt_trc20_address),
  )
  const githubInvalid = derived(
    () => !!settings.value.github_sponsors_url && !isGithubUrl(settings.value.github_sponsors_url),
  )
  const previews = derived(() => [
    {
      theme: 'feok-light',
      label: t('sponsorAdmin.modal.previewLight'),
      src: form.value.logo_url,
    },
    {
      theme: 'feok',
      label: t('sponsorAdmin.modal.previewDark'),
      src: form.value.logo_dark_url || form.value.logo_url,
    },
  ])
  const logoFor = (s) => (isDark.value && s.logo_dark_url ? s.logo_dark_url : s.logo_url) || ''
  const hostOf = (url) => {
    try {
      return new URL(url).host
    } catch {
      return url
    }
  }
  const tierChip = (tier) =>
    ({
      partner: 'y-chip-mint',
      sponsor: 'y-chip-info',
    })[tier] || 'y-chip'
  const toPayload = (s) => ({
    name: (s.name || '').trim(),
    website_url: (s.website_url || '').trim(),
    logo_url: (s.logo_url || '').trim(),
    logo_dark_url: (s.logo_dark_url || '').trim(),
    description_zh: (s.description_zh || '').trim(),
    description_en: (s.description_en || '').trim(),
    tier: s.tier,
    display_order: Number.isFinite(Number(s.display_order)) ? Math.trunc(Number(s.display_order)) : 0,
    is_active: !!s.is_active,
  })
  const fetchSponsors = async () => {
    loading.value = true
    try {
      const { data } = await axios.get('/api/admin/sponsors')
      sponsors.value = Array.isArray(data?.sponsors) ? data.sponsors : []
    } catch (err) {
      toast.error(err.response?.data?.error || t('sponsorAdmin.list.loadFailed'))
    } finally {
      loading.value = false
    }
  }
  const fetchSettings = async () => {
    settingsLoading.value = true
    try {
      const { data } = await axios.get('/api/admin/sponsor-settings')
      settings.value = {
        usdt_trc20_address: data?.usdt_trc20_address || '',
        github_sponsors_url: data?.github_sponsors_url || '',
      }
    } catch (err) {
      toast.error(err.response?.data?.error || t('sponsorAdmin.payment.loadFailed'))
    } finally {
      settingsLoading.value = false
    }
  }
  const clearSettingsError = (field) => {
    if (settingsErrorField.value === field) {
      settingsErrorField.value = ''
      settingsError.value = ''
    }
  }
  const saveSettings = async () => {
    if (usdtInvalid.value || githubInvalid.value) return
    settingsSaving.value = true
    settingsError.value = ''
    settingsErrorField.value = ''
    try {
      const { data } = await axios.put('/api/admin/sponsor-settings', {
        usdt_trc20_address: settings.value.usdt_trc20_address,
        github_sponsors_url: settings.value.github_sponsors_url,
      })
      settings.value = {
        usdt_trc20_address: data?.usdt_trc20_address ?? settings.value.usdt_trc20_address,
        github_sponsors_url: data?.github_sponsors_url ?? settings.value.github_sponsors_url,
      }
      toast.success(t('sponsorAdmin.payment.saved'))
    } catch (err) {
      const msg = err.response?.data?.error || t('sponsorAdmin.payment.saveFailed')
      settingsError.value = msg
      settingsErrorField.value = err.response?.data?.field || ''
      toast.error(msg)
    } finally {
      settingsSaving.value = false
    }
  }
  const openCreate = () => {
    editingId.value = null
    const maxOrder = sponsors.value.reduce((m, s) => Math.max(m, Number(s.display_order) || 0), 0)
    form.value = {
      ...emptyForm(),
      display_order: sponsors.value.length ? maxOrder + 10 : 0,
    }
    formError.value = ''
    fieldError.value = ''
    showModal.value = true
  }
  const openEdit = (s) => {
    editingId.value = s.id
    form.value = {
      ...emptyForm(),
      ...toPayload(s),
    }
    formError.value = ''
    fieldError.value = ''
    showModal.value = true
  }
  const closeModal = () => {
    showModal.value = false
    editingId.value = null
    formError.value = ''
    fieldError.value = ''
  }
  const clearFieldError = (field) => {
    if (fieldError.value === field) {
      fieldError.value = ''
      formError.value = ''
    }
  }
  const validateForm = () => {
    if (!form.value.name.trim())
      return {
        field: 'name',
        message: t('sponsorAdmin.modal.nameRequired'),
      }
    for (const field of ['website_url', 'logo_url', 'logo_dark_url']) {
      if (!isHttpUrl(form.value[field]))
        return {
          field,
          message: t('sponsorAdmin.modal.urlInvalid'),
        }
    }
    return null
  }
  const submit = async () => {
    const problem = validateForm()
    if (problem) {
      fieldError.value = problem.field
      formError.value = problem.message
      return
    }
    submitting.value = true
    formError.value = ''
    fieldError.value = ''
    try {
      const payload = toPayload(form.value)
      if (editingId.value) {
        await axios.put(`/api/admin/sponsors/${editingId.value}`, payload)
        toast.success(t('sponsorAdmin.toasts.updated'))
      } else {
        await axios.post('/api/admin/sponsors', payload)
        toast.success(t('sponsorAdmin.toasts.created'))
      }
      closeModal()
      await fetchSponsors()
    } catch (err) {
      formError.value = err.response?.data?.error || t('sponsorAdmin.toasts.saveFailed')
      fieldError.value = err.response?.data?.field || ''
    } finally {
      submitting.value = false
    }
  }
  const toggleActive = async (s, event) => {
    const next = event.target.checked
    togglingId.value = s.id
    try {
      const { data } = await axios.put(
        `/api/admin/sponsors/${s.id}`,
        toPayload({
          ...s,
          is_active: next,
        }),
      )
      Object.assign(
        s,
        data?.sponsor || {
          is_active: next,
        },
      )
      toast.success(
        t(next ? 'sponsorAdmin.toasts.activated' : 'sponsorAdmin.toasts.deactivated', {
          name: s.name,
        }),
      )
    } catch (err) {
      event.target.checked = s.is_active
      toast.error(err.response?.data?.error || t('sponsorAdmin.toasts.saveFailed'))
    } finally {
      togglingId.value = null
    }
  }
  const askDelete = (s) => {
    deleteTarget.value = s
  }
  const handleDelete = async () => {
    if (!deleteTarget.value) return
    deleting.value = true
    try {
      await axios.delete(`/api/admin/sponsors/${deleteTarget.value.id}`)
      toast.success(t('sponsorAdmin.toasts.deleted'))
      deleteTarget.value = null
      await fetchSponsors()
    } catch (err) {
      toast.error(err.response?.data?.error || t('sponsorAdmin.toasts.deleteFailed'))
    } finally {
      deleting.value = false
    }
  }
  useMount(() => {
    fetchSponsors()
    fetchSettings()
  })
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('sponsorAdmin.eyebrow')}
          title={t('sponsorAdmin.title')}
          description={t('sponsorAdmin.description')}
          actions={
            <>
              <Link href="/sponsor" target="_blank" className="btn btn-ghost gap-1.5">
                {t('sponsorAdmin.viewPage')} <ArrowUpRight size={16} strokeWidth={1.5} />
              </Link>
              <button
                type="button"
                onClick={openCreate}
                className="btn btn-primary gap-1.5"
              >
                <Plus size={16} strokeWidth={1.5} /> {t('sponsorAdmin.list.add')}
              </button>
            </>
          }
        />
        <section className="y-panel">
          <div className="y-panel-header">
            <div>
              <h2 className="m-0 text-base font-semibold text-y-text">
                {t('sponsorAdmin.payment.title')}
              </h2>
              <p className="m-0 mt-0.5 text-sm text-y-muted">{t('sponsorAdmin.payment.description')}</p>
            </div>
          </div>
          {settingsLoading.value ? (
            <YLoader compact={true} />
          ) : (
            <form
              noValidate={true}
              onSubmit={($event) => {
                $event.preventDefault()
                saveSettings($event)
              }}
              className="flex flex-col gap-5 p-5"
            >
              <div className="grid gap-5 lg:grid-cols-2">
                <label className="y-field min-w-0">
                  <span className="y-field-label">{t('sponsorAdmin.payment.usdtLabel')}</span>
                  <input
                    type="text"
                    placeholder="T…"
                    autoComplete="off"
                    spellCheck="false"
                    maxLength="64"
                    value={settings.value.usdt_trc20_address ?? ''}
                    onChange={($event) => {
                      settings.value.usdt_trc20_address = $event.currentTarget.value.trim()
                      clearSettingsError('usdt_trc20_address')
                    }}
                    className={clsx('input input-bordered w-full font-mono text-[14px]', {
                      'input-error': usdtInvalid.value || settingsErrorField.value === 'usdt_trc20_address',
                    })}
                  />
                  {usdtInvalid.value ? (
                    <span className="text-xs text-y-danger-text">
                      {t('sponsorAdmin.payment.usdtInvalid')}
                    </span>
                  ) : (
                    <span className="y-field-hint">{t('sponsorAdmin.payment.usdtHint')}</span>
                  )}
                </label>
                <label className="y-field min-w-0">
                  <span className="y-field-label">{t('sponsorAdmin.payment.githubLabel')}</span>
                  <input
                    type="url"
                    placeholder="https://github.com/sponsors/…"
                    autoComplete="off"
                    spellCheck="false"
                    value={settings.value.github_sponsors_url ?? ''}
                    onChange={($event) => {
                      settings.value.github_sponsors_url = $event.currentTarget.value.trim()
                      clearSettingsError('github_sponsors_url')
                    }}
                    className={clsx('input input-bordered w-full font-mono text-[14px]', {
                      'input-error': githubInvalid.value || settingsErrorField.value === 'github_sponsors_url',
                    })}
                  />
                  {githubInvalid.value ? (
                    <span className="text-xs text-y-danger-text">
                      {t('sponsorAdmin.payment.githubInvalid')}
                    </span>
                  ) : (
                    <span className="y-field-hint">{t('sponsorAdmin.payment.githubHint')}</span>
                  )}
                </label>
              </div>
              {settingsError.value ? (
                <div role="alert" className="flex items-start gap-2 text-sm text-y-danger-text">
                  <CircleAlert size={16} strokeWidth={1.5} className="mt-0.5 shrink-0" />
                  <span>{settingsError.value}</span>
                </div>
              ) : null}
              <div>
                <button
                  type="submit"
                  disabled={settingsSaving.value || usdtInvalid.value || githubInvalid.value}
                  className="btn btn-primary btn-sm gap-1.5"
                >
                  {settingsSaving.value ? (
                    <span className="loading loading-spinner loading-xs" />
                  ) : (
                    <Save size={14} strokeWidth={1.5} />
                  )}{' '}
                  {t('sponsorAdmin.payment.save')}
                </button>
              </div>
            </form>
          )}
        </section>
        <section className="y-panel">
          <div className="y-panel-header">
            <div className="flex items-baseline gap-3">
              <h2 className="m-0 text-base font-semibold text-y-text">{t('sponsorAdmin.list.title')}</h2>
              {!loading.value ? (
                <span className="font-mono text-xs text-y-faint">
                  {t('sponsorAdmin.list.count', {
                    n: sponsors.value.length,
                  })}
                </span>
              ) : null}
            </div>
          </div>
          {loading.value ? (
            <YLoader />
          ) : sponsors.value.length === 0 ? (
            <EmptyState
              title={t('sponsorAdmin.list.emptyTitle')}
              description={t('sponsorAdmin.list.emptyDesc')}
            >
              <button
                type="button"
                onClick={openCreate}
                className="btn btn-outline btn-sm gap-1.5"
              >
                <Plus size={14} strokeWidth={1.5} /> {t('sponsorAdmin.list.add')}
              </button>
            </EmptyState>
          ) : (
            <div className="overflow-x-auto">
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th className="w-[112px]">{t('sponsorAdmin.columns.logo')}</th>
                    <th>{t('sponsorAdmin.columns.name')}</th>
                    <th>{t('sponsorAdmin.columns.tier')}</th>
                    <th className="text-right">{t('sponsorAdmin.columns.order')}</th>
                    <th>{t('sponsorAdmin.columns.active')}</th>
                    <th className="text-right">{t('sponsorAdmin.columns.actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(sponsors.value ?? []).map((s) => (
                    <tr
                      key={s.id}
                      className={clsx({
                        'opacity-60': !s.is_active,
                      })}
                    >
                      <td data-label={t('sponsorAdmin.columns.logo')}>
                        <div
                          className="y-inset flex h-10 w-20 items-center justify-center overflow-hidden p-1.5"
                        >
                          <SponsorLogo src={logoFor(s)} name={s.name} small={true} />
                        </div>
                      </td>
                      <td data-label={t('sponsorAdmin.columns.name')} className="max-w-[320px]">
                        <p className="m-0 truncate font-medium text-y-text">{s.name}</p>
                        {s.website_url ? (
                          <a
                            href={s.website_url}
                            target="_blank"
                            rel="noopener"
                            className="block truncate font-mono text-xs text-y-faint hover:text-y-mint-text"
                          >
                            {hostOf(s.website_url)}
                          </a>
                        ) : null}
                      </td>
                      <td data-label={t('sponsorAdmin.columns.tier')} className="whitespace-nowrap">
                        <span className={clsx(tierChip(s.tier))}>{t(`sponsor.tierSingle.${s.tier}`)}</span>
                      </td>
                      <td data-label={t('sponsorAdmin.columns.order')} className="text-right font-mono">{s.display_order}</td>
                      <td data-label={t('sponsorAdmin.columns.active')}>
                        <input
                          type="checkbox"
                          checked={s.is_active}
                          disabled={togglingId.value === s.id}
                          aria-label={t('sponsorAdmin.toggleActive')}
                          title={t('sponsorAdmin.toggleActive')}
                          onChange={($event) => {
                            toggleActive(s, $event)
                          }}
                          className="toggle toggle-sm"
                        />
                      </td>
                      <td data-label={t('sponsorAdmin.columns.actions')}>
                        <div className="flex justify-end gap-1">
                          <button
                            type="button"
                            title={t('sponsorAdmin.edit')}
                            aria-label={t('sponsorAdmin.edit')}
                            onClick={($event) => {
                              openEdit(s)
                            }}
                            className="btn btn-ghost btn-sm btn-square"
                          >
                            <Pencil size={16} strokeWidth={1.5} />
                          </button>
                          <button
                            type="button"
                            title={t('sponsorAdmin.delete')}
                            aria-label={t('sponsorAdmin.delete')}
                            onClick={($event) => {
                              askDelete(s)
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
            'modal-open': showModal.value,
          })}
        >
          <div className="modal-box relative w-11/12 max-w-3xl">
            <button
              type="button"
              aria-label={t('common.close')}
              onClick={closeModal}
              className="btn btn-ghost btn-sm btn-square absolute right-3 top-3"
            >
              <X size={16} strokeWidth={1.5} />
            </button>
            <h3 className="pr-10 text-lg font-semibold text-y-text">
              {editingId.value
                ? t('sponsorAdmin.modal.editTitle')
                : t('sponsorAdmin.modal.createTitle')}
            </h3>
            <p className="mt-1 text-sm text-y-muted">{t('sponsorAdmin.modal.description')}</p>
            <form
              noValidate={true}
              onSubmit={($event) => {
                $event.preventDefault()
                submit($event)
              }}
              className="mt-6 flex flex-col gap-4"
            >
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <label className="y-field">
                  <span className="y-field-label">
                    {t('sponsorAdmin.modal.name')}{' '}
                    <span aria-hidden="true" className="text-y-danger-text">
                      *
                    </span>
                  </span>
                  <input
                    type="text"
                    maxLength="100"
                    placeholder={t('sponsorAdmin.modal.namePlaceholder')}
                    value={form.value.name ?? ''}
                    onChange={($event) => {
                      form.value.name = $event.currentTarget.value
                      clearFieldError('name')
                    }}
                    className={clsx('input input-bordered w-full', {
                      'input-error': fieldError.value === 'name',
                    })}
                  />
                </label>
                <label className="y-field">
                  <span className="y-field-label">{t('sponsorAdmin.modal.website')}</span>
                  <input
                    type="url"
                    placeholder="https://"
                    value={form.value.website_url ?? ''}
                    onChange={($event) => {
                      form.value.website_url = $event.currentTarget.value.trim()
                      clearFieldError('website_url')
                    }}
                    className={clsx('input input-bordered w-full font-mono text-[14px]', {
                      'input-error': fieldError.value === 'website_url' || !isHttpUrl(form.value.website_url),
                    })}
                  />
                </label>
              </div>
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <label className="y-field">
                  <span className="y-field-label">{t('sponsorAdmin.modal.tier')}</span>
                  <ChoiceSelect
                    value={form.value.tier ?? ''}
                    onValueChange={value => {
                      form.value.tier = value
                      clearFieldError('tier')
                    }}
                    className={clsx('select select-bordered w-full', {
                      'select-error': fieldError.value === 'tier',
                    })}
                    options={TIERS.map(tier => ({ value: tier, label: t(`sponsor.tierSingle.${tier}`) }))}
                  />
                </label>
                <label className="y-field">
                  <span className="y-field-label">{t('sponsorAdmin.modal.order')}</span>
                  <input
                    type="number"
                    step="1"
                    value={form.value.display_order ?? ''}
                    onChange={($event) => {
                      form.value.display_order = toNumber($event.currentTarget.value)
                      clearFieldError('display_order')
                    }}
                    className={clsx('input input-bordered w-full font-mono', {
                      'input-error': fieldError.value === 'display_order',
                    })}
                  />
                  <span className="y-field-hint">{t('sponsorAdmin.modal.orderHint')}</span>
                </label>
              </div>
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <label className="y-field">
                  <span className="y-field-label">{t('sponsorAdmin.modal.logo')}</span>
                  <input
                    type="url"
                    placeholder="https://"
                    value={form.value.logo_url ?? ''}
                    onChange={($event) => {
                      form.value.logo_url = $event.currentTarget.value.trim()
                      clearFieldError('logo_url')
                    }}
                    className={clsx('input input-bordered w-full font-mono text-[14px]', {
                      'input-error': fieldError.value === 'logo_url' || !isHttpUrl(form.value.logo_url),
                    })}
                  />
                  <span className="y-field-hint">{t('sponsorAdmin.modal.logoHint')}</span>
                </label>
                <label className="y-field">
                  <span className="y-field-label">{t('sponsorAdmin.modal.logoDark')}</span>
                  <input
                    type="url"
                    placeholder="https://"
                    value={form.value.logo_dark_url ?? ''}
                    onChange={($event) => {
                      form.value.logo_dark_url = $event.currentTarget.value.trim()
                      clearFieldError('logo_dark_url')
                    }}
                    className={clsx('input input-bordered w-full font-mono text-[14px]', {
                      'input-error': fieldError.value === 'logo_dark_url' || !isHttpUrl(form.value.logo_dark_url),
                    })}
                  />
                  <span className="y-field-hint">{t('sponsorAdmin.modal.logoDarkHint')}</span>
                </label>
              </div>
              <div className="flex flex-col gap-2">
                <span className="y-label">{t('sponsorAdmin.modal.preview')}</span>
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  {(previews.value ?? []).map((p) => (
                    <div
                      key={p.theme}
                      data-theme={p.theme}
                      className="flex flex-col gap-2 rounded-md border border-y-line bg-y-bg p-3"
                    >
                      <span className="font-mono text-[11px] uppercase tracking-[0.08em] text-y-faint">
                        {p.label}
                      </span>
                      <div className="flex h-20 items-center rounded-md border border-y-line bg-y-surface px-4">
                        <div className="flex h-12 min-w-0 items-center">
                          <SponsorLogo src={p.src} name={form.value.name || '?'} />
                        </div>
                      </div>
                    </div>
                  ))}
                </div>
              </div>
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <label className="y-field">
                  <span className="y-field-label">{t('sponsorAdmin.modal.descEn')}</span>
                  <textarea
                    rows="3"
                    maxLength="500"
                    value={form.value.description_en ?? ''}
                    onChange={($event) => {
                      form.value.description_en = $event.currentTarget.value
                      clearFieldError('description_en')
                    }}
                    className={clsx('textarea textarea-bordered w-full text-sm leading-6', {
                      'textarea-error': fieldError.value === 'description_en',
                    })}
                  />
                </label>
                <label className="y-field">
                  <span className="y-field-label">{t('sponsorAdmin.modal.descZh')}</span>
                  <textarea
                    rows="3"
                    maxLength="500"
                    value={form.value.description_zh ?? ''}
                    onChange={($event) => {
                      form.value.description_zh = $event.currentTarget.value
                      clearFieldError('description_zh')
                    }}
                    className={clsx('textarea textarea-bordered w-full text-sm leading-6', {
                      'textarea-error': fieldError.value === 'description_zh',
                    })}
                  />
                </label>
              </div>
              <label className="flex cursor-pointer items-start gap-3 rounded-md border border-y-line px-4 py-3">
                <input
                  type="checkbox"
                  checked={Boolean(form.value.is_active)}
                  onChange={($event) => {
                    form.value.is_active = $event.currentTarget.checked
                  }}
                  className="checkbox checkbox-sm mt-0.5"
                />
                <span className="flex flex-col gap-0.5">
                  <span className="y-field-label">{t('sponsorAdmin.modal.active')}</span>
                  <span className="y-field-hint">{t('sponsorAdmin.modal.activeHint')}</span>
                </span>
              </label>
              {formError.value ? (
                <div role="alert" className="flex items-start gap-2 text-sm text-y-danger-text">
                  <CircleAlert size={16} strokeWidth={1.5} className="mt-0.5 shrink-0" />
                  <span>{formError.value}</span>
                </div>
              ) : null}
              <div className="modal-action">
                <button
                  type="button"
                  onClick={closeModal}
                  className="btn btn-ghost"
                >
                  {t('sponsorAdmin.modal.cancel')}
                </button>
                <button type="submit" disabled={submitting.value} className="btn btn-primary">
                  {submitting.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                  {editingId.value ? t('sponsorAdmin.modal.save') : t('sponsorAdmin.modal.create')}
                </button>
              </div>
            </form>
          </div>
          <form
            method="dialog"
            onClick={closeModal}
            className="modal-backdrop"
          >
            <button>{t('common.close')}</button>
          </form>
        </dialog>
        <dialog
          className={clsx('modal', {
            'modal-open': !!deleteTarget.value,
          })}
        >
          <div className="modal-box">
            <h3 className="text-lg font-semibold text-y-text">{t('sponsorAdmin.deleteTitle')}</h3>
            <p className="mt-3 text-sm leading-6 text-y-muted">
              {t('sponsorAdmin.deleteMessage', {
                name: deleteTarget.value?.name,
              })}
            </p>
            <div className="modal-action">
              <button
                type="button"
                onClick={($event) => {
                  deleteTarget.value = null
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
              deleteTarget.value = null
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
