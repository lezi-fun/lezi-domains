import type { Metadata } from 'next'
import localFont from 'next/font/local'
import { Suspense, type ReactNode } from 'react'
import { RouteViewport } from '@/components/route-viewport'
import RouteLoading from '@/components/route-loading'
import { AdminBootHead, AdminBootStatus } from '@/components/admin-boot'
import { Providers } from '@/components/providers'
import { Footer, SiteNavigation } from '@/components/site-shell'
import { Sky } from '@/components/solar-system'
import { ConfirmHost } from '@/features/confirm'
import '../features/system.css'
import '../features/details.css'
import './globals.css'
import './navigation.css'
import './motion.css'
import './domain-dialog.css'
import './choice-select.css'
import './solar.css'
import './glass.css'

const geist = localFont({
  src: [
    { path: '../public/fonts/Geist-Regular.ttf', weight: '400' },
    { path: '../public/fonts/Geist-SemiBold.ttf', weight: '600' },
    { path: '../public/fonts/Geist-Black.ttf', weight: '800 900' },
  ],
  variable: '--geist',
  display: 'swap',
})

const mono = localFont({
  src: '../public/fonts/GeistMono-Regular.ttf',
  variable: '--geist-mono',
  display: 'swap',
})

export const metadata: Metadata = {
  // Every route is private to crawlers until a public page explicitly opts in.
  robots: { index: false, follow: false },
  title: { default: '乐子Domain', template: '%s · 乐子Domain' },
  description: '查找你的二级域名，自助管理 DNS。',
  icons: {
    icon: [
      { url: '/favicon.ico?v=20261216', sizes: 'any' },
      { url: '/favicon-32x32.png?v=20261216', sizes: '32x32', type: 'image/png' },
      { url: '/favicon-16x16.png?v=20261216', sizes: '16x16', type: 'image/png' },
    ],
    apple: '/apple-touch-icon.png?v=20261216',
  },
}

export default function RootLayout({ children }: { children: ReactNode }) {
  return (
    <html lang="zh-CN" data-theme="dark" suppressHydrationWarning>
      <head><AdminBootHead /></head>
      <body className={`${geist.variable} ${mono.variable}`}>
        <AdminBootStatus />
        <Providers>
          <div className="site-layout">
            <Sky />
            <SiteNavigation />
            <div className="site-content">
              {/* Keep the previous page visible while the next route streams. */}
              <Suspense fallback={<RouteLoading />}>
                <RouteViewport>{children}</RouteViewport>
              </Suspense>
              <Footer />
            </div>
          </div>
          <ConfirmHost />
        </Providers>
      </body>
    </html>
  )
}
