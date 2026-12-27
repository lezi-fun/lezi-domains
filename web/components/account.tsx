'use client'

import Link from '@/components/route-link'
import Image from 'next/image'
import mark from '../public/brand/lezidomain-mark.png'
import { useRouter } from 'next/navigation'
import { CircleAlert, Github, Mail, ShieldCheck, Fingerprint, Globe2 } from 'lucide-react'
import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { api, errorText, localReturnPath } from '@/lib/api'
import { useUi } from './providers'

const oauthReturnKey = 'feok-next-return'

function AccountCard({ title, description, children }: {
  title: string
  description: string
  children: ReactNode
}) {
  return <section className="container account-shell">
    <div className="panel account-card">
      <Image src={mark} width={54} height={54} alt="" unoptimized />
      <h1>{title}</h1>
      <p className="muted">{description}</p>
      {children}
    </div>
  </section>
}

function OAuthProgress({ opening = '', failed = false }: { opening?: string; failed?: boolean }) {
  const { t } = useUi()
  const [slow, setSlow] = useState(false)
  useEffect(() => {
    const timer = window.setTimeout(() => setSlow(true), 8000)
    return () => window.clearTimeout(timer)
  }, [])

  return <section className="oauth-stage">
    <div className="oauth-panel" role={failed ? 'alert' : 'status'}>
      <div className={failed ? 'oauth-indicator failed' : 'oauth-indicator'}>
        {failed ? <CircleAlert size={28} aria-hidden /> : <ShieldCheck size={28} aria-hidden />}
      </div>
      <h1>{failed ? t('登录未完成', 'Sign-in incomplete') : opening
        ? t('正在前往 ' + opening, 'Opening ' + opening) : t('正在验证账户', 'Verifying your account')}</h1>
      <p>{failed ? t('无法验证此次登录，请重新授权。', 'We could not verify this sign-in. Please try again.')
        : slow ? t('等待时间较长，你可以继续等待或返回登录。', 'This is taking longer than usual. You can wait or try again.')
        : opening ? t('请在服务商页面确认授权。', 'Confirm access on the provider’s page.')
        : t('验证完成后会自动跳转。', 'You’ll be redirected automatically.')}</p>
      {(failed || slow) && <Link href="/login">{t('返回登录', 'Back to sign-in')}</Link>}
    </div>
  </section>
}

export function Login({ next, register, oauthError }: {
  oauthError?: string
  next?: string
  register?: boolean
}) {
  const { t, session, siteName, signIn, config } = useUi()
  const router = useRouter()
  const returnTo = localReturnPath(next)
  const [opening, setOpening] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [unverifiedToken, setUnverifiedToken] = useState('')
  const [emailChallenge, setEmailChallenge] = useState<{ token: string; provider: string } | null>(null)
  const [resendWait, setResendWait] = useState(0)

  // First Noxc login with a provider-unverified email lands here with a
  // challenge token in the fragment; a 6-digit code was mailed to that
  // address. Clear the fragment so the token stays out of history.
  useEffect(() => {
    const params = new URLSearchParams(window.location.hash.slice(1))
    const token = params.get('oauth_email_challenge')
    const provider = params.get('provider')
    if (!token || !provider) return
    window.history.replaceState(window.history.state, '', window.location.pathname + window.location.search)
    setEmailChallenge({ token, provider })
    setResendWait(60)
    setNotice(t('该邮箱尚未在服务商处验证，验证码已发送到你的邮箱，请输入 6 位验证码完成首次登录。',
      'Your provider has not verified this email. We sent a 6-digit code to it; enter it to finish your first sign-in.'))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    if (resendWait <= 0) return
    const timer = window.setTimeout(() => setResendWait(wait => wait - 1), 1000)
    return () => window.clearTimeout(timer)
  }, [resendWait])

  async function submitEmailCode(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy || !emailChallenge) return
    const code = String(new FormData(event.currentTarget).get('code')).trim()
    setBusy(true)
    setError('')
    try {
      const result = await api<{ token: string }>(
        '/auth/plugins/' + encodeURIComponent(emailChallenge.provider) + '/email-code',
        { method: 'POST', body: { challenge: emailChallenge.token, code } },
      )
      const next = localReturnPath(sessionStorage.getItem(oauthReturnKey))
      sessionStorage.removeItem(oauthReturnKey)
      await signIn(result.token)
      router.replace(next === '/dashboard' || next.startsWith('/dashboard?') ? returnTo : next)
    } catch (failure) {
      setError(errorText(failure, t('验证码不正确或已过期，请重试。', 'That code is incorrect or expired. Please try again.')))
      setBusy(false)
    }
  }

  async function resendEmailCode() {
    if (busy || !emailChallenge || resendWait > 0) return
    setBusy(true)
    setError('')
    try {
      await api('/auth/plugins/' + encodeURIComponent(emailChallenge.provider) + '/email-code/resend',
        { method: 'POST', body: { challenge: emailChallenge.token } })
      setResendWait(60)
      setNotice(t('新的验证码已发送，请查收邮箱。', 'A new code was sent. Check your inbox.'))
    } catch (failure) {
      setError(errorText(failure, t('暂时无法发送验证码，请稍后再试。', 'Could not send a code right now. Please try again later.')))
    } finally {
      setBusy(false)
    }
  }

  async function submitEmail(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy) return
    const form = new FormData(event.currentTarget)
    const email = String(form.get('email')).trim()
    const password = String(form.get('password'))
    setBusy(true)
    setError('')
    setNotice('')
    try {
      if (register) {
        if (password !== String(form.get('confirmation'))) {
          setError(t('两次输入的密码不一致。', 'The two passwords differ.'))
          return
        }
        const result = await api<{ email_verification_sent?: boolean }>('/auth/register', {
          method: 'POST',
          body: { username: String(form.get('username')).trim(), email, password },
        })
        setNotice(result.email_verification_sent
          ? t('注册成功，验证邮件已发送，请查收邮箱完成验证后登录。', 'Registered. Check your inbox to verify your email, then sign in.')
          : t('注册成功，但验证邮件发送失败，请登录后重新发送。', 'Registered, but the verification email failed to send. Sign in to resend it.'))
      } else {
        const result = await api<{ token: string; user: { email_verified: boolean } }>('/auth/login', {
          method: 'POST',
          body: { email, password },
        })
        if (!result.user.email_verified) {
          setUnverifiedToken(result.token)
          setNotice(t('邮箱尚未验证。验证前可以登录，但领取域名前需要先验证。', 'Your email is not verified yet. You can sign in, but verify before claiming a domain.'))
          return
        }
        await signIn(result.token)
        router.replace(returnTo)
      }
    } catch (failure) {
      setError(errorText(failure, t('暂时无法完成。请重试。', 'Could not complete the request. Try again.')))
    } finally {
      setBusy(false)
    }
  }

  async function resendAndContinue() {
    if (busy || !unverifiedToken) return
    setBusy(true)
    setError('')
    try {
      await api('/user/resend-verification', { method: 'POST', token: unverifiedToken }).catch(() => undefined)
      await signIn(unverifiedToken)
      router.replace(returnTo)
    } catch (failure) {
      setError(errorText(failure, t('暂时无法完成。请重试。', 'Could not complete the request. Try again.')))
      setBusy(false)
    }
  }

  useEffect(() => {
    const reset = () => setOpening('')
    window.addEventListener('pageshow', reset)
    return () => window.removeEventListener('pageshow', reset)
  }, [])

  useEffect(() => {
    if (session?.signedIn) router.replace(returnTo)
  }, [returnTo, router, session?.signedIn])

  if (opening) return <OAuthProgress opening={opening} />

  const providers = [
    ...(config && config.oauth?.nodeloc !== false ? [{ name: 'NodeLoc', id: 'nodeloc', icon: <Image src="/brand/nodeloc.svg" width={20} height={20} alt="" unoptimized /> }] : []),
    ...(config?.oauth?.github ? [{ name: 'GitHub', id: 'github', icon: <Github size={20} /> }] : []),
    ...(config?.oauth?.google ? [{ name: 'Google', id: 'google', icon: <Globe2 size={20} /> }] : []),
    ...(config?.login_plugins || []).map(p => ({ name: p.name, id: 'plugins/' + encodeURIComponent(p.id), icon: <Fingerprint size={20} /> })),
  ]
  return <AccountCard
    title={register ? t('创建你的账户', 'Create your account') : t('登录 ' + siteName, 'Sign in to ' + siteName)}
    description={t('管理你的域名和 DNS 记录。', 'Manage your domains and DNS records.')}
  >
    {oauthError && <p role="alert" className="feedback error">
      {oauthError === 'email_in_use' ? t('此邮箱已有账号，请使用原登录方式。', 'Use the existing sign-in method for this email.')
        : oauthError === 'unverified_identity' ? t('未能核验身份，请确认服务商已验证你的邮箱。', 'Check that your provider has verified your email.')
        : oauthError === 'email_code_rate_limited' ? t('验证码发送太频繁，请等一分钟后重新登录获取验证码。', 'Too many codes requested. Wait a minute, then sign in again to get a new code.')
        : t('授权未完成，请重新登录。', 'Authorization was not completed. Please try again.')}
    </p>}
    {notice && !emailChallenge && <p role="status" className="feedback positive">{notice}</p>}
    {emailChallenge && <form onSubmit={submitEmailCode} className="form-stack">
      {notice && <p role="status" className="feedback positive">{notice}</p>}
      <label>{t('邮箱验证码', 'Email verification code')}
        <input name="code" inputMode="numeric" autoComplete="one-time-code" pattern="[0-9]{6}" minLength={6} maxLength={6} required autoFocus />
      </label>
      {error && <p role="alert" className="feedback error">{error}</p>}
      <button type="submit" className="button button-primary login-action" disabled={busy}>
        <ShieldCheck size={20} aria-hidden />
        <span>{busy ? t('验证中', 'Verifying') : t('验证并登录', 'Verify and sign in')}</span>
      </button>
      <button type="button" className="button button-quiet login-action" disabled={busy || resendWait > 0} onClick={resendEmailCode}>
        <Mail size={20} aria-hidden />
        <span>{resendWait > 0
          ? t('重新发送验证码（' + resendWait + ' 秒）', 'Resend code (' + resendWait + 's)')
          : t('重新发送验证码', 'Resend code')}</span>
      </button>
    </form>}
    {!emailChallenge && providers.map(({ name, id, icon }, index) => <a key={id}
      className={'button login-action ' + (index === 0 ? 'button-primary' : 'button-quiet')} href={'/api/auth/' + id}
      onClick={event => {
        if (event.metaKey || event.ctrlKey || event.altKey || event.shiftKey || event.button !== 0) return
        event.preventDefault()
        const href = event.currentTarget.href
        if (!oauthError || next) sessionStorage.setItem(oauthReturnKey, returnTo)
        setOpening(name)
        requestAnimationFrame(() => requestAnimationFrame(() => window.location.assign(href)))
      }}>
      {icon}<span>{t('使用 ' + name + ' 继续', 'Continue with ' + name)}</span>
    </a>)}
    {!emailChallenge && providers.length > 0 && <p className="fine-print">{t('或使用邮箱', 'Or use email')}</p>}
    {emailChallenge ? null : unverifiedToken
      ? <button type="button" className="button button-primary login-action" disabled={busy} onClick={resendAndContinue}>
          <Mail size={20} aria-hidden />
          <span>{busy ? t('提交中', 'Submitting') : t('重新发送验证邮件并继续', 'Resend verification email and continue')}</span>
        </button>
      : <form onSubmit={submitEmail} className="form-stack">
          {register && <label>{t('用户名', 'Username')}<input name="username" minLength={3} maxLength={50} autoComplete="username" required /></label>}
          <label>{t('电子邮件', 'Email')}<input name="email" type="email" autoComplete="email" required /></label>
          <label>{t('密码', 'Password')}<input name="password" type="password" minLength={6} autoComplete={register ? 'new-password' : 'current-password'} required /></label>
          {register && <label>{t('确认密码', 'Confirm password')}<input name="confirmation" type="password" minLength={6} autoComplete="new-password" required /></label>}
          {error && <p role="alert" className="feedback error">{error}</p>}
          <button type="submit" className="button button-primary login-action" disabled={busy}>
            <Mail size={20} aria-hidden />
            <span>{busy ? t('提交中', 'Submitting') : register ? t('使用邮箱注册', 'Register with email') : t('使用邮箱登录', 'Sign in with email')}</span>
          </button>
        </form>}
    {!register && <Link href="/forgot-password">{t('忘记密码？', 'Forgot password?')}</Link>}
    {register ? <Link href={'/login?next=' + encodeURIComponent(returnTo)}>{t('已有账户？登录', 'Already have an account? Sign in')}</Link>
      : <Link href={'/register?next=' + encodeURIComponent(returnTo)}>{t('创建账户', 'Create an account')}</Link>}
    <p className="fine-print"><Link href="/acceptable-use">{t('使用规则', 'Acceptable use policy')}</Link></p>
  </AccountCard>
}

export function OAuthCallback() {
  const { signIn } = useUi()
  const router = useRouter()
  const pending = useRef<Promise<string> | null>(null)
  const navigating = useRef(false)
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    if (!pending.current) {
      const token = new URLSearchParams(window.location.hash.slice(1)).get('token') || new URLSearchParams(window.location.search).get('token')
      const next = localReturnPath(sessionStorage.getItem(oauthReturnKey))
      sessionStorage.removeItem(oauthReturnKey)
      window.history.replaceState(window.history.state, '', '/auth/callback')
      pending.current = token ? signIn(token).then(() => next) : Promise.reject(new Error('No session token.'))
    }
    let mounted = true
    pending.current.then(
      next => {
        if (!mounted || navigating.current) return
        navigating.current = true
        router.replace(next)
      },
      () => { if (mounted) setFailed(true) },
    )
    return () => { mounted = false }
  }, [router, signIn])

  return <OAuthProgress failed={failed} />
}

export function PasswordForm({ reset, token }: { reset?: boolean; token?: string }) {
  const { t } = useUi()
  const [busy, setBusy] = useState(false)
  const [sent, setSent] = useState(false)
  const [error, setError] = useState('')
  const title = reset ? t('重设密码', 'Reset password') : t('找回密码', 'Forgot password')
  const missingToken = reset && !token

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy || missingToken) return
    const form = new FormData(event.currentTarget)
    const password = form.get('password')
    if (reset && password !== form.get('confirmation')) {
      setError(t('两次输入的密码不一致。', 'The two passwords differ.'))
      return
    }
    setBusy(true)
    setError('')
    try {
      await api(reset ? '/auth/reset-password' : '/auth/forgot-password', {
        method: 'POST',
        body: reset ? { token, password } : { email: String(form.get('email')).trim() },
      })
      setSent(true)
    } catch (failure) {
      setError(errorText(failure, t('暂时无法完成。请重试。', 'Could not complete the request. Try again.')))
    } finally {
      setBusy(false)
    }
  }

  return <AccountCard title={title} description={reset
    ? t('为你的账户设置一个新密码。', 'Set a new password for your account.')
    : t('提交邮箱地址以获取重设密码的链接。', 'Request a password reset link by email.')}>
    {sent ? <p className="feedback positive" role="status">{reset
      ? t('密码已更新。', 'Your password was updated.')
      : t('如果此邮箱关联账户，你会收到重设链接。', 'If this address is registered, you’ll receive a reset link.')}</p>
      : missingToken ? <p className="feedback error">{t('缺少重设令牌，请重新申请链接。', 'The reset token is missing. Request another link.')}</p>
        : <form onSubmit={submit} className="form-stack">
          {reset ? <>
            <label>{t('新密码', 'New password')}<input name="password" type="password" minLength={6} autoComplete="new-password" required /></label>
            <label>{t('确认密码', 'Confirm password')}<input name="confirmation" type="password" minLength={6} autoComplete="new-password" required /></label>
          </> : <label>{t('电子邮件', 'Email')}<input name="email" type="email" autoComplete="email" required /></label>}
          {error && <p role="alert" className="feedback error">{error}</p>}
          <button type="submit" className="button button-primary" disabled={busy}>
            {busy ? t('提交中', 'Submitting') : reset ? t('保存密码', 'Save password') : t('发送重设链接', 'Send reset link')}
          </button>
        </form>}
    <Link href={missingToken ? '/forgot-password' : '/login'}>{missingToken ? t('申请新链接', 'Request new link') : t('返回登录', 'Back to sign-in')}</Link>
  </AccountCard>
}

export function VerifyEmail({ token }: { token?: string }) {
  const { t } = useUi()
  const [status, setStatus] = useState<'pending' | 'success' | 'failed'>(token ? 'pending' : 'failed')
  const request = useRef<Promise<unknown> | null>(null)

  useEffect(() => {
    if (!token) return
    let mounted = true
    request.current ??= api('/auth/verify-email', { method: 'POST', body: { token } })
    request.current.then(
      () => { if (mounted) setStatus('success') },
      () => { if (mounted) setStatus('failed') },
    )
    return () => { mounted = false }
  }, [token])

  return <AccountCard title={t('验证电子邮件', 'Verify email')} description={
    status === 'success' ? t('邮箱已验证。', 'Your email is verified.')
      : status === 'failed' ? t('验证链接无效或已过期。', 'This verification link is invalid or expired.')
        : t('正在验证邮箱。', 'Verifying your email.')
  }>
    {status !== 'pending' && <Link href="/login" className="button button-primary">{t('返回登录', 'Back to sign-in')}</Link>}
  </AccountCard>
}
