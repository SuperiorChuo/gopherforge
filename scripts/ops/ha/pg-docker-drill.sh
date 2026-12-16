#!/usr/bin/env bash
# Isolated PG18/pgvector rehearsal. Uses only newly labelled containers/network/volumes.
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd -P)
image=${PGHA_DRILL_IMAGE:-pgvector/pgvector:0.8.7-pg18}
wait_for=${PGHA_DRILL_WAIT_SECONDS:-300}
[[ $wait_for =~ ^[1-9][0-9]{0,3}$ ]] || { echo 'invalid drill timeout' >&2; exit 1; }
docker image inspect "$image" >/dev/null
# Pin the local image ID across all operations: iteration neither pulls nor retags.
image=$(docker image inspect --format '{{.Id}}' "$image")
run_id=$(od -An -N9 -tx1 /dev/urandom | tr -d ' \n')
prefix="gak-pgha-drill-$run_id"; label=io.gak.pg-ha-drill
p="$prefix-primary"; s="$prefix-standby"; net="$prefix-net"
pv="$prefix-pg1"; sv="$prefix-pg2"; sec="$prefix-keys"; data=/var/lib/postgresql/18/docker
check_label() {
  [[ $(docker "$1" inspect --format "{{index .Labels \"$label\"}}" "$2" 2>/dev/null) == "$run_id" ]]
}
cleanup() {
  local rc=$? name
  trap - EXIT
  set +e
  for name in "$s" "$p" "$prefix-init" "$prefix-prepare"; do
    if [[ $(docker container inspect --format "{{index .Config.Labels \"$label\"}}" "$name" 2>/dev/null) == "$run_id" ]]; then
      docker rm -f -v "$name" >/dev/null || rc=1
    fi
  done
  for name in "$sv" "$pv" "$sec"; do
    if check_label volume "$name"; then docker volume rm "$name" >/dev/null || rc=1; fi
  done
  if check_label network "$net"; then docker network rm "$net" >/dev/null || rc=1; fi
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
for volume in "$pv" "$sv" "$sec"; do
  if docker volume inspect "$volume" >/dev/null 2>&1; then echo 'drill name already in use' >&2; exit 1; fi
  docker volume create --label "$label=$run_id" "$volume" >/dev/null
done
docker network create --internal --label "$label=$run_id" "$net" >/dev/null
cidr=$(docker network inspect --format '{{(index .IPAM.Config 0).Subnet}}' "$net")
[[ $cidr =~ ^[0-9.]+/[0-9]+$ ]] || { echo 'expected private IPv4 Docker network' >&2; exit 1; }
base=(--pull=never --label "$label=$run_id" --network "$net" --cpus 0.5 --memory 640m)
script_mount=(--mount "type=bind,src=$here/pg-standby.sh,dst=/opt/pg-standby.sh,readonly")
envs=(-e "PGDATA=$data" -e PGHA_SOURCE_HOST=primary -e PGHA_REPL_USER=gak_drill_stream -e PGHA_SSLMODE=disable -e PGPASSFILE=/run/pg-ha/standby.pass)
# Secrets originate in an isolated volume, never in controller arguments or Docker env.
docker run --rm "${base[@]}" --name "$prefix-prepare" --user root -v "$sec:/run/pg-ha" -v "$sv:/standby" --entrypoint bash "$image" -ceu '
  umask 077
  test -z "$(ls -A /standby)" && test -z "$(ls -A /run/pg-ha)"
  od -An -N32 -tx1 /dev/urandom | tr -d " \n" > /run/pg-ha/admin
  od -An -N32 -tx1 /dev/urandom | tr -d " \n" > /run/pg-ha/stream
  { printf "primary:5432:*:gak_drill_stream:"; cat /run/pg-ha/stream; printf "\n"; } > /run/pg-ha/standby.pass
  chown postgres:postgres /standby /run/pg-ha /run/pg-ha/*
  chmod 700 /standby /run/pg-ha
'
docker run -d "${base[@]}" --name "$p" --network-alias primary -v "$pv:$data" -v "$sec:/run/pg-ha:ro" \
  -e "PGDATA=$data" -e POSTGRES_PASSWORD_FILE=/run/pg-ha/admin -e 'POSTGRES_INITDB_ARGS=--auth-local=peer --auth-host=scram-sha-256' "$image" \
  postgres -c max_connections=300 -c shared_buffers=32MB -c shared_preload_libraries=pg_stat_statements >/dev/null
sql() { docker exec --user postgres "$1" psql -X -w -qAt -v ON_ERROR_STOP=1 -U postgres -d postgres -c "$2"; }
until_sql() {
  local end=$((SECONDS+wait_for))
  while ((SECONDS < end)); do
    if [[ $(sql "$1" "$2" 2>/dev/null) == "$3" ]]; then return; fi
    sleep 2
  done
  printf 'timeout waiting for isolated %s\n' "$1" >&2; exit 1
}
# Distinguish final PID 1 postmaster from entrypoint's temporary bootstrap server.
end=$((SECONDS+wait_for))
until [[ $(docker exec "$p" cat /proc/1/comm 2>/dev/null) == postgres ]] && [[ $(sql "$p" 'SELECT 1' 2>/dev/null) == 1 ]]; do
  (( SECONDS < end )) || { echo 'isolated primary startup timed out' >&2; exit 1; }; sleep 2
done
docker exec --user postgres -i "$p" psql -X -w -q -v ON_ERROR_STOP=1 -U postgres -d postgres <<'SQL'
DO $bootstrap$
BEGIN
  EXECUTE format('CREATE ROLE gak_drill_stream LOGIN REPLICATION PASSWORD %L',pg_read_file('/run/pg-ha/stream'));
END $bootstrap$;
GRANT EXECUTE ON FUNCTION pg_control_system() TO gak_drill_stream;
CREATE EXTENSION vector;
CREATE TABLE pg_ha_probe (id integer PRIMARY KEY, embedding vector(2));
SQL
docker exec --user postgres "$p" bash -ceu 'printf "host replication gak_drill_stream %s scram-sha-256\n" "$1" >> "$PGDATA/pg_hba.conf"' bash "$cidr"
[[ $(sql "$p" 'SELECT pg_reload_conf()') == t ]]
docker run --rm "${base[@]}" --name "$prefix-init" --user postgres "${script_mount[@]}" "${envs[@]}" \
  -v "$sv:$data" -v "$sec:/run/pg-ha:ro" --entrypoint bash "$image" /opt/pg-standby.sh init
docker run -d "${base[@]}" --name "$s" "${script_mount[@]}" "${envs[@]}" \
  -v "$sv:$data" -v "$sec:/run/pg-ha" "$image" postgres -c shared_buffers=32MB -c shared_preload_libraries=pg_stat_statements >/dev/null
until_sql "$s" 'SELECT pg_is_in_recovery()' t
sql "$p" "INSERT INTO pg_ha_probe VALUES (1,'[3,4]')"
until_sql "$s" "SELECT count(*) FROM pg_ha_probe WHERE embedding='[3,4]'::vector" 1
until_sql "$s" "SELECT status FROM pg_stat_wal_receiver" streaming
[[ $(sql "$s" 'SHOW max_connections') == 300 ]]
docker exec --user postgres "$s" bash /opt/pg-standby.sh status
if sql "$s" "INSERT INTO pg_ha_probe VALUES (2,'[0,1]')" >/dev/null 2>&1; then echo 'standby accepted a write' >&2; exit 1; fi
docker exec --user postgres "$s" bash -ceu 'umask 077; bash /opt/pg-standby.sh source-position > /run/pg-ha/fence'
promote() { docker exec --user postgres -e "PGHA_FENCE_FILE=/run/pg-ha/$1" "$s" bash /opt/pg-standby.sh promote; }
if promote fence >/dev/null 2>&1; then echo 'accepted incomplete fence' >&2; exit 1; fi
# Deliberately fabricated drill-only receipt: a reachable upstream must veto it.
docker exec --user postgres "$s" bash -ceu 'umask 077; cp /run/pg-ha/fence /run/pg-ha/false-fence
printf "WRITES_QUIESCED=yes\nOLD_PRIMARY_FENCED=yes\nFENCE_REFERENCE=drill-still-alive\n" >> /run/pg-ha/false-fence'
if promote false-fence >/dev/null 2>&1; then echo 'accepted live primary' >&2; exit 1; fi
docker stop --time 90 "$p" >/dev/null
[[ $(docker container inspect --format '{{.State.Running}}' "$p") == false ]]
docker exec --user postgres "$s" bash -ceu 'printf "WRITES_QUIESCED=yes\nOLD_PRIMARY_FENCED=yes\nFENCE_REFERENCE=%s\n" "$1" >> /run/pg-ha/fence
umask 077; sed "s/^REQUIRED_LSN=.*/REQUIRED_LSN=FFFFFFFF\\/FFFFFFFE/" /run/pg-ha/fence > /run/pg-ha/ahead' bash "$p"
until_sql "$s" 'SELECT count(*) FROM pg_stat_wal_receiver' 0
if promote ahead >/dev/null 2>&1; then echo 'accepted unreplayed LSN' >&2; exit 1; fi
promote fence
sql "$s" "INSERT INTO pg_ha_probe VALUES (2,'[0,1]')"
[[ $(sql "$s" 'SELECT count(*) FROM pg_ha_probe') == 2 ]]
echo 'PASS: PG18/pgvector physical replication, protected promotion and post-promotion writes verified in isolated containers'
