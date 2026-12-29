#!/usr/bin/env bash
# Disposable loopback-only PostgreSQL for the real checkout/worker and migration tests.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
p=${PG_BINDIR:-$(pg_config --bindir)}
tmp=$(mktemp -d)
trap '"$p/pg_ctl" -D "$tmp/db" -m immediate stop >/dev/null 2>&1 || :; rm -rf -- "$tmp"' EXIT
mkdir "$tmp/sock"
export PGPORT
PGPORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0)); print(s.getsockname()[1]);s.close()')
export PGHOST=127.0.0.1 PGUSER=fd_fixture PGDATABASE=fd_fixture
export PGPASSWORD=$(python3 -c 'import secrets; print(secrets.token_urlsafe(32))')
printf "%s\n" "$PGPASSWORD" > "$tmp/pass"; chmod 600 "$tmp/pass"
share=()
if [ -n "${PG_SHARE:-}" ]; then share=(-L "$PG_SHARE"); fi
"$p/initdb" -D "$tmp/db" -U "$PGUSER" --auth-local=trust --auth-host=scram-sha-256 --pwfile="$tmp/pass" --no-sync --no-locale "${share[@]}" >"$tmp/init.log"
"$p/pg_ctl" -D "$tmp/db" -l "$tmp/pg.log" -w -o "-c listen_addresses=127.0.0.1 -c unix_socket_directories='' -p $PGPORT" start >/dev/null || { cat "$tmp/pg.log";exit 1; }
"$p/createdb" "$PGDATABASE"
ps(){ "$p/psql" -X -qAt -v ON_ERROR_STOP=1 "$@"; }
up="$root/migrations/000052_freedns_receipts.up.sql"
down="$root/migrations/000052_freedns_receipts.down.sql"
ps -f "$up"; ps -f "$down"
[ "$(ps -c "SELECT to_regclass('freedns_receipts') IS NULL")" = t ]
ps -f "$up"
# Let another transaction own a row before the rollback tries to acquire its
# lock; rollback in autocommit must not drop the receipt once writer commits.
ps >"$tmp/writer.log" 2>&1 <<SQL &
BEGIN;
INSERT INTO freedns_receipts(provider,domain,uid,digest,intent,phase,snapshot_cipher,ns_plan) VALUES('sample','case.example.net',11,'sample','sample','dispatched','cipher-fixture','[]');
\! touch "$tmp/inserted"
SELECT pg_sleep(1);
COMMIT;
SQL
writer=$!
for _ in $(seq 1 100);do [ -e "$tmp/inserted" ] && break; sleep .04; done
[ -e "$tmp/inserted" ]
if ps -f "$down" >"$tmp/guard.log" 2>&1;then echo "unsafe downgrade";exit 1;fi
wait "$writer"
grep -q 'FreeDNS receipt data exists' "$tmp/guard.log"
[ "$(ps -c "SELECT phase FROM freedns_receipts WHERE domain='case.example.net'")" = dispatched ]
ps -c 'TRUNCATE freedns_receipts';ps -f "$down"
echo "PASS: concurrent receipt committed, rollback refused and row preserved; empty rollback allowed"
for f in "$root"/migrations/*.up.sql; do ps --single-transaction -f "$f" >>"$tmp/migrate.log" 2>&1 || { echo "Failed: $(basename "$f")";tail -5 "$tmp/migrate.log";exit 1;}; done
cd "$root"
LEZI_FREEDNS_DISPOSABLE_PG=1 go test ./plugins -run '^TestFreeDNSPortalCheckoutPostgres$' -count=1 -v
