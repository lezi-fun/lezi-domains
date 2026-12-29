#!/bin/bash
# feok-dnsdist-reconcile.sh — dnsdist auth 后缀路由自动对账（防漏项复发）。
#
# 数据源：alpha PowerDNS 全部 zone 名 ∪ 静态种子后缀（seed-suffixes.txt）。
#   ser916：docker feok-pdns-db 容器内查询（凭据用容器环境变量，不打印）。
#   zy(bravo)：本机 pdns 副本库（/etc/powerdns/pdns.conf 的 gmysql-*，密码不打印）；
#              DR 提升 bravo 为主库后同一路径继续工作；库不可达时安全闸门放弃整轮。
# 祖先约简：父后缀已覆盖的 zone 不单独写；种子后缀始终保留。
# 安全闸门（任一触发整轮放弃、保留旧配置、journal 告警、退出码 0）：
#   数据源不可达 / zone 列表为空 / 缺 feok.uk / zone 或期望条数较上次成功骤降 >50%
#   / 任一 zone 名不合正则 / 种子文件缺失为空或缺 feok.uk。
# 应用：逐目标把期望列表喂给 feok-dnsdist-apply.sh（本机或 SSH），
#       对方只替换 smnAuth 块、校验、原子替换、仅变更时重启、验 aa、失败回滚。
# flock 防重入；日志走 stdout（systemd journal）+ logger。
set -u
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

BASE=/etc/feok-dnsdist
SEED_FILE="${FEOK_DNSDIST_SEED:-$BASE/seed-suffixes.txt}"
TARGETS_FILE="${FEOK_DNSDIST_TARGETS:-$BASE/targets.txt}"
STATE_DIR=/var/lib/feok-dnsdist
STATE_FILE="$STATE_DIR/last-success.txt"
LOCK=/run/feok-dnsdist-reconcile.lock
TAG=feok-dnsdist-reconcile

log()  { echo "[$TAG] $*"; logger -t "$TAG" -p daemon.info -- "$*" 2>/dev/null || true; }
warn() { echo "[$TAG] WARNING: $*" >&2; logger -t "$TAG" -p daemon.warning -- "$*" 2>/dev/null || true; }
err()  { echo "[$TAG] ERROR: $*" >&2; logger -t "$TAG" -p daemon.err -- "$*" 2>/dev/null || true; }
gate() { warn "safety gate: $*; aborting this round, keeping existing dnsdist config"; exit 0; }

valid_name() {
  local n="$1" label
  [ "${#n}" -ge 4 ] && [ "${#n}" -le 253 ] || return 1
  [[ "$n" =~ ^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$ ]] || return 1
  local IFS=.
  for label in $n; do
    [ "${#label}" -ge 1 ] && [ "${#label}" -le 63 ] || return 1
  done
  return 0
}

mkdir -p "$STATE_DIR"
exec 9>"$LOCK" || { err "cannot open lock $LOCK"; exit 1; }
if ! flock -n 9; then
  log "another reconcile round is running, skipping"
  exit 0
fi

tmpdir="$(mktemp -d /tmp/feok-dnsdist-reconcile.XXXXXX)" || exit 1
trap 'rm -rf "$tmpdir"' EXIT

# ---------- 种子 ----------
[ -f "$SEED_FILE" ] || gate "seed file missing: $SEED_FILE"
seeds="$tmpdir/seeds.txt"
: >"$seeds"
while IFS= read -r line || [ -n "$line" ]; do
  line="$(printf '%s' "$line" | tr -d ' \t\r' | tr 'A-Z' 'a-z')"
  line="${line%.}"
  [ -n "$line" ] || continue
  case "$line" in \#*) continue;; esac
  valid_name "$line" || gate "invalid seed suffix: $line"
  grep -qxF "$line" "$seeds" || printf '%s\n' "$line" >>"$seeds"
done <"$SEED_FILE"
seed_count="$(wc -l <"$seeds" | tr -d ' ')"
[ "$seed_count" -gt 0 ] || gate "seed file empty"
grep -qxF 'feok.uk' "$seeds" || gate "seed file missing feok.uk"

# ---------- 数据源：全部 zone 名 ----------
zones_raw="$tmpdir/zones.raw"
source_desc=""
if command -v docker >/dev/null 2>&1 && docker inspect -f '{{.State.Running}}' feok-pdns-db 2>/dev/null | grep -qx true; then
  source_desc="alpha pdns DB (docker feok-pdns-db)"
  if ! docker exec feok-pdns-db sh -c \
      'mysql -N -B -u"$MYSQL_USER" -p"$MYSQL_PASSWORD" "$MYSQL_DATABASE" -e "SELECT name FROM domains ORDER BY name"' \
      >"$zones_raw" 2>"$tmpdir/source.err"; then
    gate "cannot query $source_desc: $(head -c 300 "$tmpdir/source.err")"
  fi
elif [ -f /etc/powerdns/pdns.conf ] && grep -q '^gmysql-host=' /etc/powerdns/pdns.conf; then
  source_desc="local pdns DB (bravo replica/primary)"
  g_host="$(sed -n 's/^gmysql-host=//p' /etc/powerdns/pdns.conf | head -1)"
  g_port="$(sed -n 's/^gmysql-port=//p' /etc/powerdns/pdns.conf | head -1)"
  g_user="$(sed -n 's/^gmysql-user=//p' /etc/powerdns/pdns.conf | head -1)"
  g_db="$(sed -n 's/^gmysql-dbname=//p' /etc/powerdns/pdns.conf | head -1)"
  g_pass="$(sed -n 's/^gmysql-password=//p' /etc/powerdns/pdns.conf | head -1)"
  [ -n "$g_host" ] && [ -n "$g_user" ] && [ -n "$g_db" ] || gate "incomplete gmysql config in /etc/powerdns/pdns.conf"
  if ! MYSQL_PWD="$g_pass" mysql -N -B -h "$g_host" -P "${g_port:-3306}" -u "$g_user" "$g_db" \
      -e "SELECT name FROM domains ORDER BY name" >"$zones_raw" 2>"$tmpdir/source.err"; then
    gate "cannot query $source_desc: $(head -c 300 "$tmpdir/source.err")"
  fi
  unset g_pass
else
  gate "no pdns data source available (no docker feok-pdns-db, no local gmysql config)"
fi

zones="$tmpdir/zones.txt"
: >"$zones"
while IFS= read -r line || [ -n "$line" ]; do
  line="$(printf '%s' "$line" | tr -d ' \t\r' | tr 'A-Z' 'a-z')"
  line="${line%.}"
  [ -n "$line" ] || continue
  valid_name "$line" || gate "invalid zone name from DB: $line"
  grep -qxF "$line" "$zones" || printf '%s\n' "$line" >>"$zones"
done <"$zones_raw"
zone_count="$(wc -l <"$zones" | tr -d ' ')"
[ "$zone_count" -gt 0 ] || gate "zone list empty from $source_desc"
grep -qxF 'feok.uk' "$zones" || gate "zone list missing feok.uk from $source_desc"

# ---------- 祖先约简：种子保留，zone 被种子/其它 zone 祖先覆盖则不单独写 ----------
desired="$tmpdir/desired.txt"
cp "$seeds" "$desired"
# zone 按长度升序处理，保证祖先先入选
awk '{ print length($0), $0 }' "$zones" | sort -n -k1,1 -k2,2 | awk '{ print $2 }' >"$tmpdir/zones.by-len"
while IFS= read -r z; do
  covered=0
  while IFS= read -r kept; do
    if [ "$z" = "$kept" ]; then covered=1; break; fi
    case "$z" in *".$kept") covered=1; break;; esac
  done <"$desired"
  [ "$covered" -eq 1 ] || printf '%s\n' "$z" >>"$desired"
done <"$tmpdir/zones.by-len"
desired_count="$(wc -l <"$desired" | tr -d ' ')"
grep -qxF 'feok.uk' "$desired" || gate "desired list missing feok.uk"

# ---------- 骤降闸门（与上次成功对比，>50% 放弃） ----------
if [ -f "$STATE_FILE" ]; then
  last_zones="$(sed -n 's/^zones=//p' "$STATE_FILE" | head -1)"
  last_desired="$(sed -n 's/^desired=//p' "$STATE_FILE" | head -1)"
  case "$last_zones" in ''|*[!0-9]*) last_zones=0;; esac
  case "$last_desired" in ''|*[!0-9]*) last_desired=0;; esac
  if [ "$last_zones" -gt 0 ] && [ $((zone_count * 2)) -lt "$last_zones" ]; then
    gate "zone count dropped >50% ($last_zones -> $zone_count)"
  fi
  if [ "$last_desired" -gt 0 ] && [ $((desired_count * 2)) -lt "$last_desired" ]; then
    gate "desired suffix count dropped >50% ($last_desired -> $desired_count)"
  fi
fi

log "source=$source_desc zones=$zone_count seeds=$seed_count desired=$desired_count"

# ---------- 逐目标应用 ----------
[ -f "$TARGETS_FILE" ] || gate "targets file missing: $TARGETS_FILE"
fail=0
applied=0
while IFS="$(printf '\t')" read -r t_name t_mode t_dest t_identity || [ -n "${t_name:-}" ]; do
  case "${t_name:-}" in ''|\#*) continue;; esac
  out="$tmpdir/apply-$t_name.out"
  rc=0
  if [ "$t_mode" = "local" ]; then
    /usr/local/sbin/feok-dnsdist-apply.sh <"$desired" >"$out" 2>&1 || rc=$?
  elif [ "$t_mode" = "ssh" ]; then
    ssh_opts="-o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes -o ServerAliveInterval=10 -o ServerAliveCountMax=3"
    if [ -n "${t_identity:-}" ] && [ "$t_identity" != "-" ]; then
      # shellcheck disable=SC2086
      ssh $ssh_opts -i "$t_identity" -o IdentitiesOnly=yes "$t_dest" \
        /usr/local/sbin/feok-dnsdist-apply.sh <"$desired" >"$out" 2>&1 || rc=$?
    else
      # shellcheck disable=SC2086
      ssh $ssh_opts "$t_dest" \
        /usr/local/sbin/feok-dnsdist-apply.sh <"$desired" >"$out" 2>&1 || rc=$?
    fi
  else
    err "target $t_name: unknown mode '$t_mode'"
    fail=1
    continue
  fi
  if [ "$rc" -ne 0 ]; then
    err "target $t_name apply FAILED (rc=$rc): $(tail -c 500 "$out")"
    fail=1
  else
    log "target $t_name: $(grep '^RESULT' "$out" || tail -1 "$out")"
    applied=$((applied + 1))
  fi
done <"$TARGETS_FILE"

if [ "$fail" -ne 0 ]; then
  err "reconcile round finished with failures (applied=$applied); state not updated, will retry next round"
  exit 1
fi
[ "$applied" -gt 0 ] || gate "no targets applied (targets file empty?)"

printf 'zones=%s\ndesired=%s\nupdated=%s\nsource=%s\n' \
  "$zone_count" "$desired_count" "$(date -Is)" "$source_desc" >"$STATE_FILE.tmp"
mv -f "$STATE_FILE.tmp" "$STATE_FILE"
log "reconcile OK: zones=$zone_count desired=$desired_count targets=$applied"
exit 0
