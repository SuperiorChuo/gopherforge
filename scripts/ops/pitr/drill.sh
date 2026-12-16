#!/usr/bin/env bash
# Native PG16+ or private PG18 container. No caller-supplied source or data directory.
set -Eeuo pipefail
umask 077
[[ $(id -u) != 0 ]] || { echo 'run as postgres or an unprivileged native OS user' >&2; exit 1; }
here=$(cd -P "$(dirname "$0")" && pwd); ctl="$here/pitr.sh"; parent=${PITR_DRILL_TMP:-/tmp}
root=$(mktemp -d "$parent/pitr.XXXXXXXX"); root=$(cd "$root" && pwd -P)
p="$root/p"; r="$root/r"; r2="$root/r2"; socket="$root/s"; repo="$root/repo"; recv=''
cleanup() {
  local rc=$?; trap - EXIT; set +e
  if [[ -n $recv ]]; then kill -TERM "$recv" 2>/dev/null; wait "$recv" 2>/dev/null; fi
  for dir in "$r" "$r2" "$p"; do
    if [[ -s $dir/postmaster.pid ]]; then pg_ctl -D "$dir" -m immediate -w stop >/dev/null || { echo 'cleanup could not stop isolated PG' >&2; return 1; }; fi
  done
  if ((rc)); then
    for f in "$root"/{r,p,recv}.log; do [[ ! -f $f ]] || tail -8 "$f" >&2; done
  fi
  rm -rf -- "$root"; exit "$rc"
}
trap cleanup EXIT; trap 'exit 143' TERM; trap 'exit 130' INT
mkdir -m 700 "$r" "$r2" "$socket" "$repo"; pguser=$(id -un)
port=${PITR_DRILL_PORT:-}
if [[ -z $port ]]; then port=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])'); fi
[[ $port =~ ^[1-9][0-9]{0,4}$ && $port -le 65535 ]] || exit 2
od -An -N32 -tx1 /dev/urandom | tr -d ' \n' > "$root/repl-key"
{ printf '127.0.0.1:%s:*:pitr_drill_stream:' "$port"; cat "$root/repl-key"; printf '\n'; } > "$root/pass"
initdb -D "$p" -U "$pguser" --no-locale -E UTF8 --auth-local=peer --auth-host=trust >/dev/null
# No TCP trust rule survives startup. Only the new role's scram entry is served on the random loopback port.
printf 'local all all peer\nhost replication pitr_drill_stream 127.0.0.1/32 scram-sha-256\nhost postgres pitr_drill_stream 127.0.0.1/32 scram-sha-256\n' > "$p/pg_hba.conf"
pg_ctl -D "$p" -l "$root/p.log" -o "-k $socket -p $port -c listen_addresses=127.0.0.1 -c shared_buffers=24MB -c max_connections=300 -c max_slot_wal_keep_size=256MB" -w start >/dev/null
sql() { psql -X -w -qAt -v ON_ERROR_STOP=1 -h "$socket" -p "$port" -U "$pguser" -d postgres -c "$1"; }
recovered() { psql -X -w -qAt -v ON_ERROR_STOP=1 -h "$r/.pitr-socket" -U "$pguser" -d postgres -c "$1"; }
sql "DO \$create\$ BEGIN EXECUTE format('CREATE ROLE pitr_drill_stream LOGIN REPLICATION PASSWORD %L',pg_read_file('$root/repl-key')); END \$create\$;
GRANT EXECUTE ON FUNCTION pg_control_system() TO pitr_drill_stream; CREATE TABLE pitr_probe(id int PRIMARY KEY, note text NOT NULL)" > /dev/null
if [[ ${PITR_DRILL_VECTOR:-0} == 1 ]]; then sql "CREATE EXTENSION vector; CREATE TABLE pitr_vec (id int primary key, v vector(2)); INSERT INTO pitr_vec VALUES(1,'[2,3]')" >/dev/null; fi
export PITR_REPO="$repo" PITR_HOST=127.0.0.1 PITR_PORT="$port" PITR_DB=postgres PITR_USER=pitr_drill_stream PITR_SLOT=gak_pitr_drill PGPASSFILE="$root/pass" PITR_SSLMODE=disable PITR_MIN_FREE_MIB=32 PITR_BASE_CHECKPOINT=fast
"$ctl" register
sysid=$(sql 'select (pg_control_system()).system_identifier'); export PITR_CONFIRM_SLOT="$sysid/$PITR_SLOT"
reject() { if "$@" >/dev/null 2>&1; then echo 'expected controlled refusal' >&2; exit 1; fi; }
reject env PITR_CONFIRM_SLOT=wrong "$ctl" slot-create
"$ctl" slot-create
reject "$ctl" slot-create
"$ctl" receive > "$root/recv.log" 2>&1 & recv=$!
for ((i=0;i<120;i++)); do [[ $(sql "select active from pg_replication_slots where slot_name='$PITR_SLOT'") == t ]] && break; sleep 1; done
reject "$ctl" slot-drop
base=$("$ctl" base)
sql "INSERT INTO pitr_probe VALUES (1,'before')" >/dev/null
target=$(sql "SELECT to_char(clock_timestamp() AT TIME ZONE 'UTC','YYYY-MM-DD\"T\"HH24:MI:SS.US\"Z\"')")
# Separate the sentinel commits even on a coarse host clock.
sleep 1
sql "INSERT INTO pitr_probe VALUES (2,'after')" >/dev/null
[[ $(sql 'SELECT count(*) FROM pitr_probe') == 2 ]]
seg=$(sql 'SELECT pg_walfile_name(pg_current_wal_insert_lsn())'); sql 'SELECT pg_switch_wal()' >/dev/null
for ((i=0;i<120;i++)); do [[ -f $repo/wal/$seg ]] && break; sleep 1; done
[[ -f $repo/wal/$seg ]]; "$ctl" status
# Rehearse export/import as well: off-host repo contains only complete WAL + immutable base.
mkdir -m 700 "$root/imported"
if [[ ${PITR_DRILL_ENCRYPT:-0} == 1 ]]; then
  age=${AGE_BIN:-age}; keygen=${AGE_KEYGEN_BIN:-age-keygen}
  "$keygen" -o "$root/age-key" 2>"$root/age.log"; recipient=$("$keygen" -y "$root/age-key")
  "$ctl" export "$base" | "$age" -r "$recipient" > "$root/copy.tar.age"
  "$age" -d -i "$root/age-key" "$root/copy.tar.age" | tar -xf - -C "$root/imported"
  echo 'Verified encrypted physical base and WAL round trip with a fresh drill identity.'
else
  "$ctl" export "$base" | tar -xf - -C "$root/imported"
fi
chmod 700 "$root/imported/bases" "$root/imported/wal"; export PITR_REPO="$root/imported"
reject "$ctl" restore "$base" "$target" "$p"
touch "$r/existing"; reject "$ctl" restore "$base" "$target" "$r"; [[ -f $r/existing ]]; rm "$r/existing"
reject "$ctl" restore "$base" '2000-01-01T00:00:00.000000Z' "$r"
"$ctl" restore "$base" "$target" "$r"
# A distinct socket directory and no TCP bind keep the production address unusable for recovery.
pg_ctl -D "$r" -l "$root/r.log" -w start >/dev/null
for ((i=0;i<120;i++)); do [[ $(recovered "SELECT pg_get_wal_replay_pause_state()") == paused ]] && break; sleep 1; done
[[ $(recovered "SELECT pg_is_in_recovery() AND pg_get_wal_replay_pause_state()='paused' AND current_setting('transaction_read_only')='on'") == t ]]
[[ $(recovered "SELECT string_agg(note,',' ORDER BY id) FROM pitr_probe") == before ]]
[[ $(recovered "SHOW max_connections") == 300 ]]
if [[ ${PITR_DRILL_VECTOR:-0} == 1 ]]; then [[ $(recovered "SELECT count(*) FROM pitr_vec WHERE v='[2,3]'::vector") == 1 ]]; fi
reject recovered "insert into pitr_probe values (3,'unexpected')"
# A target beyond our finite archive must fail recovery instead of opening for writes.
"$ctl" restore "$base" '2099-01-01T00:00:00.000000Z' "$r2" >/dev/null
pg_ctl -D "$r2" -l "$root/unreachable.log" -w start >/dev/null 2>&1 || :
for ((i=0;i<20;i++)); do [[ ! -s $r2/postmaster.pid ]] && break; sleep 1; done
[[ ! -s $r2/postmaster.pid ]] && grep -Fq 'recovery ended before configured recovery target was reached' "$root/unreachable.log"
[[ $(sql 'SELECT count(*) FROM pitr_probe') == 2 ]]
kill -TERM "$recv"; wait "$recv" || [[ $? == 143 ]]; recv=''
export PITR_REPO="$repo"; "$ctl" slot-drop
[[ $(sql "SELECT count(*) FROM pg_replication_slots WHERE slot_name='$PITR_SLOT'") == 0 ]]
printf 'PASS: source=before,after; PITR UTC=%s; restored=before; recovery=paused/read-only, max_connections=300; complete export/import, unreachable-target, live-slot and overwrite guards verified\n' "$target"
