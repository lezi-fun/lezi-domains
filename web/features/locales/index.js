import zh from './zh-CN'
import en from './en-US'
import extra0 from './extra/abuse-admin'
import extra1 from './extra/admin1'
import extra2 from './extra/admin2'
import extra3 from './extra/admin3'
import extra4 from './extra/auth-email'
import extra5 from './extra/domains'
import extra6 from './extra/home-motion'
import extra7 from './extra/landing'
import extra8 from './extra/pagination'
import extra9 from './extra/partner'
import extra10 from './extra/public'
import extra11 from './extra/shell'
import extra12 from './extra/sponsor'
import extra13 from './extra/user'
import extra14 from './extra/website-app'
import extra15 from './extra/website-docs'
import extra16 from './extra/website-public'

function merge(base, extra) {
  for (const [key, value] of Object.entries(extra ?? {})) {
    if (value && typeof value === 'object' && !Array.isArray(value) && base[key]) merge(base[key], value)
    else base[key] = value
  }
}

for (const extra of [extra0, extra1, extra2, extra3, extra4, extra5, extra6, extra7, extra8, extra9, extra10, extra11, extra12, extra13, extra14, extra15, extra16]) {
  merge(zh, extra['zh-CN'])
  merge(en, extra['en-US'])
}

export function readMessage(language, key) {
  const lookup = data => key.split('.').reduce((node, part) => node?.[part], data)
  return (language === 'en-US' ? lookup(en) : null) ?? lookup(zh)
}
