-- One atomic statement, including in psql/autocommit. Holding both locks from
-- the check through DROP prevents a concurrent install/configuration being lost.
-- This is not a rollback of an already-published DNS delegation.
DO $$
BEGIN
    LOCK TABLE wasm_plugin_packages, wasm_plugin_personal_configs IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM wasm_plugin_packages) OR EXISTS (SELECT 1 FROM wasm_plugin_personal_configs) THEN
        RAISE EXCEPTION 'Remove installed WASM plugins and personal configurations before rollback';
    END IF;
    DROP TABLE wasm_plugin_personal_configs;
    DROP TABLE wasm_plugin_packages;
END $$;
