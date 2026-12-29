#!/usr/bin/env bash
# Fresh, isolated local cluster only. Never connects to a caller's database.
# Set PG_BINDIR and optionally PG_SHARE for a relocatable PostgreSQL distribution.
set -eu
base=$(cd "$(dirname "$0")" && pwd)
p=${PG_BINDIR:-$(pg_config --bindir)}
tmp=$(mktemp -d)
mkdir "$tmp/sock"
chmod 700 "$tmp/sock"
port=$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')
export PGPASSWORD=$(python3 -c 'import secrets; print(secrets.token_urlsafe(32))')
printf "%s\n" "$PGPASSWORD" > "$tmp/pass"
chmod 600 "$tmp/pass"
trap '"$p/pg_ctl" -D "$tmp/db" -m immediate stop >/dev/null 2>&1 || :; rm -rf -- "$tmp"' EXIT
share=()
if [ -n "${PG_SHARE:-}" ]; then share=(-L "$PG_SHARE"); fi
"$p/initdb" -D "$tmp/db" -U ext_test --auth-local=trust --auth-host=scram-sha-256 --pwfile="$tmp/pass" --no-sync --no-locale "${share[@]}" > "$tmp/init.log"
"$p/pg_ctl" -D "$tmp/db" -l "$tmp/log" -w -o "-c listen_addresses=127.0.0.1 -c unix_socket_directories='' -p $port" start >/dev/null || { cat "$tmp/log" >&2; exit 1; }
export PGHOST=127.0.0.1 PGPORT="$port" PGUSER=ext_test PGDATABASE=postgres
ps() { "$p/psql" -X -v ON_ERROR_STOP=1 -Atq "$@"; }
ps -c 'CREATE TABLE users(id bigint PRIMARY KEY); INSERT INTO users VALUES(1),(2);
CREATE TABLE root_domains(id BIGSERIAL PRIMARY KEY,domain text UNIQUE NOT NULL);
CREATE TABLE system_settings(setting_key text PRIMARY KEY,setting_value text,description text,created_at timestamptz,updated_at timestamptz);'
# The official PowerDNS 5.1.8 gpgsql and gmysql schema has account VARCHAR(40).
# Exercise the real PostgreSQL width constraint in isolation, not an application DB.
ps -c 'CREATE TABLE authority_fixture (name text PRIMARY KEY, account varchar(40));'
old="feok-ext-$(printf '%048d' 0)"
compact=$(python3 -c 'import base64,hashlib,sys; print("feok-ext2-"+base64.urlsafe_b64encode(hashlib.sha256(("external-zone-account-v2:"+sys.argv[1]).encode()).digest()[:21]).decode())' "$old")
if ps -c "INSERT INTO authority_fixture VALUES('old.fixture.net','$old')" 2>"$tmp/overlong-account"; then echo "old PowerDNS account unexpectedly fits" >&2; exit 1; fi
grep -q 'value too long for type character varying(40)' "$tmp/overlong-account"
ps -c "INSERT INTO authority_fixture VALUES('new.fixture.net','$compact')"
[ "$(ps -c "SELECT account FROM authority_fixture WHERE name='new.fixture.net'")" = "$compact" ]
echo "PowerDNS account VARCHAR(40) on actual PostgreSQL: legacy marker rejected; compact marker round-trips: PASS"
ps --single-transaction -f "$base/000045_external_domains.up.sql"
[ "$(ps -c "SELECT setting_value FROM system_settings WHERE setting_key='allow_external_domains'")" = false ]
# Hold an external reservation while a separate transaction tries to add a
# platform root below it. The first may commit; the contender must not.
ps -c "BEGIN; INSERT INTO external_domains(user_id,name,state,marker) VALUES(1,'account-fixture.net','ready','fixture'); SELECT pg_sleep(0.8); COMMIT;" >"$tmp/holder" & holder=$!
for i in $(seq 1 80); do
  [ "$(ps -c 'SELECT count(*) FROM pg_locks WHERE locktype=$$advisory$$ AND objid=130602441 AND granted')" -ge 1 ] && break
  sleep .02
done
if ps -c "INSERT INTO root_domains(domain) VALUES('shop.account-fixture.net')" 2>"$tmp/conflict"; then echo "overlapping namespace accepted" >&2; exit 1; fi
wait "$holder"
grep -q 'DNS namespace already reserved' "$tmp/conflict"
if ps -c "INSERT INTO external_domains(user_id,name,state,marker) VALUES(1,'Not-Canonical.NET.','ready','fixture')" 2>"$tmp/case"; then exit 1; fi
ps -c "INSERT INTO root_domains(domain) VALUES('another.net')"
if ps -c "INSERT INTO external_domains(user_id,name,state,marker) VALUES(2,'another.net','preparing','fixture')" 2>"$tmp/conflict"; then exit 1; fi
grep -q 'DNS namespace already reserved' "$tmp/conflict"
# Delegated siblings may coexist. Neither direction of parent/child overlap
# may be reserved, even when independent accounts both verified a TXT.
ps -c "INSERT INTO external_domains(user_id,name,state,marker) VALUES(1,'mail.member-fixture.net','ready','mail'),(2,'dev.member-fixture.net','ready','dev')"
for conflict in member-fixture.net deep.mail.member-fixture.net; do
  if ps -c "INSERT INTO external_domains(user_id,name,state,marker) VALUES(2,'$conflict','preparing','other')" 2>"$tmp/child"; then echo "nested zone accepted" >&2; exit 1; fi
  grep -q 'DNS namespace already reserved' "$tmp/child"
done
if ps -c 'DELETE FROM users WHERE id=1' 2>"$tmp/restrict"; then exit 1; fi
if ps --single-transaction -f "$base/000045_external_domains.down.sql" 2>"$tmp/rollback"; then exit 1; fi
grep -q 'retire external zones before rollback' "$tmp/rollback"
# A deletion intent is durable, cannot release the namespace prematurely,
# and cannot be erased by rolling back the schema.
ps --single-transaction -f "$base/000053_external_domain_removal.up.sql"
# Signed apex intent survives ordinary legacy rows and is never discarded by
# a downgrade that would make generated addresses look user-managed.
ps --single-transaction -f "$base/000054_hosted_apex_flatten.up.sql"
[ "$(ps -c "SELECT count(*) FROM external_domains WHERE apex_flatten='' AND apex_flatten_due IS NULL")" = 3 ]
ps -c "UPDATE external_domains SET apex_flatten='fixture-journal', apex_flatten_due=now()-interval '1 minute' WHERE name='account-fixture.net'"
[ "$(ps -c "SELECT count(*) FROM external_domains WHERE state='ready' AND apex_flatten_due<=now()")" = 1 ]
if ps --single-transaction -f "$base/000054_hosted_apex_flatten.down.sql" 2>"$tmp/flatten-downgrade"; then exit 1; fi
grep -q 'Remove hosted apex aliases' "$tmp/flatten-downgrade"
[ "$(ps -c "SELECT apex_flatten FROM external_domains WHERE name='account-fixture.net'")" = fixture-journal ]

if ps -c "UPDATE external_domains SET state='deleting' WHERE name='account-fixture.net'" 2>"$tmp/intent-invalid"; then exit 1; fi
grep -q 'external_domains_state_check' "$tmp/intent-invalid"
ps -c "UPDATE external_domains SET state='deleting',removal_nameservers='[\"ns1.fixture.net\",\"ns2.fixture.net\"]',removal_revision=repeat('a',64),removal_started_at=now() WHERE name='account-fixture.net'"
[ "$(ps -c "SELECT count(*) FROM external_domains WHERE state='ready' AND apex_flatten_due<=now()")" = 0 ]
if ps --single-transaction -f "$base/000054_hosted_apex_flatten.down.sql" 2>"$tmp/held-job"; then exit 1; fi
grep -q 'Remove hosted apex aliases' "$tmp/held-job"
if ps -c "INSERT INTO root_domains(domain) VALUES('shop.account-fixture.net')" 2>"$tmp/removal-reserve"; then exit 1; fi
grep -q 'DNS namespace already reserved' "$tmp/removal-reserve"
if ps -f "$base/000053_external_domain_removal.down.sql" 2>"$tmp/removal-rollback"; then exit 1; fi
grep -q 'External domain removal data exists' "$tmp/removal-rollback"
# Only after confirmed absence does the application create a receipt and
# delete the owned reservation in one transaction.
ps -c "BEGIN; INSERT INTO external_domain_removals(domain_id,user_id,name,completed_at) SELECT id,user_id,name,now() FROM external_domains WHERE name='account-fixture.net'; DELETE FROM external_domains WHERE name='account-fixture.net'; COMMIT;"
ps -c "INSERT INTO external_domains(user_id,name,state,marker) VALUES(1,'account-fixture.net','preparing','new')"
[ "$(ps -c 'SELECT count(*) FROM external_domain_removals WHERE user_id=1')" = 1 ]
if ps -f "$base/000053_external_domain_removal.down.sql" 2>"$tmp/receipt-rollback"; then exit 1; fi
grep -q 'External domain removal data exists' "$tmp/receipt-rollback"
[ "$(ps -c "SELECT count(*) FROM external_domains WHERE apex_flatten<>'' OR apex_flatten_due IS NOT NULL")" = 0 ]
ps --single-transaction -f "$base/000054_hosted_apex_flatten.down.sql"
echo "PostgreSQL: 53+54 coexist, paused deletion queue, removal cleanup, protected reverse-order rollback: PASS"
ps -c 'DELETE FROM external_domain_removals;'
ps --single-transaction -f "$base/000053_external_domain_removal.down.sql"
echo "PostgreSQL: removal intent constraint, namespace hold, receipt, safe relink, rollback guards: PASS"
ps -c 'DELETE FROM external_domains;'
ps -c "INSERT INTO external_domain_claims(user_id,name,token,expires_at,next_check,next_confirm,preview_until) VALUES(1,'another-fixture.net','fixture',now()+interval '30 minutes',now(),now(),now())"
if ps -f "$base/000045_external_domains.down.sql" 2>"$tmp/pending"; then exit 1; fi
grep -q 'outstanding external-domain claims' "$tmp/pending"
ps -c "UPDATE external_domain_claims SET expires_at=now()-interval '1 minute'"
ps --single-transaction -f "$base/000045_external_domains.down.sql"
[ "$(ps -c "SELECT (to_regclass('external_domains') IS NULL AND NOT EXISTS(SELECT FROM system_settings WHERE setting_key='allow_external_domains'))")" = t ]
echo "PostgreSQL: default-off, overlapping concurrent claims/roots, reverse collision, own-zone FK, rollback guard and safe downgrade: PASS"
