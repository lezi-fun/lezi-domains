#!/usr/bin/env bash
# Isolated local PostgreSQL only; never read configured application DSNs.
set -euo pipefail
base=$(cd "$(dirname "$0")/.." && pwd)
bin=${PG_BINDIR:-$(pg_config --bindir)}
tmp=$(mktemp -d)
unset PGDATABASE PGHOST PGHOSTADDR PGPORT PGUSER PGSERVICE PGSERVICEFILE PGOPTIONS PGPASSFILE PGPASSWORD PGSSLMODE PGDATA
umask 077
export PGHOST=127.0.0.1 PGPORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()') PGUSER=fixture PGDATABASE=postgres PGCONNECT_TIMEOUT=2
export PGPASSWORD=$(python3 -c 'import secrets;print(secrets.token_hex(32))')
printf '%s\n' "$PGPASSWORD" > "$tmp/pw"
daemon=''
cleanup(){ if [[ -n $daemon ]];then kill "$daemon" 2>/dev/null || :;wait "$daemon" 2>/dev/null || :;fi;rm -rf -- "$tmp"; }
trap cleanup EXIT
share=(); if [[ -n ${PG_SHARE:-} ]];then share=(-L "$PG_SHARE");fi
"$bin/initdb" "${share[@]}" -D "$tmp/db" -U "$PGUSER" --pwfile="$tmp/pw" --auth-local=trust --auth-host=scram-sha-256 --no-sync --no-locale >"$tmp/init.log"
"$bin/postgres" -D "$tmp/db" -h 127.0.0.1 -p "$PGPORT" -c unix_socket_directories= >"$tmp/server.log" 2>&1 & daemon=$!
ps(){ "$bin/psql" -X -qAt -v ON_ERROR_STOP=1 "$@"; }
for _ in $(seq 1 80); do if ps -c 'select 1' >/dev/null 2>&1;then break;fi;sleep .15;done
ps -c 'select version()'
for f in "$base"/migrations/[0-9]*.up.sql;do
  [[ $(basename "$f") == 000057_* ]] && continue
  [[ $(basename "$f") > 000057 ]] && continue
  ps -1 -f "$f" >"$tmp/migrate.log" 2>&1 || { echo "Failed: $(basename "$f")";tail -8 "$tmp/migrate.log";exit 1;}
done
uid=$(ps -c "INSERT INTO users(username,email,password_hash,invite_code) VALUES('oauthfixture','oauth@example.test','fixture','fixture-oauth') RETURNING id")
ps -c "INSERT INTO oauth_provider_codes(code_hash,client_id,user_id,redirect_uri,scope,expires_at) VALUES(repeat('c',64),'lezi-mail',$uid,'https://example.test/callback','openid',now()+interval '5 minutes');INSERT INTO oauth_provider_tokens(token_hash,client_id,user_id,scope,expires_at) VALUES(repeat('d',64),'lezi-mail',$uid,'openid',now()+interval '1 hour');"
m="$base/migrations/000057_oauth_applications"
ps -1 -f "$m.up.sql"
[[ $(ps -c "SELECT client_revision FROM oauth_provider_codes") == 0 ]]
[[ $(ps -c "SELECT client_revision FROM oauth_provider_tokens") == 0 ]]
ps -1 -f "$m.down.sql"
[[ $(ps -c "SELECT count(*) FROM oauth_provider_codes WHERE client_id='lezi-mail'") == 1 ]]
ps -1 -f "$m.up.sql"
ps -c "INSERT INTO oauth_provider_applications(client_id,name,icon,redirect_uris,scopes,secret_hash,enabled,revision,grant_revision) VALUES('app_fixture','Fixture','app','https://example.test/callback','openid',repeat('a',64),true,1,1)"
if ps -1 -f "$m.down.sql" >"$tmp/down.log" 2>&1;then echo "unsafe rollback accepted";exit 1;fi
grep -q 'OAuth applications or managed grants exist' "$tmp/down.log"
[[ $(ps -c "SELECT revision FROM oauth_provider_applications WHERE client_id='app_fixture'") == 1 ]]
ps -c "DELETE FROM oauth_provider_applications WHERE client_id='app_fixture';INSERT INTO oauth_provider_tokens(token_hash,client_id,user_id,scope,expires_at,client_revision) VALUES(repeat('e',64),'app_fixture',$uid,'openid',now()+interval '1 hour',1)"
if ps -1 -f "$m.down.sql" >"$tmp/down.log" 2>&1;then echo "unsafe grant rollback accepted";exit 1;fi
grep -q 'OAuth applications or managed grants exist' "$tmp/down.log"
[[ $(ps -c "SELECT count(*) FROM oauth_provider_tokens") == 2 ]]
echo 'PASS: migrations through 057; legacy code/token survive migrate/rollback; managed applications and managed grants independently block rollback.'
