-- Only public, typed driver options go here. Secrets stay in encrypted_key.
ALTER TABLE domain_plugins ADD COLUMN options TEXT NOT NULL DEFAULT '';
ALTER TABLE root_domains ADD COLUMN dns_plugin_id VARCHAR(20) NOT NULL DEFAULT '';
CREATE INDEX idx_root_dns_plugin ON root_domains (dns_plugin_id) WHERE dns_plugin_id <> '';
ALTER TABLE domain_plugins ADD COLUMN user_enabled BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE root_domains ADD COLUMN parent_plugin_id VARCHAR(20) NOT NULL DEFAULT '';
CREATE INDEX idx_root_parent_plugin ON root_domains (parent_plugin_id) WHERE parent_plugin_id <> '';
CREATE TABLE user_plugin_configs (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    plugin_id VARCHAR(20) NOT NULL REFERENCES domain_plugins(id) ON DELETE CASCADE,
    options TEXT NOT NULL DEFAULT '',
    encrypted_key TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, plugin_id)
);
