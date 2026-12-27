-- Approve exact immutable packages independently for administrator and member
-- execution. Each member consents independently; neither an enable flag nor
-- installing a package grants a host capability.
ALTER TABLE wasm_plugin_packages ADD CONSTRAINT uq_wasm_package_digest UNIQUE (id,digest);
CREATE TABLE wasm_plugin_host_grants (
    plugin_id VARCHAR(64) NOT NULL,
    scope VARCHAR(8) NOT NULL CHECK (scope IN ('admin','user')),
    digest CHAR(64) NOT NULL CHECK (digest ~ '^[0-9a-f]{64}$'),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    FOREIGN KEY (plugin_id,digest) REFERENCES wasm_plugin_packages(id,digest) ON DELETE CASCADE,
    PRIMARY KEY (plugin_id,scope)
);
CREATE TABLE wasm_plugin_host_consents (
    plugin_id VARCHAR(64) NOT NULL,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    digest CHAR(64) NOT NULL CHECK (digest ~ '^[0-9a-f]{64}$'),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    FOREIGN KEY (plugin_id,digest) REFERENCES wasm_plugin_packages(id,digest) ON DELETE CASCADE,
    PRIMARY KEY (plugin_id,user_id)
);
CREATE INDEX idx_wasm_host_consent_actor ON wasm_plugin_host_consents(user_id);
CREATE TABLE wasm_plugin_host_values (
    plugin_id VARCHAR(64) NOT NULL,
    digest CHAR(64) NOT NULL CHECK (digest ~ '^[0-9a-f]{64}$'),
    scope VARCHAR(8) NOT NULL CHECK (scope IN ('admin','user')),
    actor_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    key VARCHAR(64) NOT NULL CHECK (key ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
    ciphertext TEXT NOT NULL CHECK (octet_length(ciphertext) BETWEEN 1 AND 8192),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    FOREIGN KEY (plugin_id,digest) REFERENCES wasm_plugin_packages(id,digest) ON DELETE CASCADE,
    PRIMARY KEY (plugin_id,digest,scope,actor_id,key)
);
CREATE INDEX idx_wasm_host_value_actor ON wasm_plugin_host_values(actor_id);
