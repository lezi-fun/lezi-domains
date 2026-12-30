import type { Metadata } from 'next'
import { OAuthAuthorize, type OAuthAuthorizeParams } from '@/components/oauth-authorize'

export const metadata: Metadata = { title: '授权登录', referrer: 'no-referrer' }

export default async function OAuthAuthorizePage({ searchParams }: { searchParams: Promise<Record<string, string | string[] | undefined>> }) {
  const params = await searchParams
  const pick = (key: string) => (typeof params[key] === 'string' ? params[key] : undefined)
  const request: OAuthAuthorizeParams = {
    response_type: pick('response_type'),
    client_id: pick('client_id'),
    redirect_uri: pick('redirect_uri'),
    scope: pick('scope'),
    state: pick('state'),
    code_challenge: pick('code_challenge'),
    code_challenge_method: pick('code_challenge_method'),
  }
  // Query-only app navigation must not inherit another request's pending decision.
  return <OAuthAuthorize key={JSON.stringify(request)} params={request} />
}
