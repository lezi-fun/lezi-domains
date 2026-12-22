'use client'

import Image from 'next/image'
import { flushSync } from 'react-dom'
import Link from '@/components/route-link'
import { usePathname } from 'next/navigation'
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import {
  ArrowUpRight, CircleUserRound, Globe2, Languages, LogIn, LogOut, Menu, Moon,
  PanelLeftClose, PanelLeftOpen, Sun, X,
} from 'lucide-react'
import mark from '../public/brand/lezidomain-mark.png'
import { dashboardHref } from '@/lib/api'
import { Navigation, repository } from './navigation'
import { useUi } from './providers'

function Preferences({ desktop = false }: { desktop?: boolean }) {
  const { t, theme, language, toggleTheme, setLanguage } = useUi()
  function switchTheme(button: HTMLButtonElement) {
    if (!document.startViewTransition || window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      toggleTheme()
      return
    }
    const root = document.documentElement
    if (root.hasAttribute('data-theme-shift')) return
    const rect = button.getBoundingClientRect()
    const x = rect.left + rect.width / 2
    const y = rect.top + rect.height / 2
    const radius = Math.hypot(Math.max(x, innerWidth - x), Math.max(y, innerHeight - y))
    root.style.setProperty('--theme-x', x + 'px')
    root.style.setProperty('--theme-y', y + 'px')
    root.style.setProperty('--theme-radius', Math.ceil(radius) + 'px')
    root.setAttribute('data-theme-shift', '')
    const transition = document.startViewTransition(() => flushSync(toggleTheme))
    void transition.finished.finally(() => {
      root.removeAttribute('data-theme-shift')
      for (const key of ['--theme-x', '--theme-y', '--theme-radius']) root.style.removeProperty(key)
    })
  }

  return <>
    <button className="icon-button language-button" type="button"
      title={t('切换为英文', 'Switch to Chinese')} aria-label={t('切换为英文', 'Switch to Chinese')}
      onClick={() => setLanguage(language === 'zh-CN' ? 'en-US' : 'zh-CN')}>
      <Languages size={17} aria-hidden /> <span>{desktop ? t('简体中文', 'English') : t('中', 'EN')}</span>
    </button>
    <button className="icon-button theme-button" type="button" onClick={event => switchTheme(event.currentTarget)}
      title={theme === 'dark' ? t('使用浅色主题', 'Use light theme') : t('使用深色主题', 'Use dark theme')}
      aria-label={theme === 'dark' ? t('使用浅色主题', 'Use light theme') : t('使用深色主题', 'Use dark theme')}>
      {theme === 'dark' ? <Sun size={18} aria-hidden /> : <Moon size={18} aria-hidden />}
    </button>
  </>
}

function AccountEntry() {
  const { t, session } = useUi()
  const pathname = usePathname()
  if (session?.signedIn) {
    return <Link href={dashboardHref} prefetch={false} className="dashboard-entry">
      <CircleUserRound size={18} strokeWidth={1.7} aria-hidden />{t('仪表盘', 'Dashboard')}
    </Link>
  }
  if (!session || pathname === '/login' || pathname === '/auth/callback') return null
  return <Link href="/login" className="mobile-signin">{t('登录', 'Sign in')}</Link>
}

// Keep the scroll container independent of the keyed page. Restore only on
// entry, so clicking even a partially visible item doesn't move the menu.
function useMenuScroll(key: string | null) {
  const ref = useRef<HTMLElement>(null)
  useLayoutEffect(() => {
    const menu = ref.current
    if (!menu || !key) return
    const restore = () => {
      if (!menu.clientHeight) return
      try { menu.scrollTop = Number(sessionStorage.getItem(key)) || 0 } catch {}
      const current = menu.querySelector<HTMLElement>('[aria-current="page"]')
      if (!current) return
      const item = current.getBoundingClientRect()
      const viewport = menu.getBoundingClientRect()
      if (item.bottom <= viewport.top || item.top >= viewport.bottom) {
        menu.scrollTop += item.top - viewport.top - (menu.clientHeight - item.height) / 2
      }
    }
    const remember = () => {
      if (!menu.clientHeight) return
      try { sessionStorage.setItem(key, String(menu.scrollTop)) } catch {}
    }
    const desktop = matchMedia('(min-width: 1024px)')
    restore()
    desktop.addEventListener('change', restore)
    menu.addEventListener('scroll', remember, { passive: true })
    return () => {
      desktop.removeEventListener('change', restore)
      menu.removeEventListener('scroll', remember)
    }
  }, [key])
  return ref
}

function MobileHeader() {
  const { t, siteName, session, signOut } = useUi()
  const path = usePathname()
  const dialog = useRef<HTMLDialogElement>(null)
  const [open, setOpen] = useState(false)
  function close() {
    dialog.current?.close()
  }

  const nav = useMenuScroll(open && session ? 'feok:mobile-menu' : null)
  useEffect(close, [path])
  useEffect(() => {
    const desktop = window.matchMedia('(min-width: 1024px)')
    desktop.addEventListener('change', close)
    return () => desktop.removeEventListener('change', close)
  }, [])

  const brand = <Link href="/" className="mobile-brand" onClick={close}>
    <Image src={mark} width={28} height={28} alt="" unoptimized />
    <span>{siteName}</span>
  </Link>

  return <header className="mobile-bar">
    <button type="button" className="menu-trigger" aria-controls="site-drawer" aria-haspopup="dialog"
      aria-label={t('菜单', 'Menu')} aria-expanded={open}
      onClick={() => { dialog.current?.showModal(); setOpen(true) }}>
      <Menu size={21} aria-hidden />
    </button>
    {brand}
    <AccountEntry />
    <dialog id="site-drawer" ref={dialog} className="mobile-sheet" aria-label={t('菜单', 'Menu')}
      onClick={event => { if (event.target === event.currentTarget) close() }} onClose={() => setOpen(false)}>
      <div className="sheet-body">
        <div className="sheet-top">
          {brand}
          <button type="button" className="menu-trigger" aria-label={t('关闭', 'Close')} onClick={close}>
            <X size={21} aria-hidden />
          </button>
        </div>
        <nav ref={nav} className="sheet-scroll" aria-label={t('主导航', 'Main navigation')} onClick={event => {
          if ((event.target as Element).closest('a')) close()
        }}>
          <Navigation mobile />
        </nav>
        <div className="sheet-tools">
          <div className="sheet-controls"><Preferences /></div>
          {session?.signedIn && <button type="button" className="sheet-logout" onClick={() => {
            close()
            signOut()
            window.location.assign('/')
          }}><LogOut size={17} aria-hidden />{t('退出登录', 'Sign out')}</button>}
        </div>
      </div>
    </dialog>
  </header>
}

function DesktopSidebar() {
  const { t, siteName, session, signOut } = useUi()
  const path = usePathname()
  const [compact, setCompact] = useState(false)
  const toggleLabel = compact ? t('展开侧栏', 'Expand sidebar') : t('收起侧栏', 'Collapse sidebar')
  const Toggle = compact ? PanelLeftOpen : PanelLeftClose

  const adminMenu = session?.user?.is_admin && (path === '/admin' || path.startsWith('/admin/'))
  const nav = useMenuScroll(session ? (adminMenu ? 'feok:admin-menu' : 'feok:site-menu') : null)

  // A single marker moves inside the scroll container without moving its links.
  useLayoutEffect(() => {
    const menu = nav.current
    if (!menu) return
    const link = menu.querySelector<HTMLElement>('[aria-current="page"]')
    if (!link) {
      delete menu.dataset.marker
      return
    }
    const place = () => {
      const { offsetHeight, offsetTop } = link
      if (!offsetHeight) return
      menu.style.setProperty('--active-y', offsetTop + 'px')
      menu.style.setProperty('--active-height', offsetHeight + 'px')
      menu.dataset.marker = ''
    }
    place()
    const resize = new ResizeObserver(place)
    resize.observe(menu)
    resize.observe(link)
    return () => resize.disconnect()
  }, [nav, path, session, compact])

  return <aside className="desktop-sidebar" data-compact={compact} aria-label={t('侧栏', 'Sidebar')}>
    <div className="sidebar-top">
      <Link className="brand" href="/" title={siteName}>
        <Image src={mark} alt="" width={31} height={31} unoptimized />
        <span>{siteName}</span>
      </Link>
      <button className="icon-button" type="button" title={toggleLabel} aria-label={toggleLabel}
        aria-controls="desktop-menu" aria-expanded={!compact} onClick={() => setCompact(value => !value)}>
        <Toggle size={18} strokeWidth={1.7} aria-hidden />
      </button>
    </div>
    <nav ref={nav} id="desktop-menu" className="sidebar-menu"
      aria-label={t('主导航', 'Main navigation')}>
      <Navigation />
    </nav>
    <div className="sidebar-bottom">
      <div className="sidebar-tools"><Preferences desktop /></div>
      {session?.signedIn ? <div className="sidebar-user">
        <Link href={dashboardHref} prefetch={false} className="sidebar-identity" title={t('仪表盘', 'Dashboard')}>
          <CircleUserRound size={25} strokeWidth={1.6} aria-hidden />
          <span><strong>{session.user?.username}</strong><small>{t('仪表盘', 'Dashboard')}</small></span>
        </Link>
        <button className="icon-button" type="button" title={t('退出登录', 'Sign out')}
          aria-label={t('退出登录', 'Sign out')} onClick={() => {
            signOut()
            window.location.assign('/')
          }}><LogOut size={17} aria-hidden /></button>
      </div> : session && <Link className="sidebar-signin button button-primary" href="/login"
        title={t('登录', 'Sign in')} aria-current={path === '/login' ? 'page' : undefined}>
        <LogIn size={17} aria-hidden /><span>{t('登录', 'Sign in')}</span>
      </Link>}
    </div>
  </aside>
}

export function SiteNavigation() {
  const { t } = useUi()
  return <>
    <a href="#main-content" className="skip-link">{t('跳到主要内容', 'Skip to content')}</a>
    <MobileHeader />
    <DesktopSidebar />
  </>
}

export function Footer() {
  const { siteName, t } = useUi()
  return (
    <footer className="site-footer">
      <div className="container footer-inner">
        <Link href="/" className="brand"><Globe2 size={18} aria-hidden />{siteName}</Link>
        <nav aria-label={t('页脚', 'Footer')}>
          <Link href="/acceptable-use">{t('使用规则', 'Acceptable use')}</Link>
          <Link href="/report">{t('滥用举报', 'Report abuse')}</Link>
          <a href="mailto:support@lezi.chat">support@lezi.chat</a>
          <a href="mailto:abuse@feok.uk">abuse@feok.uk</a>
          <a href="mailto:security@feok.uk">security@feok.uk</a>
          <a href={repository}>GitHub <ArrowUpRight size={13} aria-hidden /></a>
        </nav>
      </div>
    </footer>
  )
}
