import { OAuthAuthorize } from '@/components/oauth-authorize'

export default async function OAuthAuthorizePage({ searchParams }: { searchParams: Promise<Record<string, string | string[] | undefined>> }) {
  const params = await searchParams
  const pick = (key: string) => (typeof params[key] === 'string' ? params[key] : undefined)
  return <OAuthAuthorize params={{
    response_type: pick('response_type'),
    client_id: pick('client_id'),
    redirect_uri: pick('redirect_uri'),
    scope: pick('scope'),
    state: pick('state'),
    code_challenge: pick('code_challenge'),
    code_challenge_method: pick('code_challenge_method'),
  }} />
}
