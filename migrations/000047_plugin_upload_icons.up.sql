-- Extend the previously shipped constraint without touching installed archives,
-- grants, credentials, or their digests. Assumes the WASM 43–46 lineage.
DO $$ BEGIN
    ALTER TABLE wasm_plugin_packages DROP CONSTRAINT wasm_plugin_packages_bundle_check,
        ADD CONSTRAINT wasm_plugin_packages_bundle_check CHECK (octet_length(bundle) BETWEEN 1 AND 33554432),
        ADD COLUMN icon_override TEXT NOT NULL DEFAULT '' CHECK (octet_length(icon_override) <= 24576);
    ALTER TABLE domain_plugins ADD COLUMN icon_override TEXT NOT NULL DEFAULT '' CHECK (octet_length(icon_override) <= 24576);
END $$;
