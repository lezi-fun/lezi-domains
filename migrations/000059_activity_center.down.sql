-- The guard and DDL share a PostgreSQL transaction even when invoked outside
-- a migration runner's explicit BEGIN/COMMIT.
DO $$ BEGIN
 LOCK TABLE activity_config,activity_checkins,activity_rewards,activity_challenges,coupons IN ACCESS EXCLUSIVE MODE;
 IF EXISTS (SELECT 1 FROM activity_checkins) OR EXISTS (SELECT 1 FROM activity_rewards) OR EXISTS (SELECT 1 FROM activity_challenges)
 OR EXISTS (SELECT 1 FROM coupons WHERE activity_source<>'')
 OR EXISTS (SELECT 1 FROM activity_config WHERE enabled OR sitekey<>'' OR encrypted_secret<>'' OR rules<>'[]')
 THEN RAISE EXCEPTION 'activity center has business data or configuration; restore a consistent backup instead'; END IF;
 DROP TABLE activity_rewards,activity_challenges,activity_checkins,activity_config;
 ALTER TABLE coupons DROP COLUMN activity_source;
END $$;
