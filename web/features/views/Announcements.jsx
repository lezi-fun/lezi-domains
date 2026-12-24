'use client'

import { SharedText, usePreview } from '@/components/shared-element'
import { Fragment } from 'react'
import DOMPurify from 'dompurify'
import Link from '@/components/route-link'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, useMount, useI18n, Dynamic } from '@/features/hooks'
import { Megaphone, Wrench, Sparkles, TriangleAlert, Star, ArrowRight } from 'lucide-react'
import axios from '../utils/axios'
import YLoader from '../components/brand/YLoader'
import EmptyState from '../components/ui/EmptyState'
export default observer(function Announcements(props) {
  const { t, locale } = useI18n()
  const announcements = useBox([])
  const loading = useBox(true)
  const previous = usePreview('announcements', loading.value ? undefined : announcements.value)
  const items = loading.value ? previous : announcements.value
  useMount(async () => {
    await fetchAnnouncements()
  })
  const fetchAnnouncements = async () => {
    loading.value = true
    try {
      const response = await axios.get('/api/public/announcements')
      announcements.value = response.data.announcements
    } catch (error) {
      console.error('Failed to fetch announcements:', error)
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
    const typeKey = `announcement.${type}`
    return t(typeKey)
  }
  const formatDate = (dateString) => {
    return new Date(dateString).toLocaleDateString(locale.value, {
      year: 'numeric',
      month: 'long',
      day: 'numeric',
    })
  }
  const formatContent = (content) => {
    // Basic markdown-like formatting
    return DOMPurify.sanitize(content)
      .replace(/\n/g, '<br>')
      .replace(/\*\*(.*?)\*\*/g, '<strong>$1</strong>')
      .replace(/\*(.*?)\*/g, '<em>$1</em>')
  }
  return (
    <>
      <div className="y-container py-14 sm:py-16">
        <div className="max-w-2xl">
          <p className="y-eyebrow">{t('uiPublic.announcements.eyebrow')}</p>
          <h1 className="y-h1 mt-4">{t('announcement.title')}</h1>
          <p className="y-lead mt-4">{t('announcement.subtitle')}</p>
        </div>
        <div className="mt-10">
          {loading.value && !items ? (
            <YLoader label={t('common.loading')} />
          ) : !items?.length ? (
            <div className="y-panel">
              <EmptyState
                title={t('announcement.noAnnouncements')}
                description={t('announcement.checkLater')}
              />
            </div>
          ) : (
            <div className="grid gap-3">
              {items.map((announcement) => (
                <Link
                  key={announcement.id}
                  href={`/announcements/${announcement.id}`}
                  className="y-link-tile flex gap-5 p-5 sm:p-6"
                >
                  <span className="y-icon-tile hidden sm:inline-flex">
                    <Dynamic as={getTypeIcon(announcement.type)} size={20} strokeWidth={1.5} />
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className={clsx(getTypeBadgeClass(announcement.type))}>
                        <Dynamic as={getTypeIcon(announcement.type)} size={12} strokeWidth={1.75} />{' '}
                        {formatType(announcement.type)}
                      </span>
                      {announcement.priority > 0 ? (
                        <span className="y-chip-warn">
                          <Star size={12} strokeWidth={1.75} /> {t('announcement.priority')}
                        </span>
                      ) : null}
                    </div>
                    <h2 className="y-h3 mt-3">
                      <SharedText name={`news-${announcement.id}`}>{announcement.title}</SharedText>
                    </h2>
                    <p className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-y-faint">
                      <span>{formatDate(announcement.published_at || announcement.created_at)}</span>
                      {announcement.author_name ? (
                        <Fragment>
                          <span aria-hidden="true">·</span>
                          <span>
                            {t('uiPublic.announcements.byAuthor', {
                              name: announcement.author_name,
                            })}
                          </span>
                        </Fragment>
                      ) : null}
                      <span aria-hidden="true">·</span>
                      <span>
                        {t('uiPublic.announcements.viewsCount', {
                          count: announcement.views || 0,
                        })}
                      </span>
                    </p>
                    <div
                      dangerouslySetInnerHTML={{
                        __html: formatContent(announcement.content),
                      }}
                      className="prose prose-sm mt-3 max-w-none line-clamp-3"
                    />
                    <span className="mt-4 inline-flex items-center gap-1.5 text-sm font-medium text-y-mint-text">
                      {t('uiPublic.announcements.read')} <ArrowRight size={16} strokeWidth={1.5} />
                    </span>
                  </div>
                </Link>
              ))}
            </div>
          )}
        </div>
      </div>
    </>
  )
})
