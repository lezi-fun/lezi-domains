# OAuth applications (identity provider)

Use **Administration → OAuth applications** to register an external confidential
application that signs its users in through this site. This is separate from
the incoming OAuth login plugins (which let users sign in to this site).

## Registration

1. Create an application, choose a display name and built-in icon, and register
   its complete callback URLs (one per line, HTTPS; HTTP is allowed only for
   localhost or numeric loopback during development). Redirect URIs are
   compared byte for byte. Queries may be registered, but fragments, embedded
   credentials and OAuth response parameters are forbidden.
2. Choose the scopes the integration needs. The generated client ID is public;
   store the generated client secret in the integration's **server-side**
   configuration. It is displayed only once. Only a SHA-256 digest of the
   randomly generated 256-bit secret is persisted.
3. Use the registered endpoints shown on the page:
   - GET `/api/oauth/authorize`: `response_type=code`, `client_id`,
     `redirect_uri`, `scope`, a fresh unpredictable `state`, and PKCE
     `code_challenge_method=S256` and `code_challenge`.
   - POST `/api/oauth/token`: authenticate the confidential client using HTTP
     Basic, send `grant_type=authorization_code`, `code`, exact
     `redirect_uri`, and the original `code_verifier`. The client must verify
     the returned state before redemption. The code is single-use and expires
     in five minutes. Do not send secrets in URLs.
   - GET `/api/oauth/userinfo` with the returned **Bearer access token**.
     Tokens expire in one hour; no refresh token or OpenID Connect ID token
     is issued.

Every grant includes the account's unique `id` and `sub`. `profile` additionally
allows username, optional avatar, tier/domain/level/mail quotas, and the linked
NodeLoc ID/tier if present; `email` adds email and verification status. No
scope grants domain management or writes. If no scope is requested, the
configured scopes are used and disclosed on the consent screen. New clients
require S256 PKCE in addition to their confidential-client secret.

The existing environment-managed LeziMail application remains visible as a
read-only row. Its exact `OAUTH_PROVIDER_MAIL_*` credentials and callback
configuration are not changed or imported; its existing userinfo profile and
quota contract is preserved, including those fields on non-profile scopes.
If its secret is missing or invalid it is marked disabled.

## Changes and recovery

Editing the name/icon does not interrupt existing grants. Changing allowed
callback URLs, scopes, enabling/disabling, or rotating the secret advances the
grant revision and invalidates outstanding authorization codes and access
tokens. An old secret cannot redeem a code after rotation. Previously loaded
consent pages must reload after any application edit before they can approve.
Re-enabling never revives retired grants. Requests already admitted before an
edit may finish; any issued old-revision grant cannot subsequently be redeemed
or used. Rotation has no grace period for the previous secret; coordinate
integration deployment first. If a creation/rotation response is lost, refresh
the list and explicitly rotate again after confirming the result.

Migration 000057 is additive and keeps prior environment-client grants at
revision zero. Its rollback refuses when managed applications or managed
authorization records exist, rather than dropping credentials or changing
their meaning. Apply migrations before starting the new server. Back up the
database; do not roll back to an older OAuth server while new applications
remain configured.
