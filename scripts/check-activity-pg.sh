#!/usr/bin/env bash
# Uses a fresh, private throwaway PostgreSQL cluster. Never accepts a DSN.
# Run as non-root with PostgreSQL 17 and Go on PATH.
set -euo pipefail
cd "$(dirname "$0")/.."
port=${ACTIVITY_TEST_PORT:-55584}
[[ "$port" =~ ^[0-9]+$ ]] || exit 2
# A failed bind must not fall back to connecting to an existing instance.
ports=("$port")
if [[ ${FEOK_ACTIVITY_RUN_BROWSER:-0} == 1 ]]; then
  [[ "$port" != 55656 && "$port" != 55657 ]] || exit 2
  ports+=(55656 55657)
fi
python3 - "${ports[@]}" <<'PYPORT'
import socket, sys
sockets = []
for p in sys.argv[1:]:
    s = socket.socket()
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    try:
        if not 1 <= int(p) <= 65535: raise ValueError("invalid port")
        s.bind(("127.0.0.1", int(p)))
        s.listen(1)
    except (OSError, ValueError, OverflowError):
        raise SystemExit("Refusing occupied or invalid local test port: " + p)
    sockets.append(s)
PYPORT
scratch_base=$(cd "${TMPDIR:-/tmp}" && pwd -P)
scratch=$(mktemp -d "$scratch_base/feok-activity-pg.XXXXXXXX")
F= N=
cleanup() {
  local status=$? cleanup_ok=1
  trap - EXIT
  # Terminate only process groups explicitly started by the fixture below.
  for pid in "$F" "$N"; do
    if [[ -n "$pid" ]]; then kill -TERM -- "-$pid" 2>/dev/null || true; fi
  done
  if [[ -n "$F" || -n "$N" ]]; then sleep 1; fi
  for pid in "$F" "$N"; do
    if [[ -n "$pid" ]]; then
      kill -KILL -- "-$pid" 2>/dev/null || true
      wait "$pid" 2>/dev/null || true
    fi
  done
  if pg_ctl -D "$scratch/pg" status >/dev/null 2>&1; then
    pg_ctl -D "$scratch/pg" stop -m fast >/dev/null || { status=1; cleanup_ok=0; }
  fi
  if (( status != 0 )); then
    for log in "$scratch/init.log" "$scratch/postgres.log" "$scratch/browser-fixture.log" "$scratch/next.log"; do
      if [[ -f "$log" ]]; then tail -20 "$log"; fi
    done
  fi
  # Never remove a caller-supplied path: this exact private directory was
  # allocated above by mktemp and stores only ephemeral fixture data.
  if [[ "$cleanup_ok" == 1 && "$scratch" == "$scratch_base"/feok-activity-pg.* && -d "$scratch" && ! -L "$scratch" ]]; then
    rm -rf -- "$scratch"
  fi
  exit "$status"
}
trap cleanup EXIT
# Discard all inherited libpq connection settings and preserve only the
# operator's optional path to PostgreSQL's local shared data directory.
for v in $(compgen -v PG); do
  [[ "$v" == PGSHARE ]] || unset "$v"
done
pgargs=()
if [[ -n ${PGSHARE:-} ]]; then pgargs+=(-L "$PGSHARE"); fi
TZ=UTC initdb -D "$scratch/pg" -A trust "${pgargs[@]}" >"$scratch/init.log"
pg_ctl -D "$scratch/pg" -o "-c unix_socket_directories='' -c timezone=UTC -h 127.0.0.1 -p $port" -l "$scratch/postgres.log" start
export PGHOST=127.0.0.1 PGPORT=$port PGUSER=$(id -un) PGDATABASE=activity_test_suite PGSSLMODE=disable
createdb "$PGDATABASE"
for f in migrations/*.up.sql; do psql -X -q -v ON_ERROR_STOP=1 -1f "$f" >/dev/null; done
for n in 60 59; do psql -X -q -v ON_ERROR_STOP=1 -1f migrations/0000${n}_*.down.sql; done
for n in 59 60; do psql -X -q -v ON_ERROR_STOP=1 -1f migrations/0000${n}_*.up.sql; done
export FEOK_ACTIVITY_TEST_PG="postgres://$PGUSER@127.0.0.1:$port/$PGDATABASE?sslmode=disable"
TZ=UTC go test ./internal/handler ${ACTIVITY_GO_FLAGS:-} -run '^(TestActivityPostgresContention|TestGitHubActivityPostgres)$' -count=1
# Once real check-ins have awarded coupons, rollback must not lose accrual
# history, anti-replay records, or allow a repeated reward.
if psql -X -q -v ON_ERROR_STOP=1 -1f migrations/000059_*.down.sql >"$scratch/guard" 2>&1; then
  echo 'Activity downgrade unexpectedly succeeded with earned coupons'
  exit 1
fi
grep -q "activity center has business data" "$scratch/guard" || { cat "$scratch/guard"; exit 1; }
if psql -X -q -v ON_ERROR_STOP=1 -1f migrations/000060_*.down.sql >"$scratch/github-guard" 2>&1; then
  echo "GitHub activity downgrade unexpectedly bypassed its guard"; exit 1;
fi
grep -q "GitHub activity has business data" "$scratch/github-guard" || { cat "$scratch/github-guard"; exit 1; }
echo 'Verified fresh PostgreSQL migrations, pristine activity rollback/reapply, concurrent activity flow, and activity downgrade guard.'

# Optional: exercise the same production Next build in a real browser with
# synthetic third-party responses, never a live Cloudflare or GitHub request.
if [[ ${FEOK_ACTIVITY_RUN_BROWSER:-0} == 1 ]]; then
  export PGDATABASE=activity_test_browser
  createdb "$PGDATABASE"
  for f in migrations/*.up.sql; do psql -X -q -v ON_ERROR_STOP=1 -1f "$f" >/dev/null; done
  export FEOK_ACTIVITY_TEST_PG="postgres://$PGUSER@127.0.0.1:$port/$PGDATABASE?sslmode=disable"
  # setsid isolates the fixture server and any children of go/npm.
  set +m
  export FEOK_ACTIVITY_FIXTURE_ID="${scratch##*/}"
  setsid env FEOK_ACTIVITY_BROWSER=1 go test ./internal/handler -run '^TestActivityBrowserFixture$' -count=1 -v >"$scratch/browser-fixture.log" 2>&1 & F=$!
  setsid bash -c 'cd web && exec env PORT=55656 FEOK_BIND_HOST=127.0.0.1 npm run start' >"$scratch/next.log" 2>&1 & N=$!
  ok=0
  for i in {1..160}; do
    if ! kill -0 "$F" "$N" 2>/dev/null; then break; fi
    if curl -fsS http://127.0.0.1:55657/fixture 2>/dev/null | grep -Fq "$FEOK_ACTIVITY_FIXTURE_ID" && curl -fsS http://127.0.0.1:55656/activity >/dev/null 2>&1; then ok=1;break;fi
    sleep .4
  done
  if [[ "$ok" != 1 ]]; then tail -30 "$scratch/browser-fixture.log" "$scratch/next.log"; exit 1; fi
  node web/scripts/smoke-activity.cjs || { tail -30 "$scratch/browser-fixture.log" "$scratch/next.log"; exit 1; }
fi
