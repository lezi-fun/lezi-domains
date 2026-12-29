-- feok.uk as an OAuth provider for 乐子Mail ("通过乐子Domain登录").
-- Client registration lives in the server .env (OAUTH_PROVIDER_MAIL_*);
-- only hashes of authorization codes and access tokens are stored here.
CREATE TABLE IF NOT EXISTS oauth_provider_codes (
    id BIGSERIAL PRIMARY KEY,
    code_hash VARCHAR(64) NOT NULL UNIQUE,
    client_id VARCHAR(100) NOT NULL,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    redirect_uri VARCHAR(500) NOT NULL,
    scope VARCHAR(200) NOT NULL,
    code_challenge VARCHAR(200) NOT NULL DEFAULT '',
    code_challenge_method VARCHAR(20) NOT NULL DEFAULT '',
    expires_at TIMESTAMPTZ NOT NULL,
    used_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_oauth_provider_codes_client ON oauth_provider_codes(client_id);
CREATE INDEX IF NOT EXISTS idx_oauth_provider_codes_user ON oauth_provider_codes(user_id);
CREATE INDEX IF NOT EXISTS idx_oauth_provider_codes_expires ON oauth_provider_codes(expires_at);

CREATE TABLE IF NOT EXISTS oauth_provider_tokens (
    id BIGSERIAL PRIMARY KEY,
    token_hash VARCHAR(64) NOT NULL UNIQUE,
    client_id VARCHAR(100) NOT NULL,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    scope VARCHAR(200) NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_oauth_provider_tokens_client ON oauth_provider_tokens(client_id);
CREATE INDEX IF NOT EXISTS idx_oauth_provider_tokens_user ON oauth_provider_tokens(user_id);
CREATE INDEX IF NOT EXISTS idx_oauth_provider_tokens_expires ON oauth_provider_tokens(expires_at);
