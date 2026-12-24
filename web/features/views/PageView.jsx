'use client'

import { Fragment, useRef } from 'react'
import Link from '@/components/route-link'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useMount, useUnmount, useWatch, afterPaint, useRoute, useI18n } from '@/features/hooks'
import { CircleX, ArrowLeft, ArrowRight } from 'lucide-react'
import axios from '../utils/axios'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import YLoader from '../components/brand/YLoader'
import { useDocsPages } from '../composables/useDocsPages'
import { DOCS_PATH } from '../config/links'
export default observer(function PageView(props) {
  const route = useRoute()
  const { t, locale } = useI18n()
  const { load, findBySlug, neighbours } = useDocsPages()
  const page = useBox(null)
  const loading = useBox(true)
  const error = useBox(null)
  const notFound = useBox(false)
  const helpful = useBox(null)
  const bodyRef = useRef(null)
  const toc = useBox([])
  const activeId = useBox('')
  const groupName = derived(() => findBySlug(route.params.slug)?.group || '')
  const prevNext = derived(() => neighbours(route.params.slug))
  const rendered = derived(() => {
    if (!page.value?.content) return ''
    return DOMPurify.sanitize(marked.parse(page.value.content))
  })
  const readMinutes = derived(() => {
    const text = (page.value?.content || '')
      .replace(/[#>*`|\-\[\]()]/g, ' ')
      .replace(/\s+/g, ' ')
      .trim()
    return Math.max(1, Math.round(text.length / 1200))
  })
  const formatDate = (date) => {
    if (!date) return ''
    return new Date(date).toLocaleDateString(locale.value === 'zh-CN' ? 'zh-CN' : 'en-GB', {
      day: 'numeric',
      month: 'short',
      year: 'numeric',
    })
  }
  const slugify = (text) =>
    text
      .toLowerCase()
      .trim()
      .replace(/[^\p{L}\p{N}]+/gu, '-')
      .replace(/^-+|-+$/g, '')
  const makeCopyButton = () => {
    const btn = document.createElement('button')
    btn.type = 'button'
    btn.className = 'docs-copy'
    btn.textContent = t('docs.copy')
    return btn
  }

  // Post-process the sanitized HTML: heading ids for the TOC, copy buttons on code
  // blocks and tables, and callout styling for blockquotes.
  // Post-process the sanitized HTML: heading ids for the TOC, copy buttons on code
  // blocks and tables, and callout styling for blockquotes.
  const enhance = async () => {
    await afterPaint()
    const root = bodyRef.current
    if (!root) return

    // A markdown body that starts with an H1 repeating the page title would
    // duplicate the header we already render above the content.
    const first = root.firstElementChild
    if (
      first?.tagName === 'H1' &&
      first.textContent.trim().toLowerCase() === (page.value?.title || '').trim().toLowerCase()
    ) {
      first.remove()
    }
    const used = new Set()
    toc.value = [...root.querySelectorAll('h2, h3')].map((h, i) => {
      const base = slugify(h.textContent) || `section-${i + 1}`
      let id = base
      let n = 2
      while (used.has(id)) id = `${base}-${n++}`
      used.add(id)
      h.id = id
      return {
        id,
        text: h.textContent,
        level: h.tagName === 'H3' ? 3 : 2,
      }
    })
    root.querySelectorAll('pre').forEach((pre) => {
      if (pre.parentElement?.classList.contains('docs-pre')) return
      const wrap = document.createElement('div')
      wrap.className = 'docs-pre'
      pre.parentNode.insertBefore(wrap, pre)
      wrap.appendChild(pre)
      wrap.appendChild(makeCopyButton())
    })
    root.querySelectorAll('table').forEach((table) => {
      if (table.closest('.docs-table-card')) return
      const card = document.createElement('div')
      card.className = 'docs-table-card'
      table.parentNode.insertBefore(card, table)
      const head = document.createElement('div')
      head.className = 'docs-table-head'
      head.appendChild(makeCopyButton())
      const scroller = document.createElement('div')
      scroller.className = 'docs-table-scroll'
      card.appendChild(head)
      card.appendChild(scroller)
      scroller.appendChild(table)
    })
    root.querySelectorAll('blockquote').forEach((q) => {
      const warn = /^\s*\[?!?\s*(warn|attention|注意|警告|caution|danger)/i.test(q.textContent)
      q.classList.add(warn ? 'docs-quote-warn' : 'docs-quote-info')
    })
    updateScrollspy()
  }
  const onBodyClick = (e) => {
    const btn = e.target.closest('.docs-copy')
    if (!btn) return
    const pre = btn.closest('.docs-pre')
    const card = btn.closest('.docs-table-card')
    let text = ''
    if (pre) {
      text = pre.querySelector('pre')?.innerText || ''
    } else if (card) {
      text = [...card.querySelectorAll('tr')]
        .map((tr) => [...tr.cells].map((c) => c.innerText).join('\t'))
        .join('\n')
    }
    if (text) navigator.clipboard?.writeText(text).catch(() => {})
    btn.textContent = t('docs.copied')
    btn.classList.add('is-copied')
    setTimeout(() => {
      btn.textContent = t('docs.copy')
      btn.classList.remove('is-copied')
    }, 1500)
  }
  const scrollToHeading = (id) => {
    document.getElementById(id)?.scrollIntoView({
      behavior: 'smooth',
      block: 'start',
    })
    history.replaceState(null, '', `#${id}`)
    activeId.value = id
  }
  const updateScrollspy = () => {
    const root = bodyRef.current
    if (!root) return
    const heads = [...root.querySelectorAll('h2[id], h3[id]')]
    let current = heads[0]?.id || ''
    for (const h of heads) {
      if (h.getBoundingClientRect().top <= 120) current = h.id
    }
    activeId.value = current
  }
  const ticking = useRef(false)
  const onScroll = () => {
    if (ticking.current) return
    ticking.current = true
    requestAnimationFrame(() => {
      updateScrollspy()
      ticking.current = false
    })
  }
  const fetchPage = async () => {
    try {
      loading.value = true
      error.value = null
      notFound.value = false
      page.value = null
      helpful.value = null
      toc.value = []
      const response = await axios.get(`/api/public/pages/${route.params.slug}`)
      page.value = response.data
      loading.value = false // body must render before enhance() can walk it
      await enhance()
    } catch (err) {
      notFound.value = err.response?.status === 404
      error.value = err.response?.data?.error || t('page.loadFailed')
    } finally {
      loading.value = false
    }
  }
  useWatch(
    () => route.params.slug,
    (slug, prev) => {
      if (slug && slug !== prev) fetchPage()
    },
  )
  useMount(() => {
    load()
    fetchPage()
    window.addEventListener('scroll', onScroll, {
      passive: true,
    })
  })
  useUnmount(() => {
    window.removeEventListener('scroll', onScroll)
  })
  return (
    <>
      <div className="flex w-full items-start gap-12 py-8 lg:py-10">
        {loading.value ? (
          <YLoader label={t('page.loading')} className="min-h-[50vh] flex-1" />
        ) : error.value ? (
          <div className="mx-auto w-full max-w-xl py-10">
            <div className="y-panel flex flex-col items-center px-6 py-14 text-center">
              <span
                className={
                  'inline-flex h-10 w-10 items-center justify-center rounded-md border border-y-line bg-y-surface-2 text-y-danger-text'
                }
              >
                <CircleX size={20} strokeWidth={1.5} />
              </span>
              <h1 className="y-h3 mt-5">
                {notFound.value ? t('docs.notFoundTitle') : t('uiPublic.page.errorTitle')}
              </h1>
              <p className="mt-2 max-w-md text-sm leading-6 text-y-muted">
                {notFound.value ? t('docs.notFoundDesc') : error.value}
              </p>
              <Link href={notFound.value ? DOCS_PATH : '/'} className="btn btn-primary mt-6">
                {notFound.value ? t('docs.backToDocs') : t('uiPublic.backHome')}
              </Link>
            </div>
          </div>
        ) : page.value ? (
          <Fragment>
            <article className="min-w-0 max-w-[760px] flex-1 pb-16">
              <nav
                aria-label={t('docs.crumbRoot')}
                className="flex flex-wrap items-center gap-2 text-[13px] text-y-faint"
              >
                <Link href={DOCS_PATH} className="transition-colors hover:text-y-text">
                  {t('docs.crumbRoot')}
                </Link>
                {groupName.value ? (
                  <Fragment>
                    <span aria-hidden="true">/</span>
                    <span>{groupName.value}</span>
                  </Fragment>
                ) : null}
                <span aria-hidden="true">/</span>
                <span className="text-y-muted">{page.value.title}</span>
              </nav>
              <header className="mt-7 flex flex-col gap-3.5">
                <h1
                  className={
                    'break-words text-[clamp(2rem,5vw,2.75rem)] font-extrabold leading-[1.05] tracking-[-0.035em] text-y-text'
                  }
                >
                  {page.value.title}
                </h1>
                <p className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[13px] text-y-faint">
                  <span>
                    {t('docs.updated', {
                      date: formatDate(page.value.updated_at),
                    })}
                  </span>
                  <span aria-hidden="true">·</span>
                  <span>
                    {t('docs.readTime', {
                      n: readMinutes.value,
                    })}
                  </span>
                </p>
              </header>
              <div
                ref={bodyRef}
                dangerouslySetInnerHTML={{
                  __html: rendered.value,
                }}
                onClick={onBodyClick}
                className="docs-body prose mt-8 max-w-none"
              />
              {prevNext.value.prev || prevNext.value.next ? (
                <div className="mt-12 flex flex-wrap gap-4 border-t border-y-line pt-7">
                  {prevNext.value.prev ? (
                    <Link href={prevNext.value.prev.to} className="docs-pn">
                      <span className="flex items-center gap-1.5 text-[13px] text-y-faint">
                        <ArrowLeft size={14} strokeWidth={1.5} /> {t('docs.previous')}
                      </span>
                      <span className="mt-1 block font-semibold text-y-text">{prevNext.value.prev.title}</span>
                    </Link>
                  ) : (
                    <span aria-hidden="true" className="hidden flex-1 sm:block" />
                  )}
                  {prevNext.value.next ? (
                    <Link href={prevNext.value.next.to} className="docs-pn text-right">
                      <span className="flex items-center justify-end gap-1.5 text-[13px] text-y-faint">
                        {t('docs.next')} <ArrowRight size={14} strokeWidth={1.5} />
                      </span>
                      <span className="mt-1 block font-semibold text-y-text">{prevNext.value.next.title}</span>
                    </Link>
                  ) : null}
                </div>
              ) : null}
              <div
                className="mt-8 flex flex-wrap items-center justify-between gap-x-6 gap-y-3 text-sm text-y-faint"
              >
                {helpful.value ? (
                  <p className="text-y-muted">{t('docs.thanks')}</p>
                ) : (
                  <p>
                    {t('docs.helpful')}{' '}
                    <button
                      type="button"
                      onClick={($event) => {
                        helpful.value = 'yes'
                      }}
                      className="ml-1 font-medium text-y-mint-text hover:underline"
                    >
                      {t('docs.yes')}
                    </button>
                    <span aria-hidden="true"> · </span>
                    <button
                      type="button"
                      onClick={($event) => {
                        helpful.value = 'no'
                      }}
                      className="font-medium text-y-mint-text hover:underline"
                    >
                      {t('docs.no')}
                    </button>
                  </p>
                )}
                <p>{t('docs.needHelp')}</p>
              </div>
            </article>
            {toc.value.length ? (
              <nav
                aria-label={t('docs.onThisPage')}
                className="sticky top-24 hidden w-[200px] shrink-0 flex-col gap-2.5 py-2 xl:flex"
              >
                <div className="mb-1 font-mono text-[11px] uppercase tracking-[0.1em] text-y-faint">
                  {t('docs.onThisPage')}
                </div>
                {(toc.value ?? []).map((h) => (
                  <a
                    key={h.id}
                    href={`#${h.id}`}
                    onClick={($event) => {
                      $event.preventDefault()
                      scrollToHeading(h.id)
                    }}
                    className={clsx('block text-[13px] leading-5 transition-colors', [
                      h.level === 3 ? 'pl-4' : '',
                      activeId.value === h.id ? 'text-y-mint-text' : 'text-y-faint hover:text-y-text',
                    ])}
                  >
                    {h.text}
                  </a>
                ))}
              </nav>
            ) : null}
          </Fragment>
        ) : null}
      </div>
    </>
  )
})
