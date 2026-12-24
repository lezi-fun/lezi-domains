'use client'

import { useRef, useImperativeHandle } from 'react'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, useModel, derived, useWatch, afterPaint, useI18n, Message } from '@/features/hooks'
import { Check, CircleAlert, Send } from 'lucide-react'
import axios from '../../utils/axios'
export default observer(function PartnerApplicationForm(props) {
  const { t } = useI18n()
  const TYPES = ['sponsorship', 'resources', 'business', 'community', 'other']
  const LIMITS = {
    name: 100,
    email: 254,
    organization: 200,
    website: 500,
    message: 5000,
    contact: 200,
  }
  const MESSAGE_MIN = 10
  const FIELD_ORDER = ['name', 'email', 'organization', 'website', 'partnership_type', 'message', 'contact']
  const FIELD_IDS = {
    name: 'partner-name',
    email: 'partner-email',
    organization: 'partner-org',
    website: 'partner-website',
    message: 'partner-message',
    contact: 'partner-contact',
  }
  const emptyForm = () => ({
    name: '',
    email: '',
    organization: '',
    website: '',
    partnership_type: '',
    message: '',
    contact: '',
    fax: '',
  })
  const form = useModel(emptyForm())
  const errors = useModel({})
  const formError = useBox('')
  const sending = useBox(false)
  const sent = useBox(false)
  const attempted = useBox(false)
  const submitted = useModel({
    id: null,
    name: '',
    email: '',
  })
  const nameRef = useRef(null)
  const successRef = useRef(null)
  const typeRefs = useRef({}).current
  const typeOptions = derived(() =>
    TYPES.map((id) => ({
      id,
      label: t(`partner.types.${id}`),
      hint: t(`partner.typeHints.${id}`),
    })),
  )
  const isHttpUrl = (value) => {
    try {
      const u = new URL(value)
      return (u.protocol === 'http:' || u.protocol === 'https:') && !!u.hostname
    } catch {
      return false
    }
  }
  const validateAll = () => {
    const e = {}
    const name = form.name.trim()
    const email = form.email.trim()
    const organization = form.organization.trim()
    const website = form.website.trim()
    const message = form.message.trim()
    const contact = form.contact.trim()
    if (!name) e.name = t('partner.errNameRequired')
    else if ([...name].length > LIMITS.name)
      e.name = t('partner.errNameLong', {
        max: LIMITS.name,
      })
    if (!email) e.email = t('partner.errEmailRequired')
    else if (email.length > LIMITS.email) e.email = t('partner.errEmailLong')
    else if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) e.email = t('partner.errEmailInvalid')
    if ([...organization].length > LIMITS.organization)
      e.organization = t('partner.errOrganizationLong', {
        max: LIMITS.organization,
      })
    if (website) {
      if (website.length > LIMITS.website)
        e.website = t('partner.errWebsiteLong', {
          max: LIMITS.website,
        })
      else if (!/^https?:\/\//i.test(website) || !isHttpUrl(website)) e.website = t('partner.errWebsiteInvalid')
    }
    if (!TYPES.includes(form.partnership_type)) e.partnership_type = t('partner.errTypeRequired')
    const messageLen = [...message].length
    if (messageLen < MESSAGE_MIN)
      e.message = t('partner.errMessageShort', {
        min: MESSAGE_MIN,
      })
    else if (messageLen > LIMITS.message)
      e.message = t('partner.errMessageLong', {
        max: LIMITS.message,
      })
    if ([...contact].length > LIMITS.contact)
      e.contact = t('partner.errContactLong', {
        max: LIMITS.contact,
      })
    return e
  }
  const applyErrors = (next) => {
    for (const key of Object.keys(errors)) delete errors[key]
    Object.assign(errors, next)
  }

  // Re-validate as the user types, but only after the first submit so empty fields are not flagged on load.
  useWatch(form, () => {
    if (!attempted.value) return
    applyErrors(validateAll())
    if (formError.value && Object.keys(errors).length === 0) formError.value = ''
  })
  const focusField = (key) => {
    if (key === 'partnership_type') {
      const el = typeRefs[form.partnership_type] || typeRefs[TYPES[0]]
      el?.focus()
      return
    }
    document.getElementById(FIELD_IDS[key])?.focus()
  }
  const submit = async () => {
    if (sending.value) return
    attempted.value = true
    formError.value = ''
    const next = validateAll()
    applyErrors(next)
    const firstInvalid = FIELD_ORDER.find((key) => next[key])
    if (firstInvalid) {
      formError.value = t('partner.errSummary')
      focusField(firstInvalid)
      return
    }
    sending.value = true
    try {
      const body = {
        name: form.name.trim(),
        email: form.email.trim(),
        organization: form.organization.trim(),
        website: form.website.trim(),
        partnership_type: form.partnership_type,
        message: form.message.trim(),
        contact: form.contact.trim(),
        fax: form.fax,
      }
      const { data } = await axios.post('/api/public/partner-applications', body)
      submitted.id = data?.id ?? null
      submitted.name = body.name
      submitted.email = body.email
      sent.value = true
      await afterPaint()
      // The confirmation is much shorter than the form, so bring it back into view.
      successRef.current?.scrollIntoView({
        behavior: 'smooth',
        block: 'nearest',
      })
      successRef.current?.focus({
        preventScroll: true,
      })
    } catch (err) {
      const status = err.response?.status
      const serverError = err.response?.data?.error
      if (status === 429) formError.value = t('partner.errRateLimited')
      else if (status === 400 && serverError) formError.value = serverError
      else formError.value = t('partner.errGeneric')
    } finally {
      sending.value = false
    }
  }
  const resetForm = async () => {
    Object.assign(form, emptyForm())
    applyErrors({})
    formError.value = ''
    attempted.value = false
    sent.value = false
    submitted.id = null
    submitted.name = ''
    submitted.email = ''
    await afterPaint()
    nameRef.current?.focus()
  }
  const setType = (type) => {
    if (!TYPES.includes(type)) return
    if (sent.value) resetForm()
    form.partnership_type = type
  }
  useImperativeHandle(props.ref, () => ({
    setType,
  }))
  return (
    <>
      <div className="y-card p-5 sm:p-8">
        {sent.value ? (
          <div
            ref={successRef}
            role="status"
            tabIndex="-1"
            className="flex scroll-mt-28 flex-col gap-3.5 outline-none"
          >
            <span
              style={{
                boxShadow: '0 0 24px rgb(var(--y-mint) / 0.5)',
              }}
              aria-hidden="true"
              className="flex h-12 w-12 items-center justify-center rounded-full bg-y-mint"
            >
              <Check size={24} strokeWidth={2.5} className="text-y-on-mint" />
            </span>
            <h3 className="m-0 text-[28px] font-extrabold leading-[34px] tracking-[-0.03em] text-y-text">
              {t('partner.successTitle')}
            </h3>
            <Message
              keypath="partner.successBody"
              tag="p"
              className="m-0 text-y-muted"
              name={
                <>
                  <span className="font-medium text-y-text">{submitted.name}</span>
                </>
              }
              email={
                <>
                  <span className="break-all font-mono text-y-text">{submitted.email}</span>
                </>
              }
            />
            {submitted.id ? (
              <p className="m-0 font-mono text-xs uppercase tracking-[0.08em] text-y-faint">
                {t('partner.successRef', {
                  id: submitted.id,
                })}
              </p>
            ) : null}
            <div className="pt-1">
              <button
                type="button"
                onClick={resetForm}
                className="btn btn-outline"
              >
                {t('partner.another')}
              </button>
            </div>
          </div>
        ) : (
          <form
            noValidate={true}
            onSubmit={($event) => {
              $event.preventDefault()
              submit($event)
            }}
            className="flex flex-col gap-6"
          >
            <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
              <h3 className="m-0 text-xl font-bold tracking-[-0.02em] text-y-text">
                {t('partner.formTitle')}
              </h3>
              <span className="text-xs text-y-faint">
                <span aria-hidden="true" className="text-y-danger-text">
                  *
                </span>{' '}
                {t('partner.required')}
              </span>
            </div>
            <div className="grid gap-6 sm:grid-cols-2">
              <div className="y-field">
                <label htmlFor="partner-name" className="y-field-label">
                  {t('partner.nameLabel')}{' '}
                  <span aria-hidden="true" className="text-y-danger-text">
                    *
                  </span>
                </label>
                <input
                  id="partner-name"
                  ref={nameRef}
                  type="text"
                  name="name"
                  maxLength={LIMITS.name}
                  placeholder={t('partner.namePlaceholder')}
                  autoComplete="name"
                  required={true}
                  aria-invalid={errors.name ? 'true' : 'false'}
                  aria-describedby={errors.name ? 'partner-name-error' : undefined}
                  value={form.name ?? ''}
                  onChange={($event) => {
                    form.name = $event.currentTarget.value
                  }}
                  className={clsx('input input-bordered w-full', {
                    'input-error': errors.name,
                  })}
                />
                {errors.name ? (
                  <p id="partner-name-error" className="y-field-error">
                    {errors.name}
                  </p>
                ) : null}
              </div>
              <div className="y-field">
                <label htmlFor="partner-email" className="y-field-label">
                  {t('partner.emailLabel')}{' '}
                  <span aria-hidden="true" className="text-y-danger-text">
                    *
                  </span>
                </label>
                <input
                  id="partner-email"
                  type="email"
                  name="email"
                  inputMode="email"
                  maxLength={LIMITS.email}
                  placeholder="you@example.com"
                  autoComplete="email"
                  autoCapitalize="off"
                  spellCheck="false"
                  required={true}
                  aria-invalid={errors.email ? 'true' : 'false'}
                  aria-describedby={errors.email ? 'partner-email-error partner-email-hint' : 'partner-email-hint'}
                  value={form.email ?? ''}
                  onChange={($event) => {
                    form.email = $event.currentTarget.value
                  }}
                  className={clsx('input input-bordered w-full', {
                    'input-error': errors.email,
                  })}
                />
                {errors.email ? (
                  <p id="partner-email-error" className="y-field-error">
                    {errors.email}
                  </p>
                ) : null}
                <p id="partner-email-hint" className="y-field-hint">
                  {t('partner.emailHint')}
                </p>
              </div>
              <div className="y-field">
                <label htmlFor="partner-org" className="y-field-label">
                  {t('partner.organizationLabel')}{' '}
                  <span className="font-normal text-y-faint">{t('partner.optional')}</span>
                </label>
                <input
                  id="partner-org"
                  type="text"
                  name="organization"
                  maxLength={LIMITS.organization}
                  placeholder={t('partner.organizationPlaceholder')}
                  autoComplete="organization"
                  aria-invalid={errors.organization ? 'true' : 'false'}
                  aria-describedby={errors.organization ? 'partner-org-error' : undefined}
                  value={form.organization ?? ''}
                  onChange={($event) => {
                    form.organization = $event.currentTarget.value
                  }}
                  className={clsx('input input-bordered w-full', {
                    'input-error': errors.organization,
                  })}
                />
                {errors.organization ? (
                  <p id="partner-org-error" className="y-field-error">
                    {errors.organization}
                  </p>
                ) : null}
              </div>
              <div className="y-field">
                <label htmlFor="partner-website" className="y-field-label">
                  {t('partner.websiteLabel')}{' '}
                  <span className="font-normal text-y-faint">{t('partner.optional')}</span>
                </label>
                <input
                  id="partner-website"
                  type="url"
                  name="website"
                  inputMode="url"
                  maxLength={LIMITS.website}
                  placeholder="https://example.com"
                  autoComplete="url"
                  autoCapitalize="off"
                  spellCheck="false"
                  aria-invalid={errors.website ? 'true' : 'false'}
                  aria-describedby={errors.website ? 'partner-website-error' : undefined}
                  value={form.website ?? ''}
                  onChange={($event) => {
                    form.website = $event.currentTarget.value
                  }}
                  className={clsx('input input-bordered w-full font-mono text-[15px]', {
                    'input-error': errors.website,
                  })}
                />
                {errors.website ? (
                  <p id="partner-website-error" className="y-field-error">
                    {errors.website}
                  </p>
                ) : null}
              </div>
            </div>
            <fieldset
              aria-invalid={errors.partnership_type ? 'true' : undefined}
              aria-describedby={errors.partnership_type ? 'partner-type-error' : undefined}
              className="m-0 flex min-w-0 flex-col gap-2.5 border-0 p-0"
            >
              <legend className="float-left w-full p-0 pb-2.5 text-sm font-medium text-y-text">
                {t('partner.typeLegend')}{' '}
                <span aria-hidden="true" className="text-y-danger-text">
                  *
                </span>
              </legend>
              <div className="grid gap-2.5 sm:grid-cols-2">
                {(typeOptions.value ?? []).map((type) => (
                  <label
                    key={type.id}
                    className={clsx('y-choice partner-choice cursor-pointer', {
                      'is-active': form.partnership_type === type.id,
                      'partner-choice-error': errors.partnership_type,
                    })}
                  >
                    <input
                      ref={(el) => (typeRefs[type.id] = el)}
                      type="radio"
                      name="partnership_type"
                      value={type.id}
                      required={true}
                      checked={form.partnership_type === type.id}
                      onChange={($event) => {
                        form.partnership_type = type.id
                      }}
                      className="sr-only"
                    />
                    <span className="font-semibold text-y-text">{type.label}</span>
                    <span className="text-[13px] leading-[18px] text-y-muted">{type.hint}</span>
                  </label>
                ))}
              </div>
              {errors.partnership_type ? (
                <p id="partner-type-error" className="y-field-error">
                  {errors.partnership_type}
                </p>
              ) : null}
            </fieldset>
            <div className="y-field">
              <label htmlFor="partner-message" className="y-field-label">
                {t('partner.messageLabel')}{' '}
                <span aria-hidden="true" className="text-y-danger-text">
                  *
                </span>
              </label>
              <textarea
                id="partner-message"
                name="message"
                rows="6"
                maxLength={LIMITS.message}
                placeholder={t('partner.messagePlaceholder')}
                required={true}
                aria-invalid={errors.message ? 'true' : 'false'}
                aria-describedby={
                  errors.message ? 'partner-message-error partner-message-count' : 'partner-message-count'
                }
                value={form.message ?? ''}
                onChange={($event) => {
                  form.message = $event.currentTarget.value
                }}
                className={clsx('textarea textarea-bordered w-full text-[15px] leading-6', {
                  'textarea-error': errors.message,
                })}
              />
              <div className="flex items-start justify-between gap-4">
                {errors.message ? (
                  <p id="partner-message-error" className="y-field-error">
                    {errors.message}
                  </p>
                ) : null}
                <p id="partner-message-count" className="y-field-hint ml-auto shrink-0 font-mono">
                  {t('partner.messageCount', {
                    n: form.message.length,
                    max: LIMITS.message,
                  })}
                </p>
              </div>
            </div>
            <div className="y-field sm:max-w-[calc(50%-0.75rem)]">
              <label htmlFor="partner-contact" className="y-field-label">
                {t('partner.contactLabel')}{' '}
                <span className="font-normal text-y-faint">{t('partner.optional')}</span>
              </label>
              <input
                id="partner-contact"
                type="text"
                name="contact"
                maxLength={LIMITS.contact}
                placeholder={t('partner.contactPlaceholder')}
                autoComplete="off"
                aria-invalid={errors.contact ? 'true' : 'false'}
                aria-describedby={errors.contact ? 'partner-contact-error' : undefined}
                value={form.contact ?? ''}
                onChange={($event) => {
                  form.contact = $event.currentTarget.value
                }}
                className={clsx('input input-bordered w-full', {
                  'input-error': errors.contact,
                })}
              />
              {errors.contact ? (
                <p id="partner-contact-error" className="y-field-error">
                  {errors.contact}
                </p>
              ) : null}
            </div>
            <div aria-hidden="true" className="partner-hp">
              <label htmlFor="partner-fax">{t('partner.honeypotLabel')}</label>
              <input
                id="partner-fax"
                type="text"
                name="fax"
                tabIndex="-1"
                autoComplete="off"
                value={form.fax ?? ''}
                onChange={($event) => {
                  form.fax = $event.currentTarget.value
                }}
              />
            </div>
            {formError.value ? (
              <div role="alert" className="flex items-start gap-2.5 text-sm text-y-danger-text">
                <CircleAlert size={16} strokeWidth={1.5} aria-hidden="true" className="mt-0.5 shrink-0" />
                <span>{formError.value}</span>
              </div>
            ) : null}
            <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
              <button
                type="submit"
                disabled={sending.value}
                aria-busy={sending.value ? 'true' : 'false'}
                className="y-btn-ink min-h-[48px] w-full rounded-md px-6 sm:w-auto"
              >
                {sending.value ? (
                  <span aria-hidden="true" className="loading loading-spinner loading-sm" />
                ) : (
                  <Send size={16} strokeWidth={1.75} aria-hidden="true" />
                )}{' '}
                {sending.value ? t('partner.sending') : t('partner.submit')}
              </button>
              <span className="max-w-[320px] text-[13px] leading-5 text-y-faint">
                {t('partner.privacy')}
              </span>
            </div>
          </form>
        )}
      </div>
    </>
  )
})
