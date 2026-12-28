DO $$
BEGIN
 IF EXISTS (SELECT FROM orders WHERE status='pending' AND initial_nameservers<>'') THEN
  RAISE EXCEPTION 'Resolve pending orders with confirmed custom nameservers before rollback';
 END IF;
END $$;
ALTER TABLE orders DROP COLUMN initial_nameservers;
