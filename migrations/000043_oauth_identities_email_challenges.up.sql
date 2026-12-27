-- One local account may bind several OAuth providers. Backfill the legacy
-- single provider/oauth_id pair so existing logins keep working.
CREATE TABLE oauth_identities (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider VARCHAR(50) NOT NULL,
    subject VARCHAR(255) NOT NULL,
    email VARCHAR(100) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (provider, subject)
);
CREATE INDEX idx_oauth_identities_user ON oauth_identities (user_id);

INSERT INTO oauth_identities (user_id, provider, subject, email)
SELECT id, provider, oauth_id, email
FROM users
WHERE oauth_id IS NOT NULL AND oauth_id <> ''
  AND provider IS NOT NULL AND provider <> '' AND provider <> 'local'
ON CONFLICT (provider, subject) DO NOTHING;

-- Pending first-login email verification for OAuth identities whose provider
-- reports email_verified=false (Noxc). Only hashes are stored.
CREATE TABLE oauth_email_challenges (
    id BIGSERIAL PRIMARY KEY,
    provider VARCHAR(50) NOT NULL,
    subject VARCHAR(255) NOT NULL,
    email VARCHAR(100) NOT NULL,
    username VARCHAR(50) NOT NULL,
    revision BIGINT NOT NULL,
    token_hash CHAR(64) NOT NULL UNIQUE,
    code_hash CHAR(64) NOT NULL,
    attempts INT NOT NULL DEFAULT 0,
    resend_count INT NOT NULL DEFAULT 0,
    last_sent_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    used_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_oauth_email_challenges_subject
    ON oauth_email_challenges (provider, subject, created_at);
