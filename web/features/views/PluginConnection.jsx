'use client'

import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Globe2, LoaderCircle, Plug, X } from 'lucide-react'
import { ChoiceSelect } from '@/components/choice-select'
import { useUi } from '@/components/providers'
import Link from '@/components/route-link'
import axios from '../utils/axios'
import { useToast } from '../hooks'
import './plugins.css'

// The domain editor supplies a fixed domain. My plugins supplies a fixed
// connection instead. Both paths preview and submit exactly the same NS set.
export default function PluginConnection({ domain, plugin, onApplied }) {
  const { t, config } = useUi()
  const toast = useToast()
  // Keep the dialog outside the moving glass and its card action styles.
  const [host, setHost] = useState(null)
  return <>
    <button type="button" className="button button-quiet" onClick={e => setHost(e.currentTarget.closest('.portal') || document.body)}>
      <Plug size={16} />{domain ? t('使用插件设置 NS', 'Use a DNS plugin') : t('应用到域名', 'Apply to domain')}
    </button>
    {host && createPortal(<Picker domain={domain} plugin={plugin} presets={config?.nameserver_plugins || []}
      close={() => setHost(null)} done={() => {
        setHost(null)
        toast.success(t('已提交域名服务器变更', 'Nameserver change submitted'))
        onApplied?.()
      }} />, host)}
  </>
}

function Picker({ domain, plugin, presets, close, done }) {
  const { t } = useUi()
  const ref = useRef(null)
  const [options, setOptions] = useState(null)
  const [choice, setChoice] = useState('')
  const [ns, setNS] = useState(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const selected = options?.find(item => item.value === choice)
  const target = domain || selected?.domain
  const personal = plugin?.manifest.id || selected?.personal

  useEffect(() => {
    const el = ref.current
    el.showModal()
    const request = new AbortController()
    axios.get(domain ? '/api/user/plugins' : '/api/domains', { signal: request.signal }).then(({ data }) => {
      if (!domain) {
        setOptions((data.domains || []).filter(d => d.status === 'active').map(d => ({
          label: d.full_domain, value: String(d.id), domain: d,
        })))
        return
      }
      setOptions([
        ...presets.map(p => ({ value: 'site/' + p.id, label: p.name + t(' · 站点', ' · Site'), preset: p })),
        ...(data.plugins || []).filter(p => p.enabled).map(p => ({
          value: 'me/' + p.manifest.id, label: p.manifest.name + t(' · 个人', ' · Personal'), personal: p.manifest.id,
        })),
      ])
    }).catch(() => { if (!request.signal.aborted) setError(t('加载失败，请重试。', 'Could not load connections.')) })
    return () => { request.abort(); el.close() }
  }, [])

  useEffect(() => {
    if (!selected) return
    if (selected.preset) { setNS(selected.preset.nameservers); return }
    const request = new AbortController()
    axios.get('/api/user/plugins/' + personal + '/domains/' + target.id + '/nameservers', { signal: request.signal })
      .then(({ data }) => { if (!request.signal.aborted) setNS(data.nameservers) })
      .catch(() => {
        if (!request.signal.aborted) setError(t('读取 NS 失败，请确认服务商中已添加该完整域名，且密钥有读取权限。', 'Add this exact domain with the provider and check read permissions.'))
      })
    return () => request.abort()
  }, [selected, personal, target?.id])

  async function apply() {
    if (!ns?.length || !target || busy) return
    setBusy(true)
    try {
      await axios.put('/api/domains/' + target.id + '/nameservers', {
        nameservers: ns, ...(personal ? { user_plugin_id: personal } : { plugin_id: selected.preset.id }),
      }, { timeout: 60000 })
      done()
    } catch (e) {
      setError(e.response?.data?.error || t('更新失败，请重新读取 NS。', 'Refresh the nameservers and try again.'))
      setNS(null)
      setChoice('')
    } finally { setBusy(false) }
  }
  const label = domain ? t('插件来源', 'Connection') : t('选择域名', 'Select a domain')
  return <dialog ref={ref} className="plugin-modal" aria-labelledby="connect-title"
    onCancel={e => { e.preventDefault(); if (!busy) close() }}>
    <form onSubmit={e => { e.preventDefault(); apply() }}>
      <header><h2 id="connect-title">{domain?.full_domain || plugin?.manifest.name}</h2>
        <button type="button" className="icon-button" disabled={busy} onClick={close} aria-label={t('关闭', 'Close')}><X size={18} /></button>
      </header>
      {options?.length === 0 ? <p>{domain ? t('还没有可用的插件。', 'No connections yet.') : t('暂无可用的域名。', 'No active domains.')}{' '}
        <Link href={domain ? '/plugins' : '/'}>{domain ? t('管理插件', 'Manage plugins') : t('查找域名', 'Find a domain')}</Link></p>
        : options ? <div className="y-field"><label htmlFor="ns-source">{label}</label>
          <ChoiceSelect id="ns-source" value={choice} disabled={busy} options={options} placeholder={label}
            onValueChange={id => { if (id !== choice) { setNS(null); setError(''); setChoice(id) } }} />
        </div> : !error && <LoaderCircle className="animate-spin" />}
      {selected && !ns && !error && <p>{t('正在读取域名服务器…', 'Reading nameservers…')}</p>}
      {ns && <><div className="plugin-servers"><strong><Globe2 size={16} />{target.full_domain}</strong>
        {ns.map(host => <code key={host}>{host}</code>)}</div>
        <p className="plugin-warning">{t('确认后将替换当前 NS。切换到外部服务会移除本站托管的子区，请先在新服务商配置解析记录。', 'This replaces the current NS and removes the local child zone for external DNS. Set up your records at the new provider first.')}</p></>}
      {error && <p role="alert">{error}</p>}
      <footer><button type="button" className="button" onClick={close} disabled={busy}>{t('取消', 'Cancel')}</button>
        <button type="submit" className="button button-primary" disabled={!ns?.length || busy}>{busy ? <><LoaderCircle size={16} className="animate-spin" />{t('正在更换…', 'Applying…')}</> : t('确认更换 NS', 'Confirm NS change')}</button>
      </footer>
    </form>
  </dialog>
}
