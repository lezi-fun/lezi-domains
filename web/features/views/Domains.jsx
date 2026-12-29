'use client'

import PluginConnection from './PluginConnection'
import { HostedDomainDetails } from '@/components/external-domains'
import { useHostedInventory } from '@/lib/hosted-domains'
import { useUi } from '@/components/providers'
import { confirmDialog } from '@/features/confirm'

import { SharedText, useDomainPreview } from '@/components/shared-element'
import { isLifetime } from '@/lib/api'
import { LifetimeLabel } from '@/components/lifetime-label'

import { Fragment, useEffect, useRef } from 'react'
import Link from '@/components/route-link'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import {
  useBox,
  derived,
  useMount,
  useWatch,
  toNumber,
  useRoute,
  useRouter,
  useI18n,
  useCurrency,
  useToast,
  useAuthStore,
  useSiteConfigStore,
  Dynamic,
} from '@/features/hooks'
import {
  Plus,
  Search,
  Info,
  TriangleAlert,
  RefreshCw,
  Ellipsis,
  Server,
  Activity,
  ChartColumn,
  ArrowLeftRight,
  Trash2,
  Copy,
  Eye,
  EyeOff,
  ExternalLink,
  X,
  Check,
  CircleCheck,
  Globe,
  Network,
  Lock,
  ShieldCheck,
  Bug,
  ChevronLeft,
  ChevronRight,
  SquareArrowOutUpRight,
} from 'lucide-react'
import StatusDot from '../components/ui/StatusDot'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
import axios from '../utils/axios'
import { formatDate as formatDateUtil, formatDateTime, daysUntilExpiry, addYears } from '../utils/time'
import { DOCS_PATH } from '../config/links'
import { DnsEditor as DnsRecords } from '@/components/dns-editor'
import { Dnssec as DnssecCard } from '@/components/dnssec'

function DomainTitle({ domain }) {
  return <span className="y-domain break-anywhere text-2xl leading-8 tracking-[-0.02em]">
    <SharedText name={`domain-${domain.id}`}>{domain.full_domain}</SharedText>{domain.root_domain?.provider_name && <small className="ml-1 text-sm font-normal text-y-muted">· {domain.root_domain.provider_name}</small>}
  </span>
}

export default function Domains() {
  const { session } = useUi()
  return <DomainPortfolio key={session?.user?.id ?? 'guest'} />
}

const DomainPortfolio = observer(function DomainPortfolio() {
  const route = useRoute()
  const router = useRouter()
  const { t, te, locale } = useI18n()
  const { config, session, t: tr } = useUi()
  const hosted = useHostedInventory(!!session?.signedIn)
  const registeredError = useBox(false)
  const removedHosted = useBox([])
  const defaultNS = domain => domain?.root_domain?.dns_plugin_id
    ? readNS(domain.root_domain.nameservers) : readNS(config?.default_nameservers)
  const toast = useToast()
  const { formatPrice } = useCurrency()
  const siteConfig = useSiteConfigStore()

  // 确保加载站点配置

  // FOSSBilling 是否启用
  const fossbillingEnabled = derived(() => siteConfig.fossbilling?.enabled || false)
  const fetched = useBox([])
  const loading = useBox(true)
  const previous = useDomainPreview(loading.value ? undefined : fetched.value)
  const initialId = useBox(route.query.d || previous?.[0]?.id)
  const previewing = loading.value && !fetched.value.length && Boolean(previous?.length)
  const domains = derived(() => [...(previewing ? previous : fetched.value), ...hosted.rows.filter(d => !removedHosted.value.includes(d.id))])
  const waiting = loading.value || hosted.loading
  const connectEnabled = hosted.data?.enabled ?? config?.allow_external_domains
  const submitting = useBox(false)

  // Modal states
  const showNSModal = useBox(false)
  const showRenewModal = useBox(false)
  const showTransferModal = useBox(false)
  const showSyncModal = useBox(false)
  const showScanDetailsModal = useBox(false)
  const showHealthDetailsModal = useBox(false)
  const showDeleteModal = useBox(false)
  const deleteTargetDomain = useBox(null)
  const deleteConfirmInput = useBox('')
  const deleting = useBox(false)
  const showSuspendedInfoModal = useBox(false)
  const suspendedInfoDomain = useBox(null)
  const selectedDomain = useBox(null)

  // NS modification (modal)
  const nameservers = useBox(['', ''])
  const useCustomNS = useBox(false)

  // Inline DNS mode (reference segmented control)
  const recordCounts = useBox({})
  const segOverride = useBox(null) // null = follow the domain's saved state, 'custom' = show NS editor
  // null = follow the domain's saved state, 'custom' = show NS editor
  const inlineNS = useBox(['', ''])
  const nsSwitching = useBox(false)

  // Renew
  const renewYears = useBox(1)
  const renewIsLifetime = useBox(false)
  const renewCouponCode = useBox('')
  const renewCouponApplying = useBox(false)
  const renewCouponApplied = useBox(false)
  const renewCouponError = useBox('')
  const renewPriceData = useBox(null)

  // Transfer
  const transferTarget = useBox('')

  // FOSSBilling Sync
  const syncInProgress = useBox(false)
  const syncForm = useBox({
    fossbilling_url: '',
    fossbilling_api_key: '',
  })
  const syncResult = useBox(null)

  // Scan Details
  const scanRecords = useBox([])
  const scanLoading = useBox(false)
  const scanPage = useBox(1)
  const scanPageSize = useBox(10)
  const scanTotalPages = useBox(1)

  // CyberPanel Hosting
  const cpAccounts = useBox([])
  const cpServers = useBox([])
  const cpServersLoading = useBox(false)
  const cpSelectedServer = useBox(null)
  const showCpModal = useBox(false)
  const showCpDeleteConfirm = useBox(false)
  const cpModalDomain = useBox(null)
  const cpSubmitting = useBox(false)
  const cpFormError = useBox('')
  const cpCredentials = useBox(null) // { cp_username, cp_password, login_url }
  // { cp_username, cp_password, login_url }
  const cpCredentialsLoading = useBox(false)
  const showCpPassword = useBox(false)
  const cpAccountByDomain = derived(() => {
    const map = {}
    for (const acc of cpAccounts.value) {
      if (acc.status !== 'terminated') {
        map[acc.domain_id] = acc
      }
    }
    return map
  })
  const closeCpModal = () => {
    showCpModal.value = false
    cpCredentials.value = null
    showCpPassword.value = false
  }
  const fetchCpAccounts = async () => {
    try {
      const res = await axios.get('/api/cyberpanel/accounts')
      cpAccounts.value = res.data.accounts || []
    } catch (e) {
      // silently ignore — feature may not be configured
    }
  }
  const fetchCpServers = async () => {
    cpServersLoading.value = true
    try {
      const res = await axios.get('/api/cyberpanel/servers')
      cpServers.value = res.data.servers || []
      // 预选默认可用的第一个服务器
      const first = cpServers.value.find((s) => s.available)
      cpSelectedServer.value = first ? first.id : null
    } catch (e) {
      cpServers.value = []
    } finally {
      cpServersLoading.value = false
    }
  }
  const openCpHosting = (domain) => {
    cpModalDomain.value = domain
    cpFormError.value = ''
    cpCredentials.value = null
    showCpModal.value = true
    // 如果还没有账号，加载服务器列表
    if (!cpAccountByDomain.value[domain.id]) {
      fetchCpServers()
    }
  }
  const createCpAccount = async () => {
    cpSubmitting.value = true
    cpFormError.value = ''
    try {
      await axios.post('/api/cyberpanel/accounts', {
        domain_id: cpModalDomain.value.id,
        server_id: cpSelectedServer.value || undefined,
      })
      toast.success(t('domains.cpHostingCreated'))
      closeCpModal()
      await fetchCpAccounts()
    } catch (e) {
      cpFormError.value = e.response?.data?.error || 'Failed'
    } finally {
      cpSubmitting.value = false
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
  const fetchCpCredentials = async (acc) => {
    if (cpCredentials.value) {
      // 已加载，仅切换显示/隐藏
      showCpPassword.value = !showCpPassword.value
      return
    }
    cpCredentialsLoading.value = true
    try {
      const res = await axios.get(`/api/cyberpanel/accounts/${acc.id}/autologin`)
      const { username, password, login_url } = res.data
      cpCredentials.value = {
        cp_username: username,
        cp_password: password,
        login_url,
      }
      showCpPassword.value = true
    } catch (e) {
      toast.error(e.response?.data?.error || 'Failed to fetch credentials')
    } finally {
      cpCredentialsLoading.value = false
    }
  }
  const openCpPanel = async (acc) => {
    cpCredentialsLoading.value = true
    try {
      // 若已缓存凭据直接复用，否则请求
      let creds = cpCredentials.value
      if (!creds) {
        const res = await axios.get(`/api/cyberpanel/accounts/${acc.id}/autologin`)
        const { username, password, login_url } = res.data
        creds = {
          cp_username: username,
          cp_password: password,
          login_url,
        }
        cpCredentials.value = creds
        showCpPassword.value = true
      }
      cpFormLogin(creds.cp_username, creds.cp_password, creds.login_url)
    } catch (e) {
      toast.error(e.response?.data?.error || 'Failed to auto-login')
    } finally {
      cpCredentialsLoading.value = false
    }
  }
  const copyText = (text) => {
    navigator.clipboard.writeText(text).then(() => {
      toast.success(t('common.copied') || 'Copied!')
    })
  }
  const confirmDeleteCpAccount = () => {
    showCpDeleteConfirm.value = true
  }
  const deleteCpAccount = async () => {
    const acc = cpAccountByDomain.value[cpModalDomain.value?.id]
    if (!acc) return
    cpSubmitting.value = true
    try {
      await axios.delete(`/api/cyberpanel/accounts/${acc.id}`)
      toast.success(t('domains.cpHostingDeleted'))
      showCpDeleteConfirm.value = false
      closeCpModal()
      await fetchCpAccounts()
    } catch (e) {
      toast.error(e.response?.data?.error || 'Failed')
    } finally {
      cpSubmitting.value = false
    }
  }

  // Watch renewYears changes to reset coupon
  useWatch(renewYears, () => {
    // Reset coupon state when years change
    renewCouponApplied.value = false
    renewCouponError.value = ''
    renewPriceData.value = null
  })

  // Watch renewIsLifetime changes to reset coupon
  useWatch(renewIsLifetime, () => {
    // Reset coupon state when lifetime toggle changes
    renewCouponApplied.value = false
    renewCouponError.value = ''
    renewPriceData.value = null
  })
  useMount(async () => {
    await fetchDomains()
    await fetchCpAccounts()
  })
  const fetchDomains = async () => {
    loading.value = true
    registeredError.value = false
    try {
      const response = await axios.get('/api/domains')
      fetched.value = response.data.domains ?? []
    } catch (error) {
      registeredError.value = true
    } finally {
      loading.value = false
    }
  }

  // Selection is kept in the URL (?d=<id>) so reloads and bookmarks restore it.
  const selected = derived(() => {
    const list = domains.value
    if (!list.length) return null
    const q = route.query.d
    return q ? list.find(d => String(d.id) === q) || null : (loading.value && !previewing ? null : list[0])
  })
  // Until the API confirms ownership, only draw the list and the heading.
  const activeDomain = derived(() => previewing || selected.value?.hosted ? null : selected.value)
  // Only an explicit selection changes the URL. A late response must not
  // replace a navigation already in flight. This is local state, no RSC fetch.
  const detailsRef = useRef(null)
  const shouldFocus = useRef(Boolean(route.query.d))
  const focusDetails = () => {
    if (!window.matchMedia('(max-width: 1023px)').matches || !detailsRef.current) return
    detailsRef.current.focus({preventScroll:true})
    detailsRef.current.scrollIntoView({block:'start'})
  }
  const selectedKey = selected.value?.id
  useEffect(() => {
    if (!selectedKey || previewing || !shouldFocus.current || !detailsRef.current) return
    shouldFocus.current = false
    focusDetails()
  }, [selectedKey, previewing])
  const selectDomain = (domain) => {
    const url = new URL(window.location.href)
    if (url.searchParams.get('d') === String(domain.id)) { focusDetails(); return }
    shouldFocus.current = true
    url.searchParams.set('d', String(domain.id))
    url.searchParams.delete('setup')
    window.history.replaceState(null, '', url)
  }
  function readNS(raw) {
    try {
      const list = typeof raw === 'string' ? JSON.parse(raw) : raw
      return Array.isArray(list) ? list.filter(ns => typeof ns === 'string' && ns.trim()) : []
    } catch { return [] }
  }
  function parseNameservers(domain) {
    // Editing defaults starts from the full, current list. Keep existing
    // custom sets independent and never mutate the shared site configuration.
    const current = domain?.use_default_nameservers ? defaultNS(domain) : []
    if (current.length) return current
    const saved = readNS(domain?.nameservers)
    return saved.length ? saved : ['', '']
  }

  // Reset the inline DNS-mode editor whenever the selection (or its saved state) changes.
  useWatch(
    activeDomain,
    (d, prev) => {
      if (!d) return
      if (!prev || prev.id !== d.id || prev.use_default_nameservers !== d.use_default_nameservers) {
        segOverride.value = null
        inlineNS.value = parseNameservers(d)
      }
    },
    {
      immediate: true,
    },
  )
  const isCustomMode = derived(() => {
    const d = activeDomain.value
    if (!d) return false
    if (segOverride.value) return segOverride.value === 'custom'
    return !d.use_default_nameservers
  })
  const setMode = async (mode) => {
    const d = activeDomain.value
    if (!d) return
    if (mode === 'custom') {
      segOverride.value = 'custom'
      inlineNS.value = parseNameservers(d)
    } else if (d.use_default_nameservers) {
      segOverride.value = null
    } else if (
      await confirmDialog(
        t('app2.domains.confirmDefaultNS', {
          domain: d.full_domain,
        }),
      )
    ) {
      switchToDefaultNS(d)
    }
  }
  const showNameserverFailure = async (error) => {
    const code = error.response?.data?.code
    if (['domain_cleanup_unconfirmed', 'delegation_unconfirmed', 'parent_acknowledged_child_sync_pending'].includes(code)) {
      // Re-read only: a timeout or a failed child cleanup can follow a real
      // parent update. Retrying the write automatically may cause damage.
      await fetchDomains()
      toast.warning(t(`uiDomains.${code}`))
    } else {
      toast.error(error.response?.data?.error || 'Failed to update nameservers')
    }
  }
  const switchToDefaultNS = async (domain) => {
    nsSwitching.value = true
    try {
      await axios.put(`/api/domains/${domain.id}/nameservers`, {
        use_default_nameservers: true,
      }, { timeout: 60000 })
      toast.success('Nameservers updated successfully')
      segOverride.value = null
      await fetchDomains()
    } catch (error) {
      await showNameserverFailure(error)
    } finally {
      nsSwitching.value = false
    }
  }
  const saveInlineNS = async () => {
    const d = activeDomain.value
    if (!d) return
    const nsToSave = inlineNS.value.filter((ns) => ns.trim() !== '')
    if (nsToSave.length === 0) {
      toast.warning('Please add at least one nameserver')
      return
    }
    nsSwitching.value = true
    try {
      await axios.put(`/api/domains/${d.id}/nameservers`, {
        nameservers: nsToSave,
      }, { timeout: 60000 })
      toast.success('Nameservers updated successfully')
      await fetchDomains()
    } catch (error) {
      await showNameserverFailure(error)
    } finally {
      nsSwitching.value = false
    }
  }
  const getStatusTone = (status) => {
    switch (status) {
      case 'active':
        return 'ok'
      case 'expired':
      case 'abuse':
        return 'danger'
      case 'suspended':
        return 'warn'
      case 'pending':
        return 'info'
      default:
        return 'muted'
    }
  }
  const statusLabel = (status) => (te(`uiDomains.status.${status}`) ? t(`uiDomains.status.${status}`) : status)
  const statusTextClass = (status) =>
    ({
      active: 'text-y-faint',
      expired: 'text-y-danger-text',
      abuse: 'text-y-danger-text',
      suspended: 'text-y-warn',
      pending: 'text-y-info',
    })[status] || 'text-y-faint'

  // The glowing dot marks names that are live: custom NS, or synced/known to have records.
  const dotActive = (domain) => {
    if (domain.hosted) return domain.hosted.state === 'ready'
    if (domain.status !== 'active' || domain.dns_reconciliation) return false
    if (!domain.use_default_nameservers) return true
    const n = recordCounts.value[domain.id]
    if (n !== undefined) return n > 0
    return !!domain.dns_synced
  }
  const listStatus = (domain) => {
    if (domain.hosted) return domain.hosted.state === 'ready' ? tr('外部托管', 'Hosted DNS') : domain.hosted.state==='deleting' ? tr('删除待确认','Removal pending') : tr('待确认', 'Pending import')
    if (domain.status !== 'active') return statusLabel(domain.status)
    if (domain.dns_reconciliation) return t('uiDomains.dnsReview')
    if (!domain.use_default_nameservers) return t('app2.domains.segCustom')
    const n = recordCounts.value[domain.id]
    if (n === 0) return t('uiDomains.noRecordsShort')
    return statusLabel('active')
  }
  const formatDate = (dateString) => {
    return formatDateUtil(dateString)
  }
  const getDaysUntilExpiry = (expiryDate) => {
    return daysUntilExpiry(expiryDate)
  }
  const getDaysUntilDeletion = (firstFailedAt) => {
    if (!firstFailedAt) return null
    const now = new Date()
    const failedDate = new Date(firstFailedAt)
    const daysSinceFailure = Math.floor((now - failedDate) / (1000 * 60 * 60 * 24))
    return 30 - daysSinceFailure
  }
  // SSL 无效独立倒计时：30 天暂停解析 / 90 天删除
  const getSSLDaysSince = (firstSSLFailedAt) => {
    if (!firstSSLFailedAt) return null
    return Math.floor((new Date() - new Date(firstSSLFailedAt)) / (1000 * 60 * 60 * 24))
  }
  const isUsingDefaultNS = (domain) => {
    return domain.use_default_nameservers
  }

  // Nameserver Management (modal)
  const openModifyNS = (domain) => {
    selectedDomain.value = domain

    nameservers.value = parseNameservers(domain)
    useCustomNS.value = !domain.use_default_nameservers
    showNSModal.value = true
  }
  const addNameserver = () => {
    nameservers.value.push('')
  }
  const removeNameserver = (index) => {
    nameservers.value.splice(index, 1)
  }
  const saveNameservers = async () => {
    let nsToSave = []
    if (useCustomNS.value) {
      // Use custom nameservers
      nsToSave = nameservers.value.filter((ns) => ns.trim() !== '')
      if (nsToSave.length === 0) {
        toast.warning('Please add at least one nameserver')
        return
      }
    }
    submitting.value = true
    try {
      await axios.put(`/api/domains/${selectedDomain.value.id}/nameservers`,
        useCustomNS.value ? { nameservers: nsToSave } : { use_default_nameservers: true }, { timeout: 60000 })
      toast.success('Nameservers updated successfully')
      closeNSModal()
      await fetchDomains()
    } catch (error) {
      await showNameserverFailure(error)
    } finally {
      submitting.value = false
    }
  }
  const closeNSModal = () => {
    showNSModal.value = false
    selectedDomain.value = null
    nameservers.value = ['', '']
    useCustomNS.value = false
  }

  // Renew Domain
  const openRenew = (domain) => {
    selectedDomain.value = domain
    renewYears.value = 1
    renewIsLifetime.value = false
    showRenewModal.value = true
  }
  const calculateNewExpiry = (currentExpiry, years) => {
    if (renewIsLifetime.value) {
      return t('domains.permanentDomain')
    }
    const newDate = addYears(currentExpiry, years)
    return formatDate(newDate)
  }
  const calculateRenewPrice = () => {
    if (!selectedDomain.value?.root_domain) return 0
    if (renewIsLifetime.value) {
      return selectedDomain.value.root_domain.lifetime_price || 0
    }
    return (selectedDomain.value.root_domain.price_per_year || 0) * renewYears.value
  }
  const renewDomain = async () => {
    submitting.value = true
    try {
      const payload = {
        years: renewIsLifetime.value ? 0 : renewYears.value,
        is_lifetime: renewIsLifetime.value,
      }

      // 添加优惠券参数（如果有）
      if (renewCouponCode.value && renewCouponCode.value.trim() !== '') {
        payload.coupon_code = renewCouponCode.value.trim()
      }
      const response = await axios.post(`/api/domains/${selectedDomain.value.id}/renew`, payload)

      // 如果返回了订单ID，说明创建了订单（付费域名）
      if (response.data.order_id) {
        const orderId = response.data.order_id
        const finalPrice = response.data.final_price || 0

        // 如果后端已经处理为免费订单（requires_payment: false），直接跳转成功页
        // 后端在检测到 finalPrice < 0.01 时会自动完成续费
        if (!response.data.requires_payment || finalPrice < 0.01) {
          router.push(`/payment/success?order_id=${orderId}`)
          return
        }

        // 在支付页选择支付方式，而不是直接提交旧通道。
        router.push(`/payment/checkout?order_id=${orderId}`)
      } else {
        // 免费域名直接续费成功（没有创建订单）
        if (renewIsLifetime.value) {
          toast.success('Domain renewed for lifetime')
        } else {
          toast.success(`Domain renewed for ${renewYears.value} year(s)`)
        }
        closeRenewModal()
        await fetchDomains()
      }
    } catch (error) {
      toast.error(error.response?.data?.error || t('domains.renewFailed'))
    } finally {
      submitting.value = false
    }
  }
  const closeRenewModal = () => {
    showRenewModal.value = false
    selectedDomain.value = null
    renewYears.value = 1
    renewIsLifetime.value = false
    renewCouponCode.value = ''
    renewCouponApplied.value = false
    renewCouponError.value = ''
    renewCouponApplying.value = false
    renewPriceData.value = null
  }

  // 辅助函数：将错误消息中的 RFC3339 时间转换为本地时间
  const convertTimeInErrorMessage = (message) => {
    if (!message) return message

    // 匹配 RFC3339 格式的时间字符串，如 "2026-02-17T00:00:00Z" 或 "2026-02-17T00:00:00+08:00"
    const rfc3339Pattern = /(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2}))/g
    return message.replace(rfc3339Pattern, (match) => {
      try {
        const date = new Date(match)
        return date.toLocaleString(locale.value)
      } catch (e) {
        return match
      }
    })
  }
  const applyRenewCoupon = async () => {
    if (!renewCouponCode.value || !selectedDomain.value) return
    // MEETLEZIDOMAIN 仅限新注册，续费不可叠加（后端同样拦截）
    if (renewCouponCode.value.trim().toUpperCase() === 'MEETLEZIDOMAIN') {
      renewCouponApplied.value = false
      renewPriceData.value = null
      renewCouponError.value = '优惠码 MEETLEZIDOMAIN 仅限新注册使用，不能用于域名续费叠加'
      return
    }
    renewCouponApplying.value = true
    renewCouponError.value = ''
    renewCouponApplied.value = false
    try {
      const response = await axios.post('/api/orders/calculate', {
        root_domain_id: selectedDomain.value.root_domain_id,
        years: renewIsLifetime.value ? 0 : renewYears.value,
        is_lifetime: renewIsLifetime.value,
        coupon_code: renewCouponCode.value,
      })
      renewPriceData.value = response.data
      if (response.data.coupon_applied) {
        renewCouponApplied.value = true
        toast.success(t('coupon.applySuccess'))
      } else if (response.data.coupon_error) {
        // 使用后端返回的详细错误信息，并转换时间为本地时间
        renewCouponError.value = convertTimeInErrorMessage(response.data.coupon_error)
      } else {
        renewCouponError.value = t('domains.cannotApplyToRenewal')
      }
    } catch (error) {
      const errorMsg = error.response?.data?.error || t('coupon.applyFailed')
      renewCouponError.value = convertTimeInErrorMessage(errorMsg)
      renewPriceData.value = null
    } finally {
      renewCouponApplying.value = false
    }
  }

  // Transfer Domain
  const openTransfer = (domain) => {
    selectedDomain.value = domain
    transferTarget.value = ''
    showTransferModal.value = true
  }
  const transferDomain = async () => {
    if (!transferTarget.value.trim()) {
      toast.warning(t('domains.transferRecipientRequired'))
      return
    }
    if (
      !await confirmDialog(
        t('domains.confirmTransfer', {
          domain: selectedDomain.value.full_domain,
          target: transferTarget.value,
        }),
      )
    ) {
      return
    }
    submitting.value = true
    try {
      await axios.post(`/api/domains/${selectedDomain.value.id}/transfer`, {
        target: transferTarget.value,
      })
      toast.success(t('domains.transferSuccess'))
      closeTransferModal()
      await fetchDomains()
    } catch (error) {
      toast.error(error.response?.data?.error || t('domains.transferFailed'))
    } finally {
      submitting.value = false
    }
  }
  const closeTransferModal = () => {
    showTransferModal.value = false
    selectedDomain.value = null
    transferTarget.value = ''
  }

  // Suspended Info
  const openSuspendedInfo = (domain) => {
    suspendedInfoDomain.value = domain
    showSuspendedInfoModal.value = true
  }

  // Delete Domain
  const confirmDelete = (domain) => {
    deleteTargetDomain.value = domain
    deleteConfirmInput.value = ''
    showDeleteModal.value = true
  }
  const executeDelete = async () => {
    if (deleting.value) return
    if (deleteConfirmInput.value !== deleteTargetDomain.value?.full_domain) return
    deleting.value = true
    try {
      await axios.delete(`/api/domains/${deleteTargetDomain.value.id}`)
      showDeleteModal.value = false
      toast.success(t('domains.deleteSuccess'))
      await fetchDomains()
    } catch (error) {
      toast.error(error.response?.data?.error || t('domains.deleteFailed'))
    } finally {
      deleting.value = false
    }
  }

  // FOSSBilling Sync
  const openSyncModal = () => {
    // 使用配置中的默认 URL（如果有）
    syncForm.value = {
      fossbilling_url: siteConfig.fossbilling?.url || '',
      fossbilling_api_key: '',
    }
    syncResult.value = null
    showSyncModal.value = true
  }
  const syncFromFOSSBilling = async () => {
    // 验证必填字段
    if (!syncForm.value.fossbilling_url && !siteConfig.fossbilling?.url) {
      toast.warning('Please enter FOSSBilling server URL')
      return
    }
    if (!syncForm.value.fossbilling_api_key) {
      toast.warning('Please enter FOSSBilling API Key')
      return
    }
    syncInProgress.value = true
    syncResult.value = null
    try {
      const response = await axios.post('/api/user/sync-from-fossbilling', syncForm.value)
      syncResult.value = response.data
      if (response.data.synced_count > 0) {
        toast.success(`Successfully synced ${response.data.synced_count} domain(s)`)
        // Refresh domain list after sync
        await fetchDomains()
      } else {
        toast.info('No new domains to sync')
      }
    } catch (error) {
      toast.error(error.response?.data?.error || 'Failed to sync from FOSSBilling')
      syncResult.value = {
        message: 'Sync failed',
        error_count: 1,
        synced_count: 0,
        existing_count: 0,
        skipped_count: 0,
        details: [error.response?.data?.error || 'An error occurred during sync'],
      }
    } finally {
      syncInProgress.value = false
    }
  }
  const closeSyncModal = () => {
    if (syncInProgress.value) {
      return
    }
    showSyncModal.value = false
    syncForm.value = {
      fossbilling_url: '',
      fossbilling_api_key: '',
    }
    syncResult.value = null
  }

  // Health Details
  const viewHealthDetails = (domain) => {
    selectedDomain.value = domain
    showHealthDetailsModal.value = true
  }
  const closeHealthDetailsModal = () => {
    showHealthDetailsModal.value = false
    selectedDomain.value = null
  }

  // Scan Details
  const viewScanDetails = async (domain) => {
    selectedDomain.value = domain
    showScanDetailsModal.value = true
    scanPage.value = 1
    await fetchScanRecords()
  }
  const fetchScanRecords = async () => {
    if (!selectedDomain.value) return
    scanLoading.value = true
    try {
      const response = await axios.get(`/api/domain-scans/${selectedDomain.value.id}`, {
        params: {
          page: scanPage.value,
          page_size: scanPageSize.value,
        },
      })
      scanRecords.value = response.data.scans || []
      scanTotalPages.value = response.data.total_pages || 1
    } catch (error) {
      toast.error('Failed to load scan records')
      scanRecords.value = []
    } finally {
      scanLoading.value = false
    }
  }
  const changeScanPage = async (page) => {
    if (page < 1 || page > scanTotalPages.value) return
    scanPage.value = page
    await fetchScanRecords()
  }
  const closeScanDetailsModal = () => {
    showScanDetailsModal.value = false
    selectedDomain.value = null
    scanRecords.value = []
    scanPage.value = 1
    scanTotalPages.value = 1
  }

  // Badge helper functions for scan status
  const getHealthBadgeClass = (status) => {
    switch (status?.toLowerCase()) {
      case 'healthy':
        return 'y-chip-mint'
      case 'degraded':
        return 'y-chip-warn'
      case 'down':
        return 'y-chip-danger'
      default:
        return 'y-chip'
    }
  }
  const getSafeBrowsingBadgeClass = (status) => {
    switch (status?.toLowerCase()) {
      case 'safe':
        return 'y-chip-mint'
      case 'unsafe':
        return 'y-chip-danger'
      default:
        return 'y-chip'
    }
  }
  const getVirusTotalBadgeClass = (status) => {
    switch (status?.toLowerCase()) {
      case 'clean':
        return 'y-chip-mint'
      case 'malicious':
        return 'y-chip-danger'
      case 'suspicious':
        return 'y-chip-warn'
      default:
        return 'y-chip'
    }
  }
  const getUptimeClass = (percentage) => {
    if (!percentage && percentage !== 0) return 'text-y-faint'
    if (percentage >= 99) return 'text-y-mint-text'
    if (percentage >= 95) return 'text-y-text'
    if (percentage >= 90) return 'text-y-warn'
    return 'text-y-danger-text'
  }
  const getScanStatusBadgeClass = (status) => {
    switch (status?.toLowerCase()) {
      case 'completed':
        return 'y-chip-mint'
      case 'failed':
      case 'threat_detected':
        return 'y-chip-danger'
      case 'quota_exceeded':
        return 'y-chip-warn'
      default:
        return 'y-chip'
    }
  }
  const getStatusBadgeClass = (status) => {
    switch (status?.toLowerCase()) {
      case 'ok':
      case 'valid':
        return 'y-chip-mint'
      case 'error':
      case 'invalid':
        return 'y-chip-danger'
      default:
        return 'y-chip'
    }
  }
  const visibleScanPages = derived(() => {
    const pages = []
    const total = scanTotalPages.value
    const current = scanPage.value
    if (total <= 7) {
      for (let i = 1; i <= total; i++) {
        pages.push(i)
      }
    } else {
      pages.push(1)
      if (current > 3) pages.push('...')
      const start = Math.max(2, current - 1)
      const end = Math.min(total - 1, current + 1)
      for (let i = start; i <= end; i++) {
        if (!pages.includes(i)) {
          pages.push(i)
        }
      }
      if (current < total - 2) pages.push('...')
      pages.push(total)
    }
    return pages
  })

  // Presentation helpers
  const authStore = useAuthStore()
  const siteName = derived(() => siteConfig.siteName || '乐子Domain')
  const domainQuota = derived(() => {
    const q = authStore.user?.domain_quota
    return typeof q === 'number' ? q : null
  })
  const slotsLeft = derived(() =>
    domainQuota.value === null || registeredError.value || loading.value ? null : Math.max(0, domainQuota.value - fetched.value.length),
  )
  const quotaPercent = derived(() => {
    if (!domainQuota.value || registeredError.value || loading.value) return null
    return Math.min(100, Math.round((fetched.value.length / domainQuota.value) * 100))
  })
  const isRestricted = (domain) => domain.status === 'suspended' || domain.status === 'abuse'
  const isExpiringSoon = (domain) => !domain.hosted && !isLifetime(domain) && domain.status === 'active' && getDaysUntilExpiry(domain.expires_at) <= 30
  const hasDeletionNotice = (domain) =>
    !!domain.first_failed_at && getDaysUntilDeletion(domain.first_failed_at) !== null
  const hasSSLNotice = (domain) => !!domain.first_ssl_failed_at
  const needsAttention = (domain) =>
    domain.hosted ? domain.hosted.state !== 'ready' : domain.status !== 'active' || hasDeletionNotice(domain) || hasSSLNotice(domain) || isExpiringSoon(domain)
  const expiringCount = derived(() => domains.value.filter(isExpiringSoon).length)
  const attentionCount = derived(() => domains.value.filter(needsAttention).length)
  const searchQuery = useBox('')
  const statusFilter = useBox('all')
  const filterOptions = derived(() => [
    {
      key: 'all',
      label: t('uiDomains.filterAll'),
      count: domains.value.length,
    },
    {
      key: 'active',
      label: t('uiDomains.filterActive'),
      count: domains.value.filter(d => d.status === 'active' || d.status === 'hosted_ready').length,
    },
    {
      key: 'attention',
      label: t('uiDomains.filterAttention'),
      count: attentionCount.value,
    },
  ])
  const clearFilters = () => {
    searchQuery.value = ''
    statusFilter.value = 'all'
  }
  const rowNotices = (domain) => {
    const notices = []
    if (domain.status === 'abuse') {
      notices.push({
        key: 'abuse',
        tone: 'danger',
        text: t('domains.abuseNotice'),
      })
    }
    if (hasSSLNotice(domain) && !hasDeletionNotice(domain)) {
      const sslDays = getSSLDaysSince(domain.first_ssl_failed_at)
      if (domain.status === 'suspended') {
        notices.push({
          key: 'ssl',
          tone: 'danger',
          text: t('domains.sslInvalidSuspendedNotice', { days: Math.max(0, 90 - sslDays) }),
        })
      } else {
        notices.push({
          key: 'ssl',
          tone: 30 - sslDays <= 3 ? 'danger' : 'warn',
          text: t('domains.sslInvalidNotice', { days: Math.max(0, 30 - sslDays) }),
        })
      }
    }
    if (hasDeletionNotice(domain)) {
      const days = getDaysUntilDeletion(domain.first_failed_at)
      notices.push({
        key: 'deletion',
        tone: days <= 3 ? 'danger' : 'warn',
        text:
          days <= 0
            ? t('domains.pendingDeletionSoonNotice')
            : t('domains.pendingDeletionNotice', {
                days,
              }),
      })
    }
    return notices
  }
  const activeNotices = derived(() => (activeDomain.value ? rowNotices(activeDomain.value) : []))
  const rows = derived(() => {
    const q = searchQuery.value.trim().toLowerCase()
    return domains.value
      .filter((d) => {
        if (statusFilter.value === 'active' && d.status !== 'active' && d.status !== 'hosted_ready') return false
        if (statusFilter.value === 'attention' && !needsAttention(d)) return false
        return !q || (d.full_domain || '').toLowerCase().includes(q)
      })
      .map((domain) => ({
        domain,
        notices: rowNotices(domain),
      }))
  })
  const menuItems = (domain) => {
    const items = [
      {
        key: 'ns',
        label: t('domains.modifyNameservers'),
        icon: Server,
        action: () => openModifyNS(domain),
      },
    ]
    if (cpAccountByDomain.value[domain.id]) {
      items.push({
        key: 'cp',
        label: t('domains.cpHostingTitle'),
        icon: Globe,
        action: () => openCpHosting(domain),
      })
    }
    if (domain.scan_summary) {
      items.push(
        {
          key: 'health',
          label: t('domains.healthDetails'),
          icon: Activity,
          action: () => viewHealthDetails(domain),
        },
        {
          key: 'scans',
          label: t('domains.scanDetails'),
          icon: ChartColumn,
          action: () => viewScanDetails(domain),
        },
      )
    }
    if (domain.can_transfer !== false) items.push(
      {
        key: 'transfer',
        label: t('domains.transferDomainTitle'),
        icon: ArrowLeftRight,
        action: () => openTransfer(domain),
      },
    )
    items.push(
      {
        key: 'delete',
        label: t('admin.delete'),
        icon: Trash2,
        danger: true,
        divider: true,
        action: () => confirmDelete(domain),
      },
    )
    return items
  }

  // DaisyUI dropdowns stay open while focus is inside them, so drop focus before acting.
  const runMenuItem = (item) => {
    document.activeElement?.blur()
    item.action()
  }
  const healthLabel = (status) => {
    const key = status?.toLowerCase()
    if (key && te(`uiDomains.health.${key}`)) return t(`uiDomains.health.${key}`)
    return status || t('uiDomains.health.unknown')
  }
  const healthChecks = derived(() => {
    const s = selectedDomain.value?.scan_summary
    if (!s) return []
    return [
      {
        key: 'http',
        icon: Globe,
        title: t('domains.httpStatus'),
        desc: t('domains.httpStatusDesc'),
        value: s.http_status,
        cls: getStatusBadgeClass(s.http_status),
      },
      {
        key: 'dns',
        icon: Network,
        title: t('domains.dnsStatus'),
        desc: t('domains.dnsStatusDesc'),
        value: s.dns_status,
        cls: getStatusBadgeClass(s.dns_status),
      },
      {
        key: 'ssl',
        icon: Lock,
        title: t('domains.sslStatus'),
        desc: t('domains.sslStatusDesc'),
        value: s.ssl_status,
        cls: getStatusBadgeClass(s.ssl_status),
      },
      {
        key: 'safe',
        icon: ShieldCheck,
        title: t('domains.safeBrowsingStatus'),
        desc: t('domains.safeBrowsingStatusDesc'),
        value: s.safe_browsing_status,
        cls: getSafeBrowsingBadgeClass(s.safe_browsing_status),
      },
      {
        key: 'vt',
        icon: Bug,
        title: t('domains.virusTotalStatus'),
        desc: t('domains.virusTotalStatusDesc'),
        value: s.virustotal_status,
        cls: getVirusTotalBadgeClass(s.virustotal_status),
      },
    ]
  })
  const cpStatusChip = (status) =>
    ({
      active: 'y-chip-mint',
      pending: 'y-chip-info',
      suspended: 'y-chip-warn',
      terminated: 'y-chip-danger',
    })[status] || 'y-chip'
  const cpStatusLabel = (status) => {
    const key = {
      active: 'cpHostingActive',
      pending: 'cpHostingPending',
      suspended: 'cpHostingSuspended',
      terminated: 'cpHostingTerminated',
    }[status]
    return key ? t(`domains.${key}`) : status
  }
  return (
    <>
      <div>
        <div className="y-page-wide">
          {(registeredError.value || hosted.error) && <div role="alert" className="feedback error mb-4">
            {registeredError.value ? tr('注册域名暂时无法加载。','Registered domains could not be loaded.') : ''} {hosted.error ? tr('托管域名暂时无法加载。','Hosted domains could not be loaded.') : ''}
            <button type="button" className="text-button" onClick={() => {if(registeredError.value) void fetchDomains(); if(hosted.error) hosted.reload()}}>{tr('重试','Retry')}</button>
          </div>}
          {waiting && !domains.value.length ? (
            <div className="domain-layout flex flex-col gap-8 lg:flex-row lg:items-start" role="status" aria-label={t('uiDomains.loading')}>
              <aside className="flex w-full flex-col gap-4 lg:w-80 lg:shrink-0">
                <h1 className="text-[26px] font-semibold leading-8 tracking-[-0.03em] text-y-text">
                  {t('app2.domains.title')}
                </h1>
                <div className="y-panel p-4" aria-hidden><div className="pending-rows" /></div>
              </aside>
              <div className="y-panel flex-1 p-6" aria-hidden><div className="pending-rows" /></div>
            </div>
          ) : domains.value.length === 0 && (registeredError.value || hosted.error) ? null : domains.value.length === 0 ? (
            <section className="y-panel">
              <EmptyState
                title={t('app2.domains.emptyDetailTitle')}
                description={t('app2.domains.emptyDetailDesc')}
              >
                <Link href="/" className="btn btn-primary gap-1.5">
                  <Plus size={16} strokeWidth={1.5} /> {t('app2.domains.newSubdomain')}
                </Link>
                {connectEnabled && <Link href="/external-domains" className="btn btn-outline">{tr('接入外部域名','Connect an external domain')}</Link>}
              </EmptyState>
            </section>
          ) : (
            <main className="domain-layout flex flex-col gap-8 lg:flex-row lg:items-start">
              <aside id="domain-picker" tabIndex={-1} inert={previewing} className="flex w-full flex-col gap-4 lg:w-80 lg:shrink-0">
                <h1 className="text-[26px] font-semibold leading-8 tracking-[-0.03em] text-y-text">
                  {t('app2.domains.title')}
                </h1>
                <div className="flex flex-col gap-2">
                  <label className="input input-bordered input-sm flex w-full items-center gap-2">
                    <Search size={14} strokeWidth={1.5} className="shrink-0 text-y-faint" />
                    <input
                      type="search"
                      placeholder={t('uiDomains.searchPlaceholder')}
                      aria-label={t('uiDomains.searchLabel')}
                      autoComplete="off"
                      autoCapitalize="off"
                      spellCheck="false"
                      value={searchQuery.value ?? ''}
                      onChange={($event) => {
                        searchQuery.value = $event.currentTarget.value
                      }}
                      className="min-w-0 grow bg-transparent font-mono text-[13px]"
                    />
                  </label>
                  <div
                    role="tablist"
                    aria-label={t('uiDomains.filterLabel')}
                    className="tabs tabs-boxed tabs-sm w-full"
                  >
                    {(filterOptions.value ?? []).map((opt) => (
                      <button
                        key={opt.key}
                        type="button"
                        role="tab"
                        aria-selected={statusFilter.value === opt.key}
                        onClick={($event) => {
                          statusFilter.value = opt.key
                        }}
                        className={clsx('tab flex-1 gap-1', {
                          'tab-active': statusFilter.value === opt.key,
                        })}
                      >
                        {opt.label} <span className="font-mono text-[11px] text-y-faint">{opt.count}</span>
                      </button>
                    ))}
                  </div>
                </div>
                <div
                  role="list"
                  aria-label={t('app2.domains.listLabel')}
                  className="y-panel flex flex-col gap-0.5 p-1.5"
                >
                  {rows.value.length === 0 ? (
                    <div className="px-4 py-8 text-center">
                      <p className="text-sm text-y-muted">{t('uiDomains.noMatchTitle')}</p>
                      <button
                        type="button"
                        onClick={clearFilters}
                        className="btn btn-ghost btn-sm mt-2"
                      >
                        {t('uiDomains.clearFilters')}
                      </button>
                    </div>
                  ) : null}
                  {(rows.value ?? []).map((row) => (
                    <button
                      key={row.domain.id}
                      type="button"
                      role="listitem"
                      aria-pressed={
                        selected.value && row.domain.id === selected.value.id ? 'true' : 'false'
                      }
                      onClick={($event) => {
                        selectDomain(row.domain)
                      }}
                      className={clsx(
                        'flex min-h-11 w-full items-center gap-2.5 rounded-md px-3 py-2 text-left transition-colors hover:bg-y-surface-2',
                        {
                          'bg-y-surface-2': selected.value && row.domain.id === selected.value.id,
                        },
                      )}
                    >
                      <span
                        aria-hidden="true"
                        className={clsx(
                          'h-[7px] w-[7px] shrink-0 rounded-full',
                          dotActive(row.domain) ? 'y-dot-live' : 'bg-y-faint',
                        )}
                      />
                      <span
                        className={clsx(
                          'min-w-0 flex-1 truncate font-mono text-[13px] leading-5',
                          isRestricted(row.domain) ? 'text-y-muted' : 'text-y-text',
                        )}
                      >
                        {row.domain.full_domain}{row.domain.root_domain?.provider_name && <small className="ml-1 text-y-muted">· {row.domain.root_domain.provider_name}</small>}
                      </span>
                      <span
                        className={clsx(
                          'whitespace-nowrap text-xs',
                          row.domain.status === 'active' ? 'text-y-faint' : statusTextClass(row.domain.status),
                        )}
                      >
                        {listStatus(row.domain)}
                      </span>
                    </button>
                  ))}
                </div>
                <div className="y-panel flex flex-col gap-2.5 p-4">
                  <div className="flex items-baseline justify-between text-[13px] text-y-muted">
                    <span>{t('app2.domains.usage')}</span>
                    <span className="font-mono text-y-text">
                      {registeredError.value || loading.value ? '—' : fetched.value.length}
                      {domainQuota.value !== null ? (
                        <span className="text-y-faint"> / {domainQuota.value}</span>
                      ) : null}
                    </span>
                  </div>
                  {quotaPercent.value !== null ? (
                    <div
                      role="img"
                      aria-label={t('app2.domains.usageAria', {
                        used: fetched.value.length,
                        quota: domainQuota.value,
                      })}
                      className="h-1.5 overflow-hidden rounded-full bg-y-surface-2"
                    >
                      <div
                        style={{
                          width: quotaPercent.value + '%',
                        }}
                        className="h-full rounded-full bg-y-mint transition-[width] duration-300"
                      />
                    </div>
                  ) : null}
                  {slotsLeft.value !== null && slotsLeft.value === 0 ? (
                    <p className="text-xs leading-5 text-y-warn">{t('app2.domains.quotaFull')}</p>
                  ) : null}
                  {expiringCount.value > 0 ? (
                    <p className="text-xs text-y-faint">
                      {t('app2.domains.expiringCount', {
                        n: expiringCount.value,
                      })}
                    </p>
                  ) : null}
                  {attentionCount.value > 0 ? (
                    <p className="text-xs text-y-faint">
                      {t('app2.domains.attentionCount', attentionCount.value)}
                    </p>
                  ) : null}
                </div>
                <Link href="/" className="btn btn-primary w-full gap-1.5 portfolio-register-action">
                  <Plus size={16} strokeWidth={1.5} /> {t('app2.domains.newSubdomain')}
                </Link>
                {connectEnabled && <Link href="/external-domains" className="btn btn-outline btn-sm w-full portfolio-connect-action">{tr('接入外部域名','Connect an external domain')}</Link>}
                {fossbillingEnabled.value ? (
                  <button
                    type="button"
                    onClick={openSyncModal}
                    className="btn btn-outline btn-sm w-full gap-1.5"
                  >
                    <ArrowLeftRight size={14} strokeWidth={1.5} /> {t('uiDomains.syncTitle')}
                  </button>
                ) : null}
              </aside>
              {selected.value?.hosted ? (
                <section key={selected.value.id} ref={detailsRef} tabIndex={-1} className="domain-detail flex min-w-0 flex-1 flex-col gap-5">
                  <button type="button" className="text-button self-start lg:hidden" onClick={()=>{const list=document.getElementById('domain-picker');list?.focus({preventScroll:true});list?.scrollIntoView({block:'start'})}}>{tr('返回域名列表','Back to domain list')}</button>
                  <HostedDomainDetails zone={selected.value.hosted} enabled={Boolean(connectEnabled)} onRefresh={hosted.reload}
                    onRemoved={id=>{const key='hosted-'+id;removedHosted.value=[...removedHosted.value,key];hosted.reload();const url=new URL(window.location.href);if(url.searchParams.get('d')===key){url.searchParams.delete('d');url.searchParams.delete('setup');window.history.replaceState(null,'',url)}toast?.success?.(tr('已删除托管区','Hosted zone removed'))}} />
                </section>
              ) : !selected.value ? (
                <p className="y-panel p-5 flex-1" role="status">{waiting ? tr('正在读取域名…','Loading domain…') : tr('没有找到这个域名，请从列表选择。','Domain not found. Choose one from the list.')}</p>
              ) : previewing ? (
                <section className="min-w-0 flex-1" role="status" aria-label={t('uiDomains.loading')}>
                  <div className="domain-heading">
                    <div className="flex min-w-0 items-center gap-2.5">
                      <DomainTitle domain={selected.value} />
                      <span className="w-[18px] shrink-0" aria-hidden />
                    </div>
                    <div className="invisible flex items-center gap-2" aria-hidden>
                      {!isLifetime(selected.value) && <span className="btn btn-outline btn-sm gap-1.5">
                        <RefreshCw size={14} strokeWidth={1.5} /> {t('app2.domains.renew')}
                      </span>}
                      <span className="h-[38px] w-[38px]" />
                    </div>
                  </div>
                  <div className="pending-rows mt-5" aria-hidden />
                </section>
              ) : activeDomain.value ? (
                <section key={activeDomain.value.id} ref={detailsRef} tabIndex={-1} className="domain-detail flex min-w-0 flex-1 flex-col gap-5"
                  data-previewed={previous?.length && initialId.value === activeDomain.value.id ? '' : undefined}>
                  <div className="domain-heading">
                    <div className="flex min-w-0 items-center gap-2.5">
                      <DomainTitle domain={activeDomain.value} />
                      <a
                        href={'https://' + activeDomain.value.full_domain}
                        target="_blank"
                        rel="noopener"
                        aria-label={t('app2.domains.openSite', {
                          domain: activeDomain.value.full_domain,
                        })}
                        className="inline-flex shrink-0 text-y-faint transition-colors hover:text-y-text"
                      >
                        <SquareArrowOutUpRight size={18} strokeWidth={1.5} />
                      </a>
                    </div>
                    <div className="flex items-center gap-2">
                      {!isLifetime(activeDomain.value) && <button
                        type="button"
                        onClick={($event) => {
                          openRenew(activeDomain.value)
                        }}
                        className="btn btn-outline btn-sm gap-1.5"
                      >
                        <RefreshCw size={14} strokeWidth={1.5} /> {t('app2.domains.renew')}
                      </button>}
                      <div className="dropdown dropdown-end">
                        <div
                          tabIndex="0"
                          role="button"
                          title={t('uiDomains.moreActions')}
                          aria-label={t('app2.domains.actions')}
                          className="btn btn-ghost btn-sm btn-square"
                        >
                          <Ellipsis size={16} strokeWidth={1.5} />
                        </div>
                        <ul tabIndex="0" className="dropdown-content menu z-20 mt-1 w-56 rounded-md p-1.5">
                          {(menuItems(activeDomain.value) ?? []).map((item) => (
                            <Fragment key={item.key}>
                              {item.divider ? (
                                <li
                                  role="separator"
                                  className="pointer-events-none my-1 border-t border-y-line"
                                />
                              ) : null}
                              <li>
                                <button
                                  type="button"
                                  onClick={($event) => {
                                    runMenuItem(item)
                                  }}
                                  className={clsx(
                                    'flex items-center gap-2.5 rounded-sm px-3 py-2 text-sm hover:bg-y-surface-2',
                                    item.danger ? 'text-y-danger-text' : 'text-y-text',
                                  )}
                                >
                                  <Dynamic
                                    as={item.icon}
                                    size={16}
                                    strokeWidth={1.5}
                                    className={clsx(item.danger ? '' : 'text-y-faint')}
                                  />{' '}
                                  {item.label}
                                </button>
                              </li>
                            </Fragment>
                          ))}
                        </ul>
                      </div>
                    </div>
                    <p className="text-[13px] text-y-faint">
                      {t('app2.domains.claimed', {
                        date: formatDate(activeDomain.value.registered_at),
                      })}{' '}
                      ·{' '}
                      {activeDomain.value.use_default_nameservers
                        ? t('app2.domains.dnsFeok', {
                            site: siteName.value,
                          })
                        : t('app2.domains.dnsCustom')}{' '}
                      ·{' '}
                      {isLifetime(activeDomain.value) ? <LifetimeLabel /> : t('app2.domains.expires', {
                        date: formatDate(activeDomain.value.expires_at),
                      })}
                    </p>
                  </div>
                  <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                    {activeDomain.value.status === 'suspended' ? (
                      <button
                        type="button"
                        title={t('uiDomains.viewSuspension')}
                        onClick={($event) => {
                          openSuspendedInfo(activeDomain.value)
                        }}
                        className="inline-flex items-center gap-1.5 rounded-sm hover:underline"
                      >
                        <StatusDot
                          tone={getStatusTone(activeDomain.value.status)}
                          label={statusLabel(activeDomain.value.status)}
                        />
                        <Info size={14} strokeWidth={1.5} className="text-y-faint" />
                      </button>
                    ) : (
                      <StatusDot
                        tone={getStatusTone(activeDomain.value.status)}
                        label={statusLabel(activeDomain.value.status)}
                      />
                    )}
                    {activeDomain.value.dns_reconciliation ? (
                      <span className="inline-flex items-center gap-1.5 text-sm text-y-warn">
                        <TriangleAlert size={15} aria-hidden="true" />
                        {t(`uiDomains.${activeDomain.value.dns_reconciliation}`)}
                      </span>
                    ) : activeDomain.value.dns_synced ? (
                      <StatusDot tone="ok" label={t('uiDomains.synced')} />
                    ) : (
                      <span className="inline-flex items-center gap-1.5 text-sm text-y-muted">
                        <span className="loading loading-spinner loading-xs" />
                        {t('uiDomains.notSynced')}
                      </span>
                    )}
                    {isExpiringSoon(activeDomain.value) ? (
                      <span className="y-chip-warn !py-0 font-mono text-[11px]">
                        {t('uiDomains.daysLeft', {
                          n: getDaysUntilExpiry(activeDomain.value.expires_at),
                        })}
                      </span>
                    ) : null}
                    {activeDomain.value.scan_summary ? (
                      <Fragment>
                        <button
                          type="button"
                          onClick={($event) => {
                            viewHealthDetails(activeDomain.value)
                          }}
                          className={clsx(getHealthBadgeClass(activeDomain.value.scan_summary.overall_health))}
                        >
                          {healthLabel(activeDomain.value.scan_summary.overall_health)}
                        </button>
                        <button
                          type="button"
                          title={t('domains.scanDetails')}
                          aria-label={t('domains.scanDetails')}
                          onClick={($event) => {
                            viewScanDetails(activeDomain.value)
                          }}
                          className="btn btn-ghost btn-xs btn-square text-y-faint"
                        >
                          <ChartColumn size={14} strokeWidth={1.5} />
                        </button>
                      </Fragment>
                    ) : null}
                  </div>
                  {activeNotices.value.length ? (
                    <div className="space-y-1.5">
                      {(activeNotices.value ?? []).map((notice) => (
                        <p
                          key={notice.key}
                          className={clsx(
                            'flex items-start gap-2 text-xs leading-5',
                            notice.tone === 'danger' ? 'text-y-danger-text' : 'text-y-warn',
                          )}
                        >
                          <TriangleAlert size={14} strokeWidth={1.5} className="mt-0.5 shrink-0" />
                          <span>{notice.text}</span>
                        </p>
                      ))}
                    </div>
                  ) : null}
                  <div
                    role="group"
                    aria-label={t('app2.domains.dnsMode')}
                    className="y-seg self-start"
                  >
                    <button
                      type="button"
                      aria-pressed={!isCustomMode.value ? 'true' : 'false'}
                      disabled={nsSwitching.value}
                      onClick={($event) => {
                        setMode('feok')
                      }}
                    >
                      {t('app2.domains.segFeok', {
                        site: siteName.value,
                      })}
                    </button>
                    <button
                      type="button"
                      aria-pressed={isCustomMode.value ? 'true' : 'false'}
                      disabled={nsSwitching.value}
                      onClick={($event) => {
                        setMode('custom')
                      }}
                    >
                      {t('app2.domains.segCustom')}
                    </button>
                  </div>
                  {isCustomMode.value ? (
                    <section className="y-panel flex flex-col gap-4 p-5 sm:p-6">
                      <h2 className="text-lg font-semibold leading-[26px] text-y-text">
                        {t('app2.ns.customTitle')}
                      </h2>
                      <p className="text-sm text-y-muted">
                        {activeDomain.value.use_default_nameservers
                          ? t('app2.ns.customDescDelegate', {
                              site: siteName.value,
                            })
                          : t('app2.ns.customDescActive')}
                      </p>
                      <PluginConnection key={activeDomain.value.id} domain={activeDomain.value} onApplied={async () => {
                        segOverride.value = null
                        await fetchDomains()
                        inlineNS.value = parseNameservers(activeDomain.value)
                      }} />
                      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                        {(inlineNS.value ?? []).map((ns, index) => (
                          <label key={index} className="y-field text-[13px] text-y-muted">
                            {t('app2.ns.nameserver', {
                              n: index + 1,
                            })}{' '}
                            <span className="flex gap-2">
                              <input
                                type="text"
                                placeholder={t('uiDomains.nsPlaceholder', {
                                  n: index + 1,
                                })}
                                aria-label={t('app2.ns.nameserver', {
                                  n: index + 1,
                                })}
                                autoComplete="off"
                                autoCapitalize="off"
                                spellCheck="false"
                                value={inlineNS.value[index] ?? ''}
                                onChange={($event) => {
                                  inlineNS.value[index] = $event.currentTarget.value
                                }}
                                className="input input-bordered min-w-0 flex-1 font-mono text-sm"
                              />
                              {inlineNS.value.length > 1 ? (
                                <button
                                  type="button"
                                  title={t('uiDomains.nsRemove')}
                                  aria-label={t('uiDomains.nsRemove')}
                                  onClick={($event) => {
                                    inlineNS.value.splice(index, 1)
                                  }}
                                  className="btn btn-ghost btn-square shrink-0 text-y-danger-text"
                                >
                                  <X size={16} strokeWidth={1.5} />
                                </button>
                              ) : null}
                            </span>
                          </label>
                        ))}
                      </div>
                      <div className="flex flex-wrap items-center gap-2">
                        <button
                          type="button"
                          disabled={nsSwitching.value}
                          onClick={saveInlineNS}
                          className="btn btn-primary"
                        >
                          {nsSwitching.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                          {t('app2.ns.save')}
                        </button>
                        <button
                          type="button"
                          onClick={($event) => {
                            inlineNS.value.push('')
                          }}
                          className="btn btn-ghost btn-sm gap-1.5"
                        >
                          <Plus size={16} strokeWidth={1.5} /> {t('uiDomains.nsAdd')}
                        </button>
                      </div>
                      {!activeDomain.value.use_default_nameservers ? (
                        <p className="text-xs text-y-faint">
                          {t('app2.ns.defaultLabel', {
                            site: siteName.value,
                          })}
                          : <span className="font-mono">{defaultNS(activeDomain.value).join(', ')}</span>
                        </p>
                      ) : null}
                    </section>
                  ) : (
                    <Fragment>
                      <DnsRecords key={activeDomain.value.id}
                        domainId={activeDomain.value.id}
                        onCount={($event) => {
                          ;((n) => (recordCounts.value[activeDomain.value.id] = n))($event)
                        }}
                      />
                      <DnssecCard key={"ds-" + activeDomain.value.id} domainId={activeDomain.value.id} />
                      <p className="text-[13px] text-y-faint">
                        {t('app2.domains.liveNote')} {t('app2.domains.guides')}{' '}
                        <Link href={DOCS_PATH} className="text-y-mint-text hover:underline">
                          {t('shell.docs')}
                        </Link>
                      </p>
                    </Fragment>
                  )}
                </section>
              ) : null}
            </main>
          )}
        </div>
        <dialog
          inert={!showCpModal.value} aria-hidden={!showCpModal.value}
          className={clsx({
            modal: true,
            'modal-open': showCpModal.value,
          })}
        >
          {cpModalDomain.value ? (
            <div className="modal-box max-w-lg">
              <h3 className="text-lg font-semibold text-y-text">{t('domains.cpHostingTitle')}</h3>
              <p className="y-domain mt-1 text-sm !font-normal !text-y-muted">
                {cpModalDomain.value.full_domain}
              </p>
              {cpAccountByDomain.value[cpModalDomain.value.id] ? (
                <div className="mt-5 space-y-4">
                  <div className="grid grid-cols-2 gap-3">
                    <div className="y-inset px-4 py-3">
                      <p className="y-label">{t('domains.cpHostingStatus')}</p>
                      <span
                        className={clsx(
                          'mt-2',
                          cpStatusChip(cpAccountByDomain.value[cpModalDomain.value.id].status),
                        )}
                      >
                        {cpStatusLabel(cpAccountByDomain.value[cpModalDomain.value.id].status)}
                      </span>
                    </div>
                    <div className="y-inset px-4 py-3">
                      <p className="y-label">{t('domains.cpHostingServer')}</p>
                      <p className="mt-2 text-sm font-medium text-y-text">
                        {cpAccountByDomain.value[cpModalDomain.value.id].server?.name || '—'}
                      </p>
                    </div>
                    <div className="y-inset col-span-2 px-4 py-3">
                      <p className="y-label">{t('domains.cpHostingUsername')}</p>
                      <div className="mt-1.5 flex items-center justify-between gap-2">
                        <p className="break-all font-mono text-sm font-medium text-y-text">
                          {cpAccountByDomain.value[cpModalDomain.value.id].cp_username}
                        </p>
                        <button
                          type="button"
                          title={t('uiDomains.copy')}
                          aria-label={t('uiDomains.copy')}
                          onClick={($event) => {
                            copyText(cpAccountByDomain.value[cpModalDomain.value.id].cp_username)
                          }}
                          className="btn btn-ghost btn-xs btn-square"
                        >
                          <Copy size={14} strokeWidth={1.5} />
                        </button>
                      </div>
                    </div>
                    <div className="y-inset col-span-2 px-4 py-3">
                      <p className="y-label">{t('domains.cpHostingPassword')}</p>
                      <div className="mt-1.5 flex items-center justify-between gap-2">
                        <p
                          className={
                            'min-w-0 flex-1 break-all font-mono text-sm font-medium tracking-wider text-y-text'
                          }
                        >
                          {cpCredentials.value ? (
                            <span>{showCpPassword.value ? cpCredentials.value.cp_password : '••••••••'}</span>
                          ) : (
                            <span className="font-sans text-xs font-normal tracking-normal text-y-faint">
                              {t('domains.cpPasswordHidden')}
                            </span>
                          )}
                        </p>
                        <div className="flex shrink-0 gap-1">
                          <button
                            type="button"
                            disabled={cpCredentialsLoading.value}
                            onClick={($event) => {
                              fetchCpCredentials(cpAccountByDomain.value[cpModalDomain.value.id])
                            }}
                            className="btn btn-ghost btn-xs gap-1"
                          >
                            {cpCredentialsLoading.value ? (
                              <span className="loading loading-spinner loading-xs" />
                            ) : !cpCredentials.value ? (
                              <Fragment>
                                <Eye size={14} strokeWidth={1.5} />
                                {t('domains.cpPasswordShow')}
                              </Fragment>
                            ) : (
                              <Fragment>
                                {showCpPassword.value ? (
                                  <EyeOff size={14} strokeWidth={1.5} />
                                ) : (
                                  <Eye size={14} strokeWidth={1.5} />
                                )}{' '}
                                {showCpPassword.value
                                  ? t('domains.cpPasswordHide')
                                  : t('domains.cpPasswordShow')}
                              </Fragment>
                            )}
                          </button>
                          {cpCredentials.value ? (
                            <button
                              type="button"
                              title={t('uiDomains.copy')}
                              aria-label={t('uiDomains.copy')}
                              onClick={($event) => {
                                copyText(cpCredentials.value.cp_password)
                              }}
                              className="btn btn-ghost btn-xs btn-square"
                            >
                              <Copy size={14} strokeWidth={1.5} />
                            </button>
                          ) : null}
                        </div>
                      </div>
                    </div>
                  </div>
                  {cpAccountByDomain.value[cpModalDomain.value.id].error_msg ? (
                    <div className="alert alert-warning items-start text-sm">
                      <TriangleAlert size={16} strokeWidth={1.5} className="mt-0.5 shrink-0" />
                      <span>{cpAccountByDomain.value[cpModalDomain.value.id].error_msg}</span>
                    </div>
                  ) : null}
                  <div className="modal-action flex-wrap gap-2">
                    <button
                      type="button"
                      onClick={closeCpModal}
                      className="btn btn-ghost"
                    >
                      {t('common.close')}
                    </button>
                    <button
                      type="button"
                      disabled={cpSubmitting.value}
                      onClick={confirmDeleteCpAccount}
                      className="btn btn-outline text-y-danger-text"
                    >
                      {cpSubmitting.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                      {t('domains.cpHostingDelete')}
                    </button>
                    <button
                      type="button"
                      disabled={cpCredentialsLoading.value}
                      onClick={($event) => {
                        openCpPanel(cpAccountByDomain.value[cpModalDomain.value.id])
                      }}
                      className="btn btn-primary gap-1.5"
                    >
                      {cpCredentialsLoading.value ? (
                        <span className="loading loading-spinner loading-sm" />
                      ) : (
                        <ExternalLink size={16} strokeWidth={1.5} />
                      )}{' '}
                      {t('domains.cpHostingOpenPanel')}
                    </button>
                  </div>
                </div>
              ) : (
                <div className="mt-5 space-y-4">
                  <p className="text-sm text-y-muted">{t('domains.cpHostingApply')}</p>
                  {cpServersLoading.value ? (
                    <YLoader size={28} />
                  ) : cpServers.value.length === 0 ? (
                    <p className="y-inset px-4 py-6 text-center text-sm text-y-muted">
                      {t('domains.cpNoServersAvailable')}
                    </p>
                  ) : (
                    <div className="space-y-2">
                      <p className="y-field-label">{t('domains.cpHostingChooseServer')}</p>
                      {(cpServers.value ?? []).map((srv) => (
                        <label
                          key={srv.id}
                          onClick={($event) => {
                            srv.available && (cpSelectedServer.value = srv.id)
                          }}
                          className={clsx(
                            'flex items-center gap-3 rounded-md border px-4 py-3 transition-colors',
                            [
                              !srv.available
                                ? 'cursor-not-allowed border-y-line text-y-faint'
                                : cpSelectedServer.value === srv.id
                                  ? 'y-mint-soft cursor-pointer'
                                  : 'cursor-pointer border-y-line hover:border-y-line-strong hover:bg-y-surface-2',
                            ],
                          )}
                        >
                          <input
                            type="radio"
                            value={srv.id}
                            disabled={!srv.available}
                            checked={cpSelectedServer.value === srv.id}
                            onChange={($event) => {
                              cpSelectedServer.value = srv.id
                            }}
                            className="radio radio-primary radio-sm"
                          />
                          <div className="min-w-0 flex-1">
                            <p
                              className={clsx(
                                'text-sm font-medium',
                                srv.available ? 'text-y-text' : 'text-y-faint',
                              )}
                            >
                              {srv.name}
                            </p>
                            <p className="font-mono text-xs text-y-faint">
                              {srv.current_accounts} / {srv.max_accounts === 0 ? '∞' : srv.max_accounts}{' '}
                              {t('domains.cpAccountsUsed')}
                            </p>
                          </div>
                          {!srv.available ? (
                            <span className="y-chip-danger">{t('domains.cpServerFull')}</span>
                          ) : null}
                        </label>
                      ))}
                    </div>
                  )}
                  {cpFormError.value ? (
                    <div className="alert alert-error text-sm">{cpFormError.value}</div>
                  ) : null}
                  <div className="modal-action">
                    <button
                      type="button"
                      onClick={closeCpModal}
                      className="btn btn-ghost"
                    >
                      {t('common.cancel')}
                    </button>
                    <button
                      type="button"
                      disabled={cpSubmitting.value || !cpSelectedServer.value || cpServers.value.length === 0}
                      onClick={createCpAccount}
                      className="btn btn-primary"
                    >
                      {cpSubmitting.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                      {t('domains.cpApplyHosting')}
                    </button>
                  </div>
                </div>
              )}
            </div>
          ) : null}
          <form
            method="dialog"
            onClick={closeCpModal}
            className="modal-backdrop"
          />
        </dialog>
        <dialog
          inert={!showCpDeleteConfirm.value} aria-hidden={!showCpDeleteConfirm.value}
          className={clsx({
            modal: true,
            'modal-open': showCpDeleteConfirm.value,
          })}
        >
          <div className="modal-box max-w-md">
            <h3 className="text-lg font-semibold text-y-text">{t('domains.cpHostingDelete')}</h3>
            <p className="mt-2 text-sm leading-6 text-y-muted">{t('domains.cpHostingDeleteConfirm')}</p>
            <div className="modal-action">
              <button
                type="button"
                onClick={($event) => {
                  showCpDeleteConfirm.value = false
                }}
                className="btn btn-ghost"
              >
                {t('common.cancel')}
              </button>
              <button
                type="button"
                disabled={cpSubmitting.value}
                onClick={deleteCpAccount}
                className="btn btn-error"
              >
                {cpSubmitting.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                {t('admin.delete')}
              </button>
            </div>
          </div>
        </dialog>
        <dialog
          inert={!showNSModal.value} aria-hidden={!showNSModal.value}
          className={clsx({
            modal: true,
            'modal-open': showNSModal.value,
          })}
        >
          {selectedDomain.value ? (
            <div className="modal-box max-w-lg">
              <h3 className="text-lg font-semibold text-y-text">{t('domains.modifyNameservers')}</h3>
              <p className="mt-1 text-sm text-y-muted">
                {t('domains.domain')}:{' '}
                <span className="y-domain">{selectedDomain.value.full_domain}</span>
              </p>
              <label
                className="mt-5 flex cursor-pointer items-start gap-3 rounded-md border border-y-line px-4 py-3"
              >
                <input
                  type="checkbox"
                  checked={Boolean(useCustomNS.value)}
                  onChange={($event) => {
                    useCustomNS.value = $event.currentTarget.checked
                  }}
                  className="toggle toggle-primary toggle-sm mt-0.5"
                />
                <span className="min-w-0">
                  <span className="block text-sm font-medium text-y-text">
                    {t('uiDomains.nsUseCustom')}
                  </span>
                  <span className="mt-0.5 block text-xs leading-5 text-y-faint">
                    {t('uiDomains.nsUseCustomHint')}
                  </span>
                </span>
              </label>
              {!useCustomNS.value ? (
                <div className="mt-5 y-field">
                  <span className="y-field-label">{t('uiDomains.nsDefaultLabel')}</span>
                  <div className="space-y-2">
                    {defaultNS(selectedDomain.value).map(
                      (ns, index) => (
                        <input
                          key={index}
                          value={ns}
                          type="text"
                          readOnly={true}
                          disabled={true}
                          className="input input-bordered w-full font-mono text-sm text-y-muted"
                        />
                      ),
                    )}
                  </div>
                </div>
              ) : (
                <div className="mt-5 y-field">
                  <PluginConnection domain={selectedDomain.value} onApplied={() => { closeNSModal(); fetchDomains() }} />
                  <span className="y-field-label">{t('uiDomains.nsCustomLabel')}</span>
                  <div className="space-y-2">
                    {(nameservers.value ?? []).map((ns, index) => (
                      <div key={index} className="flex gap-2">
                        <input
                          type="text"
                          placeholder={t('uiDomains.nsPlaceholder', {
                            n: index + 1,
                          })}
                          aria-label={t('uiDomains.nsPlaceholder', {
                            n: index + 1,
                          })}
                          autoComplete="off"
                          autoCapitalize="off"
                          spellCheck="false"
                          value={nameservers.value[index] ?? ''}
                          onChange={($event) => {
                            nameservers.value[index] = $event.currentTarget.value
                          }}
                          className="input input-bordered min-w-0 flex-1 font-mono text-sm"
                        />
                        {nameservers.value.length > 1 ? (
                          <button
                            type="button"
                            title={t('uiDomains.nsRemove')}
                            aria-label={t('uiDomains.nsRemove')}
                            onClick={($event) => {
                              removeNameserver(index)
                            }}
                            className="btn btn-ghost btn-square text-y-danger-text"
                          >
                            <X size={16} strokeWidth={1.5} />
                          </button>
                        ) : null}
                      </div>
                    ))}
                  </div>
                  <div>
                    <button
                      type="button"
                      onClick={addNameserver}
                      className="btn btn-ghost btn-sm gap-1.5"
                    >
                      <Plus size={16} strokeWidth={1.5} /> {t('uiDomains.nsAdd')}
                    </button>
                  </div>
                </div>
              )}
              <div className="modal-action">
                <button
                  type="button"
                  onClick={closeNSModal}
                  className="btn btn-ghost"
                >
                  {t('common.cancel')}
                </button>
                <button
                  type="button"
                  disabled={submitting.value}
                  onClick={saveNameservers}
                  className="btn btn-primary"
                >
                  {submitting.value ? (
                    <span className="loading loading-spinner loading-sm" />
                  ) : (
                    <span>{t('common.save')}</span>
                  )}
                </button>
              </div>
            </div>
          ) : null}
          <form method="dialog" className="modal-backdrop">
            <button
              type="button"
              onClick={closeNSModal}
            >
              close
            </button>
          </form>
        </dialog>
        <dialog
          inert={!showRenewModal.value} aria-hidden={!showRenewModal.value}
          className={clsx({
            modal: true,
            'modal-open': showRenewModal.value,
          })}
        >
          {selectedDomain.value ? (
            <div className="modal-box max-w-lg">
              <h3 className="text-lg font-semibold text-y-text">{t('domains.renewDomainTitle')}</h3>
              <p className="mt-1 text-sm text-y-muted">
                {t('domains.domain')}:{' '}
                <span className="y-domain">{selectedDomain.value.full_domain}</span>
              </p>
              <div className="mt-5 grid grid-cols-2 gap-3">
                <div className="y-inset px-4 py-3">
                  <p className="y-label">{t('domains.currentExpiration')}</p>
                  <p className="mt-1.5 font-mono text-sm text-y-text">
                    {formatDate(selectedDomain.value.expires_at)}
                  </p>
                </div>
                <div className="y-mint-soft rounded-md border px-4 py-3">
                  <p className="y-label">{t('domains.newExpiration')}</p>
                  <p className="mt-1.5 font-mono text-sm text-y-mint-text">
                    {calculateNewExpiry(selectedDomain.value.expires_at, renewYears.value)}
                  </p>
                </div>
              </div>
              <div className="mt-5 y-field">
                <div className="flex items-baseline justify-between gap-3">
                  <span className="y-field-label">{t('domains.renewalPeriod')}</span>
                  <span className="font-mono text-sm text-y-text">
                    {t('domains.yearCount', {
                      count: renewYears.value,
                    })}
                  </span>
                </div>
                <input
                  type="range"
                  min="1"
                  max="10"
                  disabled={renewIsLifetime.value}
                  aria-label={t('domains.renewalPeriod')}
                  value={renewYears.value ?? ''}
                  onChange={($event) => {
                    renewYears.value = toNumber($event.currentTarget.value)
                  }}
                  className="range range-primary range-sm"
                />
                <div className="flex justify-between font-mono text-xs text-y-faint">
                  <span>1 {t('domains.year')}</span>
                  <span>10 {t('domains.years')}</span>
                </div>
              </div>
              {selectedDomain.value.root_domain &&
              !selectedDomain.value.root_domain.is_free &&
              selectedDomain.value.root_domain.lifetime_price ? (
                <label
                  className={
                    'mt-4 flex cursor-pointer items-start gap-3 rounded-md border border-y-line px-4 py-3'
                  }
                >
                  <input
                    type="checkbox"
                    checked={Boolean(renewIsLifetime.value)}
                    onChange={($event) => {
                      renewIsLifetime.value = $event.currentTarget.checked
                    }}
                    className="checkbox checkbox-sm mt-0.5"
                  />
                  <span className="min-w-0">
                    <span className="block text-sm font-medium text-y-text">
                      {t('domains.lifetimeRenewal')}
                    </span>
                    <span className="block text-xs text-y-faint">
                      {t('domains.lifetimeRenewalDesc')}
                    </span>
                  </span>
                </label>
              ) : null}
              {selectedDomain.value.root_domain && !selectedDomain.value.root_domain.is_free ? (
                <div className="mt-5 y-field">
                  <span className="y-field-label">
                    {t('uiDomains.couponLabel')}{' '}
                    <span className="font-normal text-y-faint">({t('uiDomains.optional')})</span>
                  </span>
                  <div className="join w-full">
                    <input
                      type="text"
                      placeholder={t('coupon.enterCode')}
                      aria-label={t('uiDomains.couponLabel')}
                      autoComplete="off"
                      autoCapitalize="off"
                      spellCheck="false"
                      value={renewCouponCode.value ?? ''}
                      onKeyUp={($event) => {
                        if ($event.key !== 'Enter') return
                        applyRenewCoupon($event)
                      }}
                      onChange={($event) => {
                        renewCouponCode.value = $event.currentTarget.value
                      }}
                      className="input input-bordered join-item min-w-0 flex-1 font-mono"
                    />
                    <button
                      type="button"
                      disabled={!renewCouponCode.value || renewCouponApplying.value}
                      onClick={applyRenewCoupon}
                      className="btn btn-outline join-item"
                    >
                      {renewCouponApplying.value ? (
                        <span className="loading loading-spinner loading-xs" />
                      ) : (
                        <span>{t('coupon.apply')}</span>
                      )}
                    </button>
                  </div>
                  {renewCouponError.value ? (
                    <p className="text-xs text-y-danger-text">{renewCouponError.value}</p>
                  ) : null}
                  {renewCouponApplied.value ? (
                    <p className="flex items-center gap-1 text-xs text-y-mint-text">
                      <Check size={14} strokeWidth={2} /> {t('order.couponApplied')}
                    </p>
                  ) : null}
                </div>
              ) : null}
              {selectedDomain.value.root_domain && !selectedDomain.value.root_domain.is_free ? (
                <div className="mt-5 y-inset space-y-2 px-4 py-4">
                  <div className="flex items-center justify-between text-sm">
                    <span className="text-y-muted">{t('order.originalPrice')}</span>
                    <span className="font-mono text-y-text">{formatPrice(calculateRenewPrice())}</span>
                  </div>
                  {renewPriceData.value && renewPriceData.value.discount_amount > 0 ? (
                    <div className="flex items-center justify-between text-sm">
                      <span className="text-y-muted">{t('order.discount')}</span>
                      <span className="font-mono text-y-mint-text">
                        -{formatPrice(renewPriceData.value.discount_amount)}
                      </span>
                    </div>
                  ) : null}
                  <div className="y-divider !my-3" />
                  <div className="flex items-center justify-between">
                    <span className="text-sm font-medium text-y-text">{t('order.finalPrice')}</span>
                    <span className="font-mono text-2xl font-medium tracking-tight text-y-text">
                      {formatPrice(
                        renewPriceData.value ? renewPriceData.value.final_price : calculateRenewPrice(),
                      )}
                    </span>
                  </div>
                </div>
              ) : null}
              <div className="modal-action">
                <button
                  type="button"
                  onClick={closeRenewModal}
                  className="btn btn-ghost"
                >
                  {t('common.cancel')}
                </button>
                <button
                  type="button"
                  disabled={submitting.value}
                  onClick={renewDomain}
                  className="btn btn-primary"
                >
                  {submitting.value ? (
                    <span className="loading loading-spinner loading-sm" />
                  ) : (
                    <span>{t('domains.renew')}</span>
                  )}
                </button>
              </div>
            </div>
          ) : null}
          <form method="dialog" className="modal-backdrop">
            <button
              type="button"
              onClick={closeRenewModal}
            >
              close
            </button>
          </form>
        </dialog>
        <dialog
          inert={!showTransferModal.value} aria-hidden={!showTransferModal.value}
          className={clsx({
            modal: true,
            'modal-open': showTransferModal.value,
          })}
        >
          {selectedDomain.value ? (
            <div className="modal-box max-w-lg">
              <h3 className="text-lg font-semibold text-y-text">{t('domains.transferDomainTitle')}</h3>
              <p className="mt-1 text-sm text-y-muted">
                {t('domains.domain')}:{' '}
                <span className="y-domain">{selectedDomain.value.full_domain}</span>
              </p>
              <div className="alert alert-warning mt-5 items-start">
                <TriangleAlert size={18} strokeWidth={1.5} className="mt-0.5 shrink-0" />
                <div>
                  <p className="text-sm font-medium">{t('uiDomains.transferWarnTitle')}</p>
                  <p className="mt-0.5 text-sm">{t('uiDomains.transferWarnDesc')}</p>
                </div>
              </div>
              <label className="mt-5 y-field">
                <span className="y-field-label">{t('uiDomains.transferTarget')}</span>
                <input
                  type="text"
                  placeholder={t('uiDomains.transferPlaceholder')}
                  autoComplete="off"
                  autoCapitalize="off"
                  spellCheck="false"
                  value={transferTarget.value ?? ''}
                  onChange={($event) => {
                    transferTarget.value = $event.currentTarget.value
                  }}
                  className="input input-bordered w-full font-mono"
                />
                <span className="y-field-hint">
                  {t('uiDomains.transferHint', {
                    site: siteName.value,
                  })}
                </span>
              </label>
              <div className="modal-action">
                <button
                  type="button"
                  onClick={closeTransferModal}
                  className="btn btn-ghost"
                >
                  {t('common.cancel')}
                </button>
                <button
                  type="button"
                  disabled={submitting.value || !transferTarget.value}
                  onClick={transferDomain}
                  className="btn btn-error"
                >
                  {submitting.value ? (
                    <span className="loading loading-spinner loading-sm" />
                  ) : (
                    <span>{t('domains.transfer')}</span>
                  )}
                </button>
              </div>
            </div>
          ) : null}
          <form method="dialog" className="modal-backdrop">
            <button
              type="button"
              onClick={closeTransferModal}
            >
              close
            </button>
          </form>
        </dialog>
        <dialog
          inert={!showSyncModal.value} aria-hidden={!showSyncModal.value}
          className={clsx({
            modal: true,
            'modal-open': showSyncModal.value,
          })}
        >
          <div className="modal-box max-w-2xl">
            <h3 className="text-lg font-semibold text-y-text">{t('uiDomains.syncTitle')}</h3>
            <p className="mt-1 text-sm text-y-muted">{t('uiDomains.syncDesc')}</p>
            <div className="mt-5 space-y-4">
              {!siteConfig.fossbilling?.url ? (
                <label className="y-field">
                  <span className="y-field-label">{t('uiDomains.syncUrl')}</span>
                  <input
                    type="text"
                    placeholder="https://your-fossbilling-server.com"
                    disabled={syncInProgress.value}
                    autoComplete="off"
                    autoCapitalize="off"
                    spellCheck="false"
                    value={syncForm.value.fossbilling_url ?? ''}
                    onChange={($event) => {
                      syncForm.value.fossbilling_url = $event.currentTarget.value
                    }}
                    className="input input-bordered w-full font-mono"
                  />
                  <span className="y-field-hint">{t('uiDomains.syncUrlHint')}</span>
                </label>
              ) : null}
              {siteConfig.fossbilling?.url ? (
                <div className="alert alert-info items-start">
                  <Info size={16} strokeWidth={1.5} className="mt-0.5 shrink-0" />
                  <span className="text-sm">
                    {t('uiDomains.syncFrom')}:{' '}
                    <span className="break-all font-mono">{siteConfig.fossbilling.url}</span>
                  </span>
                </div>
              ) : null}
              <label className="y-field">
                <span className="y-field-label">{t('uiDomains.syncKey')}</span>
                <input
                  type="text"
                  placeholder={t('uiDomains.syncKeyPlaceholder')}
                  disabled={syncInProgress.value}
                  autoComplete="off"
                  autoCapitalize="off"
                  spellCheck="false"
                  value={syncForm.value.fossbilling_api_key ?? ''}
                  onChange={($event) => {
                    syncForm.value.fossbilling_api_key = $event.currentTarget.value
                  }}
                  className="input input-bordered w-full font-mono"
                />
                <span className="y-field-hint">{t('uiDomains.syncKeyHint')}</span>
              </label>
              {syncResult.value ? (
                <div className="space-y-3">
                  <div
                    className={clsx(
                      'alert items-start',
                      syncResult.value.error_count > 0 ? 'alert-warning' : 'alert-success',
                    )}
                  >
                    {syncResult.value.error_count > 0 ? (
                      <TriangleAlert size={18} strokeWidth={1.5} className="mt-0.5 shrink-0" />
                    ) : (
                      <CircleCheck size={18} strokeWidth={1.5} className="mt-0.5 shrink-0 text-y-mint-text" />
                    )}
                    <div className="min-w-0">
                      <p className="text-sm font-medium">{syncResult.value.message}</p>
                      <p className="mt-1 flex flex-wrap gap-x-4 gap-y-1 font-mono text-xs">
                        <span>
                          {t('uiDomains.syncSynced')} {syncResult.value.synced_count}
                        </span>
                        <span>
                          {t('uiDomains.syncExisting')} {syncResult.value.existing_count}
                        </span>
                        <span>
                          {t('uiDomains.syncSkipped')} {syncResult.value.skipped_count}
                        </span>
                        <span>
                          {t('uiDomains.syncErrors')} {syncResult.value.error_count}
                        </span>
                      </p>
                    </div>
                  </div>
                  {syncResult.value.details && syncResult.value.details.length > 0 ? (
                    <div className="y-inset max-h-60 overflow-y-auto px-4 py-3">
                      <p className="y-label mb-2">{t('uiDomains.syncDetails')}</p>
                      <ul className="space-y-1 font-mono text-xs text-y-muted">
                        {(syncResult.value.details ?? []).map((detail, index) => (
                          <li key={index}>{detail}</li>
                        ))}
                      </ul>
                    </div>
                  ) : null}
                </div>
              ) : null}
            </div>
            <div className="modal-action">
              <button
                type="button"
                disabled={syncInProgress.value}
                onClick={closeSyncModal}
                className="btn btn-ghost"
              >
                {t('common.cancel')}
              </button>
              <button
                type="button"
                disabled={
                  syncInProgress.value ||
                  (!syncForm.value.fossbilling_url && !siteConfig.fossbilling?.url) ||
                  !syncForm.value.fossbilling_api_key
                }
                onClick={syncFromFOSSBilling}
                className="btn btn-primary"
              >
                {syncInProgress.value ? (
                  <span className="loading loading-spinner loading-sm" />
                ) : (
                  <span>{t('uiDomains.syncAction')}</span>
                )}
              </button>
            </div>
          </div>
          <form method="dialog" className="modal-backdrop">
            <button
              type="button"
              disabled={syncInProgress.value}
              onClick={closeSyncModal}
            >
              close
            </button>
          </form>
        </dialog>
        <dialog
          inert={!showHealthDetailsModal.value} aria-hidden={!showHealthDetailsModal.value}
          className={clsx({
            modal: true,
            'modal-open': showHealthDetailsModal.value,
          })}
        >
          {selectedDomain.value && selectedDomain.value.scan_summary ? (
            <div className="modal-box max-w-2xl">
              <h3 className="text-lg font-semibold text-y-text">{t('domains.healthDetails')}</h3>
              <p className="mt-1 text-sm text-y-muted">
                {t('domains.domain')}:{' '}
                <span className="y-domain">{selectedDomain.value.full_domain}</span>
              </p>
              <div className="mt-5 y-inset flex items-center justify-between gap-4 px-4 py-4">
                <div className="min-w-0">
                  <p className="text-sm font-medium text-y-text">{t('domains.overallHealth')}</p>
                  <p className="mt-0.5 text-xs text-y-faint">{t('domains.overallHealthDesc')}</p>
                </div>
                <span
                  className={clsx(
                    'shrink-0',
                    getHealthBadgeClass(selectedDomain.value.scan_summary.overall_health),
                  )}
                >
                  {healthLabel(selectedDomain.value.scan_summary.overall_health)}
                </span>
              </div>
              <ul className="mt-4 divide-y divide-y-line rounded-md border border-y-line">
                {(healthChecks.value ?? []).map((check) => (
                  <li key={check.key} className="flex items-center justify-between gap-4 px-4 py-3">
                    <div className="flex min-w-0 items-start gap-3">
                      <Dynamic
                        as={check.icon}
                        size={18}
                        strokeWidth={1.5}
                        className="mt-0.5 shrink-0 text-y-faint"
                      />
                      <div className="min-w-0">
                        <p className="text-sm font-medium text-y-text">{check.title}</p>
                        <p className="mt-0.5 text-xs text-y-faint">{check.desc}</p>
                      </div>
                    </div>
                    <span className={clsx('shrink-0', check.cls)}>
                      {check.value || t('uiDomains.health.unknown')}
                    </span>
                  </li>
                ))}
                <li className="flex items-center justify-between gap-4 px-4 py-3">
                  <div className="flex min-w-0 items-start gap-3">
                    <Activity size={18} strokeWidth={1.5} className="mt-0.5 shrink-0 text-y-faint" />
                    <div className="min-w-0">
                      <p className="text-sm font-medium text-y-text">{t('domains.uptimePercentage')}</p>
                      <p className="mt-0.5 text-xs text-y-faint">{t('domains.uptimePercentageDesc')}</p>
                    </div>
                  </div>
                  <span
                    className={clsx(
                      'shrink-0 font-mono text-lg font-medium',
                      getUptimeClass(selectedDomain.value.scan_summary.uptime_percentage),
                    )}
                  >
                    {selectedDomain.value.scan_summary.uptime_percentage
                      ? selectedDomain.value.scan_summary.uptime_percentage.toFixed(2) + '%'
                      : t('uiDomains.notAvailable')}
                  </span>
                </li>
              </ul>
              <div className="mt-4 grid grid-cols-2 gap-3">
                <div className="y-inset px-4 py-3">
                  <p className="y-label">{t('domains.totalScans')}</p>
                  <p className="mt-1.5 font-mono text-2xl font-medium tracking-tight text-y-text">
                    {selectedDomain.value.scan_summary.total_scans || 0}
                  </p>
                </div>
                <div className="y-inset px-4 py-3">
                  <p className="y-label">{t('domains.successfulScans')}</p>
                  <p className="mt-1.5 font-mono text-2xl font-medium tracking-tight text-y-mint-text">
                    {selectedDomain.value.scan_summary.successful_scans || 0}
                  </p>
                </div>
              </div>
              {selectedDomain.value.scan_summary.last_scanned_at ? (
                <p className="mt-4 text-xs text-y-faint">
                  {t('domains.lastScanned')}:{' '}
                  <span className="font-mono">
                    {new Date(selectedDomain.value.scan_summary.last_scanned_at).toLocaleString(locale.value)}
                  </span>
                </p>
              ) : null}
              <div className="modal-action">
                <button
                  type="button"
                  onClick={closeHealthDetailsModal}
                  className="btn btn-ghost"
                >
                  {t('common.close')}
                </button>
              </div>
            </div>
          ) : null}
          <form method="dialog" className="modal-backdrop">
            <button
              type="button"
              onClick={closeHealthDetailsModal}
            >
              close
            </button>
          </form>
        </dialog>
        <dialog
          inert={!showScanDetailsModal.value} aria-hidden={!showScanDetailsModal.value}
          className={clsx({
            modal: true,
            'modal-open': showScanDetailsModal.value,
          })}
        >
          {selectedDomain.value ? (
            <div className="modal-box max-w-5xl">
              <h3 className="text-lg font-semibold text-y-text">{t('domains.scanDetails')}</h3>
              <p className="mt-1 text-sm text-y-muted">
                {t('domains.domain')}:{' '}
                <span className="y-domain">{selectedDomain.value.full_domain}</span>
              </p>
              {selectedDomain.value.scan_summary ? (
                <div
                  className={
                    'mt-5 grid grid-cols-2 gap-px overflow-hidden rounded-md border border-y-line bg-y-line md:grid-cols-4'
                  }
                >
                  <div className="bg-y-bg px-4 py-3">
                    <p className="y-label">{t('domains.overallHealth')}</p>
                    <span
                      className={clsx(
                        'mt-2',
                        getHealthBadgeClass(selectedDomain.value.scan_summary.overall_health),
                      )}
                    >
                      {healthLabel(selectedDomain.value.scan_summary.overall_health)}
                    </span>
                  </div>
                  <div className="bg-y-bg px-4 py-3">
                    <p className="y-label">{t('uiDomains.scanSafeBrowsing')}</p>
                    <span
                      className={clsx(
                        'mt-2',
                        getSafeBrowsingBadgeClass(selectedDomain.value.scan_summary.safe_browsing_status),
                      )}
                    >
                      {selectedDomain.value.scan_summary.safe_browsing_status ||
                        t('uiDomains.notAvailable')}
                    </span>
                  </div>
                  <div className="bg-y-bg px-4 py-3">
                    <p className="y-label">{t('uiDomains.scanVirusTotal')}</p>
                    <span
                      className={clsx(
                        'mt-2',
                        getVirusTotalBadgeClass(selectedDomain.value.scan_summary.virustotal_status),
                      )}
                    >
                      {selectedDomain.value.scan_summary.virustotal_status || t('uiDomains.notAvailable')}
                    </span>
                  </div>
                  <div className="bg-y-bg px-4 py-3">
                    <p className="y-label">{t('uiDomains.scanUptime')}</p>
                    <p className="mt-1.5 font-mono text-sm font-medium text-y-text">
                      {selectedDomain.value.scan_summary.uptime_percentage
                        ? selectedDomain.value.scan_summary.uptime_percentage.toFixed(2) + '%'
                        : t('uiDomains.notAvailable')}
                    </p>
                  </div>
                </div>
              ) : null}
              <div className="mt-4">
                {scanLoading.value ? (
                  <YLoader size={28} label={t('uiDomains.scanLoading')} />
                ) : scanRecords.value.length > 0 ? (
                  <div className="overflow-x-auto rounded-md border border-y-line">
                    <table data-responsive="rows" className="y-table text-[13px]">
                      <thead>
                        <tr>
                          <th>{t('uiDomains.scanTime')}</th>
                          <th>{t('uiDomains.scanStatus')}</th>
                          <th>{t('uiDomains.scanHttp')}</th>
                          <th>{t('uiDomains.scanDns')}</th>
                          <th>{t('uiDomains.scanSsl')}</th>
                          <th>{t('uiDomains.scanSafeBrowsing')}</th>
                          <th>{t('uiDomains.scanVirusTotal')}</th>
                        </tr>
                      </thead>
                      <tbody>
                        {(scanRecords.value ?? []).map((scan) => (
                          <tr key={scan.id}>
                            <td data-label={t('uiDomains.scanTime')} className="whitespace-nowrap font-mono text-xs text-y-muted">
                              {formatDateTime(scan.scanned_at)}
                            </td>
                            <td data-label={t('uiDomains.scanStatus')} className="whitespace-nowrap">
                              <span className={clsx(getScanStatusBadgeClass(scan.status))}>{scan.status}</span>
                            </td>
                            <td data-label={t('uiDomains.scanHttp')} className="whitespace-nowrap">
                              <span className={clsx(getStatusBadgeClass(scan.http_status))}>
                                {scan.http_status || t('uiDomains.notAvailable')}
                              </span>
                            </td>
                            <td data-label={t('uiDomains.scanDns')} className="whitespace-nowrap">
                              <span className={clsx(getStatusBadgeClass(scan.dns_status))}>
                                {scan.dns_status || t('uiDomains.notAvailable')}
                              </span>
                            </td>
                            <td data-label={t('uiDomains.scanSsl')} className="whitespace-nowrap">
                              <span className={clsx(getStatusBadgeClass(scan.ssl_status))}>
                                {scan.ssl_status || t('uiDomains.notAvailable')}
                              </span>
                            </td>
                            <td data-label={t('uiDomains.scanSafeBrowsing')} className="whitespace-nowrap">
                              <span className={clsx(getSafeBrowsingBadgeClass(scan.safe_browsing_status))}>
                                {scan.safe_browsing_status || t('uiDomains.notAvailable')}
                              </span>
                            </td>
                            <td data-label={t('uiDomains.scanVirusTotal')} className="whitespace-nowrap">
                              <span className={clsx(getVirusTotalBadgeClass(scan.virustotal_status))}>
                                {scan.virustotal_status || t('uiDomains.notAvailable')}
                              </span>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                ) : (
                  <p className="y-inset px-4 py-8 text-center text-sm text-y-muted">
                    {t('uiDomains.scanEmpty')}
                  </p>
                )}
              </div>
              {scanTotalPages.value > 1 ? (
                <nav className="mt-4 flex items-center justify-center gap-1">
                  <button
                    type="button"
                    disabled={scanPage.value === 1 || scanLoading.value}
                    title={t('uiDomains.prevPage')}
                    aria-label={t('uiDomains.prevPage')}
                    onClick={($event) => {
                      changeScanPage(scanPage.value - 1)
                    }}
                    className="btn btn-ghost btn-sm btn-square"
                  >
                    <ChevronLeft size={16} strokeWidth={1.5} />
                  </button>
                  {(visibleScanPages.value ?? []).map((page) => (
                    <Fragment key={page}>
                      {page !== '...' ? (
                        <button
                          type="button"
                          aria-current={page === scanPage.value ? 'page' : undefined}
                          disabled={scanLoading.value}
                          onClick={($event) => {
                            changeScanPage(page)
                          }}
                          className={clsx(
                            'btn btn-ghost btn-sm min-w-[2.125rem] px-2 font-mono font-medium',
                            page === scanPage.value ? 'bg-y-surface-2 !text-y-text' : '!text-y-muted',
                          )}
                        >
                          {page}
                        </button>
                      ) : (
                        <span className="px-1 font-mono text-sm text-y-faint">…</span>
                      )}
                    </Fragment>
                  ))}
                  <button
                    type="button"
                    disabled={scanPage.value === scanTotalPages.value || scanLoading.value}
                    title={t('uiDomains.nextPage')}
                    aria-label={t('uiDomains.nextPage')}
                    onClick={($event) => {
                      changeScanPage(scanPage.value + 1)
                    }}
                    className="btn btn-ghost btn-sm btn-square"
                  >
                    <ChevronRight size={16} strokeWidth={1.5} />
                  </button>
                </nav>
              ) : null}
              <div className="modal-action">
                <button
                  type="button"
                  onClick={closeScanDetailsModal}
                  className="btn btn-ghost"
                >
                  {t('common.close')}
                </button>
              </div>
            </div>
          ) : null}
          <form method="dialog" className="modal-backdrop">
            <button
              type="button"
              onClick={closeScanDetailsModal}
            >
              close
            </button>
          </form>
        </dialog>
        <dialog
          inert={!showSuspendedInfoModal.value} aria-hidden={!showSuspendedInfoModal.value}
          className={clsx({
            modal: true,
            'modal-open': showSuspendedInfoModal.value,
          })}
        >
          <div className="modal-box max-w-md">
            <h3 className="flex items-center gap-2 text-lg font-semibold text-y-text">
              <span aria-hidden="true" className="y-dot bg-y-warn" /> {t('uiDomains.suspendedTitle')}
            </h3>
            {suspendedInfoDomain.value ? (
              <p className="y-domain mt-1 text-sm !font-normal !text-y-muted">
                {suspendedInfoDomain.value.full_domain}
              </p>
            ) : null}
            <p className="mt-4 text-sm leading-6 text-y-muted">{t('domains.suspendedNotice')}</p>
            {suspendedInfoDomain.value?.suspend_reason ? (
              <div className="mt-4 y-inset px-4 py-3">
                <p className="y-label">{t('domains.suspendReasonLabel')}</p>
                <p className="mt-1.5 text-sm text-y-text">{suspendedInfoDomain.value.suspend_reason}</p>
              </div>
            ) : null}
            <div className="modal-action">
              <button
                type="button"
                onClick={($event) => {
                  showSuspendedInfoModal.value = false
                }}
                className="btn btn-ghost"
              >
                {t('common.close')}
              </button>
            </div>
          </div>
          <form method="dialog" className="modal-backdrop">
            <button
              type="button"
              onClick={($event) => {
                showSuspendedInfoModal.value = false
              }}
            >
              close
            </button>
          </form>
        </dialog>
        <dialog
          inert={!showDeleteModal.value} aria-hidden={!showDeleteModal.value}
          className={clsx({
            modal: true,
            'modal-open': showDeleteModal.value,
          })}
        >
          <div className="modal-box max-w-md">
            <h3 className="text-lg font-semibold text-y-text">{t('uiDomains.deleteTitle')}</h3>
            <p className="mt-2 text-sm leading-6 text-y-muted">{t('domains.deleteTypeConfirm')}</p>
            <p className="y-domain y-inset mt-4 select-all px-3 py-2 text-sm">
              {deleteTargetDomain.value?.full_domain}
            </p>
            <input
              type="text"
              placeholder={t('domains.deleteTypeConfirmPlaceholder')}
              aria-label={t('domains.deleteTypeConfirmPlaceholder')}
              autoComplete="off"
              autoCapitalize="off"
              spellCheck="false"
              value={deleteConfirmInput.value ?? ''}
              onKeyUp={($event) => {
                if ($event.key !== 'Enter') return
                executeDelete($event)
              }}
              onChange={($event) => {
                deleteConfirmInput.value = $event.currentTarget.value
              }}
              className="input input-bordered mt-3 w-full font-mono"
            />
            <div className="modal-action">
              <button
                type="button"
                disabled={deleting.value}
                onClick={($event) => {
                  showDeleteModal.value = false
                }}
                className="btn btn-ghost"
              >
                {t('common.cancel')}
              </button>
              <button
                type="button"
                disabled={deleting.value || deleteConfirmInput.value !== deleteTargetDomain.value?.full_domain}
                onClick={executeDelete}
                className="btn btn-error"
              >
                {deleting.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                {t('domains.delete')}
              </button>
            </div>
          </div>
          <form method="dialog" className="modal-backdrop">
            <button
              type="button"
              onClick={($event) => {
                showDeleteModal.value = false
              }}
            >
              close
            </button>
          </form>
        </dialog>
      </div>
    </>
  )
})
