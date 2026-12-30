-- Optional, administrator-authorized GitHub App integration. Defaults disabled.
CREATE TABLE activity_github_settings (
 id SMALLINT PRIMARY KEY CHECK (id = 1),
 enabled BOOLEAN NOT NULL DEFAULT false,
 owner VARCHAR(100) NOT NULL DEFAULT '',
 repo VARCHAR(100) NOT NULL DEFAULT '',
 client_id VARCHAR(100) NOT NULL DEFAULT '',
 secret_cipher TEXT NOT NULL DEFAULT '',
 expires_days INTEGER NOT NULL DEFAULT 30 CHECK (expires_days BETWEEN 1 AND 365),
 revision BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0)
);
INSERT INTO activity_github_settings(id) VALUES (1);
CREATE TABLE activity_github_states (
 state_hash VARCHAR(64) PRIMARY KEY,
 user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 purpose VARCHAR(5) NOT NULL CHECK (purpose IN ('bind','claim')),
 revision BIGINT NOT NULL,
 verifier_cipher TEXT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL,
 expires_at TIMESTAMPTZ NOT NULL,
 used_at TIMESTAMPTZ
);
CREATE INDEX activity_github_states_user ON activity_github_states(user_id,created_at);
CREATE INDEX activity_github_states_expiry ON activity_github_states(expires_at,state_hash);
CREATE TABLE activity_github_bindings (
 user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 github_id BIGINT NOT NULL UNIQUE CHECK (github_id > 0),
 login VARCHAR(100) NOT NULL,
 created_at TIMESTAMPTZ NOT NULL,
 updated_at TIMESTAMPTZ NOT NULL
);
-- Keep the non-secret numeric identities of completed grants even if an account
-- is removed, so deleting or changing a binding never issues another voucher.
CREATE TABLE activity_github_awards (
 user_id BIGINT PRIMARY KEY,
 github_id BIGINT NOT NULL UNIQUE CHECK (github_id > 0),
 coupon_id BIGINT NOT NULL UNIQUE REFERENCES coupons(id) ON DELETE RESTRICT,
 repository VARCHAR(201) NOT NULL,
 created_at TIMESTAMPTZ NOT NULL
);
