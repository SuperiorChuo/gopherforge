#!/usr/bin/env bash
# Physical backup, WAL collection and isolated point-in-time recovery. See README.md.
set -Eeuo pipefail
umask 077
export LC_ALL=C PGCONNECT_TIMEOUT=5 COPYFILE_DISABLE=1
die() { printf 'pitr: %s\n' "$*" >&2; exit 1; }
[[ -z ${PGPASSWORD+x} ]] || die 'use a private PGPASSFILE'
unset PGSERVICE PGSERVICEFILE PGHOSTADDR PGOPTIONS
action=${1:-}; shift || :
case "$action" in register|slot-create|slot-drop|receive|base|status) (($# == 0)) || die 'unexpected arguments';;
  export|coverage) (($# == 1)) || die 'export/coverage BASE_ID';;
  restore) (($# == 3)) || die 'restore BASE_ID UTC_TARGET EMPTY_PGDATA';;
  *) die 'usage: pitr.sh {register|slot-create|receive|base|status|coverage|export|restore|slot-drop}';; esac
here=$(cd -P "$(dirname "$0")" && pwd)
mode() { stat -c %a "$1" 2>/dev/null || stat -f %Lp "$1"; }
path_ok() { [[ $1 =~ ^/[A-Za-z0-9_.:/-]+$ && $1 != *'/../'* && $1 != */.. && $1 != / ]]; }
private_dir() { path_ok "$1" && [[ -d $1 && -O $1 && ! -L $1 && $(mode "$1") == 700 ]] || die 'directory must be absolute, private, owner-only and not a symlink'; }
private_file() { path_ok "$1" && [[ -f $1 && -O $1 && ! -L $1 ]] && [[ $(mode "$1") == 600 || $(mode "$1") == 400 ]] || die 'private file must be owned, mode 0400/0600, non-symlink'; }
field() { awk -F= -v k="$2" '$1==k {n++;value=substr($0,length(k)+2)} END {if(n!=1||value=="") exit 1;print value}' "$1" || die "invalid metadata field $2"; }
natural() { [[ $1 =~ ^[1-9][0-9]{0,8}$ ]]; }
base_id() { [[ $1 =~ ^base-[0-9]{8}T[0-9]{6}Z-[A-Za-z0-9]{6,12}$ ]]; }
valid_wal() { [[ $1 =~ ^[0-9A-F]{24}$ ]]; }
shopt -s nullglob dotglob
repo=${PITR_REPO:?set PITR_REPO to a dedicated existing private directory}
private_dir "$repo"; repo=$(cd -P "$repo" && pwd)
min_free=${PITR_MIN_FREE_MIB:-2048}; natural "$min_free" || die 'invalid minimum free space'
free_mib() { df -Pk "$1" | awk 'END{printf "%.0f\n",int($4/1024)}'; }
disk_ok() { [[ $(free_mib "$1") -ge $min_free ]]; }
ident="$repo/cluster"
sql() { psql -X -w -qAt -F '|' -v ON_ERROR_STOP=1 "$source_sql" -c "$1"; }
current() { sql "SELECT (pg_control_system()).system_identifier,current_setting('server_version_num')::integer/10000,pg_is_in_recovery(),current_setting('wal_level'),CASE WHEN NOT pg_is_in_recovery() THEN left(pg_walfile_name(pg_current_wal_insert_lsn()),8) END,pg_size_bytes(current_setting('wal_segment_size'))"; }
online() {
  host=${PITR_HOST:?set PITR_HOST}; port=${PITR_PORT:-5432}; user=${PITR_USER:?set PITR_USER}; db=${PITR_DB:-postgres}
  ssl=${PITR_SSLMODE:-verify-full}; slot=${PITR_SLOT:-gak_pitr}
  [[ $host =~ ^[A-Za-z0-9:][A-Za-z0-9.:-]*$ && $port =~ ^[1-9][0-9]{0,4}$ && $port -le 65535 ]] || die 'invalid primary endpoint'
  [[ $user =~ ^[A-Za-z_][A-Za-z_0-9-]{0,62}$ && $db =~ ^[A-Za-z_][A-Za-z_0-9-]{0,62}$ && $slot =~ ^[a-z_][a-z_0-9]{0,62}$ ]] || die 'invalid database, user or slot'
  case "$ssl" in verify-full|verify-ca|require|disable) ;; *) die 'invalid TLS mode';; esac
  private_file "${PGPASSFILE:?set PGPASSFILE}"
  conn="host=$host port=$port user=$user passfile=$PGPASSFILE sslmode=$ssl connect_timeout=5"
  if [[ -n ${PITR_SSLROOTCERT:-} ]]; then path_ok "$PITR_SSLROOTCERT" && [[ -r $PITR_SSLROOTCERT ]] || die 'invalid CA file'; conn+=" sslrootcert=$PITR_SSLROOTCERT"; fi
  source_sql="$conn dbname=$db"; repl="$conn application_name=gak_pitr_receivewal"
  local row; row=$(current); IFS='|' read -r sysid major recovery level timeline segsize <<< "$row"
  [[ $timeline =~ ^[0-9A-F]{8}$ && $segsize =~ ^[0-9]+$ && $sysid =~ ^[0-9]+$ && $major =~ ^[0-9]+$ && $recovery == f && $level != minimal ]] || die 'endpoint is not a replication-capable primary'
}
version() { local value; value=$("$1" --version); [[ $value =~ PostgreSQL\)\ ($major)(\.|$) ]] || die "$1 major differs from cluster"; }
bound() {
  private_file "$ident"; sysid=$(field "$ident" SYSTEM_ID); major=$(field "$ident" MAJOR); slot=$(field "$ident" SLOT); timeline=$(field "$ident" TIMELINE); segsize=$(field "$ident" SEGMENT_BYTES)
  [[ $timeline =~ ^[0-9A-F]{8}$ && $segsize =~ ^[1-9][0-9]{5,9}$ && $segsize -ge 1048576 && $segsize -le 1073741824 && $((4294967296 % segsize)) == 0 ]] || die 'invalid WAL geometry'
  [[ $sysid =~ ^[0-9]{1,20}$ && $major =~ ^[1-9][0-9]+$ && $slot =~ ^[a-z_][a-z_0-9]{0,62}$ ]] || die 'invalid cluster identity'
  private_dir "$repo/bases"; private_dir "$repo/wal"
}
source_match() {
  bound; local expected=$sysid expected_slot=$slot expected_major=$major expected_timeline=$timeline
  online
  [[ $expected == "$sysid" && $expected_major == "$major" && $expected_slot == "$slot" && $expected_timeline == "$timeline" ]] || die 'configured source does not match this repository'
}
bounded_slot() { [[ $(sql "SELECT current_setting('max_slot_wal_keep_size') <> '-1' AND current_setting('max_slot_wal_keep_size') <> '0' AND current_setting('max_replication_slots')::int>0") == t ]] || die 'source requires a finite positive max_slot_wal_keep_size and available replication slots'; }
owns_slot() { private_file "$repo/slot.owned"; [[ $(cat "$repo/slot.owned") == "$sysid/$slot" ]] || die 'slot was not provisioned by this repository'; }
slot_state() { sql "SELECT coalesce(wal_status,'unknown'),active,coalesce(pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(),restart_lsn)),'unknown'),coalesce(safe_wal_size,-1),coalesce((SELECT application_name FROM pg_stat_replication WHERE pid=active_pid),'none') FROM pg_replication_slots WHERE slot_name='$slot' AND slot_type='physical'"; }
if [[ $action == register ]]; then
  online; entries=("$repo"/*); (( ${#entries[@]} == 0 )) || die 'registration requires an empty repository'
  mkdir -m 700 "$repo/bases"; mkdir -m 700 "$repo/wal"
  printf 'SYSTEM_ID=%s\nMAJOR=%s\nSLOT=%s\nTIMELINE=%s\nSEGMENT_BYTES=%s\n' "$sysid" "$major" "$slot" "$timeline" "$segsize" > "$ident"
  printf 'Registered source %s (PG%s); primary unchanged.\n' "$sysid" "$major"; exit
fi
if [[ $action == slot-create || $action == slot-drop ]]; then
  source_match
  [[ ${PITR_CONFIRM_SLOT:-} == "$sysid/$slot" ]] || die 'set PITR_CONFIRM_SLOT to the registered system ID/slot'
  if [[ $action == slot-create ]]; then
    bounded_slot
    retired=("$repo"/slot.retired-*); ((${#retired[@]} == 0)) || die 'retired repository: initialize a new recovery chain'
    [[ ! -e $repo/slot.owned && $(sql "SELECT count(*) FROM pg_replication_slots WHERE slot_name='$slot'") == 0 ]] || die 'slot or repository ownership already exists; refusing adoption'
    sql "SELECT slot_name FROM pg_create_physical_replication_slot('$slot',true)" >/dev/null
    printf '%s/%s\n' "$sysid" "$slot" > "$repo/slot.owned"; printf 'Created dedicated bounded slot %s.\n' "$slot"
  else
    owns_slot
    [[ $(sql "SELECT NOT active FROM pg_replication_slots WHERE slot_name='$slot' AND slot_type='physical'") == t ]] || die 'slot missing or receiver is still active'
    sql "SELECT pg_drop_replication_slot('$slot')" >/dev/null
    mv "$repo/slot.owned" "$repo/slot.retired-$(date -u +%Y%m%dT%H%M%SZ)"
  fi
  exit
fi
if [[ $action == receive ]]; then
  source_match; owns_slot; bounded_slot; version pg_receivewal
  row=$(slot_state); [[ -n $row && $row != lost\|* && $row != unreserved\|* ]] || die 'missing or endangered slot; establish a fresh recovery chain'
  [[ $(sql "SELECT current_setting('synchronous_standby_names')") != *'*'* ]] || die 'wildcard synchronous standby policy requires separate review'
  sync_names=$(sql "SHOW synchronous_standby_names"); [[ $sync_names != *gak_pitr_receivewal* ]] || die 'archive receiver may not participate in commit quorum'
  disk_ok "$repo" || die 'archive filesystem below minimum free space'
  pg_receivewal --no-password --no-loop --synchronous --status-interval=5 --slot="$slot" --directory="$repo/wal" --dbname="$repl" &
  child=$!
  stop() { kill -TERM "$child" 2>/dev/null || :; wait "$child" 2>/dev/null || :; }
  trap 'stop; exit 143' TERM; trap 'stop; exit 130' INT
  while kill -0 "$child" 2>/dev/null; do
    if ! disk_ok "$repo"; then stop; die 'archive storage low; receiver stopped'; fi
    sleep 3 & wait $! || :
  done
  wait "$child"; exit
fi
coverage() {
  local expected=$1 name f size lognum segnum found=0 per=$((4294967296 / segsize))
  covered_wal=()
  valid_wal "$expected" && [[ ${expected:0:8} == "$timeline" ]] || die 'base is from another timeline'
  for f in "$repo/wal/$timeline"*; do
    name=${f##*/}; valid_wal "$name" || continue; [[ $name < $1 ]] && continue
    [[ -f $f && ! -L $f && $name == "$expected" ]] || die "archive gap at $expected"
    size=$(stat -c %s "$f" 2>/dev/null || stat -f %z "$f"); [[ $size == "$segsize" ]] || die "unsealed or truncated WAL $name"
    covered_wal+=("$name"); found=1; lognum=$((16#${name:8:8})); segnum=$((16#${name:16:8}+1))
    if ((segnum == per)); then lognum=$((lognum+1)); segnum=0; fi
    printf -v expected '%s%08X%08X' "$timeline" "$lognum" "$segnum"
  done
  ((found)) || die 'no sealed WAL covering base completion'
}
if [[ $action == status ]]; then
  source_match; owns_slot; floor=${PITR_MIN_SLOT_HEADROOM_MIB:-64}; natural "$floor" || die 'invalid slot alert threshold'
  age_limit=${PITR_MAX_SEAL_AGE_SECONDS:-900}; natural "$age_limit" || die 'invalid age threshold'
  row=$(slot_state); IFS='|' read -r state active lag safe app <<< "$row"
  last=''; for f in "$repo/wal"/*; do name=${f##*/}; if valid_wal "$name" && [[ -f $f && ! -L $f && ${name:0:8} == "$timeline" ]]; then last=$f; fi; done
  age=-1; if [[ -n $last ]]; then stamp=$(stat -c %Y "$last" 2>/dev/null || stat -f %m "$last"); age=$(( $(date +%s)-stamp )); fi
  n=0; latest=; for f in "$repo/bases"/base-*; do if [[ -f "$f/meta" ]]; then n=$((n+1)); latest=$f; fi; done
  printf 'system=%s slot=%s status=%s active=%s receiver=%s retained=%s safe_wal_bytes=%s free_mib=%s sealed_wal=%s sealed_age_seconds=%s verified_bases=%s\n' "$sysid" "$slot" "$state" "$active" "$app" "$lag" "$safe" "$(free_mib "$repo")" "${last##*/}" "$age" "$n"
  [[ -n $latest ]] || die 'no verified base'; last_end=$(field "$latest/meta" END_SEG)
  valid_wal "$last_end" && [[ -f $repo/wal/$last_end && ! -L $repo/wal/$last_end ]] || die 'latest base completion WAL not sealed'
  coverage "$(field "$latest/meta" START_SEG)"
  bounded_slot; disk_ok "$repo" && [[ $active == t && $app == gak_pitr_receivewal && ( $state == reserved || $state == extended ) && $safe =~ ^[0-9]+$ && $safe -ge $((floor*1048576)) && $age -ge 0 && $age -le $age_limit && $n -gt 0 ]] || die 'PITR coverage, slot margin or archive space outside thresholds'
  exit
fi
unpack() {
  local base=$1 dest=$2
  for item in base.tar pg_wal.tar backup_manifest; do [[ -f $base/$item && ! -L $base/$item ]] || die 'missing or unsafe backup archive'; done
  # Plain physical restores support regular files and directories only. Inspect
  # tar headers before any extraction, including when consuming an off-site copy.
  for archive in "$base/base.tar" "$base/pg_wal.tar"; do
    tar -tf "$archive" | awk '/^\// || /(^|\/)\.\.(\/|$)/ {bad=1} END{exit bad}' || die 'unsafe path in backup tar'
    tar -tvf "$archive" | awk 'substr($0,1,1)!="-" && substr($0,1,1)!="d"{bad=1} END{exit bad}' || die 'archive contains links or special files'
  done
  tar -xf "$base/base.tar" -C "$dest"
  [[ -d $dest/pg_wal && ! -L $dest/pg_wal && ! -s $dest/tablespace_map && ! -e $dest/standby.signal && ! -e $dest/recovery.signal ]] || die 'unsupported tablespace, WAL layout or source recovery configuration'
  tar -xf "$base/pg_wal.tar" -C "$dest/pg_wal"
  cp "$base/backup_manifest" "$dest/backup_manifest"
  pg_verifybackup "$dest" >&2
  [[ $(pg_controldata "$dest" | awk -F: '/^Database system identifier:/{gsub(/[[:space:]]/,"",$2); print $2}') == "$sysid" ]] || die 'backup and source system identifiers differ'
}
if [[ $action == base ]]; then
  source_match; owns_slot; bounded_slot; for cmd in pg_basebackup pg_verifybackup pg_controldata pg_waldump; do version "$cmd"; done
  row=$(slot_state); [[ $row == *'|t|'* && $row == *'|gak_pitr_receivewal' ]] || die 'start the dedicated receiver before taking a base'
  [[ $(sql "SELECT count(*) FROM pg_tablespace WHERE spcname NOT IN ('pg_default','pg_global')") == 0 ]] || die 'external tablespaces require a separate mapped recovery plan'
  estimate=${PITR_BASE_ESTIMATE_MIB:-}
  if [[ -z $estimate ]]; then
    estimate=$(sql "SELECT greatest(1,ceil(sum(pg_database_size(oid))/1048576.0))::bigint FROM pg_database")
  fi
  natural "$estimate" || die 'invalid physical size estimate'
  [[ $(free_mib "$repo") -ge $((min_free + 3*estimate)) ]] || die 'insufficient capacity for base archives, validation copy and WAL reserve'
  stage=$(mktemp -d "$repo/bases/.building-XXXXXXXX"); id="base-$(date -u +%Y%m%dT%H%M%SZ)-${stage##*.building-}"; base_id "$id" || die 'bad base ID'
  checkpoint=${PITR_BASE_CHECKPOINT:-spread}; [[ $checkpoint == spread || $checkpoint == fast ]] || die 'invalid checkpoint policy'
  pg_basebackup --checkpoint="$checkpoint" --no-password --no-slot --format=tar --wal-method=stream --pgdata="$stage" --dbname="$conn application_name=gak_pitr_base" >&2
  items=("$stage"/*); ((${#items[@]} == 3)) || die 'unexpected archives (custom tablespaces unsupported)'
  verify="$stage/.verify"; mkdir -m 700 "$verify"; unpack "$stage" "$verify"
  start=$(sed -nE 's/^START WAL LOCATION: .*\(file ([0-9A-F]{24})\).*/\1/p' "$verify/backup_label")
  valid_wal "$start" || die 'missing base WAL start'
  tli=$(pg_controldata "$verify" | awk -F: '/^Latest checkpoint.s TimeLineID:/{gsub(/[[:space:]]/,"",$2); print $2}')
  [[ $tli =~ ^[1-9][0-9]*$ ]] && [[ $(printf '%08X' "$tli") == "${start:0:8}" ]] || die 'inconsistent base timeline'
  cfg=$(sql "SELECT (pg_control_system()).system_identifier,pg_walfile_name(pg_current_wal_insert_lsn()),to_char(clock_timestamp() AT TIME ZONE 'UTC','YYYY-MM-DD\"T\"HH24:MI:SS.US\"Z\"'),current_setting('max_connections'),current_setting('max_worker_processes'),current_setting('max_locks_per_transaction'),current_setting('max_wal_senders'),current_setting('max_prepared_transactions')")
  IFS='|' read -r endid end completed conns workers locks senders prepared <<< "$cfg"
  valid_wal "$end" && [[ ${end:0:8} == "${start:0:8}" && $endid == "$sysid" ]] || die 'source changed while taking backup'
  printf 'BASE=%s\nSYSTEM_ID=%s\nTIMELINE=%s\nSTART_SEG=%s\nEND_SEG=%s\nCOMPLETED_UTC=%s\nMAX_CONNECTIONS=%s\nWORKERS=%s\nLOCKS=%s\nSENDERS=%s\nPREPARED=%s\n' "$id" "$sysid" "$tli" "$start" "$end" "$completed" "$conns" "$workers" "$locks" "$senders" "$prepared" > "$stage/meta"
  rm -rf -- "$verify"; [[ ! -e $repo/bases/$id ]] || die 'base ID collision'; mv "$stage" "$repo/bases/$id"; printf '%s\n' "$id"; exit
fi

bound; id=$1; base_id "$id" || die 'invalid base ID'
base="$repo/bases/$id"; [[ -d $base && ! -L $base ]] || die 'unknown base'; private_file "$base/meta"
[[ $(field "$base/meta" SYSTEM_ID) == "$sysid" && $(field "$base/meta" BASE) == "$id" ]] || die 'backup ID mismatch'
start=$(field "$base/meta" START_SEG); end=$(field "$base/meta" END_SEG); valid_wal "$start" && valid_wal "$end" && [[ ${start:0:8} == "${end:0:8}" ]] || die 'invalid base segment range'
[[ -f $repo/wal/$end && ! -L $repo/wal/$end ]] || die 'receiver has not sealed the segment covering base completion'
for item in base.tar pg_wal.tar backup_manifest; do [[ -s $base/$item && -f $base/$item && ! -L $base/$item ]] || die 'incomplete base'; done
coverage "$start"
if [[ $action == coverage ]]; then
  printf 'base=%s timeline=%s first=%s complete_segments=%s\n' "$id" "$timeline" "$start" "${#covered_wal[@]}"; exit
fi
if [[ $action == export ]]; then
  # List immutable files only. A concurrently closed segment is picked up on the next export.
  { printf '%s\n' cluster "bases/$id/meta" "bases/$id/base.tar" "bases/$id/pg_wal.tar" "bases/$id/backup_manifest"
    printf 'wal/%s\n' "${covered_wal[@]}"
    for f in "$repo/wal"/*.history; do
      name=${f##*/}; if [[ -f $f && ! -L $f && $name =~ ^[0-9A-F]{8}\.history$ && ! ${name:0:8} > "$timeline" ]]; then printf 'wal/%s\n' "$name"; fi
    done
  } | tar -C "$repo" -cf - -T -
  exit
fi
for cmd in postgres pg_verifybackup pg_controldata pg_waldump; do version "$cmd"; done
[[ $(id -u) != 0 ]] || die 'restore as the intended postgres OS user'
target_time=$2; target=$3
[[ $target_time =~ ^[0-9]{4}-(0[1-9]|1[0-2])-([0-2][0-9]|3[01])T([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9]\.[0-9]{6}Z$ ]] || die 'supply UTC time as YYYY-MM-DDTHH:MM:SS.ffffffZ'
year=$((10#${target_time:0:4})); month=$((10#${target_time:5:2})); day=$((10#${target_time:8:2}))
case "$month" in 2) maxday=28; if ((year % 4 == 0 && (year % 100 != 0 || year % 400 == 0))); then maxday=29; fi;; 4|6|9|11) maxday=30;; *) maxday=31;; esac
((year > 0 && day >= 1 && day <= maxday)) || die 'invalid UTC calendar date'
[[ $target_time > $(field "$base/meta" COMPLETED_UTC) ]] || die 'requested time must follow the selected verified base'
private_dir "$target"; target=$(cd -P "$target" && pwd)
[[ $target != "$repo" && $target != "$repo/"* && $repo != "$target/"* ]] || die 'repository and recovery target must be disjoint'
entries=("$target"/*); ((${#entries[@]} == 0)) || die 'recovery PGDATA must be completely empty'
# Atomic claim before extraction. Keep any partial failure for inspection; never clean or start a target.
marker="$target/.pitr-restore-in-progress"; mkdir "$marker"; entries=("$target"/*); ((${#entries[@]} == 1)) || die 'recovery target changed concurrently'
# pg_verifybackup sees only manifest files, excluding our empty coordination marker.
unpack "$base" "$target"
tli=$(field "$base/meta" TIMELINE); [[ $tli =~ ^[1-9][0-9]*$ ]] || die 'invalid timeline'
for f in postgresql.conf postgresql.auto.conf; do
  if [[ -e $target/$f || -L $target/$f ]]; then mv "$target/$f" "$target/$f.source"; fi
done
server_time=${target_time/T/ }; server_time=${server_time%Z}+00
sock="$target/.pitr-socket"; mkdir -m 700 "$sock"; cp "$here/wal-fetch.sh" "$target/.pitr-wal-fetch"; chmod 700 "$target/.pitr-wal-fetch"
printf 'local all all peer\n' > "$target/.pitr-hba"
{
  printf "listen_addresses=''\nunix_socket_directories='%s'\nhba_file='%s/.pitr-hba'\narchive_mode=off\nhot_standby=on\n" "$sock" "$target"
  printf "restore_command='/bin/sh %s/.pitr-wal-fetch %s/wal %%f %%p'\nrecovery_target_time='%s'\nrecovery_target_timeline='%s'\nrecovery_target_inclusive=on\nrecovery_target_action=pause\n" "$target" "$repo" "$server_time" "$tli"
  for item in MAX_CONNECTIONS:max_connections WORKERS:max_worker_processes LOCKS:max_locks_per_transaction SENDERS:max_wal_senders PREPARED:max_prepared_transactions; do
    val=$(field "$base/meta" "${item%%:*}"); [[ $val =~ ^[0-9]+$ ]] || die 'invalid stored server setting'; printf '%s=%s\n' "${item#*:}" "$val"
  done
} > "$target/postgresql.conf"
touch "$target/postgresql.auto.conf" "$target/recovery.signal"; rmdir "$marker"
printf 'Prepared isolated recovery to %s; start only this directory and verify paused recovery and business rows.\n' "$target_time"
