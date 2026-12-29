-- One statement prevents a committed order/package/dispatch slipping between
-- the preflight and the DROP when an operator runs psql without -1.
DO $$ BEGIN
 LOCK TABLE wasm_plugin_packages, orders, registrar_dispatches IN ACCESS EXCLUSIVE MODE;
 IF EXISTS(SELECT 1 FROM orders WHERE registrar_snapshot <> '') OR EXISTS(SELECT 1 FROM registrar_dispatches) OR EXISTS(SELECT 1 FROM wasm_plugin_packages WHERE manifest::json->>'host_api'='3.0.0') THEN
 RAISE EXCEPTION 'Reconcile pending registrations and remove backend packages before rollback';
 END IF;
 DROP TABLE registrar_dispatches;
 ALTER TABLE orders DROP COLUMN registrar_snapshot;
END $$;
