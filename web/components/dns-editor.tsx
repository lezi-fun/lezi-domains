'use client'

import { ChoiceSelect } from '@/components/choice-select'
import { LoaderCircle, PencilLine, Plus, RefreshCw, ShieldAlert, ShieldCheck, Trash2 } from 'lucide-react'
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { api, errorText } from '@/lib/api'
import { useJson } from '@/lib/client'
import { useUi } from './providers'
import { useToast } from '@/features/hooks'

const recordTypes = ['A', 'AAAA', 'CNAME', 'ALIAS', 'MX', 'TXT', 'NS', 'SRV', 'CAA'] as const
type RecordType = typeof recordTypes[number]

interface DnsRecord {
  id: number | string
  values?: string[]
  revision?: string
  name: string
  type: RecordType
  content: string
  ttl: number
  priority?: number
  is_active: boolean
  synced_to_powerdns: boolean
  sync_error?: string
  apex_mode?: 'flatten' | 'lua' | ''
}

const examples: Record<RecordType, string> = {
  A: '203.0.113.10', AAAA: '2001:db8::1', CNAME: 'web.example.net', ALIAS: 'app.example.net',
  MX: 'mail.example.net', TXT: 'verify=example', NS: 'ns1.example.net', SRV: '5 5060 sip.example.net',
  CAA: '0 issue "letsencrypt.org"',
}

function needsPriority(type: RecordType) {
  return type === 'MX' || type === 'SRV'
}

interface DnssecStatus { enabled: boolean; can_enable?: boolean }
const hostedTypes = ['A', 'AAAA', 'CNAME', 'MX', 'TXT', 'SRV', 'CAA'] as const

interface HostedSet { name: string; type: RecordType; ttl: number; values: string[]; revision: string }
type HostedAlias = { available: boolean; reason?: string; mode?: 'managed' | 'native' }
type HostedFlatten = { state: 'fresh' | 'stale' | 'expired' | 'pending' | 'conflict'; effective_ttl?: number; addresses: string[]; last_confirmed?: string; stale_deadline?: string; upstream_validated: boolean }
export interface HostedAuthority {
  apex_alias?: HostedAlias
  apex_flatten?: HostedFlatten | null
  domain?: { delegation_target?: 'parent_dns' | 'registrar' }
  nameservers?: string[]
  protected_sets?: number
}
type RecordData = HostedAuthority & { records: DnsRecord[] | HostedSet[] }

// A refresh invalidates the previous editable snapshot immediately. The external
// authoritative API uses the RRset revision as a compare-and-set precondition.
function useRecords(path: string) {
  const [generation, setGeneration] = useState(0)
  const [result, setResult] = useState<{ path: string; generation: number; data?: RecordData; error?: unknown }>()
  useLayoutEffect(() => {
    const controller = new AbortController()
    api<RecordData>(path, { authenticated: true, signal: controller.signal }).then(
      data => { if (!controller.signal.aborted) setResult({ path, generation, data }) },
      error => { if (!controller.signal.aborted) setResult({ path, generation, error }) },
    )
    return () => controller.abort()
  }, [path, generation])
  const current = result?.path === path ? result : undefined
  const loading = !current || current.generation !== generation
  const reload = useCallback(() => setGeneration(n => n + 1), [])
  return { data: current?.data, error: loading ? undefined : current?.error, loading, reload }
}

type EditorProps = { domainId: number; onCount?: (count: number) => void } & (
  { hosted?: false; renderAuthority?: never } |
  { hosted: true; renderAuthority: (state: { authority?: HostedAuthority; loading: boolean; failed: boolean }) => ReactNode }
)

function normalizeHosted(row: HostedSet): DnsRecord {
  return { ...row, id: row.name + ':' + row.type, content: row.values.join('\n'), is_active: true, synced_to_powerdns: true }
}
function quoteHostedTXT(value: string) {
  return value.startsWith('"') ? value : '"' + value.replaceAll('\\','\\\\').replaceAll('"','\\"') + '"'
}


export function DnsEditor({ domainId, onCount, hosted = false, renderAuthority }: EditorProps) {
  const { t } = useUi()
  const endpoint = hosted ? `/external-domains/${domainId}/records` : `/dns/${domainId}/records`
  const { data, error: listError, loading, reload } = useRecords(endpoint)
  const { data: dnssec, reload: reloadDnssec } = useJson<DnssecStatus>(hosted ? null : `/domains/${domainId}/dnssec`, true)
  const [pendingApexCname, setPendingApexCname] = useState<ReturnType<typeof valuesFrom>>()
  const [enablingDnssec, setEnablingDnssec] = useState(false)
  const [dialogError, setDialogError] = useState('')
  const [editing, setEditing] = useState<DnsRecord | 'new'>()
  const [deleting, setDeleting] = useState<DnsRecord>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const toast = useToast() as { success: (text: string) => void } | null
  const [query, setQuery] = useState('')
  const attempts = useRef(0)
  const [mustRefresh, setMustRefresh] = useState(false)
  const writeLock = useRef(false)
  const records = hosted ? ((data?.records ?? []) as HostedSet[]).map(normalizeHosted) : (data?.records ?? []) as DnsRecord[]
  const blocked = busy || loading || !!listError || mustRefresh
  const refresh = () => { attempts.current = 0; setEditing(undefined); setDeleting(undefined); setError(''); setMustRefresh(false); reload(); if (!hosted) reloadDnssec() }
  useEffect(() => { if (data && !loading) onCount?.(records.length) }, [data, onCount, records.length, loading])
  const flatten=data?.apex_flatten
  const flatStatus=flatten?{
    fresh:t('地址已确认','Addresses confirmed'),
    stale:t('解析异常，保留上次地址','Refreshing failed; keeping last addresses'),
    expired:t('暂无有效地址，等待恢复','No valid addresses; awaiting recovery'),
    pending:t('正在核对权威记录','Checking authoritative records'),
    conflict:t('权威记录或签名状态需核对','Authority records or signing need review'),
  }[flatten.state]:undefined
  const search = query.trim().toLowerCase()
  const shown = records.filter(record => [record.name, hosted && record.type === 'ALIAS' ? 'CNAME ALIAS' : record.type, record.content].some(value => value.toLowerCase().includes(search)))
  const pending = records.some(record => record.is_active && !record.synced_to_powerdns && !record.sync_error)

  useEffect(() => {
    if (!pending || listError || loading || busy || editing || deleting || pendingApexCname || attempts.current >= 20) return
    const timer = window.setTimeout(() => {
      attempts.current += 1
      reload()
    }, 1500)
    return () => window.clearTimeout(timer)
  }, [busy, data, listError, loading, editing, deleting, pendingApexCname, pending, reload])


  useEffect(() => {
    if (!hosted || !data?.apex_flatten || loading || listError || busy || editing || deleting || mustRefresh) return
    const timer=window.setTimeout(()=>{ if(document.visibilityState==='visible') reload() }, data.apex_flatten.state==='pending' ? 3000 : 30000)
    // Visibility resume may be later than the scheduled timer.
    const resume=()=>{if(document.visibilityState==='visible') reload()}
    document.addEventListener('visibilitychange',resume)
    return ()=>{window.clearTimeout(timer); document.removeEventListener('visibilitychange',resume)}
  },[hosted,data,loading,listError,busy,editing,deleting,mustRefresh,reload])

  async function perform(action: 'save' | 'delete' | 'sync', form?: ReturnType<typeof valuesFrom>) {
    if (writeLock.current || blocked) return
    writeLock.current = true
    setBusy(true)
    setError('')
    try {
      if (action === 'save' && form) {
        if (hosted) {
          const previous = editing && editing !== 'new' ? editing : undefined
          if (previous && !previous.revision) throw Error('Missing RRset revision')
          await api(endpoint, { method: previous ? 'PUT' : 'POST', body: {
            name: previous?.name ?? form.name, type: previous?.type ?? form.type, ttl: form.ttl,
            values: form.values, revision: previous?.revision ?? '',
          }, authenticated: true })
        } else {
          // Registered-domain API stores individual records and the active flag.
          const { values: _values, ...body } = form
          await api(editing && editing !== 'new' ? `${endpoint}/${editing.id}` : endpoint,
            { method: editing && editing !== 'new' ? 'PUT' : 'POST', body, authenticated: true })
        }
        setEditing(undefined)
        toast?.success(hosted ? t('已核对权威记录。', 'Authoritative record confirmed.') : t('记录已保存。', 'Record saved.'))
      } else if (action === 'delete' && deleting) {
        if (hosted) {
          if (!deleting.revision) throw Error('Missing RRset revision')
          await api(endpoint, { method: 'DELETE', body: { name: deleting.name, type: deleting.type, revision: deleting.revision }, authenticated: true })
        } else {
          await api(`${endpoint}/${deleting.id}`, { method: 'DELETE', authenticated: true })
        }
        setDeleting(undefined)
        toast?.success(hosted ? t('已核对记录已删除。', 'Removal confirmed.') : t('记录已删除。', 'Record deleted.'))
      } else if (action === 'sync' && !hosted) {
        await api(endpoint + '/sync-from-powerdns', { method: 'POST', authenticated: true })
        toast?.success(t('已从 PowerDNS 刷新记录。', 'Records refreshed from PowerDNS.'))
      }
      attempts.current = 0
      reload()
    } catch (failure) {
      setError(errorText(failure, t('操作失败。请重试。', 'Could not complete the action. Try again.')))
      // No automatic retry after a hosted conflict or unknown write result.
      if (action === 'delete') setDeleting(undefined)
      if (hosted) setMustRefresh(true)
    } finally {
      writeLock.current = false
      setBusy(false)
    }
  }

  // Apex CNAME is served via LUA synthesis; without DNSSEC signing Google
  // Public DNS returns SERVFAIL for it, so require DNSSEC first.
  async function saveRecord(form: ReturnType<typeof valuesFrom>) {
    if (blocked || writeLock.current) return
    if (!hosted && form.type === 'CNAME' && (form.name === '@' || form.name === '') && form.apex_mode !== 'flatten') {
      // Refresh capability and signing status before prompting, including
      // changes to the selected provider since this editor was mounted.
      let status: DnssecStatus
      try {
        status = await api<DnssecStatus>(`/domains/${domainId}/dnssec`, { authenticated: true })
      } catch {
        setError(t('无法确认该域名的签名状态，请刷新后重试。','Could not confirm the signing status. Refresh and try again.'))
        return
      }
      if (!status.enabled) {
        if (status.can_enable !== true) {
          setError(t('该域名不支持开启 DNSSEC，无法保存根域 CNAME。可改用 A/AAAA 等记录。','DNSSEC activation is not supported, so an apex CNAME cannot be saved. Use A/AAAA or another supported record.'))
          return
        }
        setDialogError('')
        setPendingApexCname(form)
        return
      }
    }
    await perform('save', form)
  }

  async function enableDnssecAndSave() {
    if (hosted || !pendingApexCname || enablingDnssec) return
    setEnablingDnssec(true)
    setDialogError('')
    try {
      const current = await api<DnssecStatus>(`/domains/${domainId}/dnssec`, { authenticated: true })
      // If signing already succeeded during a previous attempt, save only.
      if (!current.enabled) {
        if (current.can_enable !== true) {
          setPendingApexCname(undefined)
          reloadDnssec()
          setError(t('当前域名已不支持开启 DNSSEC。','DNSSEC activation is no longer available.'))
          return
        }
        const activated = await api<DnssecStatus>(`/domains/${domainId}/dnssec/enable`, { method: 'POST', authenticated: true })
        if (!activated.enabled) throw Error(t('未能确认 DNSSEC 已启用，请刷新核对。','DNSSEC activation could not be confirmed. Refresh to verify.'))
      }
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

  return <><section className="panel workspace-stack dns-editor" data-hosted={hosted || undefined}>
    <div className="section-heading">
      <div><h2>DNS {t('记录', 'records')}</h2><p className="muted">{t('添加或修改域名的解析记录。', 'Add or edit the records served by this domain.')}</p></div>
      <div className="row">
        <button type="button" className="button button-quiet" disabled={busy || loading}
          onClick={refresh}>
          <RefreshCw size={15} aria-hidden />{t('刷新', 'Refresh')}
        </button>
        <button type="button" className="button button-primary" disabled={blocked}
          onClick={() => { setDeleting(undefined); setError(''); setEditing('new') }}><Plus size={16} aria-hidden />{t('添加记录', 'Add record')}</button>
      </div>
    </div>
    {error && <p className="feedback error" role="alert">{error}</p>}
    {mustRefresh && <p className="muted" role="status">{t('请先刷新，核对权威记录后再继续。', 'Refresh and check the authoritative records before continuing.')}</p>}
    {listError ? <p className="feedback error" role="alert">{errorText(listError, t('无法加载 DNS 记录。', 'Could not load DNS records.'))}</p> : null}
    {loading && <p role="status">{t('正在加载记录。', 'Loading records.')}</p>}
    {editing && <RecordForm key={editing === 'new' ? 'new' : editing.id} record={editing === 'new' ? undefined : editing}
      busy={busy} blocked={blocked} hosted={hosted} hostedAlias={data?.apex_alias} apexTypes={records.filter(r => r.name === '@').map(r => r.type)} dnssecEnabled={dnssec?.enabled} dnssecAvailable={dnssec?.can_enable === true ? true : dnssec ? false : undefined} cancel={() => setEditing(undefined)} save={saveRecord} />}
    {pendingApexCname && <div className="dnssec-dialog-scrim" onClick={() => { if (!enablingDnssec) setPendingApexCname(undefined) }}>
      <div className="dnssec-dialog" role="alertdialog" aria-modal="true" aria-labelledby="dnssec-dialog-title"
        onClick={event => event.stopPropagation()}
        onKeyDown={event => { if (event.key === 'Escape' && !enablingDnssec) setPendingApexCname(undefined) }}>
        <div className="dnssec-dialog-icon"><ShieldAlert size={26} aria-hidden /></div>
        <h3 id="dnssec-dialog-title">{t('根域 CNAME 需要先开启 DNSSEC', 'Apex CNAME requires DNSSEC')}</h3>
        <p>{t('根域（@）CNAME 有两种方式：CNAME 拉平（推荐）由我们定时解析目标并写入 A/AAAA，不需要 DNSSEC，任何解析器都能访问；动态合成（LUA）实时解析，但未开启 DNSSEC 时 Google 等解析器会返回 SERVFAIL。开启 DNSSEC 后我们会自动签名并同步 DS 记录到父域。',
          'An apex (@) CNAME can use flattening (recommended): we resolve the target on a schedule and publish A/AAAA, no DNSSEC needed. Dynamic synthesis (LUA) resolves in real time but returns SERVFAIL on resolvers such as Google without DNSSEC. Enabling DNSSEC signs the zone and publishes the DS record to the parent automatically.')}</p>
        {dialogError && <p className="feedback error" role="alert">{dialogError}</p>}
        <div className="dnssec-dialog-actions">
          <button type="button" className="button button-quiet" disabled={enablingDnssec}
            onClick={() => setPendingApexCname(undefined)}>{t('取消', 'Cancel')}</button>
          <button type="button" className="button button-quiet" disabled={enablingDnssec}
            onClick={() => { const form = pendingApexCname; setPendingApexCname(undefined); void perform('save', { ...form, apex_mode: 'flatten' }) }}>{t('改用 CNAME 拉平（推荐）', 'Use CNAME flattening (recommended)')}</button>
          <button type="button" className="button button-primary" disabled={enablingDnssec} autoFocus
            onClick={() => void enableDnssecAndSave()}>
            {enablingDnssec ? <LoaderCircle size={16} className="spin" aria-hidden /> : <ShieldCheck size={16} aria-hidden />}
            {enablingDnssec ? t('正在开启…', 'Enabling…') : t('一键开启 DNSSEC 并保存', 'Enable DNSSEC and save')}
          </button>
        </div>
      </div>
    </div>}
    {deleting && <DeleteRecordDialog record={deleting} hosted={hosted} blocked={blocked} busy={busy}
      cancel={() => setDeleting(undefined)} confirm={() => void perform('delete')} />}
    {records.length > 0 && <input type="search" className="field record-filter" aria-label={t('筛选记录', 'Filter records')}
      placeholder={t('按名称、类型或内容筛选', 'Filter by name, type or value')} value={query}
      onChange={event => setQuery(event.target.value)} />}
    {shown.length > 0 && <div className="record-table">
      <table>
        <thead><tr><th scope="col">{t('类型 / 名称', 'Type / name')}</th><th scope="col">{t('记录值', 'Value')}</th>
          <th scope="col">TTL</th><th scope="col">{t('状态', 'Status')}</th><th scope="col">{t('操作', 'Actions')}</th></tr></thead>
        <tbody>{shown.map(record => <tr key={record.id} className={hosted ? 'hosted-record dns-record'+(record.type==='ALIAS'&&flatten?' dns-record-flattened':'') : 'dns-record'}>
          <td><span className="record-type mono">{hosted && record.type === 'ALIAS' ? t('CNAME · 扁平化', 'CNAME · flattened') : !hosted && record.type === 'CNAME' && record.apex_mode === 'flatten' ? t('CNAME · 拉平', 'CNAME · flattened') : record.type}</span><span className="mono break-word">{record.name}</span></td>
          <td className="mono break-word">{record.values ? record.values.map(value => <span className="record-value" key={value}>{value}</span>) : <>{needsPriority(record.type) && record.priority != null ? record.priority + ' ' : ''}{record.content}</>}</td>
          <td className="mono">{record.ttl}{hosted && record.type==='ALIAS' && flatten?.effective_ttl!=null && <small className="record-value muted">{t('实际','Effective')} {flatten.effective_ttl}s</small>}</td>
          <td>{hosted && record.type==='ALIAS' && flatten ? <div className="flat-record-status">
            <span className={!loading && !mustRefresh && flatten.state==='fresh'?'positive':'muted'}>{loading||mustRefresh?t('待核对','Check pending'):flatStatus}</span>
            {flatten.state==='conflict' && <small className="error">{t('为保护已有记录，已暂停写入。','Updates paused to protect existing records.')}</small>}
            {flatten.state==='stale' && <small>{t('最长保留24小时；自动重试。','Retained for up to 24 hours; retrying automatically.')}</small>}
            {(flatten.addresses.length > 0 || flatten.last_confirmed) && <details className="flat-record-details"><summary>{flatten.addresses.length?t('当前权威地址','Current authoritative addresses'):t('确认详情','Confirmation details')}</summary>
              <div className="flat-record-details-content">
                {flatten.addresses.length>0&&<div className="mono break-word">{flatten.addresses.map(a=><span className="record-value" key={a}>{a}</span>)}</div>}
                {flatten.state==='fresh' && <small className="muted">{flatten.upstream_validated?t('上游 DNSSEC 已验证','Upstream DNSSEC validated'):t('上游未返回 DNSSEC 验证标记','No upstream DNSSEC AD flag')}</small>}
                {flatten.last_confirmed && <small className="muted">{t('上次确认','Last confirmed')} {new Date(flatten.last_confirmed).toLocaleString()}</small>}
              </div>
            </details>}
            </div> : hosted && record.type==='ALIAS' && data?.apex_alias?.mode==='managed' ? <span className="muted">{t('请编辑转换为可签名别名','Edit to convert to signable alias')}</span> : hosted && record.type==='ALIAS' && data?.apex_alias?.reason==='signed' ? <span className="muted">{t('当前权威签名方式不兼容','Current signing mode is incompatible')}</span> : hosted ? <span className={mustRefresh || loading ? 'muted' : 'positive'}>{mustRefresh || loading ? t('待核对', 'Check pending') : t('权威已确认', 'Authority confirmed')}</span> : record.sync_error ? <details className="error"><summary>{t('同步失败', 'Sync failed')}</summary><p className="break-word">{record.sync_error}</p></details>
            : !record.is_active ? t('已停用', 'Disabled')
              : record.synced_to_powerdns ? <span className="positive">{t('已同步', 'Synced')}</span> : <span className="syncing"><LoaderCircle size={14} className="spin" aria-hidden />{t('同步中', 'Syncing')}</span>}</td>
          <td><div className="dns-record-actions">
            <button type="button" className="dns-record-action" disabled={blocked}
              onClick={() => { setDeleting(undefined); setError(''); setEditing(record) }}>
              <PencilLine size={14} strokeWidth={1.7} aria-hidden /><span>{t('编辑', 'Edit')}</span>
            </button>
            <button type="button" className="dns-record-action dns-record-action-danger" disabled={blocked}
              onClick={() => { setEditing(undefined); setError(''); setDeleting(record) }}>
              <Trash2 size={14} strokeWidth={1.7} aria-hidden /><span>{t('删除', 'Delete')}</span>
            </button>
          </div></td>
        </tr>)}</tbody>
      </table>
    </div>}
    {data && !loading && !shown.length && <p className="muted">{records.length ? t('没有符合的记录。', 'No matching records.') : t('还没有 DNS 记录。', 'No DNS records yet.')}</p>}
    {hosted && (data?.protected_sets ?? 0) > 0 && <p className="muted">{t('另有不可编辑的记录集，已保留：','Additional protected RRsets preserved: ')}{data?.protected_sets}</p>}
    {!hosted && <button type="button" className="button button-quiet sync-button" disabled={blocked} onClick={() => void perform('sync')}>{t('从 PowerDNS 同步', 'Sync from PowerDNS')}</button>}
  </section>{hosted && renderAuthority?.({authority: loading ? undefined : data, loading, failed: !!listError || mustRefresh})}</>
}

function DeleteRecordDialog({record, hosted, busy, blocked, cancel, confirm}: {record:DnsRecord; hosted:boolean; busy:boolean; blocked:boolean; cancel:()=>void; confirm:()=>void}) {
  const { t } = useUi()
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => { const dialog=ref.current; dialog?.showModal(); return () => dialog?.close() }, [])
  return <dialog ref={ref} className="record-delete-dialog" aria-labelledby="record-delete-title"
    onCancel={e => { e.preventDefault(); if (!busy) cancel() }}>
    <div className="workspace-stack"><h3 id="record-delete-title">{hosted ? t('删除整个记录集？','Delete this entire RRset?') : t('确认删除记录','Delete record?')}</h3>
    <p><strong className="mono">{record.type} {record.name}</strong>{hosted && (record.values?.length ?? 0) > 1 ? ' (' + record.values!.length + ')' : ''}</p>
    <div className="row"><button type="button" autoFocus className="button button-quiet" onClick={cancel} disabled={busy}>{t('取消','Cancel')}</button>
      <button type="button" className="button button-danger" disabled={blocked} onClick={confirm}>{t('确认删除','Confirm deletion')}</button></div></div>
  </dialog>
}

function valuesFrom(form: FormData, type: RecordType, hosted = false) {
  const priority = String(form.get('priority') ?? '')
  const contents = form.getAll('content').map(value => String(value).trim())
  const priorities = form.getAll('priority').map(String)
  const values = hosted ? contents.map((value, i) => type === 'TXT' ? quoteHostedTXT(value)
    : needsPriority(type) ? String(Number(priorities[i])) + ' ' + value : value) : []
  return {
    type, values,
    name: String(form.get('name') ?? '').trim() || '@',
    content: String(form.get('content') ?? '').trim(),
    ttl: Number(form.get('ttl')),
    priority: needsPriority(type) && priority ? Number(priority) : null,
    is_active: form.get('enabled') !== null || !form.has('editing'),
    apex_mode: String(form.get('apex_mode') ?? ''),
  }
}

function RecordForm({ record, busy, blocked, hosted, hostedAlias, apexTypes, dnssecEnabled, dnssecAvailable, cancel, save }: {
  record?: DnsRecord
  busy: boolean
  blocked: boolean
  hosted: boolean
  hostedAlias?: HostedAlias
  apexTypes: RecordType[]
  dnssecEnabled?: boolean
  dnssecAvailable?: boolean
  cancel: () => void
  save: (form: ReturnType<typeof valuesFrom>) => Promise<void>
}) {
  const { t } = useUi()
  const [type, setType] = useState<RecordType>(hosted && record?.type === 'ALIAS' ? 'CNAME' : record?.type ?? 'A')
  const [name, setName] = useState(record?.name ?? '')
  const [entries, setEntries] = useState(() => (record?.values ?? [record?.content ?? '']).map((raw, id) => {
    const match = hosted && !!record && needsPriority(record.type) ? raw.match(/^(\d+)\s+(.*)$/) : null
    return { id, content: match ? match[2] : raw, priority: match ? Number(match[1]) : record?.priority }
  }))
  const nextEntry = useRef(entries.length)
  const formRef = useRef<HTMLFormElement>(null)
  useEffect(() => {
    const frame = requestAnimationFrame(() => {
      formRef.current?.querySelector<HTMLInputElement>('input:not([readonly]):not([type=hidden]):not([disabled])')?.focus({preventScroll:true})
      formRef.current?.scrollIntoView({block: 'nearest'})
    })
    return () => cancelAnimationFrame(frame)
  }, [])
  const isApexCname = type === 'CNAME' && (name.trim() === '' || name.trim() === '@')
  const [apexMode, setApexMode] = useState<'flatten' | 'lua'>(record?.apex_mode === 'lua' || (record && !record.apex_mode && record.type === 'CNAME' && (record.name === '@' || record.name === '')) ? 'lua' : 'flatten')
  const apexCnameNeedsDnssec = !hosted && isApexCname && apexMode === 'lua' && dnssecEnabled === false
  const unsupportedApex = apexCnameNeedsDnssec && dnssecAvailable === false
  const apex = name.trim() === '' || name.trim() === '@'
  const aliasConflict = hosted && apex && ((isApexCname && apexTypes.some(x => x === 'A' || x === 'AAAA')) ||
    ((type === 'A' || type === 'AAAA') && apexTypes.includes('ALIAS')))
  const unavailable = hosted && isApexCname && hostedAlias?.available !== true
  const multipleCname = hosted && type === 'CNAME' && entries.length > 1
  const invalid = unsupportedApex || aliasConflict || unavailable || multipleCname
  const types = hosted ? hostedTypes : recordTypes
  const fieldPriority = (entry: typeof entries[number]) => <label>{t('优先级', 'Priority')}<input name="priority" type="number" min={0} max={65535}
    defaultValue={entry.priority ?? (type === 'MX' ? 10 : 0)} required disabled={blocked} /></label>
  const fieldValue = (entry: typeof entries[number]) => <label>{t('记录值', 'Value')}<input name="content" defaultValue={entry.content}
    placeholder={examples[type]} spellCheck={false} autoComplete="off" required disabled={blocked} /></label>

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (blocked || invalid) return
    const controls = new FormData(event.currentTarget)
    const blank = Array.from(event.currentTarget.querySelectorAll<HTMLInputElement>('input[name=content]')).find(input => !input.value.trim())
    if (blank) { blank.focus(); return }
    void save(valuesFrom(controls, type, hosted))
  }

  return <form ref={formRef} onSubmit={submit} className="form-stack record-form">
    <h3>{record ? t('编辑记录', 'Edit record') : t('新建记录', 'New record')}</h3>
    <div className="record-fields">
      <label>{t('类型', 'Type')}<ChoiceSelect aria-label={t('记录类型','Record type')} value={type}
        options={types.map(value => ({ value, label: value }))} disabled={blocked || hosted && !!record}
        onValueChange={value => setType(value as RecordType)} /></label>
      <label>{t('主机名', 'Name')}<input name="name" placeholder="@" value={name} onChange={event => setName(event.target.value)}
        readOnly={hosted && !!record} disabled={blocked} spellCheck={false} /></label>
      <label>TTL<input name="ttl" type="number" min={hosted ? 1 : 60} max={hosted ? 2147483647 : 86400}
        defaultValue={record?.ttl ?? 3600} required disabled={blocked} /></label>
      {needsPriority(type) && fieldPriority(entries[0])}
    </div>
    {fieldValue(entries[0])}
    {hosted && entries.slice(1).map(entry => <div key={entry.id} className="record-extra-value">
      {needsPriority(type) && fieldPriority(entry)}
      {fieldValue(entry)}
      <button type="button" className="text-button error" disabled={blocked} onClick={() => setEntries(rows => rows.filter(row => row.id !== entry.id))}>{t('移除此值','Remove value')}</button>
    </div>)}
    {hosted && <>
      {type !== 'CNAME' && <button type="button" className="button button-quiet sync-button" disabled={blocked || entries.length >= 48}
        onClick={() => setEntries(rows => [...rows, {id: nextEntry.current++, content: '', priority: undefined}])}><Plus size={15} aria-hidden/>{t('添加记录值','Add value')}</button>}
      {isApexCname && <p className="muted">{hostedAlias?.mode==='managed' ? t('此根域别名会自动刷新普通 A/AAAA，由权威服务进行 DNSSEC 签名；保留 NS、SOA 和邮件记录。','This apex alias automatically refreshes ordinary A/AAAA for DNSSEC signing, preserving NS, SOA and mail records.') : t('根域别名会跟随目标的 IPv4 / IPv6 地址；NS、SOA 和邮件等记录保持不变。','An apex alias follows the target’s IPv4 / IPv6 addresses. NS, SOA and mail records remain unchanged.')}</p>}
      {unavailable && <p role="alert" className="feedback error">{hostedAlias?.reason === 'signed'
        ? t('当前签名方式或权威状态无法确认支持自动签名别名。请勿关闭 DNSSEC；可联系管理员。','The authority has not confirmed live signing for apex aliases. Keep DNSSEC enabled and contact your administrator.')
        : hostedAlias?.reason === 'secondaries' ? t('管理员尚未确认所有权威节点支持根域别名。','The administrator has not verified apex aliases on all authoritative servers.')
        : hostedAlias?.reason === 'resolver' ? t('权威服务未配置别名展开或递归解析器。请联系管理员。','Alias expansion or the recursive resolver is not configured on the authority. Contact your administrator.')
        : hostedAlias?.reason === 'disabled' ? t('管理员已停用根域别名。','The administrator has disabled apex aliases.')
        : t('未能确认权威服务支持根域别名，请刷新或联系管理员。','Apex alias support could not be confirmed. Refresh or contact your administrator.')}</p>}
      {aliasConflict && <p role="alert" className="feedback error">{t('根域别名不能与同名 A/AAAA 并存。请先核对并单独删除冲突记录，不会自动覆盖。','An apex alias cannot coexist with A/AAAA. Review and remove conflicts separately; nothing is overwritten.')}</p>}
      {multipleCname && <p role="alert" className="feedback error">{t('CNAME 只能有一个值，请先移除多余值。','CNAME permits one value. Remove the extra values first.')}</p>}
      {type === 'TXT' && <p className="muted">{t('普通文本自动加引号，已加引号的分段值保持不变。','Plain text is quoted automatically; quoted chunks are preserved.')}</p>}
      {record && <p className="muted">{t('外接域名按记录集修改，同一名称和类型的记录值一次保存。','Hosted records are edited as a set: values for the same name and type are saved together.')}</p>}
    </>}
{!hosted && isApexCname && <div className="form-stack">
      <input type="hidden" name="apex_mode" value={apexMode} />
      <label>{t('根域 CNAME 方式', 'Apex CNAME mode')}<ChoiceSelect aria-label={t('根域 CNAME 方式','Apex CNAME mode')} value={apexMode}
        options={[
          { value: 'flatten', label: t('CNAME 拉平（推荐，免 DNSSEC）', 'CNAME flattening (recommended, no DNSSEC)') },
          { value: 'lua', label: t('动态合成 LUA（需 DNSSEC）', 'Dynamic synthesis LUA (requires DNSSEC)') },
        ]} disabled={blocked}
        onValueChange={value => setApexMode(value as 'flatten' | 'lua')} /></label>
      <p className="muted">{apexMode === 'flatten'
        ? t('推荐使用 CNAME 拉平：我们每 2 分钟解析一次目标，把 A/AAAA（TTL 300）写入你的域名，不需要开启 DNSSEC，Google 等解析器都能正常访问。目标 IP 变化最多延迟几分钟生效。',
          'Flattening is recommended: we resolve the target every 2 minutes and publish A/AAAA (TTL 300). No DNSSEC needed and every resolver works; target IP changes take a few minutes to follow.')
        : t('动态合成实时解析目标，但必须开启 DNSSEC，否则 Google 等解析器会返回 SERVFAIL。',
          'Dynamic synthesis resolves in real time but requires DNSSEC, otherwise resolvers such as Google return SERVFAIL.')}</p>
    </div>}
    {unsupportedApex ? <p className="feedback error" role="alert">{t('该域名不支持开启 DNSSEC，无法使用动态合成。可改用 CNAME 拉平（推荐）。','DNSSEC activation is not supported, so dynamic synthesis cannot be used. Use CNAME flattening (recommended) instead.')}</p> :
      apexCnameNeedsDnssec && dnssecAvailable === true && <p className="dnssec-hint"><ShieldAlert size={16} aria-hidden />
      {t('该域名尚未开启 DNSSEC，动态合成保存前需要先开启；或改用 CNAME 拉平（推荐），免 DNSSEC。',
        'DNSSEC is not enabled yet. Enable it before saving dynamic synthesis, or switch to CNAME flattening (recommended), which needs no DNSSEC.')}</p>}
    {record && !hosted && <div className="row"><input type="hidden" name="editing" value="1" /><input type="checkbox" id="dns-enabled" name="enabled" defaultChecked={record.is_active} disabled={blocked}/><label htmlFor="dns-enabled">{t('启用记录', 'Enable record')}</label></div>}
    <div className="row"><button type="submit" className="button button-primary" disabled={blocked || invalid}>{busy ? t('保存中', 'Saving') : t('保存记录', 'Save record')}</button>
      <button type="button" className="button button-quiet" disabled={busy} onClick={cancel}>{t('取消', 'Cancel')}</button></div>
  </form>
}
