'use client'

import { Fragment, useRef } from 'react'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useUnmount, useWatch, useRouter, useI18n } from '@/features/hooks'
import { Search } from 'lucide-react'
export default observer(function DocsSearch(props) {
  const { items = [] } = props
  const { t } = useI18n()
  const router = useRouter()
  const rootRef = useRef(null)
  const inputRef = useRef(null)
  const query = useBox('')
  const open = useBox(false)
  const active = useBox(0)
  const isMac =
    typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent)
  const shortcut = isMac ? '⌘K' : 'Ctrl K'
  const results = derived(() => {
    const q = query.value.trim().toLowerCase()
    if (!q) return props.items
    return props.items
      .map((item) => {
        const title = item.title.toLowerCase()
        const at = title.indexOf(q)
        const slugHit = item.slug && item.slug.includes(q)
        return {
          item,
          score: at === 0 ? 0 : at > 0 ? 1 : slugHit ? 2 : -1,
        }
      })
      .filter((r) => r.score >= 0)
      .sort((a, b) => a.score - b.score)
      .map((r) => r.item)
  })
  useWatch(query, () => {
    active.value = 0
    open.value = true
  })
  const go = (item) => {
    if (!item) return
    query.value = ''
    open.value = false
    inputRef.current?.blur()
    router.push(item.to)
  }
  const onKeydown = (e) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      open.value = true
      active.value = Math.min(active.value + 1, results.value.length - 1)
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      active.value = Math.max(active.value - 1, 0)
    } else if (e.key === 'Enter') {
      e.preventDefault()
      go(results.value[active.value])
    } else if (e.key === 'Escape') {
      open.value = false
      inputRef.current?.blur()
    }
  }
  const onGlobalKeydown = (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault()
      inputRef.current?.focus()
      inputRef.current?.select()
    }
  }
  useMount(() => window.addEventListener('keydown', onGlobalKeydown))
  useUnmount(() => window.removeEventListener('keydown', onGlobalKeydown))
  return (
    <>
      <div ref={rootRef} className="relative w-full">
        <label className="relative flex w-full">
          <span className="sr-only">{t('docs.searchLabel')}</span>
          <Search
            size={16}
            strokeWidth={1.75}
            className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-y-faint"
          />
          <input
            ref={inputRef}
            type="search"
            role="combobox"
            aria-expanded={open.value}
            aria-controls="docs-search-results"
            aria-autocomplete="list"
            aria-activedescendant={
              open.value && results.value[active.value] ? `docs-search-opt-${active.value}` : undefined
            }
            placeholder={t('docs.search')}
            autoComplete="off"
            spellCheck="false"
            value={query.value ?? ''}
            onFocus={($event) => {
              open.value = true
            }}
            onBlur={($event) => {
              open.value = false
            }}
            onKeyDown={onKeydown}
            onChange={($event) => {
              query.value = $event.currentTarget.value
            }}
            className={
              'docs-search-input h-10 w-full rounded-md border border-y-line bg-y-surface pl-9 pr-16 text-sm text-y-text placeholder:text-y-faint'
            }
          />
          <span
            aria-hidden="true"
            className="y-kbd pointer-events-none absolute right-2.5 top-1/2 -translate-y-1/2"
          >
            {shortcut}
          </span>
        </label>
        {open.value ? (
          <div
            id="docs-search-results"
            role="listbox"
            className={
              'absolute left-0 right-0 top-full z-50 mt-2 max-h-[min(24rem,70vh)] overflow-y-auto rounded-md border border-y-line bg-y-surface p-1.5'
            }
          >
            {results.value.length ? (
              <Fragment>
                {(results.value ?? []).map((item, i) => (
                  <button
                    id={`docs-search-opt-${i}`}
                    key={item.to}
                    type="button"
                    role="option"
                    aria-selected={i === active.value}
                    onMouseDown={($event) => {
                      $event.preventDefault()
                    }}
                    onMouseEnter={($event) => {
                      active.value = i
                    }}
                    onClick={($event) => {
                      go(item)
                    }}
                    className={clsx(
                      'flex w-full items-center justify-between gap-3 rounded-sm px-3 py-2 text-left text-sm transition-colors',
                      i === active.value ? 'bg-y-surface-2 text-y-text' : 'text-y-muted',
                    )}
                  >
                    <span className="truncate">{item.title}</span>
                    <span className="shrink-0 font-mono text-[11px] uppercase tracking-[0.08em] text-y-faint">
                      {item.group}
                    </span>
                  </button>
                ))}
              </Fragment>
            ) : (
              <p className="px-3 py-2 text-sm text-y-faint">
                {t('docs.noResults', {
                  q: query.value,
                })}
              </p>
            )}
          </div>
        ) : null}
      </div>
    </>
  )
})
