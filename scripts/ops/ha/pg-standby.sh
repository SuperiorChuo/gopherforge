#!/usr/bin/env bash
# Run as the OS user that owns the standby data directory. See pg-README.md.
set -euo pipefail
umask 077
fail() { printf 'pg-ha: %s\n' "$*" >&2; exit 1; }
case "${1:-}" in init|status|source-position|promote) action=$1;; *) fail 'usage: pg-standby.sh {init|status|source-position|promote}';; esac
[[ $# == 1 ]] || fail 'use environment variables for settings, a passfile for credentials'
[[ -z ${PGPASSWORD+x} ]] || fail 'unset PGPASSWORD and use a private passfile'
unset PGSERVICE PGSERVICEFILE PGHOSTADDR PGOPTIONS PGREQUIRESSL PGCHANNELBINDING
export PGCONNECT_TIMEOUT=5
export LC_ALL=C
plain_path() { [[ $1 =~ ^/[A-Za-z0-9_./-]+$ && $1 != *'/../'* && $1 != */.. && $1 != / ]]; }
word() { [[ $1 =~ ^[a-zA-Z_][a-zA-Z0-9_-]{0,62}$ ]]; }
port_ok() { [[ $1 =~ ^[1-9][0-9]{0,4}$ ]] && ((10#$1 <= 65535)); }
mode_of() { stat -c '%a' "$1" 2>/dev/null || stat -f '%Lp' "$1"; }
private_file() {
  plain_path "$1" && [[ -f $1 && -O $1 && ! -L $1 && -r $1 ]] || fail 'file must be a readable absolute regular file owned by this OS user'
  case "$(mode_of "$1")" in 600|400) ;; *) fail 'private file must have mode 0600 or 0400';; esac
}
real_dir() { (cd -P -- "$1" && pwd -P); }
psql_safe() { psql -X -w -qAt -F '|' -v ON_ERROR_STOP=1 "$@"; }
field() {
  awk -v k="$2" 'index($0,k"=")==1{n++; value=substr($0,length(k)+2)} END{if(n!=1 || !length(value)) exit 1; print value}' "$1" || fail "missing or duplicate $2"
}

if [[ $action != source-position ]]; then
  data=${PGDATA:-/var/lib/postgresql/18/docker}
  plain_path "$data" && [[ -d $data && -O $data && ! -L $data ]] || fail 'PGDATA must be an existing directory owned by this user'
  data=$(real_dir "$data")
fi

source_config() {
  host=${PGHA_SOURCE_HOST:?set PGHA_SOURCE_HOST}; port=${PGHA_SOURCE_PORT:-5432}
  repl=${PGHA_REPL_USER:?set PGHA_REPL_USER}; sqluser=${PGHA_SOURCE_SQL_USER:-$repl}
  db=${PGHA_DB:-postgres}; app=${PGHA_APPLICATION_NAME:-gak_standby}; ssl=${PGHA_SSLMODE:-verify-full}
  [[ $host =~ ^[A-Za-z0-9][A-Za-z0-9.:-]*$ || $host =~ ^:[0-9a-fA-F:]+$ ]] || fail 'provide exactly one DNS name or IP address for the primary'
  port_ok "$port" && word "$repl" && word "$sqluser" && word "$db" && word "$app" || fail 'invalid port, database, username or application name'
  case "$ssl" in verify-full|verify-ca|require|disable) ;; *) fail 'invalid PGHA_SSLMODE';; esac
  private_file "${PGPASSFILE:?set PGPASSFILE to a private mounted file}"
  common="host=$host port=$port sslmode=$ssl passfile=$PGPASSFILE connect_timeout=5"
  if [[ -n ${PGHA_SSLROOTCERT:-} ]]; then
    plain_path "$PGHA_SSLROOTCERT" && [[ -r $PGHA_SSLROOTCERT ]] || fail 'unreadable CA file'
    common+=" sslrootcert=$PGHA_SSLROOTCERT"
  fi
  source_sql="$common user=$sqluser dbname=$db"
}
local_config() {
  sock=${PGHA_LOCAL_SOCKET:-/var/run/postgresql}; localport=${PGHA_LOCAL_PORT:-5432}
  localuser=${PGHA_LOCAL_USER:-postgres}; db=${PGHA_DB:-postgres}
  plain_path "$sock" && [[ -d $sock ]] && port_ok "$localport" && word "$localuser" && word "$db" || fail 'invalid local socket, port, database or username'
  if [[ -n ${PGPASSFILE:-} ]]; then private_file "$PGPASSFILE"; fi
  local_sql="host=$sock port=$localport user=$localuser dbname=$db"
  locdir=$(psql_safe "$local_sql" -c 'SHOW data_directory')
  [[ $(real_dir "$locdir") == "$data" ]] || fail 'local PostgreSQL socket does not serve this PGDATA'
}
# A loopback drill is permitted only when the live source and empty target are
# different directories inside the same explicitly selected private scratch root.
guard_source() {
  local addr mine local_endpoint=0 drill=${PGHA_DRILL_ROOT:-}
  if [[ -n $drill ]]; then
    [[ $host == 127.0.0.1 ]] || fail 'private native drill must use IPv4 loopback'
    plain_path "$drill" && [[ -d $drill && -O $drill && ! -L $drill && $(mode_of "$drill") == 700 ]] || fail 'invalid private drill root'
    drill=$(real_dir "$drill")
    case "$drill" in /tmp/gak-pgha-drill.*|/private/tmp/gak-pgha-drill.*) ;; *) fail 'invalid native drill directory';; esac
    local srcdir
    srcdir=$(psql_safe "$source_sql" -c 'SHOW data_directory')
    [[ $(real_dir "$srcdir") == "$drill/primary" && $data == "$drill/standby" ]] || fail 'drill endpoints do not match the private fixture'
    return
  fi
  case "$host" in localhost|localhost.*|127.*|::1|0.0.0.0|::|"$(hostname)"|"$(hostname -s)") fail 'source points back to this node';; esac
  command -v getent >/dev/null || fail 'Linux getent is required to check source identity (native tests use a private drill)'
  local remote_ips local_ips
  remote_ips=$(getent ahosts "$host" | awk '{print $1}' | sort -u)
  [[ -n $remote_ips ]] || fail 'cannot resolve source address'
  local_ips="$(hostname -I) $(getent ahosts "$(hostname)" | awk '{print $1}' | sort -u)"
  [[ -n ${local_ips// /} ]] || fail 'cannot resolve local addresses'
  for addr in $remote_ips; do
    case "$addr" in 127.*|::1|::ffff:127.*|0.0.0.0|::) local_endpoint=1;; esac
    for mine in $local_ips; do [[ $addr != "$mine" ]] || local_endpoint=1; done
  done
  ((local_endpoint == 0)) || fail 'source resolves to this node'
}
position() {
  # Query the actual system ID, WAL insertion position and active timeline. The last async
  # commit can already be inserted while not yet flushed; wait for replay of it.
  psql_safe "$source_sql" -c "SELECT (pg_control_system()).system_identifier,
    ('x'||left(pg_walfile_name(p),8))::bit(32)::bigint,p
    FROM (SELECT pg_current_wal_insert_lsn() p WHERE NOT pg_is_in_recovery()) AS s"
}
if [[ $action == source-position ]]; then
  source_config
  pos=$(position); [[ -n $pos ]] || fail 'source must be a primary'
  IFS='|' read -r sysid tli lsn <<< "$pos"
  printf 'SOURCE_HOST=%s\nSOURCE_PORT=%s\nSYSTEM_ID=%s\nTIMELINE=%s\nREQUIRED_LSN=%s\n' "$host" "$port" "$sysid" "$tli" "$lsn"
  exit
fi

if [[ $action == init ]]; then
  [[ $(id -u) != 0 ]] || fail 'run init as the standby postgres OS user'
  shopt -s nullglob dotglob
  entries=("$data"/*); (( ${#entries[@]} == 0 )) || fail 'PGDATA is not empty; refusing to overwrite or resume'
  source_config; guard_source
  cfg=$(psql_safe "$source_sql" -c "SELECT current_setting('server_version_num')::integer/10000,
    current_setting('max_connections'), current_setting('max_worker_processes'),
    current_setting('max_locks_per_transaction'), current_setting('max_wal_senders'),
    current_setting('max_prepared_transactions'), current_setting('wal_level'),
    (SELECT count(*) FROM pg_tablespace WHERE spcname NOT IN ('pg_default','pg_global')),
    (pg_control_system()).system_identifier, pg_is_in_recovery()")
  IFS='|' read -r major conns workers locks senders prepared wal tablespaces sysid recovery <<< "$cfg"
  [[ $recovery == f && $tablespaces == 0 && $wal != minimal ]] || fail 'source must be a primary with replica WAL and no custom tablespaces'
  for value in "$major" "$conns" "$workers" "$locks" "$senders" "$prepared" "$sysid"; do [[ $value =~ ^[0-9]+$ ]] || fail 'incomplete primary settings'; done
  for bin in postgres pg_basebackup pg_verifybackup pg_waldump pg_controldata; do
    ver=$("$bin" --version); [[ $ver =~ PostgreSQL\)\ ($major)(\.|$) ]] || fail "$bin major version differs from upstream"
  done
  slot=${PGHA_SLOT:-}; args=()
  if [[ -n $slot ]]; then [[ $slot =~ ^[a-z0-9_]{1,63}$ ]] || fail 'invalid physical slot name'; args+=("--slot=$slot"); fi
  # mkdir is the exclusive lock between cooperating initializers. No cleanup of failed backups.
  stage="$data/.pg-ha-init"; mkdir -m 700 "$stage" || fail 'another initializer owns this target'
  entries=("$data"/*); (( ${#entries[@]} == 1 )) || fail 'another process populated PGDATA'
  repl_conn="$common user=$repl application_name=$app"
  bb=(pg_basebackup --no-password --format=tar --wal-method=stream "--pgdata=$stage" "--dbname=$repl_conn")
  if [[ -n $slot ]]; then bb+=("${args[@]}"); fi
  "${bb[@]}"
  entries=("$stage"/*)
  (( ${#entries[@]} == 3 )) && [[ -f $stage/base.tar && -f $stage/pg_wal.tar && -f $stage/backup_manifest ]] || fail 'unexpected backup archives (external tablespaces unsupported)'
  # Tar format confines the backup to this target even if tablespaces change mid-copy.
  tar -xf "$stage/base.tar" -C "$data"
  [[ -d $data/pg_wal && ! -L $data/pg_wal ]] || fail 'unexpected WAL directory'
  tar -xf "$stage/pg_wal.tar" -C "$data/pg_wal"
  cp "$stage/backup_manifest" "$data/backup_manifest"
  pg_verifybackup --ignore=.pg-ha-init "$data"
  copied_id=$(pg_controldata "$data" | awk -F: '/^Database system identifier:/{gsub(/[[:space:]]/,"",$2);print $2}')
  [[ $copied_id == "$sysid" ]] || fail 'backup came from a different cluster than the source preflight'
  [[ ! -e $data/standby.signal && ! -e $data/recovery.signal ]] || fail 'source carries recovery signal files'
  [[ ! -L $data/postgresql.auto.conf ]] || fail 'unexpected symlink in recovery configuration'
  if grep -Eq '^[[:space:]]*(primary_conninfo|primary_slot_name|recovery_target([_a-z]*)?|restore_command|archive_cleanup_command)[[:space:]]*=' "$data/postgresql.auto.conf" "$data/postgresql.conf"; then
    fail 'source has recovery directives; review before building a standby'
  fi
  {
    printf "\n# pg-standby.sh: snapshot of upstream recovery requirements\n"
    printf 'max_connections = %s\nmax_worker_processes = %s\nmax_locks_per_transaction = %s\nmax_wal_senders = %s\nmax_prepared_transactions = %s\n' "$conns" "$workers" "$locks" "$senders" "$prepared"
    printf "hot_standby = on\nprimary_conninfo = '%s'\nprimary_slot_name = '%s'\n" "$repl_conn" "$slot"
  } >> "$data/postgresql.auto.conf"
  printf 'SOURCE_HOST=%s\nSOURCE_PORT=%s\nSYSTEM_ID=%s\n' "$host" "$port" "$sysid" > "$data/.pg-ha-source"
  touch "$data/standby.signal"
  rm -- "$stage/base.tar" "$stage/pg_wal.tar" "$stage/backup_manifest"; rmdir "$stage"
  printf 'Verified PG%s standby is ready to start; upstream max_connections=%s.\n' "$major" "$conns"
  exit
fi

local_config
if [[ $action == status ]]; then
  psql -X -w -v ON_ERROR_STOP=1 --pset pager=off --expanded "$local_sql" -c "
    SELECT pg_is_in_recovery() AS in_recovery, current_setting('transaction_read_only') AS transaction_read_only,
    current_setting('max_connections') AS max_connections, (pg_control_system()).system_identifier AS system_id,
    (SELECT status FROM pg_stat_wal_receiver) AS receiver, (SELECT latest_end_lsn FROM pg_stat_wal_receiver) AS last_reported_primary_lsn,
    pg_last_wal_receive_lsn() AS received_lsn, pg_last_wal_replay_lsn() AS replayed_lsn,
    pg_wal_lsn_diff(pg_last_wal_receive_lsn(),pg_last_wal_replay_lsn()) AS received_not_replayed_bytes,
    pg_wal_lsn_diff((SELECT latest_end_lsn FROM pg_stat_wal_receiver),pg_last_wal_replay_lsn()) AS last_reported_primary_minus_replay_bytes,
    now()-pg_last_xact_replay_timestamp() AS last_replayed_transaction_age"
  exit
fi

fence=${PGHA_FENCE_FILE:?set PGHA_FENCE_FILE with manually recorded fencing evidence}
private_file "$fence"; private_file "$data/.pg-ha-source"
for key in SOURCE_HOST SOURCE_PORT SYSTEM_ID; do
  expect=$(field "$data/.pg-ha-source" "$key"); got=$(field "$fence" "$key")
  [[ $expect == "$got" ]] || fail "fence does not match this standby: $key"
done
host=$(field "$fence" SOURCE_HOST); port=$(field "$fence" SOURCE_PORT)
sysid=$(field "$fence" SYSTEM_ID); tli=$(field "$fence" TIMELINE); lsn=$(field "$fence" REQUIRED_LSN)
[[ $sysid =~ ^[0-9]+$ && $tli =~ ^[1-9][0-9]*$ && $lsn =~ ^[0-9A-Fa-f]{1,8}/[0-9A-Fa-f]{1,8}$ && $lsn != 0/0 ]] || fail 'invalid system identifier, timeline or LSN'
[[ $(field "$fence" WRITES_QUIESCED) == yes && $(field "$fence" OLD_PRIMARY_FENCED) == yes ]] || fail 'explicit confirmation of write quiescence and old-primary isolation is required'
ref=$(field "$fence" FENCE_REFERENCE); [[ $ref =~ ^[A-Za-z0-9][A-Za-z0-9._:/-]{2,180}$ ]] || fail 'supply an external infrastructure fence reference'
# Do not trust a dropped connection alone. Any response, even rejection, vetoes promotion.
rc=0; pg_isready -q -h "$host" -p "$port" -t 3 || rc=$?
[[ $rc == 2 ]] || fail 'old endpoint still responds, or its isolation could not be checked'
state=$(psql_safe "$local_sql" -c "SELECT pg_is_in_recovery() AND NOT pg_is_wal_replay_paused()
 AND (pg_control_system()).system_identifier::text='$sysid'
 AND (pg_control_checkpoint()).timeline_id=$tli AND pg_last_wal_replay_lsn()>='$lsn'::pg_lsn
 AND NOT EXISTS (SELECT 1 FROM pg_stat_wal_receiver)")
[[ $state == t ]] || fail 'standby not eligible (recovery, timeline, source, receiver or replay LSN check failed)'
ok=$(psql_safe "$local_sql" -c 'SELECT pg_promote(true, 60)')
[[ $ok == t ]] || fail 'promotion not confirmed; inspect local state'
state=$(psql_safe "$local_sql" -c "SELECT NOT pg_is_in_recovery() AND current_setting('transaction_read_only')='off'")
[[ $state == t ]] || fail 'promoted server is not writable'
printf 'Standby promoted after replay through %s (fence %s). Keep the former primary isolated.\n' "$lsn" "$ref"
