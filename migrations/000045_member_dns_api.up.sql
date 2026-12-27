-- A key addresses one immutable (zone kind, row ID), never an entire account.
CREATE TABLE member_dns_keys (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name VARCHAR(64) NOT NULL,
    zone_kind VARCHAR(12) NOT NULL CHECK (zone_kind IN ('registered','external')),
    zone_id BIGINT NOT NULL CHECK (zone_id > 0),
    zone_name VARCHAR(255) NOT NULL,
    scopes INTEGER NOT NULL CHECK (scopes BETWEEN 1 AND 15),
    public_id VARCHAR(20) NOT NULL UNIQUE,
    verifier BYTEA NOT NULL CHECK (octet_length(verifier) = 32),
    last_four CHAR(4) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    last_used_at TIMESTAMPTZ,
    rate_window BIGINT NOT NULL DEFAULT 0,
    rate_count INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX ix_member_dns_keys_owner ON member_dns_keys (user_id, created_at DESC);
