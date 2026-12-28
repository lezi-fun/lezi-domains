-- Packages are immutable and inert until an administrator explicitly grants
-- the relevant scope. Operator and individual account settings never mix.
CREATE TABLE wasm_plugin_packages (
    id VARCHAR(64) PRIMARY KEY,
    digest CHAR(64) NOT NULL,
    bundle BYTEA NOT NULL CHECK (octet_length(bundle) BETWEEN 1 AND 4194304),
    manifest TEXT NOT NULL,
    admin_schema TEXT NOT NULL,
    user_schema TEXT NOT NULL DEFAULT '',
    encrypted_config TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    user_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE wasm_plugin_personal_configs (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    plugin_id VARCHAR(64) NOT NULL REFERENCES wasm_plugin_packages(id) ON DELETE RESTRICT,
    encrypted_config TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, plugin_id)
);
CREATE INDEX idx_wasm_plugin_personal_id ON wasm_plugin_personal_configs(plugin_id);
