#!/usr/bin/env bash
# Isolated ephemeral test database only. Server is bound only to this sandbox's loopback.
set -euo pipefail
base=$(cd "$(dirname "$0")/.." && pwd)
# Only a new temporary data directory: never accept an existing PGDATA/DSN.
B=${PG_BINDIR:-$(pg_config --bindir)}
work=$(mktemp -d)
chmod 700 "$work"
umask 077
unset PGDATABASE PGHOST PGHOSTADDR PGPORT PGUSER PGSERVICE PGSERVICEFILE PGOPTIONS PGPASSFILE PGPASSWORD PGSSLMODE PGDATA
export PGHOST=127.0.0.1 PGPORT=${PLATFORM_TEST_PGPORT:-$(python3 -c 'import socket; s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')} PGUSER=fixture PGDATABASE=postgres PGCONNECT_TIMEOUT=2
pword="$work/fixture-pw"; python3 -c 'import secrets;print(secrets.token_hex(32))' > "$pword"
export PGPASSWORD; PGPASSWORD=$(cat "$pword")
daemon=''
cleanup() {
    if [ -n "$daemon" ]; then kill "$daemon" 2>/dev/null || :; wait "$daemon" 2>/dev/null || :; fi
    rm -rf -- "$work"
}
trap cleanup EXIT
share=()
if [ -n "${PG_SHARE:-}" ]; then share=(-L "$PG_SHARE"); fi
"$B/initdb" "${share[@]}" -D "$work/db" -U "$PGUSER" --pwfile="$pword" --auth-local=trust --auth-host=scram-sha-256 --no-sync --no-locale > "$work/init.log"
"$B/postgres" -D "$work/db" -h 127.0.0.1 -p "$PGPORT" -c 'unix_socket_directories=' > "$work/server.log" 2>&1 & daemon=$!
psql() { "$B/psql" -X -qAt -v ON_ERROR_STOP=1 "$@"; }
for _ in $(seq 1 80); do if psql -c 'select 1' >/dev/null 2>&1; then break; fi; sleep .15; done
psql -c 'select version()'
for f in "$base"/migrations/[0-9]*.up.sql; do
    name=$(basename "$f"); [[ ${name%%_*} > 000048 ]] && continue
    psql -1 -f "$f" > "$work/migrate.log" 2>&1 || { echo "Failed: $name"; tail -8 "$work/migrate.log"; exit 2; }
done
[ "$(psql -c "select count(*) from pg_tables where schemaname='public' and tablename in ('wasm_plugin_packages','wasm_plugin_personal_configs','external_domains','external_domain_claims','member_dns_keys','wasm_plugin_host_grants','wasm_plugin_host_consents','wasm_plugin_host_values')")" = 8 ]
uid=$(psql -c "insert into users(username,email,password_hash,invite_code) values('stage2fixture','cumulative@example.test','not-a-login','test-cumulative') returning id")
zoneid=$(psql -c "insert into external_domains(user_id,name,state,marker) values ($uid,'stage2-fixture.net','ready','fixture-only') returning id")
# Seed an old pending order BEFORE applying either newer checkout schema.
rootid=$(psql -c "insert into root_domains(domain,nameservers) values('checkout-fixture.test','[]') returning id")
oid=$(psql -c "insert into orders(order_number,user_id,subdomain,root_domain_id,full_domain,years,base_price,final_price,expires_at) values('fixture-before-49',$uid,'legacy',$rootid,'legacy.checkout-fixture.test',1,1.25,1.25,now()+interval '1 hour') returning id")
m49="$base/migrations/000049_order_initial_nameservers"
m50="$base/migrations/000050_backend_adapters"
psql -1 -f "$m49.up.sql"
psql -1 -f "$m50.up.sql"
[ "$(psql -c "select initial_nameservers='' and registrar_snapshot='' and final_price=1.25 and status='pending' from orders where id=$oid")" = t ]
echo 'PASS: applied through 000050 over a real pre-49 order with unchanged price/status and empty snapshot defaults.'
# Optional real checkout integration; clone the migrated fixture so browser writes
# cannot influence the independent rollback assertions below.
if [[ ${FEOK_REGISTRAR_BROWSER:-0} == 1 ]]; then
    psql -c 'create database fixture_browser template postgres'
    # The paid registrar path now opens the host-owned payment selector.
    # Include the payment tables only in this independent browser database.
    psql -d fixture_browser -1 -f "$base/migrations/000051_payment_adapters.up.sql"
    (cd "$base" && PGDATABASE=fixture_browser FEOK_REGISTRAR_BROWSER_PG=1 "${GO:-go}" test -count=1 -v ./plugins -run '^TestPGRegistrarBrowserCheckout$')
    psql -c 'drop database fixture_browser'
fi
# Run each down file in ordinary psql autocommit. A concurrent, not-yet-
# visible writer must finish before deciding whether the schema can be dropped.
race_down() {
    local relation=$1 write=$2 file=$3 guard=$4
    psql -c "BEGIN; $write; SELECT pg_sleep(1); COMMIT" > "$work/write.log" & local writer=$!
    local held=0
    for _ in $(seq 1 60); do
       if [ "$(psql -c "select exists(select from pg_locks where relation='$relation'::regclass and mode='RowExclusiveLock' and granted)")" = t ]; then held=1; break; fi
       sleep .025
    done
    [ "$held" = 1 ] || { echo "fixture writer never acquired lock: $relation"; return 1; }
    if psql -f "$file.down.sql" > "$work/down.log" 2>&1; then echo "concurrent $relation data lost"; return 1; fi
    wait "$writer"
    grep -Fq "$guard" "$work/down.log"
}
race_down orders "update orders set registrar_snapshot='fixture-encrypted' where id=$oid" "$m50" 'Reconcile pending registrations'
[ "$(psql -c "select registrar_snapshot from orders where id=$oid")" = fixture-encrypted ]
psql -c "update orders set registrar_snapshot='' where id=$oid"
race_down registrar_dispatches "insert into registrar_dispatches(provider,domain,intent_digest) values('test-provider','legacy.checkout-fixture.test',repeat('a',64))" "$m50" 'Reconcile pending registrations'
[ "$(psql -c 'select count(*) from registrar_dispatches')" = 1 ]
psql -c 'delete from registrar_dispatches'
race_down wasm_plugin_packages "insert into wasm_plugin_packages(id,digest,bundle,manifest,admin_schema) values('backend-fixture',repeat('b',64),decode('00','hex'),'{\"host_api\":\"3.0.0\"}','{}')" "$m50" 'Reconcile pending registrations'
psql -c "delete from wasm_plugin_packages where id='backend-fixture'"
psql -f "$m50.down.sql"
# Newer schema must not invalidate previously confirmed, still-pending DNS.
race_down orders "update orders set initial_nameservers='[\"ns1.fixture.test\",\"ns2.fixture.test\"]' where id=$oid" "$m49" 'Resolve pending orders'
[ "$(psql -c "select jsonb_array_length(initial_nameservers::jsonb) from orders where id=$oid")" = 2 ]
psql -c "update orders set initial_nameservers='' where id=$oid"
psql -f "$m49.down.sql"
[ "$(psql -c "select count(*) from information_schema.columns where table_name='orders' and column_name in ('initial_nameservers','registrar_snapshot')")" = 0 ]
[ "$(psql -c "select to_regclass('public.registrar_dispatches') is null")" = t ]
[ "$(psql -c "select count(*) from orders where id=$oid and order_number='fixture-before-49'")" = 1 ]
echo 'PASS: 49/50 autocommit downgrade guards serialize with order snapshots, provider package and dispatch writes; clean downgrade preserves the legacy order.'
# Migration 47: a larger package is accepted, the new upper bound still
# holds, and downgrade refuses both larger bundles and independent icons.
psql -c "insert into wasm_plugin_packages(id,digest,bundle,manifest,admin_schema) values('size-proof',repeat('7',64),decode(repeat('ab',4194305),'hex'),'{}','{}')"
if psql -f "$base/migrations/000048_plugin_upload_icons.down.sql" > "$work/large.log" 2>&1; then echo 'oversize data lost'; exit 11; fi
grep -q 'before rolling back 000048' "$work/large.log"
if psql -c "update wasm_plugin_packages set bundle=decode(repeat('ab',33554433),'hex') where id='size-proof'" > "$work/size.log" 2>&1; then echo 'database size limit missing'; exit 12; fi
[ "$(psql -c "select octet_length(bundle) from wasm_plugin_packages where id='size-proof'")" = 4194305 ]
psql -c "delete from wasm_plugin_packages where id='size-proof'; update domain_plugins set icon_override='shield' where id='zerexa'"
if psql -f "$base/migrations/000048_plugin_upload_icons.down.sql" > "$work/icon.log" 2>&1; then echo 'custom icon lost'; exit 13; fi
grep -q 'before rolling back 000048' "$work/icon.log"
psql -c "update domain_plugins set icon_override='' where id='zerexa'"
psql -f "$base/migrations/000048_plugin_upload_icons.down.sql"
if psql -c "insert into wasm_plugin_packages(id,digest,bundle,manifest,admin_schema) values('old-limit',repeat('7',64),decode(repeat('ab',4194305),'hex'),'{}','{}')" > "$work/old-limit.log" 2>&1; then echo 'original limit not restored'; exit 14; fi
psql -f "$base/migrations/000048_plugin_upload_icons.up.sql"
# Race a genuine new install against an unsuspecting autocommit downgrade.
psql -c "begin; insert into wasm_plugin_packages(id,digest,bundle,manifest,admin_schema) values ('fixture',repeat('0',64),decode('00','hex'),'{}','{}'); select pg_sleep(1.2); commit" > "$work/installed.log" & install=$!
for _ in $(seq 1 35); do
  [ "$(psql -c "select count(*) from pg_locks where relation='wasm_plugin_packages'::regclass and mode='RowExclusiveLock' and granted")" != 0 ] && break
  sleep .04
done
if psql -f "$base/migrations/000044_wasm_plugins.down.sql" > "$work/installrace.log" 2>&1; then echo 'concurrent installation lost'; exit 6; fi
wait "$install"
grep -q 'before rollback' "$work/installrace.log"
psql -c "insert into wasm_plugin_personal_configs(user_id,plugin_id,encrypted_config) values ($uid,'fixture','synthetic')"
# Race an exact-digest grant with rollback. A mismatched digest is rejected
# by the database even if a future caller forgets the application check.
if psql -c "insert into wasm_plugin_host_grants (plugin_id,scope,digest) values ('fixture','admin',repeat('f',64))" >"$work/digest.log" 2>&1; then echo 'mismatched digest accepted'; exit 7; fi
psql -c "begin; select id from wasm_plugin_packages where id='fixture' for update; insert into wasm_plugin_host_grants(plugin_id,scope,digest) values('fixture','user',repeat('0',64)); select pg_sleep(1.1); commit" >"$work/hostgrant.log" & grant=$!
for _ in $(seq 1 35); do
 [ "$(psql -c "select count(*) from pg_locks where relation='wasm_plugin_host_grants'::regclass and mode='RowExclusiveLock' and granted")" != 0 ] && break
 sleep .04
done
if psql -f "$base/migrations/000047_wasm_host.down.sql" >"$work/hostrace.log" 2>&1; then echo 'concurrent grant lost'; exit 8; fi
wait "$grant"; grep -q 'before rolling back 000047' "$work/hostrace.log"
psql -c "insert into wasm_plugin_host_consents (plugin_id,user_id,digest) values('fixture',$uid,repeat('0',64)); insert into wasm_plugin_host_values(plugin_id,digest,scope,actor_id,key,ciphertext) values('fixture',repeat('0',64),'user',$uid,'fixture','synthetic')"

psql -c "insert into member_dns_keys(user_id,name,zone_kind,zone_id,zone_name,scopes,public_id,verifier,last_four,expires_at) values ($uid,'fixture','external',$zoneid,'stage2-fixture.net',1,'fixture-id',decode(repeat('00',32),'hex'),'0000',now()+interval '1 hour')"
for n in 44 45 46 47; do
    f=$(printf '%s/migrations/%06d' "$base" "$n"); files=("$f"*.down.sql)
    if psql -f "${files[0]}" > "$work/guard$n.log" 2>&1; then echo "unguarded rollback $n"; exit 4; fi
    grep -Eq 'before rollback|before rolling back' "$work/guard$n.log"
done
[ "$(psql -c 'select count(*) from member_dns_keys')" = 1 ] && [ "$(psql -c 'select count(*) from external_domains')" = 1 ] && [ "$(psql -c 'select count(*) from wasm_plugin_packages')" = 1 ]
# Cross-connection namespace collision. A root's name may not overlap a previously committed external zone.
psql -c "begin; insert into external_domains(user_id,name,state,marker) values($uid,'stage2-race.net','preparing','synthetic'); select pg_sleep(1.5); commit" > "$work/owner.log" & holder=$!
for _ in $(seq 1 35); do [ "$(psql -c 'select count(*) from pg_locks where locktype=$$advisory$$ and granted')" != 0 ] && break; sleep .04; done
if psql -c "insert into root_domains(domain,nameservers) values('child.stage2-race.net','[]')" > "$work/race.log" 2>&1; then echo 'overlap accepted'; exit 5; fi
wait "$holder"; grep -q 'DNS namespace already reserved' "$work/race.log"
# Drop 47 first; upgraded data has been cleared by the fixture.
psql -f "$base/migrations/000048_plugin_upload_icons.down.sql"
# No GUC/transaction wrapper here: guards and their drops must also work through autocommit clients.
psql -c 'delete from wasm_plugin_host_consents; delete from wasm_plugin_host_values; delete from wasm_plugin_host_grants'; psql -f "$base/migrations/000047_wasm_host.down.sql"
psql -c 'update member_dns_keys set revoked_at=now()'; psql -f "$base/migrations/000046_member_dns_api.down.sql"
psql -c 'delete from external_domains'; psql -f "$base/migrations/000045_external_domains.down.sql"
psql -c 'delete from wasm_plugin_personal_configs; delete from wasm_plugin_packages'; psql -f "$base/migrations/000044_wasm_plugins.down.sql"
[ "$(psql -c "select count(*) from pg_tables where schemaname='public' and tablename in ('wasm_plugin_packages','wasm_plugin_personal_configs','external_domains','external_domain_claims','member_dns_keys','wasm_plugin_host_grants','wasm_plugin_host_consents','wasm_plugin_host_values')")" = 0 ]
echo 'PASS: migrations through 000050; size and icon downgrade guards; exact digest FK, concurrent grant/install/downgrade and namespace reservations; reverse clean downgrade.'
