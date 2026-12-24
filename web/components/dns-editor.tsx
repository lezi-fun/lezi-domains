'use client'

import { ChoiceSelect } from '@/components/choice-select'
import { LoaderCircle, Plus, RefreshCw, ShieldAlert, ShieldCheck } from 'lucide-react'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { api, errorText } from '@/lib/api'
import { useJson } from '@/lib/client'
import { useUi } from './providers'

const recordTypes = ['A', 'AAAA', 'CNAME', 'ALIAS', 'MX', 'TXT', 'NS', 'SRV', 'CAA'] as const
type RecordType = typeof recordTypes[number]

interface DnsRecord {
  id: number
  name: string
  type: RecordType
  content: string
  ttl: number
  priority?: number
  is_active: boolean
  synced_to_powerdns: boolean
  sync_error?: string
}

const examples: Record<RecordType, string> = {
  A: '203.0.113.10', AAAA: '2001:db8::1', CNAME: 'web.example.net', ALIAS: 'app.example.net',
  MX: 'mail.example.net', TXT: 'verify=example', NS: 'ns1.example.net', SRV: '5 5060 sip.example.net',
  CAA: '0 issue "letsencrypt.org"',
}

function needsPriority(type: RecordType) {
  return type === 'MX' || type === 'SRV'
}

interface DnssecStatus { enabled: boolean }

export function DnsEditor({ domainId, onCount }: { domainId: number; onCount?: (count: number) => void }) {
  const { t } = useUi()
  const endpoint = `/dns/${domainId}/records`
  const { data, error: listError, loading, reload } = useJson<{ records: DnsRecord[] }>(endpoint, true)
  const { data: dnssec, reload: reloadDnssec } = useJson<DnssecStatus>(`/domains/${domainId}/dnssec`, true)
  const [pendingApexCname, setPendingApexCname] = useState<ReturnType<typeof valuesFrom>>()
  const [enablingDnssec, setEnablingDnssec] = useState(false)
  const [dialogError, setDialogError] = useState('')
  const [editing, setEditing] = useState<DnsRecord | 'new'>()
  const [deleting, setDeleting] = useState<DnsRecord>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [feedback, setFeedback] = useState('')
  const [query, setQuery] = useState('')
  const attempts = useRef(0)
  const records = data?.records ?? []
  useEffect(() => { if (data) onCount?.(records.length) }, [data, onCount, records.length])
  const search = query.trim().toLowerCase()
  const shown = records.filter(record => [record.name, record.type, record.content].some(value => value.toLowerCase().includes(search)))
  const pending = records.some(record => record.is_active && !record.synced_to_powerdns && !record.sync_error)

  useEffect(() => {
    if (!pending || listError || busy || attempts.current >= 20) return
    const timer = window.setTimeout(() => {
      attempts.current += 1
      reload()
    }, 1500)
    return () => window.clearTimeout(timer)
  }, [busy, data, listError, pending, reload])

  async function perform(action: 'save' | 'delete' | 'sync', form?: ReturnType<typeof valuesFrom>) {
    if (busy) return
    setBusy(true)
    setError('')
    setFeedback('')
    try {
      if (action === 'save' && form) {
        if (editing && editing !== 'new') {
          await api(`${endpoint}/${editing.id}`, { method: 'PUT', body: form, authenticated: true })
        } else {
          await api(endpoint, { method: 'POST', body: form, authenticated: true })
        }
        setEditing(undefined)
        setFeedback(t('记录已保存。', 'Record saved.'))
      } else if (action === 'delete' && deleting) {
        await api(`${endpoint}/${deleting.id}`, { method: 'DELETE', authenticated: true })
        setDeleting(undefined)
        setFeedback(t('记录已删除。', 'Record deleted.'))
      } else if (action === 'sync') {
        await api(endpoint + '/sync-from-powerdns', { method: 'POST', authenticated: true })
        setFeedback(t('已从 PowerDNS 刷新记录。', 'Records refreshed from PowerDNS.'))
      }
      attempts.current = 0
      reload()
    } catch (failure) {
      setError(errorText(failure, t('操作失败。请重试。', 'Could not complete the action. Try again.')))
    } finally {
      setBusy(false)
    }
  }

  // Apex CNAME is served via LUA synthesis; without DNSSEC signing Google
  // Public DNS returns SERVFAIL for it, so require DNSSEC first.
  async function saveRecord(form: ReturnType<typeof valuesFrom>) {
    if (form.type === 'CNAME' && (form.name === '@' || form.name === '')) {
      let enabled = dnssec?.enabled
      if (enabled === undefined) {
        try {
          enabled = (await api<DnssecStatus>(`/domains/${domainId}/dnssec`, { authenticated: true })).enabled
        } catch { enabled = undefined }
      }
      if (enabled === false) {
        setDialogError('')
        setPendingApexCname(form)
        return
      }
    }
    await perform('save', form)
  }

  async function enableDnssecAndSave() {
    if (!pendingApexCname || enablingDnssec) return
    setEnablingDnssec(true)
    setDialogError('')
    try {
      await api(`/domains/${domainId}/dnssec/enable`, { method: 'POST', authenticated: true })
      reloadDnssec()
      const form = pendingApexCname
      setPendingApexCname(undefined)
      await perform('save', form)
    } catch (failure) {
      setDialogError(errorText(failure, t('开启 DNSSEC 失败，请重试。', 'Could not enable DNSSEC. Try again.')))
    } finally {
      setEnablingDnssec(false)
    }
  }

  return <section className="panel stack">
    <div className="section-heading">
      <div><h2>DNS {t('记录', 'records')}</h2><p className="muted">{t('添加或修改域名的解析记录。', 'Add or edit the records served by this domain.')}</p></div>
      <div className="row">
        <button type="button" className="button button-quiet" disabled={busy}
          onClick={() => { attempts.current = 0; reload() }}>
          <RefreshCw size={15} aria-hidden />{t('刷新', 'Refresh')}
        </button>
        <button type="button" className="button button-primary" disabled={busy}
          onClick={() => { setDeleting(undefined); setError(''); setEditing('new') }}><Plus size={16} aria-hidden />{t('添加记录', 'Add record')}</button>
      </div>
    </div>
    {feedback && <p className="feedback positive" role="status">{feedback}</p>}
    {error && <p className="feedback error" role="alert">{error}</p>}
    {listError ? <p className="feedback error" role="alert">{errorText(listError, t('无法加载 DNS 记录。', 'Could not load DNS records.'))}</p> : null}
    {loading && <p role="status">{t('正在加载记录。', 'Loading records.')}</p>}
    {editing && <RecordForm key={editing === 'new' ? 'new' : editing.id} record={editing === 'new' ? undefined : editing}
      busy={busy} dnssecEnabled={dnssec?.enabled} cancel={() => setEditing(undefined)} save={saveRecord} />}
    {pendingApexCname && <div className="dnssec-dialog-scrim" onClick={() => { if (!enablingDnssec) setPendingApexCname(undefined) }}>
      <div className="dnssec-dialog" role="alertdialog" aria-modal="true" aria-labelledby="dnssec-dialog-title"
        onClick={event => event.stopPropagation()}
        onKeyDown={event => { if (event.key === 'Escape' && !enablingDnssec) setPendingApexCname(undefined) }}>
        <div className="dnssec-dialog-icon"><ShieldAlert size={26} aria-hidden /></div>
        <h3 id="dnssec-dialog-title">{t('根域 CNAME 需要先开启 DNSSEC', 'Apex CNAME requires DNSSEC')}</h3>
        <p>{t('根域（@）CNAME 通过动态合成解析，未开启 DNSSEC 时 Google 等解析器会返回 SERVFAIL，网站将间歇无法访问。开启后我们会自动签名并同步 DS 记录到父域。',
          'An apex (@) CNAME is answered by dynamic synthesis. Without DNSSEC, resolvers such as Google return SERVFAIL and the site becomes intermittently unreachable. Enabling it signs the zone and publishes the DS record to the parent automatically.')}</p>
        {dialogError && <p className="feedback error" role="alert">{dialogError}</p>}
        <div className="dnssec-dialog-actions">
          <button type="button" className="button button-quiet" disabled={enablingDnssec}
            onClick={() => setPendingApexCname(undefined)}>{t('取消', 'Cancel')}</button>
          <button type="button" className="button button-primary" disabled={enablingDnssec} autoFocus
            onClick={() => void enableDnssecAndSave()}>
            {enablingDnssec ? <LoaderCircle size={16} className="spin" aria-hidden /> : <ShieldCheck size={16} aria-hidden />}
            {enablingDnssec ? t('正在开启…', 'Enabling…') : t('一键开启 DNSSEC 并保存', 'Enable DNSSEC and save')}
          </button>
        </div>
      </div>
    </div>}
    {deleting && <div className="feedback stack">
      <p>{t('确认删除记录', 'Delete record')} <strong className="mono">{deleting.type} {deleting.name}</strong>?</p>
      <div className="row"><button type="button" className="button button-danger" disabled={busy} onClick={() => void perform('delete')}>{t('确认删除', 'Confirm deletion')}</button>
        <button type="button" className="button button-quiet" disabled={busy} onClick={() => setDeleting(undefined)}>{t('取消', 'Cancel')}</button></div>
    </div>}
    {records.length > 0 && <input type="search" className="field record-filter" aria-label={t('筛选记录', 'Filter records')}
      placeholder={t('按名称、类型或内容筛选', 'Filter by name, type or value')} value={query}
      onChange={event => setQuery(event.target.value)} />}
    {shown.length > 0 && <div className="record-table">
      <table>
        <thead><tr><th scope="col">{t('类型 / 名称', 'Type / name')}</th><th scope="col">{t('记录值', 'Value')}</th>
          <th scope="col">TTL</th><th scope="col">{t('状态', 'Status')}</th><th scope="col">{t('操作', 'Actions')}</th></tr></thead>
        <tbody>{shown.map(record => <tr key={record.id}>
          <td><span className="record-type mono">{record.type}</span><span className="mono break-word">{record.name}</span></td>
          <td className="mono break-word">{needsPriority(record.type) && record.priority != null ? record.priority + ' ' : ''}{record.content}</td>
          <td className="mono">{record.ttl}</td>
          <td>{record.sync_error ? <details className="error"><summary>{t('同步失败', 'Sync failed')}</summary><p className="break-word">{record.sync_error}</p></details>
            : !record.is_active ? t('已停用', 'Disabled')
              : record.synced_to_powerdns ? <span className="positive">{t('已同步', 'Synced')}</span> : <span className="syncing"><LoaderCircle size={14} className="spin" aria-hidden />{t('同步中', 'Syncing')}</span>}</td>
          <td><div className="row">
            <button type="button" className="text-button" disabled={busy}
              onClick={() => { setDeleting(undefined); setError(''); setEditing(record) }}>{t('编辑', 'Edit')}</button>
            <button type="button" className="text-button error" disabled={busy}
              onClick={() => { setEditing(undefined); setError(''); setDeleting(record) }}>{t('删除', 'Delete')}</button>
          </div></td>
        </tr>)}</tbody>
      </table>
    </div>}
    {data && !shown.length && <p className="muted">{records.length ? t('没有符合的记录。', 'No matching records.') : t('还没有 DNS 记录。', 'No DNS records yet.')}</p>}
    <button type="button" className="button button-quiet sync-button" disabled={busy} onClick={() => void perform('sync')}>{t('从 PowerDNS 同步', 'Sync from PowerDNS')}</button>
  </section>
}

function valuesFrom(form: FormData, type: RecordType) {
  const priority = String(form.get('priority') ?? '')
  return {
    type,
    name: String(form.get('name') ?? '').trim() || '@',
    content: String(form.get('content') ?? '').trim(),
    ttl: Number(form.get('ttl')),
    priority: needsPriority(type) && priority ? Number(priority) : null,
    is_active: form.get('enabled') !== null || !form.has('editing'),
  }
}

function RecordForm({ record, busy, dnssecEnabled, cancel, save }: {
  record?: DnsRecord
  busy: boolean
  dnssecEnabled?: boolean
  cancel: () => void
  save: (form: ReturnType<typeof valuesFrom>) => Promise<void>
}) {
  const { t } = useUi()
  const [type, setType] = useState<RecordType>(record?.type ?? 'A')
  const [name, setName] = useState(record?.name ?? '')
  const apexCnameNeedsDnssec = type === 'CNAME' && (name.trim() === '' || name.trim() === '@') && dnssecEnabled === false

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy) return
    void save(valuesFrom(new FormData(event.currentTarget), type))
  }

  return <form onSubmit={submit} className="form-stack record-form">
    <h3>{record ? t('编辑记录', 'Edit record') : t('新建记录', 'New record')}</h3>
    <div className="record-fields">
      <label>{t('类型', 'Type')}<ChoiceSelect value={type} options={recordTypes.map(value => ({ value, label: value }))}
        onValueChange={value => setType(value as RecordType)} /></label>
      <label>{t('主机名', 'Name')}<input name="name" placeholder="@" value={name} onChange={event => setName(event.target.value)} spellCheck={false} /></label>
      <label>TTL<input name="ttl" type="number" min={60} max={86400} defaultValue={record?.ttl ?? 3600} required /></label>
      {needsPriority(type) && <label>{t('优先级', 'Priority')}<input name="priority" type="number" min={0} max={65535} defaultValue={record?.priority ?? (type === 'MX' ? 10 : 0)} required /></label>}
    </div>
    <label>{t('记录值', 'Value')}<input name="content" defaultValue={record?.content ?? ''} placeholder={examples[type]} spellCheck={false} required /></label>
    {apexCnameNeedsDnssec && <p className="dnssec-hint"><ShieldAlert size={16} aria-hidden />
      {t('该域名尚未开启 DNSSEC，保存根域 CNAME 前需要先开启，否则 Google 等解析器会返回 SERVFAIL。',
        'DNSSEC is not enabled for this domain yet. It must be enabled before saving an apex CNAME, otherwise resolvers such as Google return SERVFAIL.')}</p>}
    {record && <div className="row"><input type="hidden" name="editing" value="1" /><input type="checkbox" id="dns-enabled" name="enabled" defaultChecked={record.is_active} /><label htmlFor="dns-enabled">{t('启用记录', 'Enable record')}</label></div>}
    <div className="row"><button type="submit" className="button button-primary" disabled={busy}>{busy ? t('保存中', 'Saving') : t('保存记录', 'Save record')}</button>
      <button type="button" className="button button-quiet" disabled={busy} onClick={cancel}>{t('取消', 'Cancel')}</button></div>
  </form>
}
