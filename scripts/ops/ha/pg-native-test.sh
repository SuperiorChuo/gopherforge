#!/usr/bin/env bash
# Disposable localhost integration for an installed PostgreSQL server and clients.
set -euo pipefail
umask 077
script=$(cd "$(dirname "$0")" && pwd -P)/pg-standby.sh
root=$(mktemp -d /tmp/gak-pgha-drill.XXXXXXXX); root=$(cd "$root" && pwd -P)
primary=$root/primary; standby=$root/standby; sock=$root/s
mkdir -m 700 "$standby" "$sock"
finish() {
  for d in "$standby" "$primary"; do
    if [[ -s $d/postmaster.pid ]]; then pg_ctl -D "$d" -m immediate -w stop >/dev/null || return 1; fi
  done
  rm -rf -- "$root"
}
trap finish EXIT
# Port pairs are dynamically allocated; pg_ctl fails if a listener races us.
ports=$(python3 -c 'import socket; s=[socket.socket(),socket.socket()]; [v.bind(("127.0.0.1",0)) for v in s];print(*(v.getsockname()[1] for v in s))')
read -r sport tport <<< "$ports"
printf '127.0.0.1:%s:*:fixture:%s\n' "$sport" "$(openssl rand -hex 32)" > "$root/pass"
cut -d: -f5 "$root/pass" > "$root/init-password"
initdb -A scram-sha-256 -U fixture --pwfile="$root/init-password" --no-locale -E UTF8 -D "$primary" >/dev/null
pg_ctl -l "$root/p.log" -D "$primary" -o "-p $sport -k $sock -c listen_addresses=127.0.0.1 -c max_connections=300" -w start >/dev/null
export PGDATA="$standby" PGHA_DRILL_ROOT="$root" PGHA_SOURCE_HOST=127.0.0.1 PGHA_SOURCE_PORT="$sport" PGHA_SSLMODE=disable
export PGHA_REPL_USER=gak_native_stream PGHA_LOCAL_SOCKET="$sock" PGHA_LOCAL_PORT="$tport" PGHA_LOCAL_USER=fixture PGPASSFILE="$root/pass"
# The same passfile is mounted/read by the receiver and local status client.
sed -n "s#^127.0.0.1:$sport:#$sock:$tport:#p" "$root/pass" >> "$root/local-pass"
cat "$root/local-pass" >> "$root/pass"
sql() { psql -X -w -qAt -v ON_ERROR_STOP=1 -h 127.0.0.1 -p "$sport" -U fixture -d postgres -c "$1"; }
local_sql() { psql -X -w -qAt -v ON_ERROR_STOP=1 -h "$sock" -p "$tport" -U fixture -d postgres -c "$1"; }
refuse() {
  if "$@" >/dev/null 2>&1; then echo 'expected operation to be refused' >&2; exit 1; fi
}

openssl rand -hex 32 > "$root/stream-password"
{ printf '127.0.0.1:%s:*:gak_native_stream:' "$sport"; cat "$root/stream-password"; } >> "$root/pass"
# Only the native self-check needs SHOW data_directory for both private clusters.
sql "DO \$setup\$ BEGIN EXECUTE format('CREATE ROLE gak_native_stream LOGIN REPLICATION PASSWORD %L',trim(trailing E'\\n' from pg_read_file('$root/stream-password'))); END \$setup\$;
 GRANT EXECUTE ON FUNCTION pg_control_system() TO gak_native_stream; GRANT pg_read_all_settings TO gak_native_stream;" >/dev/null
touch "$standby/untouched"; refuse "$script" init; [[ -f $standby/untouched ]]; rm "$standby/untouched"
refuse env -u PGHA_DRILL_ROOT "$script" init
refuse env PGDATA="$primary" "$script" init
sql 'CREATE TABLE ha_probe (id integer primary key)' >/dev/null
"$script" init
refuse "$script" init
pg_ctl -l "$root/s.log" -D "$standby" -o "-p $tport -k $sock -c listen_addresses=''" -w start >/dev/null
sql 'INSERT INTO ha_probe VALUES (1)'
seen=
for ((i=0;i<90;i++)); do
  seen=$(local_sql 'SELECT count(*) FROM ha_probe'); [[ $seen == 1 ]] && break; sleep 1
done
[[ $seen == 1 && $(local_sql 'SHOW max_connections') == 300 ]]
"$script" status
refuse local_sql 'INSERT INTO ha_probe VALUES (2)'
export PGHA_FENCE_FILE="$root/fence"
"$script" source-position > "$PGHA_FENCE_FILE"
refuse "$script" promote
printf 'WRITES_QUIESCED=yes\nOLD_PRIMARY_FENCED=yes\nFENCE_REFERENCE=fixture-stop\n' >> "$PGHA_FENCE_FILE"
refuse "$script" promote
pg_ctl -D "$primary" -m fast -w stop >/dev/null
for ((i=0;i<60;i++)); do
  [[ $(local_sql 'select count(*) from pg_stat_wal_receiver') == 0 ]] && break; sleep 1
done
sed 's/^REQUIRED_LSN=.*/REQUIRED_LSN=FFFFFFFF\/FFFFFFFE/' "$PGHA_FENCE_FILE" > "$root/ahead"
refuse env PGHA_FENCE_FILE="$root/ahead" "$script" promote
"$script" promote
local_sql 'INSERT INTO ha_probe VALUES (2)'
[[ $(local_sql 'SELECT count(*) FROM ha_probe') == 2 ]]
echo 'PASS: stream, read-only state, recovery settings, future LSN and live-primary refusals, fenced promotion, writable new primary'
