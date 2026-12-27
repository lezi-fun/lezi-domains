'use client'

import { Suspense, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { usePathname, useRouter } from 'next/navigation'
import { observer } from 'mobx-react-lite'
import { CircleCheck, CircleAlert, Info, X } from 'lucide-react'
import { Workspace } from '@/components/workspace'
import { WorkspaceLoading } from '@/components/workspace-loading'
import { useUi } from '@/components/providers'
import { ToastContext } from './hooks'
import { useDocsPages } from './composables/useDocsPages'
import DocsSidebar from './components/docs/DocsSidebar'
import DocsSearch from './components/docs/DocsSearch'
import YLoader from './components/brand/YLoader'

const Documentation = observer(function Documentation({ children }) {
  const { groups, policies, searchable, loading, failed, load } = useDocsPages()
  const { t } = useUi()
  useEffect(() => { void load() }, [])
  const index = <DocsSidebar groups={groups.value} policies={policies.value} loading={loading.value}
    failed={failed.value} onRetry={() => load(true)} />
  return <div className="container docs-frame">
    <aside>
      <DocsSearch items={searchable.value} />
      <details className="docs-fold"><summary>{t('文档目录', 'Contents')}</summary>{index}</details>
      <div className="docs-index">{index}</div>
    </aside>
    {children}
  </div>
})

// The server placeholder is only needed for hydration, not for later route changes.
const subscribe = () => () => {}
const mounted = () => true
const server = () => false

function Frame({ kind, children, publicIntro }) {
  const { t, session, theme } = useUi()
  const path = usePathname()
  const router = useRouter()
  const ready = useSyncExternalStore(subscribe, mounted, server)
  const [message, setMessage] = useState(null)
  const timeout = useRef()
  const [toast] = useState(() => {
    const notify = tone => (text, duration = 3500) => {
      clearTimeout(timeout.current)
      setMessage({ text, tone })
      timeout.current = setTimeout(() => setMessage(null), duration)
    }
    return { success: notify('success'), warning: notify('warning'), error: notify('error'), info: notify('info') }
  })

  useEffect(() => () => clearTimeout(timeout.current), [])

  useEffect(() => {
    if (kind === 'admin' && session?.signedIn === false) router.replace('/login?next=' + encodeURIComponent(path + window.location.search))
  }, [kind, session?.signedIn, path, router])

  if (kind === 'admin' && (!ready || !session?.signedIn)) {
    return <WorkspaceLoading label={session?.signedIn === false
      ? t('正在前往登录', 'Opening sign-in') : t('正在加载管理后台', 'Loading administration')} />
  }
  if (!ready) {
    return kind === 'account'
      ? <WorkspaceLoading label={t('正在加载工作区', 'Loading workspace')} />
      : publicIntro || <YLoader label={t('正在加载', 'Loading')} />
  }
  if (kind === 'admin' && !session?.user?.is_admin) return <div role="alert" className="container view-empty">
    {t('此页面需要管理员权限。', 'Administrator access required.')}
  </div>

  const ToastIcon = message?.tone === 'success' ? CircleCheck : message?.tone === 'info' ? Info : CircleAlert
  return <ToastContext.Provider value={toast}>
    <div className="portal" data-theme={theme === 'light' ? 'feok-light' : 'feok'}
      data-path={path}>
      {kind === 'account' ? <Workspace>{children}</Workspace> :
        kind === 'admin' ? <div className="admin-content">{children}</div> :
        kind === 'docs' ? <Documentation>{children}</Documentation> : children}
      {message && <div className="view-toast" key={message.text} data-tone={message.tone}
        role={message.tone === 'error' ? 'alert' : 'status'}>
        <ToastIcon size={18} aria-hidden /><span>{message.text}</span>
        <button className="icon-button" type="button" aria-label={t('关闭', 'Close')} onClick={() => setMessage(null)}>
          <X size={15} aria-hidden />
        </button>
      </div>}
    </div>
  </ToastContext.Provider>
}

export default function Portal(props) {
  return <Suspense fallback={<YLoader />}><Frame {...props} /></Suspense>
}
