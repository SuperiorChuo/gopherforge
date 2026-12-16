#!/usr/bin/env bash
# Dedicated container, no network, no host ports, a new uniquely labelled volume.
set -euo pipefail
here=$(cd -P "$(dirname "$0")" && pwd)
image=$(docker image inspect "${PITR_DRILL_IMAGE:-pgvector/pgvector:0.8.7-pg18}" --format '{{.Id}}')
id=$(od -An -N10 -tx1 /dev/urandom | tr -d ' \n')
label=io.gak.pg-pitr-drill; name=gak-pitr-drill-$id; vol=$name-data
if docker volume inspect "$vol" >/dev/null 2>&1 || docker container inspect "$name" >/dev/null 2>&1; then echo 'unique name already in use' >&2; exit 1; fi
clean() {
  local rc=$?; trap - EXIT; set +e
  if [[ $(docker container inspect --format "{{index .Config.Labels \"$label\"}}" "$name" 2>/dev/null) == "$id" ]]; then docker rm -fv "$name" >/dev/null || rc=1; fi
  if [[ $(docker volume inspect --format "{{index .Labels \"$label\"}}" "$vol" 2>/dev/null) == "$id" ]]; then docker volume rm "$vol" >/dev/null || rc=1; fi
  exit "$rc"
}
trap clean EXIT; trap 'exit 143' TERM; trap 'exit 130' INT
docker volume create --label "$label=$id" "$vol" >/dev/null
docker run --name "$name" --rm --pull=never --label "$label=$id" --network none --memory 768m --cpus 0.75 \
 --mount "type=bind,src=$here,dst=/opt/pitr,readonly" -v "$vol:/scratch" -e PITR_DRILL_TMP=/scratch \
 -e PITR_DRILL_PORT=5437 -e PITR_DRILL_VECTOR=1 --entrypoint bash "$image" -ceu '
  test -z "$(ls -A /scratch)"; chown postgres:postgres /scratch && chmod 700 /scratch
  exec gosu postgres bash /opt/pitr/drill.sh
'
