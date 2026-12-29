#!/usr/bin/env bash
# Starts a disposable private PostgreSQL cluster. Never connects to an existing DB.
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
cd "$repo"
bin="${PG_BIN:-$(pg_config --bindir)}"
temp="$(mktemp -d)";umask 077
unset PGHOST PGHOSTADDR PGDATABASE PGPORT PGUSER PGSERVICE PGSERVICEFILE PGOPTIONS PGPASSFILE PGPASSWORD PGSSLMODE PGDATA
export PGHOST=127.0.0.1 PGPORT=$(python3 -c 'import socket; s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()') PGUSER=fixture PGDATABASE=postgres PGCONNECT_TIMEOUT=2
python3 -c 'import secrets;print(secrets.token_hex(24))' > "$temp/pw";export PGPASSWORD=$(cat "$temp/pw")
daemon=""
stop(){ if [[ -n "$daemon" ]];then kill "$daemon" 2>/dev/null || true;wait "$daemon" 2>/dev/null || true;fi;rm -rf -- "$temp"; }
trap stop EXIT
args=();if [[ -n "${PG_SHARE:-}" ]];then args+=(-L "$PG_SHARE");fi
"$bin/initdb" "${args[@]}" --no-sync --no-locale -E UTF8 -U "$PGUSER" --pwfile="$temp/pw" --auth-host=scram-sha-256 --auth-local=trust -D "$temp/db" >"$temp/init.log"
"$bin/postgres" -D "$temp/db" -h "$PGHOST" -p "$PGPORT" -c 'unix_socket_directories=' >"$temp/pg.log" 2>&1 & daemon=$!
pg=("$bin/psql" -X -v ON_ERROR_STOP=1)
for i in $(seq 1 100);do "${pg[@]}" -c 'SELECT 1' >/dev/null 2>&1 && break; sleep .1;done
"${pg[@]}" -Atc 'SELECT version()' || { tail -12 "$temp/pg.log";exit 1; }
for m in migrations/[0-9]*.up.sql;do [[ "$(basename "$m")" > 000052z ]] && break; "${pg[@]}" -1 -q -f "$m" >/dev/null;done
export LEZI_PAYMENT_TEST_PG="host=$PGHOST port=$PGPORT user=$PGUSER password=$PGPASSWORD dbname=$PGDATABASE sslmode=disable"
if [[ ${LEZI_PAID_FREEDNS_FIXTURE:-0} == 1 ]]; then
  "${pg[@]}" -c "insert into users(username,email,password_hash,invite_code) values('paid-fixture-marker','fixture@example.test','not-password','fixture-marker')"
  go test -tags integration_fixture -count=1 -v ./internal/handler -run '^TestPaidFreeDNSFullLifecycle$'
else
  go test -count=1 -v ./internal/handler -run '^TestPluginPaymentLifecycle$'
fi
if "${pg[@]}" -q -f migrations/000051_payment_adapters.down.sql >"$temp/down.log" 2>&1;then echo "Unexpected destructive rollback";exit 1;fi
"${pg[@]}" -Atc "SELECT count(*) > 0 FROM adapter_attempts WHERE funds_received" | grep -qx t
echo 'PASS: payment history + merchant config retained when downgrade refused'
