-- Refuse data loss or a down migration that would invalidate a larger bundle.
DO $$ BEGIN
    LOCK TABLE wasm_plugin_packages, domain_plugins IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM wasm_plugin_packages WHERE octet_length(bundle)>4194304 OR icon_override<>'')
       OR EXISTS (SELECT 1 FROM domain_plugins WHERE icon_override<>'') THEN
        RAISE EXCEPTION 'Clear icon overrides and explicitly remove oversized packages before rolling back 000048';
    END IF;
    ALTER TABLE wasm_plugin_packages DROP COLUMN icon_override,
        DROP CONSTRAINT wasm_plugin_packages_bundle_check,
        ADD CONSTRAINT wasm_plugin_packages_bundle_check CHECK (octet_length(bundle) BETWEEN 1 AND 4194304);
    ALTER TABLE domain_plugins DROP COLUMN icon_override;
END $$;
