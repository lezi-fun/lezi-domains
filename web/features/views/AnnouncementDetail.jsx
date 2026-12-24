'use client'

import { SharedText, usePreview } from '@/components/shared-element'
import Link from '@/components/route-link'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, useMount, useRoute, useI18n, Dynamic } from '@/features/hooks'
import {
  ArrowLeft,
  Calendar,
  CircleX,
  Eye,
  Megaphone,
  Sparkles,
  Star,
  TriangleAlert,
  User,
  Wrench,
} from 'lucide-react'
import axios from '../utils/axios'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import YLoader from '../components/brand/YLoader'
export default observer(function AnnouncementDetail(props) {
  const route = useRoute()
  const items = usePreview('announcements')
  const preview = items?.find(item => String(item.id) === route.params.id)
  const { t, te, locale } = useI18n()
  const announcement = useBox(preview)
  const loading = useBox(true)
  const error = useBox(null)
  useMount(async () => {
    await fetchAnnouncement()
  })
  const fetchAnnouncement = async () => {
    loading.value = true
    error.value = null
    try {
      const response = await axios.get(`/api/public/announcements/${route.params.id}`)
      announcement.value = response.data
    } catch (err) {
      console.error('Failed to fetch announcement:', err)
      error.value = err.response?.data?.error || 'Failed to load announcement'
    } finally {
      loading.value = false
    }
  }
  const getTypeBadgeClass = (type) => {
    const classes = {
      general: 'y-chip',
      maintenance: 'y-chip-warn',
      update: 'y-chip-mint',
      important: 'y-chip-danger',
    }
    return classes[type] || 'y-chip'
  }
  const getTypeIcon = (type) => {
    const icons = {
      general: Megaphone,
      maintenance: Wrench,
      update: Sparkles,
      important: TriangleAlert,
    }
    return icons[type] || Megaphone
  }
  const formatType = (type) => {
    const key = `announcement.${type}`
    return te(key) ? t(key) : type
  }
  const formatDate = (dateString) => {
    return new Date(dateString).toLocaleDateString(locale.value, {
      year: 'numeric',
      month: 'long',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
    })
  }
  const formatContent = (content) => {
    if (!content) return ''
    return DOMPurify.sanitize(marked.parse(content))
  }
  return (
    <>
      <div className="y-container py-14 sm:py-16">
        <div className="mx-auto max-w-3xl">
          <Link href="/announcements" className="btn btn-ghost btn-sm -ml-3 gap-1.5 text-y-muted">
            <ArrowLeft size={16} strokeWidth={1.5} /> {t('announcement.back')}
          </Link>
          {loading.value && !announcement.value ? (
            <YLoader label={t('common.loading')} className="mt-6" />
          ) : error.value ? (
            <div className="y-panel mt-6 flex flex-col items-center px-6 py-14 text-center">
              <span
                className={
                  'inline-flex h-10 w-10 items-center justify-center rounded-md border border-y-line bg-y-surface-2 text-y-danger-text'
                }
              >
                <CircleX size={20} strokeWidth={1.5} />
              </span>
              <h1 className="y-h3 mt-5">{t('uiPublic.announcements.loadFailedTitle')}</h1>
              <p className="mt-2 max-w-md text-sm leading-6 text-y-muted">{error.value}</p>
              <Link href="/announcements" className="btn btn-primary mt-6">
                {t('announcement.back')}
              </Link>
            </div>
          ) : announcement.value ? (
            <article className="mt-6">
              <header>
                <div className="flex flex-wrap items-center gap-2">
                  <span className={clsx(getTypeBadgeClass(announcement.value.type))}>
                    <Dynamic as={getTypeIcon(announcement.value.type)} size={12} strokeWidth={1.75} />{' '}
                    {formatType(announcement.value.type)}
                  </span>
                  {announcement.value.priority > 0 ? (
                    <span className="y-chip-warn">
                      <Star size={12} strokeWidth={1.75} /> {t('announcement.priority')}
                    </span>
                  ) : null}
                </div>
                <h1 className="y-h1 mt-5 break-words">
                  <SharedText name={`news-${announcement.value.id}`}>{announcement.value.title}</SharedText>
                </h1>
                <div className="mt-5 flex flex-wrap items-center gap-x-5 gap-y-2 text-sm text-y-faint">
                  <span className="inline-flex items-center gap-1.5">
                    <Calendar size={16} strokeWidth={1.5} />{' '}
                    {formatDate(announcement.value.published_at || announcement.value.created_at)}
                  </span>
                  {announcement.value.author_name ? (
                    <span className="inline-flex items-center gap-1.5">
                      <User size={16} strokeWidth={1.5} /> {announcement.value.author_name}
                    </span>
                  ) : null}
                  <span className="inline-flex items-center gap-1.5">
                    <Eye size={16} strokeWidth={1.5} />{' '}
                    {t('uiPublic.announcements.viewsCount', {
                      count: announcement.value.views || 0,
                    })}
                  </span>
                </div>
              </header>
              {loading.value ? <YLoader label={t('common.loading')} className="mt-8" /> : (
                <div className="y-panel mt-8 p-6 sm:p-10">
                  <div
                    dangerouslySetInnerHTML={{
                      __html: formatContent(announcement.value.content),
                    }}
                    className="prose max-w-none sm:prose-lg"
                  />
                </div>
              )}
            </article>
          ) : null}
        </div>
      </div>
    </>
  )
})
