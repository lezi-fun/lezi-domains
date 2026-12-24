'use client'

import { ChoiceSelect } from '@/components/choice-select'
import { CalendarDays, Check, ChevronRight, Globe2, Infinity as Infinite, LoaderCircle, Search, X } from 'lucide-react'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { api, ApiError, errorText, type Domain } from '@/lib/api'
import { useJson } from '@/lib/client'
import { useUi } from './providers'

type Owner = { id: number; username: string; email: string }
type Root = { id: number; domain: string; is_active: boolean; provider_paused?: boolean }
type Props = { onCancel: () => void; onCreated: (domain: Domain, requestedLifetime: boolean) => void }

function OwnerLabel({ owner }: { owner: Owner }) {
  return <>
    <span className="owner-initial" aria-hidden>{owner.username.slice(0, 1).toUpperCase()}</span>
    <span className="owner-info"><strong>{owner.username}</strong><small>{owner.email} · ID {owner.id}</small></span>
  </>
}

export function AdminDomainDialog({ onCancel, onCreated }: Props) {
  const { t } = useUi()
  const dialog = useRef<HTMLDialogElement>(null)
  const userField = useRef<HTMLInputElement>(null)
  const nameField = useRef<HTMLInputElement>(null)
  const [query, setQuery] = useState('')
  const [users, setUsers] = useState<Owner[]>()
  const [searchFailed, setSearchFailed] = useState(false)
  const [owner, setOwner] = useState<Owner>()
  const [name, setName] = useState('')
  const [rootId, setRootId] = useState<number>()
  const [years, setYears] = useState(1)
  const [lifetime, setLifetime] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const roots = useJson<{ root_domains: Root[]; supports_lifetime_grants?: boolean }>('/admin/root-domains', true)
  const supportsLifetime = roots.data?.supports_lifetime_grants === true
  const options = roots.data?.root_domains?.filter(item => item.is_active && !item.provider_paused) ?? []
  const root = options.find(item => item.id === rootId) ?? (options.length === 1 ? options[0] : undefined)
  const label = name.trim().toLowerCase()
  const valid = /^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$/.test(label)
  const term = (n: number) => t(n + ' 年', n + (n === 1 ? ' year' : ' years'))
  const canCreate = Boolean(owner && root && valid && !saving && (!lifetime || supportsLifetime))
  const keyword = query.trim()

  useEffect(() => {
    const el = dialog.current!
    const trigger = document.activeElement
    el.showModal()
    userField.current?.focus()
    return () => {
      el.close()
      if (trigger instanceof HTMLElement && trigger.isConnected) trigger.focus({ preventScroll: true })
    }
  }, [])

  useEffect(() => {
    if (owner || !keyword) return
    const controller = new AbortController()
    const timer = setTimeout(async () => {
      try {
        const data = await api<{ users: Owner[] }>('/admin/users?search=' + encodeURIComponent(keyword) + '&page=1&page_size=8',
          { authenticated: true, signal: controller.signal })
        if (!controller.signal.aborted) setUsers(data.users || [])
      } catch {
        if (!controller.signal.aborted) setSearchFailed(true)
      }
    }, 240)
    return () => { clearTimeout(timer); controller.abort() }
  }, [keyword, owner])

  function choose(user: Owner) {
    setOwner(user)
    setQuery('')
    setUsers(undefined)
    nameField.current?.focus()
  }

  function dismiss() {
    const node = dialog.current
    if (!node || saving || node.inert) return
    // Let the modal finish its exit before restoring focus to the trigger.
    node.inert = true
    node.dataset.closing = ''
    void Promise.allSettled(node.getAnimations().map(animation => animation.finished)).then(onCancel)
  }

  async function create(event: FormEvent) {
    event.preventDefault()
    if (!canCreate || !owner || !root || dialog.current?.inert) return
    setSaving(true)
    setError('')
    try {
      const result = await api<{ domain: Domain }>('/admin/domains', {
        method: 'POST', authenticated: true, signal: AbortSignal.timeout(20000),
        body: {
          user_id: owner.id, root_domain_id: root.id, subdomain: label,
          years: lifetime ? 0 : years, is_lifetime: lifetime,
        },
      })
      onCreated(result.domain, lifetime)
    } catch (failure) {
      setError(failure instanceof ApiError && failure.status === 409
        ? t('该域名已被注册，请更换名称。', 'That domain is already taken. Choose another name.')
        : errorText(failure, t('创建结果未确认，请先检查域名列表。', 'Check the domain list before retrying.')))
      setSaving(false)
    }
  }

  return <dialog ref={dialog} aria-labelledby="new-domain-title" className="create-domain"
    onCancel={event => { event.preventDefault(); dismiss() }}
    onClick={event => { if (event.target === event.currentTarget) dismiss() }}>
    <form onSubmit={create} onChange={() => setError('')}>
      <header>
        <span className="create-icon"><Globe2 size={21} aria-hidden /></span>
        <h2 id="new-domain-title">{t('为用户新增域名', 'Add domain for user')}</h2>
        <button type="button" className="icon-button" onClick={dismiss} disabled={saving}
          aria-label={t('关闭', 'Close')}><X size={19} /></button>
      </header>
      <fieldset className="create-fields" disabled={saving}>
        <div className="create-field">
          <label htmlFor={owner ? undefined : 'new-domain-owner'}>{t('域名所有者', 'Domain owner')}</label>
          {owner ? <div className="owner-choice">
            <OwnerLabel owner={owner} />
            <button type="button" className="text-button" onClick={() => {
              setOwner(undefined)
              requestAnimationFrame(() => userField.current?.focus())
            }}>{t('更换', 'Change')}</button>
          </div> : <div className="owner-search">
            <Search size={17} aria-hidden />
            <input id="new-domain-owner" ref={userField} type="search" value={query}
              autoComplete="off" placeholder={t('搜索用户名或邮箱', 'Find by username or email')}
              onChange={event => {
                const value = event.target.value
                if (value.trim() !== keyword) { setUsers(undefined); setSearchFailed(false) }
                setQuery(value)
              }}
              onKeyDown={event => {
                if (event.key === 'Enter' && !event.nativeEvent.isComposing) {
                  event.preventDefault()
                  if (users?.length === 1) choose(users[0])
                }
              }} />
            {keyword && <div className="owner-options" aria-live="polite">
              {searchFailed ? <p>{t('查询失败，请重新搜索。', 'Search failed. Try again.')}</p>
                : !users ? <p>{t('正在搜索…', 'Searching…')}</p>
                : !users.length ? <p>{t('没有找到匹配的用户', 'No matching users')}</p>
                : users.map(user => <button key={user.id} type="button" onClick={() => choose(user)}>
                  <OwnerLabel owner={user} /><ChevronRight size={16} aria-hidden />
                </button>)}
            </div>}
          </div>}
        </div>
        <div className="create-field">
          <label htmlFor="admin-domain-subdomain">{t('域名', 'Domain')}</label>
          <div className="domain-compose">
            <input ref={nameField} id="admin-domain-subdomain" value={name} placeholder="studio"
              maxLength={63} spellCheck={false} autoComplete="off" autoCapitalize="none"
              onChange={event => setName(event.target.value)} aria-invalid={!!label && !valid} />
            <ChoiceSelect id="admin-domain-root" value={root?.id ?? ''} aria-label={t('根域名', 'Root domain')}
              placeholder={roots.loading ? '…' : t('选择后缀', 'Select suffix')}
              options={options.map(item => ({ value: item.id, label: '.' + item.domain }))}
              onValueChange={value => { setRootId(Number(value)); setError('') }} />
          </div>
          {roots.error ? <button className="text-button" type="button" onClick={roots.reload}>{t('重新加载后缀', 'Retry loading suffixes')}</button>
            : !roots.loading && !options.length ? <small>{t('请先在根域名管理中启用后缀。', 'Enable a root domain first.')}</small> : null}
          {label && !valid && <small className="error" role="alert">{t('限 3–63 个字母、数字或连字符，首尾不能是连字符。', 'Use 3–63 letters, digits or hyphens. No leading or trailing hyphen.')}</small>}
        </div>
        <div className="create-field">
          <span id="term-label">{t('有效期', 'Registration term')}</span>
          <div className="domain-terms" role="group" aria-labelledby="term-label">
            <button type="button" aria-pressed={!lifetime} onClick={() => setLifetime(false)}>
              <CalendarDays size={17} aria-hidden />{t('按年', 'Fixed term')}{!lifetime && <Check size={15} aria-hidden />}
            </button>
            <button type="button" aria-pressed={lifetime} disabled={!supportsLifetime} onClick={() => setLifetime(true)}>
              <Infinite size={19} aria-hidden />{t('永久', 'Lifetime')}{lifetime && <Check size={15} aria-hidden />}
            </button>
          </div>
          {roots.data && !supportsLifetime && <small role="status">
            {t('请先更新后端，再创建永久域名。', 'Update the API to enable lifetime domains.')}
          </small>}
          <div className="term-detail" key={String(lifetime)}>
            {lifetime ? <span>{t('无到期日，无需续费。', 'No expiration or renewal required.')}</span>
              : <><label htmlFor="admin-domain-years">{t('注册年限', 'Duration')}</label>
                <ChoiceSelect id="admin-domain-years" value={years}
                  options={Array.from({ length: 10 }, (_, i) => ({ value: i + 1, label: term(i + 1) }))}
                  onValueChange={value => { setYears(Number(value)); setError('') }} /></>}
          </div>
        </div>
        <div className="domain-review" aria-live="polite">
          <span className="mono">{valid && root ? label + '.' + root.domain : t('域名预览', 'Domain preview')}</span>
          <strong>{lifetime ? t('永久有效', 'Lifetime') : term(years)}</strong>
        </div>
        {error && <p className="error" role="alert">{error}</p>}
      </fieldset>
      <footer>
        <button type="button" className="button button-quiet" onClick={dismiss} disabled={saving}>{t('取消', 'Cancel')}</button>
        <button type="submit" className="button button-primary" disabled={!canCreate}>
          {saving && <LoaderCircle className="spin" size={16} aria-hidden />}
          {saving ? t('正在创建…', 'Creating…') : lifetime ? t('创建永久域名', 'Create lifetime domain') : t('创建域名', 'Create domain')}
        </button>
      </footer>
    </form>
  </dialog>
}
