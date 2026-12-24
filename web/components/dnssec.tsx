'use client'

import { ShieldCheck } from 'lucide-react'
import { useState } from 'react'
import { api, errorText } from '@/lib/api'
import { useJson } from '@/lib/client'
import { useUi } from './providers'

interface DnssecStatus {
  enabled: boolean
  external_parent?: boolean
  parent_signed: boolean
  ds_published: boolean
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

  async function apply(action: 'enable' | 'disable' | 'publish-ds') {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      await api(endpoint + '/' + action, { method: 'POST', authenticated: true })
      setConfirm(false)
      reload()
    } catch (failure) {
      setError(errorText(failure, t('无法更新 DNSSEC。', 'Could not update DNSSEC.')))
    } finally {
      setBusy(false)
    }
  }

  return <section className="panel stack">
    <div className="section-heading"><h2 className="row"><ShieldCheck size={20} aria-hidden className="accent" /> DNSSEC</h2>
      {data && <span className={data.enabled ? 'positive' : 'muted'}>{data.enabled ? t('已启用', 'Enabled') : t('未启用', 'Disabled')}</span>}
    </div>
    {loading && <p role="status">{t('正在检查签名状态。', 'Checking signing status.')}</p>}
    {loadError ? <div role="alert" className="feedback error">
      {errorText(loadError, t('无法读取 DNSSEC。', 'Could not load DNSSEC.'))} <button type="button" className="text-button" onClick={reload}>{t('重试', 'Retry')}</button>
    </div> : null}
    {error && <p role="alert" className="feedback error">{error}</p>}
    {data && <>
      {data.enabled && <div className="stack">
        <p className={data.chain_valid ? 'positive' : 'muted'}>{data.chain_valid
          ? t('DNSSEC 信任链有效。', 'The DNSSEC chain of trust is valid.')
          : data.external_parent ? t('父区由注册服务商管理，请联系服务商发布 DS 记录。', 'Contact the registration provider to publish DS records in the parent zone.')
          : data.ds_published ? t('DS 已发布，父域尚未签名。', 'DS is published and the parent zone is unsigned.')
            : t('当前签名尚未在父域发布匹配的 DS 记录。', 'The parent has no matching DS record for the current signature.')}</p>
        {data.keys.flatMap(key => (key.ds ?? []).map(value => ({ value, id: key.id }))).map(({ id, value }) =>
          <code className="ds-record mono break-word" key={`${id}-${value}`}>{value}</code>)}
      </div>}
      {confirm && <div className="feedback stack">
        <p>{t('确认停用 DNSSEC？', 'Disable DNSSEC for this domain?')}</p>
        <div className="row">
          <button type="button" className="button button-danger" disabled={busy} onClick={() => void apply('disable')}>{t('确认停用', 'Confirm disable')}</button>
          <button type="button" className="button button-quiet" disabled={busy} onClick={() => setConfirm(false)}>{t('取消', 'Cancel')}</button>
        </div>
      </div>}
      {!confirm && <div className="row">
        {data.enabled
          ? <>{!data.external_parent && <button type="button" className="button button-quiet" disabled={busy} onClick={() => void apply('publish-ds')}>{t('发布 DS', 'Publish DS')}</button>}
            <button type="button" className="button button-danger" disabled={busy} onClick={() => setConfirm(true)}>{t('停用 DNSSEC', 'Disable DNSSEC')}</button></>
          : <button type="button" className="button button-primary" disabled={busy} onClick={() => void apply('enable')}>{t('启用 DNSSEC', 'Enable DNSSEC')}</button>}
      </div>}
    </>}
  </section>
}
