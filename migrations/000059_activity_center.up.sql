-- Legacy codes remain public campaigns; only the transactionally minted activity
-- entitlement records have a source. This field is not admin-editable.
ALTER TABLE coupons ADD COLUMN activity_source VARCHAR(10) NOT NULL DEFAULT ''
 CHECK (activity_source IN ('','daily','first','streak','total','github'));
CREATE INDEX coupons_public_campaigns ON coupons(created_at DESC) WHERE activity_source='';
CREATE TABLE activity_config (
 id INTEGER PRIMARY KEY CHECK(id=1),
 enabled BOOLEAN NOT NULL DEFAULT false,
 sitekey TEXT NOT NULL DEFAULT '',
 encrypted_secret TEXT NOT NULL DEFAULT '',
 rules TEXT NOT NULL DEFAULT '[]',
 revision BIGINT NOT NULL DEFAULT 0
);
INSERT INTO activity_config(id) VALUES (1);
CREATE TABLE activity_checkins (
 user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 day VARCHAR(10) NOT NULL,
 streak INTEGER NOT NULL CHECK(streak>0),
 total INTEGER NOT NULL CHECK(total>0),
 created_at TIMESTAMPTZ NOT NULL,
 PRIMARY KEY(user_id,day)
);
CREATE INDEX activity_checkin_user_recent ON activity_checkins(user_id,day DESC);
CREATE TABLE activity_challenges (
 token_hash VARCHAR(64) PRIMARY KEY,
 user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX activity_challenge_age ON activity_challenges(created_at);
CREATE INDEX activity_challenge_user_age ON activity_challenges(user_id,created_at);
CREATE TABLE activity_rewards (
 user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 coupon_id BIGINT PRIMARY KEY REFERENCES coupons(id) ON DELETE RESTRICT,
 kind VARCHAR(10) NOT NULL CHECK(kind IN ('daily','first','streak','total')),
 threshold INTEGER NOT NULL,
 day VARCHAR(10) NOT NULL,
 issued_at TIMESTAMPTZ NOT NULL,
 amount NUMERIC(10,2) NOT NULL CHECK(amount>0),
 event_key VARCHAR(64) NOT NULL,
 UNIQUE(user_id,event_key)
);
CREATE INDEX activity_reward_summary ON activity_rewards(user_id,issued_at DESC);
