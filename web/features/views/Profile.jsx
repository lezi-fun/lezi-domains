'use client'

import { observer } from 'mobx-react-lite'
import { useBox, useModel, derived, useMount, useI18n, useToast, useAuthStore } from '@/features/hooks'
import axios from '../utils/axios'
import { Copy } from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import StatusDot from '../components/ui/StatusDot'
import UserAvatar from '../components/ui/UserAvatar'
export default observer(function Profile(props) {
  const { t, te } = useI18n()
  const authStore = useAuthStore()
  const user = derived(() => authStore.user)
  const toast = useToast()
  const levelLabel = derived(() => {
    const level = user.value?.user_level
    if (!level) return '—'
    return te(`home.levelNames.${level}`) ? t(`home.levelNames.${level}`) : level
  })
  const changingPassword = useBox(false)
  const passwordForm = useModel({
    currentPassword: '',
    newPassword: '',
    confirmPassword: '',
  })
  useMount(async () => {
    if (!authStore.user) {
      await authStore.fetchProfile()
    }
  })
  const copyInviteCode = () => {
    if (user.value?.invite_code) {
      navigator.clipboard.writeText(user.value.invite_code)
      toast.success(t('user.inviteCodeCopied'))
    }
  }
  const changePassword = async () => {
    if (passwordForm.newPassword !== passwordForm.confirmPassword) {
      toast.error(t('user.passwordMismatch'))
      return
    }
    if (passwordForm.newPassword.length < 6) {
      toast.error(t('user.passwordTooShort'))
      return
    }
    changingPassword.value = true
    try {
      await axios.put('/api/user/change-password', {
        current_password: passwordForm.currentPassword,
        new_password: passwordForm.newPassword,
      })
      toast.success(t('user.passwordChangeSuccess'))
      resetPasswordForm()
    } catch (error) {
      toast.error(t('user.passwordChangeFailed') + ': ' + (error.response?.data?.error || error.message))
    } finally {
      changingPassword.value = false
    }
  }
  const resetPasswordForm = () => {
    passwordForm.currentPassword = ''
    passwordForm.newPassword = ''
    passwordForm.confirmPassword = ''
  }
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('uiUser.profile.eyebrow')}
          title={t('uiUser.profile.title')}
          description={t('uiUser.profile.description')}
        />
        <div className="grid gap-6 lg:grid-cols-[1.1fr_1fr] lg:items-start">
          <section className="y-panel">
            <div className="flex items-center gap-4 border-b border-y-line px-5 py-5">
              <UserAvatar src={user.value?.avatar} name={user.value?.username} size={48} />
              <div className="min-w-0">
                <p className="truncate text-[17px] font-semibold text-y-text">{user.value?.username || '—'}</p>
                <p className="truncate text-sm text-y-muted">{user.value?.email || '—'}</p>
              </div>
            </div>
            <dl className="grid gap-px bg-y-line sm:grid-cols-2">
              <div className="bg-y-surface px-5 py-4">
                <dt className="y-label">{t('uiUser.profile.username')}</dt>
                <dd className="mt-2 truncate text-[15px] text-y-text">{user.value?.username || '—'}</dd>
              </div>
              <div className="bg-y-surface px-5 py-4">
                <dt className="y-label">{t('uiUser.profile.email')}</dt>
                <dd className="mt-2 space-y-1.5">
                  <span title={user.value?.email} className="block truncate text-[15px] text-y-text">
                    {user.value?.email || '—'}
                  </span>
                  {user.value ? (
                    <StatusDot
                      tone={user.value.email_verified ? 'ok' : 'warn'}
                      label={
                        user.value.email_verified
                          ? t('uiUser.dashboard.verified')
                          : t('uiUser.dashboard.notVerified')
                      }
                    />
                  ) : null}
                </dd>
              </div>
              <div className="bg-y-surface px-5 py-4">
                <dt className="y-label">{t('uiUser.profile.level')}</dt>
                <dd className="mt-2 text-[15px] text-y-text">{levelLabel.value}</dd>
              </div>
              <div className="bg-y-surface px-5 py-4">
                <dt className="y-label">{t('uiUser.profile.quota')}</dt>
                <dd className="mt-2 font-mono text-[15px] text-y-text">{user.value?.domain_quota ?? '—'}</dd>
              </div>
            </dl>
            <div className="space-y-3 border-t border-y-line px-5 py-5">
              <p className="y-label">{t('uiUser.profile.inviteCode')}</p>
              <div className="flex items-center gap-2">
                <div className="y-inset min-w-0 flex-1 truncate px-4 py-2.5 font-mono text-[15px] text-y-text">
                  {user.value?.invite_code || '—'}
                </div>
                <button
                  type="button"
                  disabled={!user.value?.invite_code}
                  onClick={copyInviteCode}
                  className="btn btn-outline gap-1.5"
                >
                  <Copy size={16} strokeWidth={1.5} /> {t('uiUser.common.copy')}
                </button>
              </div>
              <p className="y-field-hint">{t('uiUser.profile.inviteHint')}</p>
            </div>
          </section>
          <section className="y-panel">
            <div className="border-b border-y-line px-5 py-4">
              <h2 className="y-h3">{t('uiUser.profile.passwordTitle')}</h2>
              <p className="mt-1 text-sm text-y-muted">{t('uiUser.profile.passwordDesc')}</p>
            </div>
            <form
              onSubmit={($event) => {
                $event.preventDefault()
                changePassword($event)
              }}
              className="space-y-5 px-5 py-5"
            >
              <label className="y-field">
                <span className="y-field-label">{t('uiUser.profile.currentPassword')}</span>
                <input
                  type="password"
                  placeholder={t('uiUser.profile.currentPasswordPlaceholder')}
                  autoComplete="current-password"
                  required={true}
                  value={passwordForm.currentPassword ?? ''}
                  onChange={($event) => {
                    passwordForm.currentPassword = $event.currentTarget.value
                  }}
                  className="input input-bordered w-full"
                />
              </label>
              <label className="y-field">
                <span className="y-field-label">{t('uiUser.profile.newPassword')}</span>
                <input
                  type="password"
                  placeholder={t('uiUser.profile.newPasswordPlaceholder')}
                  autoComplete="new-password"
                  minLength="6"
                  required={true}
                  value={passwordForm.newPassword ?? ''}
                  onChange={($event) => {
                    passwordForm.newPassword = $event.currentTarget.value
                  }}
                  className="input input-bordered w-full"
                />
                <span className="y-field-hint">{t('uiUser.profile.newPasswordHint')}</span>
              </label>
              <label className="y-field">
                <span className="y-field-label">{t('uiUser.profile.confirmPassword')}</span>
                <input
                  type="password"
                  placeholder={t('uiUser.profile.confirmPasswordPlaceholder')}
                  autoComplete="new-password"
                  minLength="6"
                  required={true}
                  value={passwordForm.confirmPassword ?? ''}
                  onChange={($event) => {
                    passwordForm.confirmPassword = $event.currentTarget.value
                  }}
                  className="input input-bordered w-full"
                />
              </label>
              <div className="flex flex-wrap gap-2 pt-1">
                <button type="submit" disabled={changingPassword.value} className="btn btn-primary">
                  {changingPassword.value ? <span className="loading loading-spinner loading-sm" /> : null}{' '}
                  {changingPassword.value
                    ? t('uiUser.profile.updating')
                    : t('uiUser.profile.updatePassword')}
                </button>
                <button
                  type="button"
                  onClick={resetPasswordForm}
                  className="btn btn-ghost"
                >
                  {t('common.cancel')}
                </button>
              </div>
            </form>
          </section>
        </div>
      </div>
    </>
  )
})
