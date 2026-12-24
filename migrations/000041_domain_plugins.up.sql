-- Built-in manifests live in the binary. Custom descriptors and encrypted
-- credential overrides live here, outside generic admin settings.
CREATE TABLE domain_plugins (
    id VARCHAR(20) PRIMARY KEY,
    manifest TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    base_url TEXT NOT NULL DEFAULT '',
    partner_id TEXT NOT NULL DEFAULT '',
    encrypted_key TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
INSERT INTO domain_plugins (id, enabled) VALUES ('zerexa', TRUE), ('noxc', TRUE);
