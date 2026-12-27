-- Atomic even under psql autocommit. Use the same package-first lock order as
-- invocation/approval/uninstall. Never silently erase approved state.
DO $$ BEGIN
    LOCK TABLE wasm_plugin_packages, wasm_plugin_host_grants, wasm_plugin_host_consents, wasm_plugin_host_values IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM wasm_plugin_host_grants) OR EXISTS (SELECT 1 FROM wasm_plugin_host_consents)
       OR EXISTS (SELECT 1 FROM wasm_plugin_host_values) THEN
        RAISE EXCEPTION 'Remove host grants, consents and plugin storage before rolling back 000046';
    END IF;
    DROP TABLE wasm_plugin_host_values;
    DROP TABLE wasm_plugin_host_consents;
    DROP TABLE wasm_plugin_host_grants;
    ALTER TABLE wasm_plugin_packages DROP CONSTRAINT uq_wasm_package_digest;
END $$;
