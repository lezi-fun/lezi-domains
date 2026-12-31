'use client'

import { ShieldCheck } from 'lucide-react'
import { useEffect, useState } from 'react'
import { api, errorText } from '@/lib/api'
import { useJson } from '@/lib/client'
import { useUi } from './providers'

export interface DnssecStatus {
  supported?: boolean
  can_enable?: boolean
  enabled: boolean
  external_parent?: boolean
  parent_signed: boolean
  ds_published: boolean
  ds_pending?: boolean
  ds_check_failed?: boolean
  chain_valid: boolean
  keys: Array<{ id: number; keytype: string; ds: string[] | null; dnskey?: string }>
}

export function Dnssec({ domainId }: { domainId: number }) {
  const { t } = useUi()
  const endpoint = `/domains/${domainId}/dnssec`
  const { data, error: loadError, loading, reload } = useJson<DnssecStatus>(endpoint, true)
  const [busy, setBusy] = useState(false)
  const [confirm, setConfirm] = useState(false)
  const [error, setError] = useState('')
  const [readingBack, setReadingBack] = useState(false)
  useEffect(() => { setReadingBack(false) }, [data, loadError])

  useEffect(() => {
    if (!data?.enabled || data.external_parent || (!data.ds_pending && !data.ds_check_failed)) return
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') reload()
    }, 60000)
    return () => window.clearInterval(timer)
  }, [data, reload])

  async function apply(action: 'enable' | 'disable') {
    if (busy || readingBack || loadError || (action === 'enable' ? data?.can_enable !== true || data.enabled : !data?.enabled)) return
    setBusy(true)
    setError('')
    try {
      await api(endpoint + '/' + action, { method: 'POST', authenticated: true })
      setConfirm(false)
    } catch (failure) {
      setError(errorText(failure, t('无法更新 DNSSEC。', 'Could not update DNSSEC.')))
    } finally {
      setReadingBack(true)
      reload()
      setBusy(false)
    }
  }

  // Missing capability is not consent to sign. A legacy signed zone must
  // remain visible even if its provider no longer supports new activations.
  if (data && !loadError && !data.enabled && data.can_enable !== true) return null
  return <section className="panel workspace-stack dnssec-card">
    <div className="section-heading"><h2 className="row"><ShieldCheck size={20} aria-hidden className="accent" /> DNSSEC</h2>
      {data && !loadError && <span className={data.enabled ? 'positive' : 'muted'}>{data.enabled ? t('已启用', 'Enabled') : t('未启用', 'Disabled')}</span>}
    </div>
    {loading && <p role="status">{t('正在检查签名状态。', 'Checking signing status.')}</p>}
    {loadError ? <div role="alert" className="feedback error">
      {errorText(loadError, t('无法读取 DNSSEC。', 'Could not load DNSSEC.'))} <button type="button" className="text-button" onClick={reload}>{t('重试', 'Retry')}</button>
    </div> : null}
    {error && <p role="alert" className="feedback error">{error}</p>}
    {data && !loadError && <>
      {data.enabled && <div className="workspace-stack">
        {data.can_enable !== true && <p className="muted">{t('当前服务商或域名状态不支持新开启 DNSSEC；已启用的签名仍可查看和停用。','New activation is unavailable for this provider or domain. Existing signing can still be reviewed and disabled.')}</p>}
        <p role="status" className={data.chain_valid && !data.ds_pending ? 'positive' : 'muted'}>
          {data.external_parent ? t('父区由外部服务商管理，请在服务商处发布下方 DS 记录。', 'Publish the DS records below with the external parent provider.')
            : data.ds_check_failed ? t('暂时无法核对 DS 记录，将自动重试。', 'Could not check DS records. Retrying automatically.')
            : data.ds_pending ? t('DS 记录等待自动同步。', 'DS records are pending automatic synchronization.')
            : data.chain_valid ? t('DNSSEC 信任链有效。', 'The DNSSEC chain of trust is valid.')
            : data.ds_published ? t('DS 已发布，父域尚未签名。', 'DS is published and the parent zone is unsigned.')
            : t('暂未检测到匹配的 DS 记录。', 'No matching DS records detected yet.')}
        </p>
        {data.keys.flatMap(key => (key.ds ?? []).map(value => ({ value, id: key.id }))).map(({ id, value }) =>
          <code className="ds-record mono break-word" key={`${id}-${value}`}>{value}</code>)}
      </div>}
      {confirm && <div className="feedback workspace-stack">
        <p>{data.external_parent ? t('停用前请在原服务商删除 DS 记录并等待其 TTL 过期，否则解析可能失败。确认停用？','Remove the DS record at the external parent and wait for its TTL before disabling, or validation may fail. Disable now?') : t('确认停用 DNSSEC？', 'Disable DNSSEC for this domain?')}</p>
        <div className="row">
          <button type="button" className="button button-danger" disabled={busy || readingBack} onClick={() => void apply('disable')}>{t('确认停用', 'Confirm disable')}</button>
          <button type="button" className="button button-quiet" disabled={busy} onClick={() => setConfirm(false)}>{t('取消', 'Cancel')}</button>
        </div>
      </div>}
      {!confirm && <div className="row">
        {data.enabled
          ? <button type="button" className="button button-danger" disabled={busy || readingBack} onClick={() => setConfirm(true)}>{t('停用 DNSSEC', 'Disable DNSSEC')}</button>
          : data.can_enable === true && <button type="button" className="button button-primary" disabled={busy || readingBack} onClick={() => void apply('enable')}>{t('启用 DNSSEC', 'Enable DNSSEC')}</button>}
      </div>}
    </>}
  </section>
}
