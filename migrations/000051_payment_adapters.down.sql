DO $$ BEGIN
 LOCK TABLE adapter_merchants, adapter_routes, adapter_attempts, adapter_receipts IN ACCESS EXCLUSIVE MODE;
 IF EXISTS(SELECT 1 FROM adapter_merchants) OR EXISTS(SELECT 1 FROM adapter_attempts) OR EXISTS(SELECT 1 FROM adapter_routes) THEN
  RAISE EXCEPTION 'Payment configurations or history exist. Archive and reconcile before rollback.';
 END IF;
 DROP TABLE adapter_receipts, adapter_attempts, adapter_routes, adapter_merchants;
 DROP INDEX payment_package_identity;
END $$;
