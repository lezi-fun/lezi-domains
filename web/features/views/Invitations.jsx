'use client'

import { observer } from 'mobx-react-lite'
import { useBox, derived, useMount, useI18n, useToast } from '@/features/hooks'
import axios from '../utils/axios'
import { Copy, Link2 } from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import StatusDot from '../components/ui/StatusDot'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'
export default observer(function Invitations(props) {
  const { t, locale } = useI18n()
  const toast = useToast()
  const stats = useBox({})
  const invitations = useBox([])
  const loadingInvitations = useBox(true)
  const inviteUrl = derived(() => {
    if (!stats.value.invite_code) return ''
    return `${window.location.origin}/register?ref=${stats.value.invite_code}`
  })
  const statCells = derived(() => [
    {
      label: t('uiUser.invitations.totalInvites'),
      value: stats.value.total_invites || 0,
    },
    {
      label: t('uiUser.invitations.successful'),
      value: stats.value.successful_invites || 0,
    },
    {
      label: t('uiUser.invitations.totalRewards'),
      value: stats.value.total_rewards || 0,
    },
    {
      label: t('uiUser.invitations.currentQuota'),
      value: stats.value.current_quota || 0,
    },
  ])
  const steps = derived(() => [
    {
      title: t('uiUser.invitations.step1Title'),
      desc: t('uiUser.invitations.step1Desc'),
    },
    {
      title: t('uiUser.invitations.step2Title'),
      desc: t('uiUser.invitations.step2Desc'),
    },
    {
      title: t('uiUser.invitations.step3Title'),
      desc: t('uiUser.invitations.step3Desc'),
    },
  ])
  useMount(async () => {
    await Promise.all([fetchStats(), fetchInvitations()])
  })
  const fetchStats = async () => {
    try {
      const response = await axios.get('/api/invitations/stats')
      stats.value = response.data
    } catch (error) {
      console.error('Failed to fetch stats:', error)
    }
  }
  const fetchInvitations = async () => {
    loadingInvitations.value = true
    try {
      const response = await axios.get('/api/invitations/my')
      invitations.value = response.data.invitations
    } catch (error) {
      console.error('Failed to fetch invitations:', error)
    } finally {
      loadingInvitations.value = false
    }
  }
  const copyInviteCode = () => {
    if (stats.value.invite_code) {
      navigator.clipboard.writeText(stats.value.invite_code)
      toast.success(t('user.inviteCodeCopied'))
    }
  }
  const copyInviteUrl = () => {
    if (inviteUrl.value) {
      navigator.clipboard.writeText(inviteUrl.value)
      toast.success(t('invitation.urlCopied'))
    }
  }
  const formatDate = (dateString) => {
    return new Date(dateString).toLocaleDateString(locale.value, {
      year: 'numeric',
      month: 'short',
      day: 'numeric',
    })
  }
  return (
    <>
      <div className="y-page">
        <PageHeader
          eyebrow={t('uiUser.invitations.eyebrow')}
          title={t('uiUser.invitations.title')}
          description={t('uiUser.invitations.description')}
        />
        <section className="y-panel overflow-hidden">
          <div className="grid gap-px bg-y-line lg:grid-cols-[1fr_1.6fr]">
            <div className="space-y-3 bg-y-surface px-5 py-5">
              <p className="y-label">{t('uiUser.invitations.codeLabel')}</p>
              <div className="flex items-center gap-2">
                <div
                  className={
                    'y-inset min-w-0 flex-1 truncate px-4 py-2.5 font-mono text-xl font-medium tracking-tight text-y-text'
                  }
                >
                  {stats.value.invite_code || '—'}
                </div>
                <button
                  type="button"
                  disabled={!stats.value.invite_code}
                  onClick={copyInviteCode}
                  className="btn btn-outline gap-1.5"
                >
                  <Copy size={16} strokeWidth={1.5} /> {t('uiUser.common.copy')}
                </button>
              </div>
            </div>
            <div className="space-y-3 bg-y-surface px-5 py-5">
              <p className="y-label">{t('uiUser.invitations.linkLabel')}</p>
              <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
                <input
                  value={inviteUrl.value || '—'}
                  readOnly={true}
                  aria-label={t('uiUser.invitations.linkLabel')}
                  onClick={($event) => {
                    $event.target.select()
                  }}
                  className={
                    'y-inset h-11 min-w-0 truncate sm:flex-1 px-4 font-mono text-sm text-y-text focus:border-y-mint/70 focus-visible:outline-none'
                  }
                />
                <button
                  type="button"
                  disabled={!inviteUrl.value}
                  onClick={copyInviteUrl}
                  className="btn btn-primary gap-1.5"
                >
                  <Link2 size={16} strokeWidth={1.5} /> {t('uiUser.invitations.copyLink')}
                </button>
              </div>
            </div>
          </div>
        </section>
        <section className="y-panel grid grid-cols-2 gap-px overflow-hidden bg-y-line lg:grid-cols-4">
          {(statCells.value ?? []).map((stat) => (
            <div key={stat.label} className="bg-y-surface px-5 py-6">
              <p className="y-label">{stat.label}</p>
              <p className="mt-3 font-mono text-3xl font-medium tracking-tight text-y-text">{stat.value}</p>
            </div>
          ))}
        </section>
        <section className="y-panel overflow-hidden">
          <div className="y-panel-header">
            <h2 className="y-h3">{t('uiUser.invitations.howTitle')}</h2>
          </div>
          <ol className="grid gap-px bg-y-line md:grid-cols-3">
            {(steps.value ?? []).map((step, i) => (
              <li key={step.title} className="flex gap-4 bg-y-surface px-5 py-5">
                <span className="font-mono text-sm text-y-mint-text">0{i + 1}</span>
                <div>
                  <h3 className="text-[15px] font-semibold text-y-text">{step.title}</h3>
                  <p className="mt-1 text-sm leading-6 text-y-muted">{step.desc}</p>
                </div>
              </li>
            ))}
          </ol>
        </section>
        <section className="y-panel">
          <div className="y-panel-header">
            <h2 className="y-h3">{t('uiUser.invitations.historyTitle')}</h2>
          </div>
          {loadingInvitations.value ? (
            <YLoader label={t('uiUser.common.loading')} />
          ) : invitations.value.length === 0 ? (
            <EmptyState
              title={t('uiUser.invitations.emptyTitle')}
              description={t('uiUser.invitations.emptyDesc')}
            />
          ) : (
            <div className="overflow-x-auto">
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>{t('invitation.user')}</th>
                    <th>{t('invitation.joined')}</th>
                    <th>{t('invitation.reward')}</th>
                    <th>{t('invitation.status')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(invitations.value ?? []).map((invitation) => (
                    <tr key={invitation.id}>
                      <td data-label={t('invitation.user')} className="font-medium">{invitation.invitee_name}</td>
                      <td data-label={t('invitation.joined')} className="whitespace-nowrap font-mono text-[13px] text-y-muted">
                        {formatDate(invitation.created_at)}
                      </td>
                      <td data-label={t('invitation.reward')} className="font-mono text-[13px]">{invitation.reward_value}</td>
                      <td data-label={t('invitation.status')} className="whitespace-nowrap">
                        <StatusDot
                          tone={invitation.reward_given ? 'ok' : 'warn'}
                          label={
                            invitation.reward_given
                              ? t('invitation.completed')
                              : t('invitation.pending')
                          }
                        />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      </div>
    </>
  )
})
