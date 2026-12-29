#!/bin/bash
# feok-dnsdist-apply.sh — 在 bravo/charlie 本机应用 dnsdist auth 后缀列表。
# stdin: 每行一个后缀（期望的完整 smnAuth 列表）。
# 只替换 smnAuth:add 块（标记注释之间，或首次运行时的连续 smnAuth:add 行），
# 配置校验通过才原子替换；仅内容变化时 restart dnsdist；
# 重启后 dig SOA 验 aa，失败回滚到上一份并再次重启验证。
# 由 feok-dnsdist-reconcile.sh 经 SSH 调用（charlie 侧为 forced-command 受限密钥），
# 也可在本机手工运行：  feok-dnsdist-apply.sh < suffixes.txt
set -u
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

CONF="${FEOK_DNSDIST_CONF:-/etc/dnsdist/dnsdist.conf}"
LOCK=/run/feok-dnsdist-apply.lock
TAG=feok-dnsdist-apply
BEGIN_MARK='-- BEGIN feok-dnsdist-reconcile managed smnAuth (do not edit manually)'
END_MARK='-- END feok-dnsdist-reconcile managed smnAuth'

log()  { echo "[$TAG] $*"; logger -t "$TAG" -p daemon.info -- "$*" 2>/dev/null || true; }
warn() { echo "[$TAG] WARNING: $*" >&2; logger -t "$TAG" -p daemon.warning -- "$*" 2>/dev/null || true; }
err()  { echo "[$TAG] ERROR: $*" >&2; logger -t "$TAG" -p daemon.err -- "$*" 2>/dev/null || true; }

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

exec 9>"$LOCK" || { err "cannot open lock $LOCK"; exit 1; }
if ! flock -w 60 9; then
  err "another apply is running (lock timeout), abort"
  exit 1
fi

[ -f "$CONF" ] || { err "config not found: $CONF"; exit 1; }

tmpdir="$(mktemp -d /tmp/feok-dnsdist-apply.XXXXXX)" || exit 1
trap 'rm -rf "$tmpdir"' EXIT
desired="$tmpdir/desired.txt"

# 读取并校验期望列表（去空白/尾点/转小写/去重保序）
: >"$desired"
while IFS= read -r line || [ -n "$line" ]; do
  line="$(printf '%s' "$line" | tr -d ' \t\r' | tr 'A-Z' 'a-z')"
  line="${line%.}"
  [ -n "$line" ] || continue
  case "$line" in \#*) continue;; esac
  if ! valid_name "$line"; then
    err "invalid suffix rejected: $line"
    exit 1
  fi
  grep -qxF "$line" "$desired" || printf '%s\n' "$line" >>"$desired"
done

count="$(wc -l <"$desired" | tr -d ' ')"
if [ "$count" -eq 0 ]; then
  err "empty suffix list, refusing to apply (keeping current config)"
  exit 1
fi
if ! grep -qxF 'feok.uk' "$desired"; then
  err "suffix list missing feok.uk, refusing to apply (keeping current config)"
  exit 1
fi

# 生成新配置：只替换 smnAuth:add 块
newconf="$tmpdir/dnsdist.conf.new"
awk -v begin="$BEGIN_MARK" -v end="$END_MARK" -v listfile="$desired" '
  BEGIN {
    n = 0
    while ((getline line < listfile) > 0) { n++; suffix[n] = line }
    state = 0  # 0=before block, 1=in old block, 2=done
  }
  function emit_block(    i) {
    print begin
    for (i = 1; i <= n; i++) printf "smnAuth:add(\"%s\")\n", suffix[i]
    print end
  }
  {
    if (state == 0 && $0 == begin) { emit_block(); state = 1; next }
    if (state == 1 && $0 == end)   { state = 2; next }
    if (state == 1)                { next }
    if (state == 0 && $0 ~ /^smnAuth:add\(/) {
      # 首次运行：连续的 smnAuth:add 行整体替换为带标记的块
      emit_block(); state = 3; next
    }
    if (state == 3 && $0 ~ /^smnAuth:add\(/) { next }
    if (state == 3) { state = 2 }
    print
  }
  END { if (state == 0) exit 3 }
' "$CONF" >"$newconf"
rc=$?
if [ "$rc" -ne 0 ]; then
  err "no smnAuth block found in $CONF (awk rc=$rc), refusing to apply"
  exit 1
fi

# 基本完整性：新配置必须仍含 SuffixMatchNodeRule(smnAuth) 且条数一致
newcount="$(grep -c '^smnAuth:add(' "$newconf" || true)"
if [ "$newcount" != "$count" ]; then
  err "generated config suffix count $newcount != desired $count, refusing"
  exit 1
fi
if ! grep -q 'SuffixMatchNodeRule(smnAuth)' "$newconf"; then
  err "generated config lost SuffixMatchNodeRule(smnAuth), refusing"
  exit 1
fi

# dnsdist 配置校验（1.8.3 与 2.0.x 均支持 --check-config）
if ! check_out="$(dnsdist --check-config -C "$newconf" 2>&1)"; then
  err "dnsdist --check-config failed, keeping current config: $check_out"
  exit 1
fi

old_hash="$(sha256sum "$CONF" | awk '{print $1}')"
new_hash="$(sha256sum "$newconf" | awk '{print $1}')"
if [ "$old_hash" = "$new_hash" ]; then
  log "no change ($count suffixes, sha256=$old_hash), dnsdist not restarted"
  echo "RESULT nochange count=$count sha256=$old_hash"
  exit 0
fi

verify() {
  # dig SOA 验 aa。dnsdist 在 bravo/charlie 不监听 127.0.0.1:53
  # （127.0.0.53 是 systemd-resolved），故用配置中第一个 IPv4 监听地址，
  # 无则回退 127.0.0.1。
  local addr name out
  addr="$(grep -Eo '(addLocal|setLocal)\("[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+:53"\)' "$CONF" \
          | head -1 | grep -Eo '[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+' || true)"
  [ -n "$addr" ] || addr=127.0.0.1
  for name in feok.uk test1.lezi.chat; do
    out="$(dig +time=3 +tries=1 @"$addr" SOA "$name" +noall +comments +answer 2>&1)" || return 1
    printf '%s\n' "$out" | grep -q 'status: NOERROR' || return 1
    printf '%s\n' "$out" | grep -Eq 'flags:.*\baa\b' || return 1
    printf '%s\n' "$out" | grep -q 'IN[[:space:]]\+SOA' || return 1
  done
  return 0
}

# 备份上一份（保留最近 5 份）
ts="$(date +%Y%m%d%H%M%S)"
backup="${CONF}.bak-reconcile-${ts}"
cp -a "$CONF" "$backup" || { err "backup failed: $backup"; exit 1; }
ls -t "${CONF}".bak-reconcile-* 2>/dev/null | tail -n +6 | while IFS= read -r old; do rm -f "$old"; done

# 原子替换（同目录 tmp + mv），保持属主/权限 root:_dnsdist 640
staged="$(dirname "$CONF")/.dnsdist.conf.reconcile.$$"
install -o root -g _dnsdist -m 0640 "$newconf" "$staged" || { err "stage failed"; rm -f "$staged"; exit 1; }
mv -f "$staged" "$CONF" || { err "atomic replace failed"; rm -f "$staged"; exit 1; }

log "config changed ($count suffixes, sha256 $old_hash -> $new_hash), restarting dnsdist; backup=$backup"
if ! systemctl restart dnsdist; then
  err "systemctl restart dnsdist failed, rolling back to $backup"
  cp -a "$backup" "$staged" && mv -f "$staged" "$CONF"
  systemctl restart dnsdist || err "rollback restart also failed, manual intervention needed"
  exit 1
fi

ok=0
for i in 1 2 3 4 5; do
  if verify; then ok=1; break; fi
  sleep 2
done
if [ "$ok" -ne 1 ]; then
  err "post-restart SOA aa verification failed (feok.uk/test1.lezi.chat), rolling back to $backup"
  cp -a "$backup" "$staged" && mv -f "$staged" "$CONF"
  if systemctl restart dnsdist; then
    if verify; then
      warn "rollback complete, previous config restored and verified"
    else
      err "rollback applied but verification still failing, manual intervention needed"
    fi
  else
    err "rollback restart failed, manual intervention needed"
  fi
  exit 1
fi

log "applied $count suffixes, dnsdist restarted, SOA aa verified for feok.uk and test1.lezi.chat"
echo "RESULT changed count=$count sha256=$new_hash backup=$backup"
exit 0
