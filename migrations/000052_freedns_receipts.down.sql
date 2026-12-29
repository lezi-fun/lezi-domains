-- The table lock, guard and drop belong to the same statement even if the
-- migration runner uses autocommit. A dispatch committed while we wait is
-- therefore considered by the guard before the table can disappear.
DO $$ BEGIN
 LOCK TABLE freedns_receipts IN ACCESS EXCLUSIVE MODE;
 IF EXISTS (SELECT 1 FROM freedns_receipts) THEN
   RAISE EXCEPTION 'FreeDNS receipt data exists: reconcile and preserve ownership records before rolling back';
 END IF;
 DROP TABLE freedns_receipts;
END $$;
