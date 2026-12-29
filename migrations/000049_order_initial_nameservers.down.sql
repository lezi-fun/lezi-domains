-- Keep the check and the destructive DDL under one lock even in autocommit.
DO $$
BEGIN
 LOCK TABLE orders IN ACCESS EXCLUSIVE MODE;
 IF EXISTS (SELECT FROM orders WHERE status='pending' AND initial_nameservers<>'') THEN
  RAISE EXCEPTION 'Resolve pending orders with confirmed custom nameservers before rollback';
 END IF;
 ALTER TABLE orders DROP COLUMN initial_nameservers;
END $$;
