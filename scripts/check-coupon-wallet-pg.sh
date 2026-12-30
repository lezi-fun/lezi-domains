#!/usr/bin/env bash
# Run with PostgreSQL 17's bin directory and Go on PATH, as a non-root user.
# Only a brand-new test cluster in a private temporary directory is used.
set -euo pipefail
cd "$(dirname "$0")/.."
scratch=$(mktemp -d)
port=${WALLET_TEST_PORT:-55583}
pgargs=()
if [[ -n ${PGSHARE:-} ]]; then pgargs+=(-L "$PGSHARE"); fi
TZ=UTC initdb -D "$scratch/pg" -A trust "${pgargs[@]}" >"$scratch/init.log"
pg_ctl -D "$scratch/pg" -o "-c unix_socket_directories='' -c timezone=UTC -h 127.0.0.1 -p $port" -l "$scratch/postgres.log" start
trap 'pg_ctl -D "$scratch/pg" stop -m fast >/dev/null' EXIT
export PGHOST=127.0.0.1 PGPORT=$port PGUSER=$(id -un) PGDATABASE=wallet_test_suite
createdb "$PGDATABASE"
# This suite deliberately rolls 58 down/up. Do not apply a later migration
# before rolling it back; those later features can reference the wallet.
for f in migrations/*.up.sql; do name=${f##*/}; [[ ${name%%_*} > 000058 ]] && continue; psql -X -q -v ON_ERROR_STOP=1 -1f "$f" >/dev/null; done
psql -X -q -v ON_ERROR_STOP=1 -1f migrations/000058_coupon_wallet.down.sql
psql -X -q -v ON_ERROR_STOP=1 -1f migrations/000058_coupon_wallet.up.sql
# Reapply to real pre-wallet records in a separate throwaway database.
createdb wallet_test_legacy
(
 export PGDATABASE=wallet_test_legacy
 for f in migrations/*.up.sql; do name=${f##*/}; [[ ${name%%_*} > 000057 ]] && continue; psql -X -q -v ON_ERROR_STOP=1 -1f "$f" >/dev/null; done
 psql -Xq -v ON_ERROR_STOP=1 <<'SQL'
INSERT INTO users(id,username,email,password_hash,invite_code) VALUES(901,'wallet-legacy-test','legacy@example.test','fixture','wallet-legacy-test');
INSERT INTO root_domains(id,domain,nameservers) VALUES(901,'legacy.wallet.example.test','[]');
INSERT INTO coupons(id,code,discount_type,discount_value,max_uses,used_count) VALUES(901,'LEGACY-TEST','fixed',9.75,5,1);
INSERT INTO coupon_usage(coupon_id,user_id) VALUES(901,901);
INSERT INTO orders(id,order_number,user_id,subdomain,root_domain_id,full_domain,years,base_price,discount_amount,final_price,coupon_id,coupon_code,status,expires_at)
 SELECT i,'legacy-wallet-'||i,901,'demo',901,'demo.legacy.wallet.example.test',1,15,9.75,5.25,901,'LEGACY-TEST',CASE i WHEN 901 THEN 'paid' WHEN 902 THEN 'pending' WHEN 903 THEN 'expired' ELSE 'cancelled' END,NOW()+INTERVAL '1 hour' FROM generate_series(901,904) i;
INSERT INTO payments(order_id,nodeloc_payment_id,amount,status) VALUES (903,'legacy-local-only',5.25,'pending'),(904,'legacy-local-only',5.25,'failed');
SQL
 psql -Xq -v ON_ERROR_STOP=1 -1f migrations/000058_coupon_wallet.up.sql
 psql -Xq -v ON_ERROR_STOP=1 <<'SQL'
DO $$ BEGIN
 IF (SELECT count(*) FROM coupon_claims WHERE user_id=901 AND coupon_id=901)<>1 OR
    (SELECT count(*) FROM order_coupon_lines WHERE order_id=902 AND coupon_id=901 AND discount_minor=975 AND state='reserved')<>1 OR
    (SELECT count(*) FROM order_coupon_lines WHERE order_id=901)<>0 OR
    (SELECT count(*) FROM order_coupon_lines WHERE order_id=903 AND state='reserved')<>1 OR
    (SELECT count(*) FROM order_coupon_lines WHERE order_id=904 AND state='released')<>1 OR
    (SELECT count(*) FROM orders WHERE id BETWEEN 901 AND 904 AND final_price=5.25 AND coupon_code='LEGACY-TEST')<>4 OR
    (SELECT used_count FROM coupons WHERE id=901)<>1
 THEN RAISE EXCEPTION 'legacy accounting or amounts changed'; END IF;
END $$;
SQL
)
# Exercise current Go models (which may include additive columns from later
# migrations), while preserving the pre-58 fixtures and rollback checks above.
for f in migrations/*.up.sql; do name=${f##*/}; [[ ${name%%_*} < 000059 ]] && continue; psql -X -q -v ON_ERROR_STOP=1 -1f "$f" >/dev/null; done
export FEOK_COUPON_TEST_PG="postgres://$PGUSER@127.0.0.1:$port/$PGDATABASE?sslmode=disable"
TZ=UTC go test ./internal/handler -count=1 -run '^TestWalletPostgresContention$'
if psql -X -q -v ON_ERROR_STOP=1 -1f migrations/000058_coupon_wallet.down.sql 2>"$scratch/guard";then echo 'Unsafe downgrade unexpectedly succeeded';exit 1;fi
grep -q 'coupon wallet has business data' "$scratch/guard" || { cat "$scratch/guard";exit 1; }
echo 'Verified: PostgreSQL migrations 1–58, clean rollback/reapply, live-data downgrade guard and concurrent wallet flow.'
