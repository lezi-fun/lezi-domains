'use client'

import { confirmDialog } from '@/features/confirm'

import { SharedText, useRootPreview } from '@/components/shared-element'
import { useUi } from '@/components/providers'
import { ChoiceSelect } from '@/components/choice-select'
import { Fragment, useRef } from 'react'
import Link from '@/components/route-link'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, useMount, toNumber, useI18n, useCurrency, useToast, Message } from '@/features/hooks'
import {
  Plus,
  Flame,
  Sparkles,
  Users,
  ArrowUpRight,
  ShieldCheck,
  Pencil,
  Trash2,
  Info,
  X,
  TriangleAlert,
  Copy,
  Wrench,
  ScanSearch,
} from 'lucide-react'
import axios from '../utils/axios'
import PageHeader from '../components/ui/PageHeader'
import StatusDot from '../components/ui/StatusDot'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function AdminRootDomains(props) {
  const { t } = useI18n()
  const toast = useToast()
  const { t: label, config } = useUi()
  const plugins = useBox([])
  const dnsServers = useBox([])
  const parentServers = useBox([])
  const chooseProvider = id => {
    formData.value.provider = id
    formData.value.domain = ''
    if (id !== 'local') {
      formData.value.parent_plugin_id = ''
      const plugin = plugins.value.find(p => p.manifest.id === id)
      formData.value.domain = plugin.manifest.suffixes.find(suffix => !rootDomains.value.some(rd => rd.domain === suffix)) || ''
      formData.value.use_default_nameservers = true
      formData.value.is_free = false
    }
  }
  const { formatPrice, currencySymbol } = useCurrency()
  const loading = useBox(true)
  const submitting = useBox(false)
  const rootDomains = useBox([])
  const previous = useRootPreview(loading.value ? undefined : rootDomains.value)
  const rows = loading.value ? previous : rootDomains.value
  const showCreateModal = useBox(false)
  const showEditModal = useBox(false)
  const editingDomain = useBox(null)
  const formData = useBox({
    domain: '',
    provider: 'local', dns_plugin_id: '', parent_plugin_id: '',
    description: '',
    priority: 0,
    is_active: true,
    is_hot: false,
    is_new: false,
    is_free: true,
    min_user_level: 'normal',
    price_per_year: null,
    lifetime_price: null,
    use_default_nameservers: true,
    nameservers: [''],
  })

  // DNSSEC state per root domain (id -> status) plus the modal state
  const dnssecStatuses = useBox({})
  const showDNSSECModal = useBox(false)
  const dnssecDomain = useBox(null)
  const dnssecState = useBox({
    loading: false,
    submitting: false,
    repairing: false,
    repair: null,
    orphanCleanup: null,
    zoneExists: false,
    enabled: false,
    known: false,
    canEnable: false,
    keys: [],
    dsRecords: [],
  })
  const repairPollTimer = useRef(null)
  const pollRepair = (domainId) => {
    clearTimeout(repairPollTimer.current)
    repairPollTimer.current = setTimeout(async () => {
      if (!showDNSSECModal.value || dnssecDomain.value?.id !== domainId) return
      try {
        const response = await axios.get(`/api/admin/root-domains/${domainId}/dnssec`)
        applyRootDNSSEC(response.data)
        if (response.data.repair?.running || response.data.orphan_cleanup?.running) pollRepair(domainId)
      } catch (error) {
        console.error('Failed to poll repair status:', error)
      }
    }, 3000)
  }
  const orphans = useBox({
    scanning: false,
    cleaning: false,
    scanned: false,
    zones: [],
  })
  const scanOrphans = async () => {
    const domain = dnssecDomain.value
    if (!domain) return
    orphans.value.scanning = true
    try {
      const response = await axios.get(`/api/admin/root-domains/${domain.id}/orphan-zones`)
      orphans.value.zones = response.data.zones || []
      orphans.value.scanned = true
    } catch (error) {
      toast.error(error.response?.data?.error || 'Failed to scan orphan zones')
    } finally {
      orphans.value.scanning = false
    }
  }
  const cleanupOrphans = async () => {
    const domain = dnssecDomain.value
    if (!domain) return
    if (
      !await confirmDialog(
        `Delete ${orphans.value.zones.length} orphan zone(s) under .${domain.domain} from PowerDNS?\n\nThese names have no domain in the database. This cannot be undone.`,
      )
    )
      return
    orphans.value.cleaning = true
    try {
      const response = await axios.post(`/api/admin/root-domains/${domain.id}/orphan-zones/cleanup`)
      dnssecState.value.orphanCleanup = response.data.orphan_cleanup
      toast.success(response.data.message || 'Cleanup started')
      orphans.value.zones = []
      orphans.value.scanned = false
      pollRepair(domain.id)
    } catch (error) {
      if (error.response?.data?.orphan_cleanup)
        dnssecState.value.orphanCleanup = error.response.data.orphan_cleanup
      toast.error(error.response?.data?.error || 'Failed to start cleanup')
    } finally {
      orphans.value.cleaning = false
    }
  }
  const repairDelegations = async () => {
    const domain = dnssecDomain.value
    if (!domain) return
    if (!await confirmDialog(`Publish NS/DS delegations for all subdomains of .${domain.domain} into its zone?`)) return
    dnssecState.value.repairing = true
    try {
      const response = await axios.post(`/api/admin/root-domains/${domain.id}/dnssec/repair`)
      dnssecState.value.repair = response.data.repair
      toast.success(response.data.message || 'Repair started')
      pollRepair(domain.id)
    } catch (error) {
      if (error.response?.data?.repair) dnssecState.value.repair = error.response.data.repair
      toast.error(error.response?.data?.error || 'Failed to start repair')
    } finally {
      dnssecState.value.repairing = false
    }
  }
  useMount(async () => {
    await fetchRootDomains()
    try {
      const { data } = await axios.get('/api/admin/plugins')
      const enabled = (data.plugins || []).filter(p => p.enabled)
      plugins.value = enabled.filter(p => !p.kind || p.kind === 'registrar')
      dnsServers.value = enabled.filter(p => p.kind === 'dns')
      parentServers.value = enabled.filter(p => p.kind === 'delegation')
      const id = new URLSearchParams(window.location.search).get('plugin')
      if (id) {
        if (plugins.value.some(p => p.manifest.id === id)) chooseProvider(id)
        else if (dnsServers.value.some(p => p.manifest.id === id)) formData.value.dns_plugin_id = id
        else if (parentServers.value.some(p => p.manifest.id === id)) formData.value.parent_plugin_id = id
        else return
        showCreateModal.value = true
      }
    } catch {
      toast.error(label('插件列表加载失败，仍可管理自有后缀。', 'Plugin list unavailable. Local roots are still available.'))
    }
  })
  const fetchRootDomains = async () => {
    loading.value = true
    try {
      const response = await axios.get('/api/admin/root-domains')
      rootDomains.value = response.data.root_domains || []
      fetchDNSSECStatuses()
    } catch (error) {
      console.error('Failed to fetch root domains:', error)
      toast.error(error.response?.data?.error || 'Failed to fetch root domains')
    } finally {
      loading.value = false
    }
  }
  const createDomain = async () => {
    if (!localRoot(formData.value) && !formData.value.is_free && !(formData.value.price_per_year > 0 || formData.value.lifetime_price > 0)) {
      toast.error(label('付费后缀需填写年价或终身价格', 'Enter an annual or lifetime price for this suffix.'))
      return
    }
    submitting.value = true
    try {
      // Filter out empty nameservers
      const nameservers = formData.value.nameservers.filter((ns) => ns.trim() !== '')
      const payload = {
        ...formData.value,
        nameservers: formData.value.use_default_nameservers ? [] : nameservers,
      }
      await axios.post('/api/admin/root-domains', payload, { timeout: 60000 })
      toast.success('Root domain created successfully!')
      closeModals()
      await fetchRootDomains()
    } catch (error) {
      toast.error(error.response?.data?.error || 'Failed to create root domain')
    } finally {
      submitting.value = false
    }
  }
  const editDomain = (domain) => {
    editingDomain.value = domain

    // Parse nameservers from JSON string
    let nameservers = ['']
    try {
      if (domain.nameservers) {
        nameservers = JSON.parse(domain.nameservers)
        if (!Array.isArray(nameservers) || nameservers.length === 0) {
          nameservers = ['']
        }
      }
    } catch (e) {
      console.error('Failed to parse nameservers:', e)
      nameservers = ['']
    }
    formData.value = {
      domain: domain.domain,
      provider: domain.provider || 'local', dns_plugin_id: domain.dns_plugin_id || '', parent_plugin_id: domain.parent_plugin_id || '',
      description: domain.description || '',
      priority: domain.priority,
      is_active: domain.is_active,
      is_hot: domain.is_hot,
      is_new: domain.is_new,
      is_free: domain.is_free ?? true,
      min_user_level: domain.min_user_level || 'normal',
      price_per_year: domain.price_per_year || null,
      lifetime_price: domain.lifetime_price || null,
      use_default_nameservers: domain.use_default_nameservers ?? true,
      nameservers: nameservers,
    }
    showEditModal.value = true
  }
  const updateDomain = async () => {
    submitting.value = true
    try {
      // Filter out empty nameservers
      const nameservers = formData.value.nameservers.filter((ns) => ns.trim() !== '')
      await axios.put(`/api/admin/root-domains/${editingDomain.value.id}`, {
        description: formData.value.description || null,
        priority: formData.value.priority,
        is_active: formData.value.is_active,
        is_hot: formData.value.is_hot,
        is_new: formData.value.is_new,
        is_free: formData.value.is_free,
        min_user_level: formData.value.min_user_level || 'normal',
        price_per_year: formData.value.is_free ? null : formData.value.price_per_year || null,
        lifetime_price: formData.value.is_free ? null : formData.value.lifetime_price || null,
        use_default_nameservers: formData.value.use_default_nameservers,
        nameservers: formData.value.use_default_nameservers ? [] : nameservers,
      })
      toast.success('Root domain updated successfully!')
      closeModals()
      await fetchRootDomains()
    } catch (error) {
      toast.error(error.response?.data?.error || 'Failed to update root domain')
    } finally {
      submitting.value = false
    }
  }
  const deleteDomain = async (domain) => {
    if (!await confirmDialog(`Are you sure you want to delete .${domain.domain}?\n\nThis cannot be undone.`)) {
      return
    }
    try {
      await axios.delete(`/api/admin/root-domains/${domain.id}`)
      toast.success('Root domain deleted successfully!')
      await fetchRootDomains()
    } catch (error) {
      toast.error(error.response?.data?.error || 'Failed to delete root domain')
    }
  }
  const localRoot = d => !d.provider || d.provider === 'local'
  const fetchDNSSECStatuses = async () => {
    await Promise.all(
      rootDomains.value
        .filter((d) => localRoot(d) && !d.parent_plugin_id)
        .map(async (d) => {
          try {
            const response = await axios.get(`/api/admin/root-domains/${d.id}/dnssec`)
            dnssecStatuses.value[d.id] = response.data
          } catch (error) {
            console.error(`Failed to fetch DNSSEC status for ${d.domain}:`, error)
          }
        }),
    )
  }
  const dnssecBadgeClass = (id) => {
    const status = dnssecStatuses.value[id]
    if (!status) return 'y-chip'
    return status.enabled ? 'y-chip-mint' : 'y-chip-warn'
  }
  const dnssecBadgeText = (id) => {
    const status = dnssecStatuses.value[id]
    if (!status) return t('uiAdmin1.rootDomains.dnssecUnknown')
    return status.enabled ? t('uiAdmin1.rootDomains.dnssecSigned') : status.can_enable === true ? t('uiAdmin1.rootDomains.dnssecUnsigned') : label('未支持', 'Unsupported')
  }
  const applyRootDNSSEC = (data) => {
    dnssecState.value.known = !data.error
    dnssecState.value.canEnable = !data.error && data.can_enable === true
    dnssecState.value.zoneExists = !!data.zone_exists
    dnssecState.value.enabled = !!data.enabled
    dnssecState.value.keys = data.keys || []
    dnssecState.value.dsRecords = data.ds_records || []
    if (data.repair !== undefined) dnssecState.value.repair = data.repair
    if (data.orphan_cleanup !== undefined) dnssecState.value.orphanCleanup = data.orphan_cleanup
    if (dnssecDomain.value) {
      dnssecStatuses.value[dnssecDomain.value.id] = data
    }
  }
  const openDNSSEC = async (domain) => {
    dnssecDomain.value = domain
    showDNSSECModal.value = true
    dnssecState.value.loading = true
    dnssecState.value.known = false
    dnssecState.value.canEnable = false
    dnssecState.value.enabled = false
    dnssecState.value.zoneExists = false
    dnssecState.value.keys = []
    dnssecState.value.dsRecords = []
    dnssecState.value.repair = null
    dnssecState.value.orphanCleanup = null
    orphans.value = {
      scanning: false,
      cleaning: false,
      scanned: false,
      zones: [],
    }
    try {
      const response = await axios.get(`/api/admin/root-domains/${domain.id}/dnssec`)
      if (dnssecDomain.value?.id !== domain.id) return
      applyRootDNSSEC(response.data)
      if (response.data.repair?.running || response.data.orphan_cleanup?.running) pollRepair(domain.id)
    } catch (error) {
      toast.error(error.response?.data?.error || 'Failed to fetch DNSSEC status')
    } finally {
      dnssecState.value.loading = false
    }
  }
  const closeDNSSEC = () => {
    clearTimeout(repairPollTimer.current)
    showDNSSECModal.value = false
    dnssecDomain.value = null
  }
  const toggleRootDNSSEC = async () => {
    const domain = dnssecDomain.value
    if (!domain || !dnssecState.value.known || dnssecState.value.submitting || (!dnssecState.value.enabled && !dnssecState.value.canEnable)) return
    if (dnssecState.value.enabled) {
      if (
        !await confirmDialog(
          `Disable DNSSEC for .${domain.domain}?\n\nRemove the DS record at the registrar FIRST and wait for its TTL to expire. Otherwise .${domain.domain} and every subdomain under it will fail validation.`,
        )
      ) {
        return
      }
    }
    dnssecState.value.submitting = true
    try {
      const action = dnssecState.value.enabled ? 'disable' : 'enable'
      const response = await axios.post(`/api/admin/root-domains/${domain.id}/dnssec/${action}`)
      applyRootDNSSEC(response.data)
      toast.success(response.data.message || `DNSSEC ${action}d`)
    } catch (error) {
      dnssecState.value.known = false
      dnssecState.value.canEnable = false
      toast.error(error.response?.data?.error || 'DNSSEC operation failed')
      try { if (dnssecDomain.value?.id === domain.id) applyRootDNSSEC((await axios.get(`/api/admin/root-domains/${domain.id}/dnssec`)).data) }
      catch { /* Do not present an unverified capability or status. */ }
    } finally {
      dnssecState.value.submitting = false
    }
  }
  const copyText = async (text) => {
    try {
      await navigator.clipboard.writeText(text)
      toast.success('Copied!')
    } catch {
      toast.error('Failed to copy')
    }
  }
  const closeModals = () => {
    showCreateModal.value = false
    showEditModal.value = false
    editingDomain.value = null
    formData.value = {
      domain: '',
      provider: 'local', dns_plugin_id: '', parent_plugin_id: '',
      description: '',
      priority: 0,
      is_active: true,
      is_hot: false,
      is_new: false,
      is_free: true,
      min_user_level: 'normal',
      price_per_year: null,
      lifetime_price: null,
      use_default_nameservers: true,
      nameservers: [''],
    }
  }
  const selected = plugins.value.find(p => p.manifest.id === formData.value.provider)
  const managed = formData.value.dns_plugin_id || formData.value.parent_plugin_id
  const activeDNS = dnsServers.value.find(p => p.manifest.id === formData.value.dns_plugin_id)
  const nsDefaults = formData.value.dns_plugin_id ? activeDNS?.nameservers || formData.value.nameservers : config?.default_nameservers
  const available = selected?.manifest.suffixes.filter(s => !rows?.some(rd => rd.domain === s)) || []
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('shell.adminArea')}
          title={t('uiAdmin1.rootDomains.title')}
          description={t('uiAdmin1.rootDomains.description')}
          actions={
            <>
              <button
                type="button"
                onClick={($event) => {
                  showCreateModal.value = true
                }}
                className="btn btn-primary gap-2"
              >
                <Plus size={16} strokeWidth={1.5} /> {t('admin.addRootDomain')}
              </button>
            </>
          }
        />
        <section className="y-panel overflow-hidden">
          {loading.value && !rows?.length ? (
            <YLoader label={t('common.loading')} />
          ) : !rows?.length ? (
            <EmptyState
              title={t('admin.noRootDomains')}
              description={t('admin.noRootDomainsDesc')}
            >
              <button
                type="button"
                onClick={($event) => {
                  showCreateModal.value = true
                }}
                className="btn btn-outline gap-2"
              >
                <Plus size={16} strokeWidth={1.5} /> {t('admin.addRootDomain')}
              </button>
            </EmptyState>
          ) : (
            <div className="overflow-x-auto" aria-busy={loading.value} inert={loading.value}>
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>{t('uiAdmin1.rootDomains.columns.domain')}</th>
                    <th>{t('uiAdmin1.rootDomains.columns.status')}</th>
                    <th>{t('uiAdmin1.rootDomains.columns.priority')}</th>
                    <th>{t('uiAdmin1.rootDomains.columns.registrations')}</th>
                    <th>{t('uiAdmin1.rootDomains.columns.dnssec')}</th>
                    <th>{t('uiAdmin1.rootDomains.columns.pricing')}</th>
                    <th className="text-right">{t('uiAdmin1.rootDomains.columns.actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((domain) => (
                    <tr key={domain.id}>
                      <td data-label={t('uiAdmin1.rootDomains.columns.domain')} className="min-w-[14rem]">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="y-domain shared-inline text-[15px]">
                            .<SharedText name={`root-${domain.id}`}>{domain.domain}</SharedText>
                          </span>
                          {!localRoot(domain) && <span className="y-chip-info">{domain.provider_name || domain.provider}{domain.provider_paused ? label(' · 暂停', ' · Paused') : ''}</span>}
                          {domain.parent_plugin_id && <span className="y-chip">{label('父区', 'Parent')} · {domain.parent_plugin_id}</span>}
                          {domain.dns_plugin_id && <span className="y-chip">DNS · {domain.dns_plugin_id}</span>}
                          {domain.is_hot ? (
                            <span className="y-chip-warn">
                              <Flame size={12} strokeWidth={1.5} /> {t('admin.hot')}
                            </span>
                          ) : null}
                          {domain.is_new ? (
                            <span className="y-chip-info">
                              <Sparkles size={12} strokeWidth={1.5} /> {t('admin.new')}
                            </span>
                          ) : null}
                        </div>
                        {domain.description ? (
                          <p className="mt-1 max-w-xs text-xs leading-5 text-y-muted">{domain.description}</p>
                        ) : null}
                      </td>
                      <td data-label={t('uiAdmin1.rootDomains.columns.status')} className="whitespace-nowrap">
                        <StatusDot
                          tone={domain.is_active ? 'ok' : 'muted'}
                          label={domain.is_active ? t('admin.active') : t('admin.inactive')}
                        />
                      </td>
                      <td data-label={t('uiAdmin1.rootDomains.columns.priority')} className="font-mono text-sm text-y-muted">{domain.priority}</td>
                      <td data-label={t('uiAdmin1.rootDomains.columns.registrations')}>
                        <Link
                          href={`/admin/root-domains/${domain.id}/domains`}
                          title={t('uiAdmin1.rootDomains.viewRegistrations')}
                          className={
                            'inline-flex items-center gap-1.5 rounded-sm font-mono text-sm text-y-text transition-colors hover:text-y-mint-text'
                          }
                        >
                          <Users size={14} strokeWidth={1.5} className="text-y-faint" />{' '}
                          {domain.registration_count || 0}{' '}
                          <ArrowUpRight size={14} strokeWidth={1.5} className="text-y-faint" />
                        </Link>
                      </td>
                      <td data-label={t('uiAdmin1.rootDomains.columns.dnssec')} className="whitespace-nowrap">
                        {localRoot(domain) && !domain.parent_plugin_id ? (
                          <button
                            type="button"
                            title={t('uiAdmin1.rootDomains.manageDnssec')}
                            onClick={($event) => {
                              openDNSSEC(domain)
                            }}
                            className={clsx(
                              'cursor-pointer underline-offset-2 hover:underline',
                              dnssecBadgeClass(domain.id),
                            )}
                          >
                            <ShieldCheck size={12} strokeWidth={1.5} /> {dnssecBadgeText(domain.id)}
                          </button>
                        ) : (
                          <span className="text-xs text-y-faint">
                            {t('uiAdmin1.rootDomains.externalNs')}
                          </span>
                        )}
                      </td>
                      <td data-label={t('uiAdmin1.rootDomains.columns.pricing')} className="whitespace-nowrap">
                        {domain.is_free ? (
                          <span className="y-chip">{t('admin.free')}</span>
                        ) : (
                          <div className="space-y-0.5">
                            {domain.price_per_year ? (
                              <p className="font-mono text-sm text-y-text">
                                {t('uiAdmin1.rootDomains.perYear', {
                                  price: formatPrice(domain.price_per_year),
                                })}
                              </p>
                            ) : null}
                            {domain.lifetime_price ? (
                              <p className="font-mono text-xs text-y-muted">
                                {t('uiAdmin1.rootDomains.lifetime', {
                                  price: formatPrice(domain.lifetime_price),
                                })}
                              </p>
                            ) : null}
                          </div>
                        )}
                      </td>
                      <td data-label={t('uiAdmin1.rootDomains.columns.actions')}>
                        <div className="flex justify-end gap-1">
                          <button
                            type="button"
                            title={t('uiAdmin1.rootDomains.edit')}
                            aria-label={t('uiAdmin1.rootDomains.edit')}
                            onClick={($event) => {
                              editDomain(domain)
                            }}
                            className="btn btn-ghost btn-sm btn-square"
                          >
                            <Pencil size={16} strokeWidth={1.5} />
                          </button>
                          <button
                            type="button"
                            title={t('uiAdmin1.rootDomains.delete')}
                            aria-label={t('uiAdmin1.rootDomains.delete')}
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
        </section>
        <dialog
          className={clsx({
            modal: true,
            'modal-open': showCreateModal.value || showEditModal.value,
          })}
        >
          <div className="modal-box w-11/12 max-w-2xl">
            <h3 className="text-lg font-semibold text-y-text">
              {showEditModal.value
                ? t('uiAdmin1.rootDomains.form.editTitle')
                : t('uiAdmin1.rootDomains.form.createTitle')}
            </h3>
            <form
              onSubmit={($event) => {
                $event.preventDefault()
                showEditModal.value ? updateDomain() : createDomain()
              }}
              className="mt-5 space-y-6"
            >
              <div className="space-y-4">
                {!showEditModal.value && plugins.value.length > 0 && (
                  <div className="y-field">
                    <label htmlFor="root-provider" className="y-field-label">{label('注册服务', 'Registration service')}</label>
                    <ChoiceSelect id="root-provider" value={formData.value.provider} onValueChange={chooseProvider}
                      className="select select-bordered w-full" options={[
                        { value: 'local', label: label('自有后缀', 'Local root') },
                        ...plugins.value.map(p => ({ value: p.manifest.id, label: p.manifest.name + ' · ' + p.manifest.id })),
                      ]} />
                  </div>
                )}
                <div className="y-field">
                  <label htmlFor="root-domain-name" className="y-field-label">
                    {t('uiAdmin1.rootDomains.form.domain')}
                  </label>
                  {selected && !showEditModal.value ? (
                    <ChoiceSelect id="root-domain-name" value={formData.value.domain}
                      placeholder={label('没有可接入的后缀', 'No unused suffixes')} disabled={!available.length}
                      className="select select-bordered w-full" options={available.map(s => ({ value: s, label: '.' + s }))}
                      onValueChange={value => { formData.value.domain = value }} />
                  ) : (
                    <div className="relative">
                      <span
                        className={
                          'pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 font-mono text-y-faint'
                        }
                      >
                        .
                      </span>
                      <input
                        id="root-domain-name"
                        type="text"
                        placeholder="example.com"
                        disabled={showEditModal.value}
                        required={true}
                        value={formData.value.domain ?? ''}
                        onChange={($event) => {
                          formData.value.domain = $event.currentTarget.value
                        }}
                        className="input input-bordered w-full pl-6 font-mono"
                      />
                    </div>
                  )}
                </div>
                <div className="y-field">
                  <label htmlFor="root-domain-description" className="y-field-label">
                    {t('uiAdmin1.rootDomains.form.description')}{' '}
                    <span className="font-normal text-y-faint">
                      · {t('uiAdmin1.rootDomains.form.optional')}
                    </span>
                  </label>
                  <textarea
                    id="root-domain-description"
                    placeholder={t('uiAdmin1.rootDomains.form.descriptionPlaceholder')}
                    value={formData.value.description ?? ''}
                    onChange={($event) => {
                      formData.value.description = $event.currentTarget.value
                    }}
                    className="textarea textarea-bordered h-20 w-full"
                  />
                </div>
                <div className="y-field sm:max-w-[12rem]">
                  <label htmlFor="root-domain-priority" className="y-field-label">
                    {t('uiAdmin1.rootDomains.form.priority')}
                  </label>
                  <input
                    id="root-domain-priority"
                    type="number"
                    min="0"
                    max="100"
                    value={formData.value.priority ?? ''}
                    onChange={($event) => {
                      formData.value.priority = toNumber($event.currentTarget.value)
                    }}
                    className="input input-bordered w-full font-mono"
                  />
                  <span className="y-field-hint">{t('uiAdmin1.rootDomains.form.priorityHint')}</span>
                </div>
              </div>
              <div className="y-divider space-y-4 pt-5">
                <p className="y-label">{t('uiAdmin1.rootDomains.form.pricing')}</p>
                <div className="y-field">
                  <label className="flex cursor-pointer items-center gap-3">
                    <input
                      type="checkbox"
                      checked={Boolean(formData.value.is_free)}
                      onChange={($event) => {
                        formData.value.is_free = $event.currentTarget.checked
                      }}
                      className="toggle toggle-primary toggle-sm"
                    />
                    <span className="text-sm font-medium text-y-text">
                      {formData.value.is_free
                        ? t('uiAdmin1.rootDomains.form.freeDomain')
                        : t('uiAdmin1.rootDomains.form.paidDomain')}
                    </span>
                  </label>
                  <span className="y-field-hint">{t('uiAdmin1.rootDomains.form.pricingHint')}</span>
                </div>
                {!formData.value.is_free ? (
                  <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                    <div className="y-field">
                      <label htmlFor="root-domain-price-year" className="y-field-label">
                        {t('uiAdmin1.rootDomains.form.pricePerYear', {
                          symbol: currencySymbol.value,
                        })}
                      </label>
                      <input
                        id="root-domain-price-year"
                        type="number"
                        step="0.01"
                        min="0"
                        placeholder="0.00"
                        value={formData.value.price_per_year ?? ''}
                        onChange={($event) => {
                          formData.value.price_per_year = toNumber($event.currentTarget.value)
                        }}
                        className="input input-bordered w-full font-mono"
                      />
                      <span className="y-field-hint">
                        {t('uiAdmin1.rootDomains.form.pricePerYearHint')}
                      </span>
                    </div>
                    <div className="y-field">
                      <label htmlFor="root-domain-price-lifetime" className="y-field-label">
                        {t('uiAdmin1.rootDomains.form.lifetimePrice', {
                          symbol: currencySymbol.value,
                        })}
                      </label>
                      <input
                        id="root-domain-price-lifetime"
                        type="number"
                        step="0.01"
                        min="0"
                        placeholder="0.00"
                        value={formData.value.lifetime_price ?? ''}
                        onChange={($event) => {
                          formData.value.lifetime_price = toNumber($event.currentTarget.value)
                        }}
                        className="input input-bordered w-full font-mono"
                      />
                      <span className="y-field-hint">
                        {t('uiAdmin1.rootDomains.form.lifetimePriceHint')}
                      </span>
                    </div>
                  </div>
                ) : null}
              </div>
              <div className="y-divider space-y-4 pt-5">
                <p className="y-label">{t('uiAdmin1.rootDomains.form.nameservers')}</p>
                {[
                  ['parent_plugin_id', label('父区 NS 委派', 'Parent delegation'), label('随权威服务器', 'On the authoritative server'), parentServers.value],
                  ['dns_plugin_id', label('权威 DNS 托管', 'Authoritative DNS'), label('站点 PowerDNS', 'Site PowerDNS'), dnsServers.value],
                ].map(([field, title, fallback, choices]) => {
                  if (field === 'parent_plugin_id' && !localRoot(formData.value)) return null
                  const id = formData.value[field]
                  if (showEditModal.value) return id && <p key={field} className="text-sm">{title} · {id}</p>
                  return choices.length > 0 && <div className="y-field" key={field}>
                    <label className="y-field-label" htmlFor={field}>{title}</label>
                    <ChoiceSelect id={field} className="select select-bordered w-full" value={id ? 'id/' + id : 'site'}
                      options={[{ value: 'site', label: fallback }, ...choices.map(p => ({ value: 'id/' + p.manifest.id, label: p.manifest.name }))]}
                      onValueChange={value => {
                        formData.value[field] = value === 'site' ? '' : value.slice(3)
                        formData.value.use_default_nameservers = true
                      }} />
                  </div>
                })}
                {managed && <p className="y-field-hint">{label('创建后不可更换 DNS 插件。外部父区须已在服务商添加，本站只管理子域的 NS 委派。', 'DNS bindings are permanent. Add a hosted parent at the provider first. Only child NS delegations are managed there.')}</p>}
                <div className="y-field">
                  <label className="flex cursor-pointer items-center gap-3">
                    <input
                      type="checkbox"
                      disabled={!!managed || !localRoot(formData.value)}
                      checked={Boolean(formData.value.use_default_nameservers)}
                      onChange={($event) => {
                        formData.value.use_default_nameservers = $event.currentTarget.checked
                      }}
                      className="toggle toggle-primary toggle-sm"
                    />
                    <span className="text-sm font-medium text-y-text">
                      {formData.value.use_default_nameservers
                        ? t('uiAdmin1.rootDomains.form.usingDefaultNs')
                        : t('uiAdmin1.rootDomains.form.usingCustomNs')}
                    </span>
                  </label>
                  <span className="y-field-hint">{t('uiAdmin1.rootDomains.form.nsHint')}</span>
                </div>
                {formData.value.use_default_nameservers ? (
                  <div className="y-inset flex items-start gap-3 px-4 py-3">
                    <Info size={16} strokeWidth={1.5} className="mt-0.5 shrink-0 text-y-info" />
                    <div className="min-w-0">
                      <p className="text-sm font-medium text-y-text">
                        {t('uiAdmin1.rootDomains.form.defaultNsTitle')}
                      </p>
                      <p className="mt-0.5 break-all font-mono text-xs text-y-muted">
                        {nsDefaults?.join(', ') || label('使用服务器配置', 'Use server settings')}
                      </p>
                    </div>
                  </div>
                ) : (
                  <div className="space-y-2">
                    {(formData.value.nameservers ?? []).map((ns, index) => (
                      <div key={index} className="flex gap-2">
                        <input
                          type="text"
                          placeholder="ns1.example.com"
                          value={formData.value.nameservers[index] ?? ''}
                          onChange={($event) => {
                            formData.value.nameservers[index] = $event.currentTarget.value
                          }}
                          className="input input-bordered flex-1 font-mono"
                        />
                        {formData.value.nameservers.length > 1 ? (
                          <button
                            type="button"
                            aria-label={t('uiAdmin1.rootDomains.form.removeNameserver')}
                            onClick={($event) => {
                              formData.value.nameservers.splice(index, 1)
                            }}
                            className="btn btn-ghost btn-square"
                          >
                            <X size={16} strokeWidth={1.5} />
                          </button>
                        ) : null}
                      </div>
                    ))}
                    <button
                      type="button"
                      onClick={($event) => {
                        formData.value.nameservers.push('')
                      }}
                      className="btn btn-ghost btn-sm gap-2"
                    >
                      <Plus size={16} strokeWidth={1.5} /> {t('uiAdmin1.rootDomains.form.addNameserver')}
                    </button>
                  </div>
                )}
              </div>
              <div className="y-divider space-y-4 pt-5">
                <p className="y-label">{t('uiAdmin1.rootDomains.form.display')}</p>
                <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  <div className="y-field">
                    <span className="y-field-label">{t('uiAdmin1.rootDomains.form.status')}</span>
                    <label className="flex h-10 cursor-pointer items-center gap-3">
                      <input
                        type="checkbox"
                        checked={Boolean(formData.value.is_active)}
                        onChange={($event) => {
                          formData.value.is_active = $event.currentTarget.checked
                        }}
                        className="toggle toggle-primary toggle-sm"
                      />
                      <span className="text-sm text-y-muted">
                        {formData.value.is_active
                          ? t('uiAdmin1.rootDomains.form.active')
                          : t('uiAdmin1.rootDomains.form.inactive')}
                      </span>
                    </label>
                  </div>
                  <div className="y-field">
                    <label htmlFor="root-domain-min-level" className="y-field-label">
                      {t('uiAdmin1.rootDomains.form.minLevel')}
                    </label>
                    <ChoiceSelect
                      id="root-domain-min-level"
                      value={formData.value.min_user_level ?? ''}
                      onValueChange={value => {
                        formData.value.min_user_level = value
                      }}
                      className="select select-bordered w-full"
                      options={[
                        { value: 'normal', label: t('uiAdmin1.rootDomains.form.levels.normal') },
                        { value: 'basic', label: t('uiAdmin1.rootDomains.form.levels.basic') },
                        { value: 'member', label: t('uiAdmin1.rootDomains.form.levels.member') },
                        { value: 'regular', label: t('uiAdmin1.rootDomains.form.levels.regular') },
                        { value: 'leader', label: t('uiAdmin1.rootDomains.form.levels.leader') },
                      ]}
                    />
                    <span className="y-field-hint">{t('uiAdmin1.rootDomains.form.minLevelHint')}</span>
                  </div>
                  <div className="y-field">
                    <span className="y-field-label">{t('uiAdmin1.rootDomains.form.markHot')}</span>
                    <label className="flex h-10 cursor-pointer items-center gap-3">
                      <input
                        type="checkbox"
                        checked={Boolean(formData.value.is_hot)}
                        onChange={($event) => {
                          formData.value.is_hot = $event.currentTarget.checked
                        }}
                        className="toggle toggle-primary toggle-sm"
                      />
                      <span className="text-sm text-y-muted">
                        {formData.value.is_hot
                          ? t('uiAdmin1.rootDomains.form.hot')
                          : t('uiAdmin1.rootDomains.form.normal')}
                      </span>
                    </label>
                  </div>
                  <div className="y-field">
                    <span className="y-field-label">{t('uiAdmin1.rootDomains.form.markNew')}</span>
                    <label className="flex h-10 cursor-pointer items-center gap-3">
                      <input
                        type="checkbox"
                        checked={Boolean(formData.value.is_new)}
                        onChange={($event) => {
                          formData.value.is_new = $event.currentTarget.checked
                        }}
                        className="toggle toggle-primary toggle-sm"
                      />
                      <span className="text-sm text-y-muted">
                        {formData.value.is_new
                          ? t('uiAdmin1.rootDomains.form.isNew')
                          : t('uiAdmin1.rootDomains.form.regular')}
                      </span>
                    </label>
                  </div>
                </div>
              </div>
              <div className="modal-action">
                <button
                  type="button"
                  onClick={closeModals}
                  className="btn btn-ghost"
                >
                  {t('common.cancel')}
                </button>
                <button type="submit" disabled={submitting.value || !formData.value.domain} className="btn btn-primary">
                  {submitting.value ? (
                    <span className="loading loading-spinner loading-sm" />
                  ) : (
                    <span>
                      {showEditModal.value
                        ? t('uiAdmin1.rootDomains.form.update')
                        : t('uiAdmin1.rootDomains.form.create')}
                    </span>
                  )}
                </button>
              </div>
            </form>
          </div>
          <form method="dialog" className="modal-backdrop">
            <button
              type="button"
              onClick={closeModals}
            >
              {t('common.close')}
            </button>
          </form>
        </dialog>
        <dialog
          className={clsx({
            modal: true,
            'modal-open': showDNSSECModal.value,
          })}
        >
          <div className="modal-box w-11/12 max-w-2xl">
            <h3 className="flex flex-wrap items-baseline gap-x-2 text-lg font-semibold text-y-text">
              {' '}
              DNSSEC <span className="y-domain text-base">.{dnssecDomain.value?.domain}</span>
            </h3>
            <p className="mt-1 text-sm leading-6 text-y-muted">
              {t('uiAdmin1.rootDomains.dnssec.intro')}
            </p>
            {dnssecState.value.loading ? (
              <YLoader size={28} />
            ) : (
              <div className="mt-5 space-y-6">
                <div className="space-y-4">
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <StatusDot
                      tone={dnssecState.value.enabled ? 'ok' : 'muted'}
                      label={
                        !dnssecState.value.known ? t('uiAdmin1.rootDomains.dnssecUnknown') : dnssecState.value.enabled
                          ? t('uiAdmin1.rootDomains.dnssecSigned')
                          : dnssecState.value.canEnable ? t('uiAdmin1.rootDomains.dnssecUnsigned') : label('未支持', 'Unsupported')
                      }
                    />
                    {dnssecState.value.known && (dnssecState.value.enabled || dnssecState.value.canEnable) && <button
                      type="button"
                      disabled={dnssecState.value.submitting}
                      onClick={toggleRootDNSSEC}
                      className={clsx(
                        'btn btn-sm',
                        dnssecState.value.enabled ? 'btn-outline text-y-danger-text' : 'btn-primary',
                      )}
                    >
                      {dnssecState.value.submitting ? (
                        <span className="loading loading-spinner loading-xs" />
                      ) : (
                        <span>
                          {dnssecState.value.enabled
                            ? t('uiAdmin1.rootDomains.dnssec.disable')
                            : t('uiAdmin1.rootDomains.dnssec.enable')}
                        </span>
                      )}
                    </button>}
                  </div>
                  {dnssecState.value.known && !dnssecState.value.zoneExists ? (
                    <div className="alert alert-warning items-start text-sm">
                      <TriangleAlert size={16} strokeWidth={1.5} className="mt-0.5 shrink-0" />
                      <span>{t('uiAdmin1.rootDomains.dnssec.zoneMissing')}</span>
                    </div>
                  ) : null}
                  {dnssecState.value.enabled ? (
                    <div className="space-y-3">
                      <div className="alert alert-info items-start text-sm">
                        <Info size={16} strokeWidth={1.5} className="mt-0.5 shrink-0" />
                        <Message
                          keypath="uiAdmin1.rootDomains.dnssec.dsInstruction"
                          tag="span"
                          domain={
                            <>
                              <strong className="font-mono font-medium">.{dnssecDomain.value?.domain}</strong>
                            </>
                          }
                        />
                      </div>
                      <p className="y-label">{t('uiAdmin1.rootDomains.dnssec.dsRecords')}</p>
                      {dnssecState.value.dsRecords.length === 0 ? (
                        <p className="text-sm text-y-faint">{t('uiAdmin1.rootDomains.dnssec.noDs')}</p>
                      ) : null}
                      {(dnssecState.value.dsRecords ?? []).map((ds, idx) => (
                        <div key={idx} className="y-inset flex items-start gap-2 py-2 pl-3 pr-2">
                          <code className="flex-1 break-all py-0.5 font-mono text-xs leading-5 text-y-text">
                            {ds}
                          </code>
                          <button
                            type="button"
                            title={t('uiAdmin1.rootDomains.dnssec.copy')}
                            aria-label={t('uiAdmin1.rootDomains.dnssec.copy')}
                            onClick={($event) => {
                              copyText(ds)
                            }}
                            className="btn btn-ghost btn-xs btn-square shrink-0"
                          >
                            <Copy size={14} strokeWidth={1.5} />
                          </button>
                        </div>
                      ))}
                      {(dnssecState.value.keys ?? []).map((key) => (
                        <div key={key.id} className="space-y-1.5 pt-1">
                          <p className="y-label">
                            DNSKEY · {key.keytype.toUpperCase()} · {key.algorithm}
                          </p>
                          <div className="y-inset flex items-start gap-2 py-2 pl-3 pr-2">
                            <code className="flex-1 break-all py-0.5 font-mono text-xs leading-5 text-y-text">
                              {key.dnskey}
                            </code>
                            <button
                              type="button"
                              title={t('uiAdmin1.rootDomains.dnssec.copy')}
                              aria-label={t('uiAdmin1.rootDomains.dnssec.copy')}
                              onClick={($event) => {
                                copyText(key.dnskey)
                              }}
                              className="btn btn-ghost btn-xs btn-square shrink-0"
                            >
                              <Copy size={14} strokeWidth={1.5} />
                            </button>
                          </div>
                        </div>
                      ))}
                    </div>
                  ) : null}
                </div>
                <div className="y-divider space-y-3 pt-5">
                  <h4 className="text-sm font-semibold text-y-text">
                    {t('uiAdmin1.rootDomains.dnssec.delegationsTitle')}
                  </h4>
                  <p className="text-sm leading-6 text-y-muted">
                    {t('uiAdmin1.rootDomains.dnssec.delegationsDesc')}
                  </p>
                  <div className="flex flex-wrap items-center gap-3">
                    <button
                      type="button"
                      disabled={dnssecState.value.repairing || dnssecState.value.repair?.running}
                      onClick={repairDelegations}
                      className="btn btn-outline btn-sm gap-2"
                    >
                      {dnssecState.value.repairing || dnssecState.value.repair?.running ? (
                        <span className="loading loading-spinner loading-xs" />
                      ) : (
                        <Wrench size={14} strokeWidth={1.5} />
                      )}{' '}
                      {t('uiAdmin1.rootDomains.dnssec.repair')}
                    </button>
                    {dnssecState.value.repair ? (
                      <span className="font-mono text-xs text-y-faint">
                        {dnssecState.value.repair.running ? (
                          <Fragment>
                            {t('uiAdmin1.rootDomains.dnssec.repairRunning', {
                              total: dnssecState.value.repair.total,
                            })}
                          </Fragment>
                        ) : (
                          <Fragment>
                            {t('uiAdmin1.rootDomains.dnssec.repairDone', {
                              delegated: dnssecState.value.repair.delegated,
                              withDs: dnssecState.value.repair.with_ds,
                              noZone: dnssecState.value.repair.no_zone,
                              errors: dnssecState.value.repair.errors?.length || 0,
                            })}
                          </Fragment>
                        )}
                      </span>
                    ) : null}
                  </div>
                  {dnssecState.value.repair &&
                  !dnssecState.value.repair.running &&
                  dnssecState.value.repair.errors?.length ? (
                    <div className="y-inset max-h-40 space-y-1 overflow-auto p-3">
                      {(dnssecState.value.repair.errors ?? []).map((e, i) => (
                        <p key={i} className="break-all font-mono text-xs text-y-danger-text">
                          {e}
                        </p>
                      ))}
                    </div>
                  ) : null}
                </div>
                <div className="y-divider space-y-3 pt-5">
                  <h4 className="text-sm font-semibold text-y-text">
                    {t('uiAdmin1.rootDomains.dnssec.orphansTitle')}
                  </h4>
                  <p className="text-sm leading-6 text-y-muted">
                    {t('uiAdmin1.rootDomains.dnssec.orphansDesc')}
                  </p>
                  <div className="flex flex-wrap items-center gap-3">
                    <button
                      type="button"
                      disabled={orphans.value.scanning}
                      onClick={scanOrphans}
                      className="btn btn-outline btn-sm gap-2"
                    >
                      {orphans.value.scanning ? (
                        <span className="loading loading-spinner loading-xs" />
                      ) : (
                        <ScanSearch size={14} strokeWidth={1.5} />
                      )}{' '}
                      {t('uiAdmin1.rootDomains.dnssec.scanOrphans')}
                    </button>
                    {orphans.value.zones.length > 0 ? (
                      <button
                        type="button"
                        disabled={orphans.value.cleaning || dnssecState.value.orphanCleanup?.running}
                        onClick={cleanupOrphans}
                        className="btn btn-error btn-sm gap-2"
                      >
                        {orphans.value.cleaning || dnssecState.value.orphanCleanup?.running ? (
                          <span className="loading loading-spinner loading-xs" />
                        ) : (
                          <Trash2 size={14} strokeWidth={1.5} />
                        )}{' '}
                        {t('uiAdmin1.rootDomains.dnssec.deleteOrphans', {
                          count: orphans.value.zones.length,
                        })}
                      </button>
                    ) : null}
                    {orphans.value.scanned ? (
                      <span className="font-mono text-xs text-y-faint">
                        {t('uiAdmin1.rootDomains.dnssec.orphansFound', {
                          count: orphans.value.zones.length,
                        })}
                      </span>
                    ) : null}
                    {dnssecState.value.orphanCleanup ? (
                      <span className="font-mono text-xs text-y-faint">
                        {dnssecState.value.orphanCleanup.running ? (
                          <Fragment>
                            {t('uiAdmin1.rootDomains.dnssec.cleaning', {
                              deleted: dnssecState.value.orphanCleanup.deleted,
                              total: dnssecState.value.orphanCleanup.total,
                            })}
                          </Fragment>
                        ) : (
                          <Fragment>
                            {t('uiAdmin1.rootDomains.dnssec.cleanupDone', {
                              deleted: dnssecState.value.orphanCleanup.deleted,
                              total: dnssecState.value.orphanCleanup.total,
                              errors: dnssecState.value.orphanCleanup.errors?.length || 0,
                            })}
                          </Fragment>
                        )}
                      </span>
                    ) : null}
                  </div>
                  {orphans.value.zones.length > 0 ? (
                    <div className="y-inset max-h-32 overflow-auto p-3 font-mono text-xs leading-5 text-y-muted">
                      {orphans.value.zones.slice(0, 200).join(', ')}
                      {orphans.value.zones.length > 200 ? (
                        <span className="text-y-faint">
                          {t('uiAdmin1.rootDomains.dnssec.more', {
                            count: orphans.value.zones.length - 200,
                          })}
                        </span>
                      ) : null}
                    </div>
                  ) : null}
                  {dnssecState.value.orphanCleanup &&
                  !dnssecState.value.orphanCleanup.running &&
                  dnssecState.value.orphanCleanup.errors?.length ? (
                    <div className="y-inset max-h-32 space-y-1 overflow-auto p-3">
                      {(dnssecState.value.orphanCleanup.errors ?? []).map((e, i) => (
                        <p key={i} className="break-all font-mono text-xs text-y-danger-text">
                          {e}
                        </p>
                      ))}
                    </div>
                  ) : null}
                </div>
              </div>
            )}
            <div className="modal-action">
              <button
                type="button"
                onClick={closeDNSSEC}
                className="btn btn-ghost"
              >
                {t('common.close')}
              </button>
            </div>
          </div>
          <form method="dialog" className="modal-backdrop">
            <button
              type="button"
              onClick={closeDNSSEC}
            >
              {t('common.close')}
            </button>
          </form>
        </dialog>
      </div>
    </>
  )
})
