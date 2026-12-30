-- Revision zero is reserved for the existing environment-managed client.
CREATE TABLE oauth_provider_applications (
  client_id VARCHAR(100) PRIMARY KEY,
  name VARCHAR(100) NOT NULL,
  icon VARCHAR(20) NOT NULL,
  redirect_uris TEXT NOT NULL,
  scopes VARCHAR(200) NOT NULL,
  secret_hash VARCHAR(64) NOT NULL CHECK (length(secret_hash) = 64),
  enabled BOOLEAN NOT NULL,
  revision BIGINT NOT NULL CHECK (revision > 0),
  grant_revision BIGINT NOT NULL CHECK (grant_revision > 0),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE oauth_provider_codes ADD COLUMN client_revision BIGINT NOT NULL DEFAULT 0;
ALTER TABLE oauth_provider_tokens ADD COLUMN client_revision BIGINT NOT NULL DEFAULT 0;
