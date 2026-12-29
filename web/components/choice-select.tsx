'use client'

import { Check, ChevronDown, Search } from 'lucide-react'
import { useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { useUi } from './providers'

type Value = string | number
type Option = { value: Value; label: string; icon?: ReactNode }
type Props = {
  value: Value
  options: Option[]
  onValueChange: (value: string) => void
  placeholder?: string
  disabled?: boolean
  required?: boolean
  id?: string
  className?: string
  'aria-label'?: string
  'aria-invalid'?: boolean
  'aria-describedby'?: string
}

// Keep the popup in a modal's focus scope, outside any scrollable form or table.
export function ChoiceSelect({ value, options, onValueChange, placeholder, disabled, required,
  id, className = '', 'aria-label': label, 'aria-invalid': invalid, 'aria-describedby': description }: Props) {
  const { t } = useUi()
  const listId = useId()
  const trigger = useRef<HTMLButtonElement>(null)
  const popup = useRef<HTMLDivElement>(null)
  const filter = useRef<HTMLInputElement>(null)
  const [host, setHost] = useState<Element | null>(null)
  const [query, setQuery] = useState('')
  const [active, setActive] = useState(0)
  const selected = options.findIndex(item => String(item.value) === String(value))
  const searchable = options.length > 8
  const term = query.trim().toLowerCase()
  const matches = term ? options.filter(item => item.label.toLowerCase().includes(term)) : options
  const open = !!host && !disabled && !!options.length

  function show() {
    const button = trigger.current!
    setQuery('')
    setActive(Math.max(0, selected))
    setHost(button.closest('dialog[open]') || document.body)
  }

  function close(restoreFocus = false) {
    setHost(null)
    if (restoreFocus) trigger.current?.focus({ preventScroll: true })
  }

  function choose(item: Option) {
    close(true)
    if (String(item.value) !== String(value)) onValueChange(String(item.value))
  }

  useLayoutEffect(() => {
    if (!open) {
      if (host) setHost(null)
      return
    }
    const button = trigger.current!
    const panel = popup.current!
    const dialog = button.closest('dialog[open]')
    const viewport = window.visualViewport
    function position() {
      const rect = button.getBoundingClientRect()
      const margin = 10
      const left = (viewport?.offsetLeft ?? 0) + margin
      const top = (viewport?.offsetTop ?? 0) + margin
      const right = left + (viewport?.width ?? innerWidth) - margin * 2
      const bottom = top + (viewport?.height ?? innerHeight) - margin * 2
      const above = rect.top - top - 6
      const below = bottom - rect.bottom - 6
      const up = below < Math.min(314, panel.scrollHeight + 2) && above > below
      const width = Math.min(right - left, Math.max(rect.width, 172))
      panel.style.minWidth = width + 'px'
      panel.style.maxWidth = Math.min(Math.max(340, width), right - left) + 'px'
      panel.style.maxHeight = Math.max(0, Math.min(314, up ? above : below)) + 'px'
      const edge = dialog?.getBoundingClientRect().right ?? right
      const x = rect.left + panel.offsetWidth > edge ? rect.right - panel.offsetWidth : rect.left
      panel.style.left = Math.max(left, Math.min(x, right - panel.offsetWidth)) + 'px'
      panel.style.top = (up ? rect.top - 6 - panel.offsetHeight : rect.bottom + 6) + 'px'
      panel.dataset.side = up ? 'top' : 'bottom'
    }
    function outside(event: Event) {
      const target = event.target as Node
      if (!button.contains(target) && !panel.contains(target)) setHost(null)
    }
    function scrolled(event: Event) {
      if (!(event.target instanceof Node && panel.contains(event.target))) position()
    }
    position()
    const observer = new ResizeObserver(position)
    observer.observe(button)
    observer.observe(panel)
    document.addEventListener('pointerdown', outside, true)
    document.addEventListener('focusin', outside, true)
    window.addEventListener('scroll', scrolled, true)
    window.addEventListener('resize', position)
    viewport?.addEventListener('resize', position)
    viewport?.addEventListener('scroll', position)
    return () => {
      observer.disconnect()
      document.removeEventListener('pointerdown', outside, true)
      document.removeEventListener('focusin', outside, true)
      window.removeEventListener('scroll', scrolled, true)
      window.removeEventListener('resize', position)
      viewport?.removeEventListener('resize', position)
      viewport?.removeEventListener('scroll', position)
    }
  }, [host, open])

  useLayoutEffect(() => {
    if (!open) return
    const row = popup.current?.querySelector<HTMLElement>('[data-active="true"]')
    const list = row?.parentElement
    if (!row || !list) return
    const bounds = list.getBoundingClientRect()
    const item = row.getBoundingClientRect()
    if (item.top < bounds.top) list.scrollTop += item.top - bounds.top
    if (item.bottom > bounds.bottom) list.scrollTop += item.bottom - bounds.bottom
  }, [open, active, term])

  function navigate(event: KeyboardEvent) {
    if (event.nativeEvent.isComposing) return
    const typing = event.target === filter.current
    const key = event.key
    if (key === 'Tab') {
      if (open) close(typing)
      return
    }
    if (key === 'Escape' && open) {
      event.preventDefault()
      event.stopPropagation()
      close(true)
      return
    }
    if (typing && (key === ' ' || key === 'Home' || key === 'End')) return
    if (['ArrowDown', 'ArrowUp', 'Home', 'End', 'Enter', ' '].includes(key)) {
      event.preventDefault()
      if (!open) {
        show()
        if (key === 'Home') setActive(0)
        if (key === 'End') setActive(options.length - 1)
      } else if (key === 'Enter' || key === ' ') {
        if (matches[active]) choose(matches[active])
      } else if (key === 'Home') setActive(0)
      else if (key === 'End') setActive(matches.length - 1)
      else if (matches.length) setActive((active + (key === 'ArrowDown' ? 1 : -1) + matches.length) % matches.length)
    } else if (!typing && key.length === 1 && !event.metaKey && !event.ctrlKey && !event.altKey) {
      event.preventDefault()
      if (!open) show()
      if (searchable) {
        setQuery(key)
        setActive(0)
        requestAnimationFrame(() => filter.current?.focus({ preventScroll: true }))
      } else {
        const index = options.findIndex(option => option.label.toLowerCase().startsWith(key.toLowerCase()))
        if (index >= 0) setActive(index)
      }
    }
  }

  const activeId = open && matches[active] ? listId + '-' + active : undefined
  return <>
    <button id={id} type="button" ref={trigger} role="combobox" aria-label={label}
      aria-expanded={open} aria-controls={open ? listId : undefined} aria-haspopup="listbox"
      aria-required={required} aria-invalid={invalid} aria-describedby={description} aria-activedescendant={activeId} disabled={disabled || !options.length}
      className={'choice-select ' + className} onKeyDown={navigate} onClick={() => open ? close() : show()}>
      <span className={options[selected]?.icon?'choice-icon-label':undefined}>{options[selected]?.icon}{options[selected]?.label ?? placeholder ?? t('请选择', 'Select')}</span>
      <ChevronDown size={16} aria-hidden />
    </button>
    {open && createPortal(<div ref={popup} className="choice-popup" onKeyDown={navigate}
      onClick={event => event.stopPropagation()}>
      {searchable && <div className="choice-search">
        <Search size={16} aria-hidden />
        <input ref={filter} size={1} autoComplete="off" role="combobox" aria-controls={listId} aria-expanded
          aria-label={t('搜索选项', 'Search options')} aria-activedescendant={activeId}
          placeholder={t('搜索选项', 'Search options')} value={query}
          onChange={event => { event.stopPropagation(); setQuery(event.target.value); setActive(0) }} />
      </div>}
      <div id={listId} role="listbox" className="choice-list" aria-label={label || t('选项', 'Options')}>
        {matches.map((option, i) => {
          const checked = String(value) === String(option.value)
          return <div key={option.value} role="option" id={listId + '-' + i}
            aria-selected={checked} data-active={active === i} className="choice-option"
            onMouseDown={event => event.preventDefault()} onClick={() => choose(option)}>
            <span className={option.icon?'choice-icon-label':undefined}>{option.icon}{option.label}</span>{checked && <Check size={16} aria-hidden />}
          </div>
        })}
      </div>
      {!matches.length && <div className="choice-empty" role="status">{t('没有匹配的选项', 'No matches')}</div>}
    </div>, host)}
  </>
}
