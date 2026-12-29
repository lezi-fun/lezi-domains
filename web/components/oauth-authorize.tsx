'use client'

import Image from 'next/image'
import mark from '../public/brand/lezidomain-mark.png'
import { useRouter } from 'next/navigation'
import { useEffect, useState } from 'react'
import { LoaderCircle, ShieldCheck, X } from 'lucide-react'
import { api, errorText } from '@/lib/api'
import { useUi } from './providers'
import './account.css'

export interface OAuthAuthorizeParams {
  response_type?: string
  client_id?: string
  redirect_uri?: string
  scope?: string
  state?: string
  code_challenge?: string
  code_challenge_method?: string
}

// Consent page for feok.uk acting as an OAuth provider (乐子Mail login).
// Unauthenticated visitors are sent to /login with a next return to this page.
export function OAuthAuthorize({ params }: { params: OAuthAuthorizeParams }) {
  const { t, session, siteName } = useUi()
  const router = useRouter()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const query = new URLSearchParams(
    Object.entries(params).filter((entry): entry is [string, string] => typeof entry[1] === 'string' && entry[1] !== ''),
  ).toString()
  const invalid = params.response_type !== 'code' || !params.client_id || !params.redirect_uri

  useEffect(() => {
    if (session && !session.signedIn && !invalid) {
      router.replace('/login?next=' + encodeURIComponent('/oauth/authorize?' + query))
    }
  }, [session, invalid, query, router])

  async function decide(decision: 'approve' | 'deny') {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      const result = await api<{ redirect_to: string }>('/oauth/authorize', {
        method: 'POST',
        authenticated: true,
        body: { ...params, decision },
      })
      window.location.assign(result.redirect_to)
    } catch (failure) {
      setError(errorText(failure, t('授权未完成，请重试。', 'Authorization failed. Please try again.')))
      setBusy(false)
    }
  }

  const clientName = params.client_id === 'lezi-mail' ? t('乐子Mail', 'LeziMail') : params.client_id || ''

  return <section className="container account-shell">
    <div className="panel account-card account-v2">
      <Image src={mark} width={54} height={54} alt="" unoptimized />
      <h1>{t('授权登录', 'Authorize sign-in')}</h1>
      {invalid
        ? <p role="alert" className="feedback error">{t('授权请求无效，请回到应用重新发起登录。', 'This authorization request is invalid. Please start again from the app.')}</p>
        : !session || !session.signedIn
          ? <p className="muted">{t('正在前往登录…', 'Redirecting to sign-in…')}</p>
          : <>
            <p className="muted">
              {t(clientName + ' 请求使用你的 ' + siteName + ' 账户登录', clientName + ' wants to sign you in with your ' + siteName + ' account')}
              {session.user ? t('（当前账户：' + session.user.username + '）', ' (signed in as ' + session.user.username + ')') : ''}。
            </p>
            <p className="muted">{t('授权后，对方将获得你的用户名、邮箱、账户等级与域名配额，用于创建邮箱账户并分配邮箱配额。不会获得你的密码，也不能操作你的域名。', 'It will receive your username, email, account tier and domain quota to create your mailbox and size its quota. It never receives your password and cannot manage your domains.')}</p>
            {error && <p role="alert" className="feedback error">{error}</p>}
            <button type="button" className="button button-primary login-action" disabled={busy} onClick={() => decide('approve')}>
              {busy ? <LoaderCircle className="account-spinner" size={20} aria-hidden /> : <ShieldCheck size={20} aria-hidden />}
              <span>{t('授权并继续', 'Authorize and continue')}</span>
            </button>
            <button type="button" className="button button-quiet login-action" disabled={busy} onClick={() => decide('deny')}>
              <X size={20} aria-hidden /><span>{t('取消', 'Cancel')}</span>
            </button>
          </>}
    </div>
  </section>
}
