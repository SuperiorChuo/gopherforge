#!/usr/bin/env bash
# Linux-only, disposable PostgreSQL test. Required bundle entries are listed below.
# No host ports, no host database mounts, no development database credentials.
set -euo pipefail
[[ "$(uname -s)" == Linux ]] || { echo 'Run on an isolated Linux Docker host, not macOS.' >&2; exit 2; }
BUNDLE="$(cd "${1:?usage: test-public-upgrade.sh BUNDLE}" && pwd)"
for required in migrate migration-rehearsal menu-seed-tests v080-menu-seed-tests public-menus-fixture.sql migrations v070 public-main v080 bundle-receipt.json; do
  [[ -e "$BUNDLE/$required" ]] || { echo "Missing bundle entry: $required" >&2; exit 2; }
done
# Fail before starting Docker if the bundle is incomplete or its inputs drifted.
python3 -I - "$BUNDLE" "$0" <<'PY'
import hashlib, json, pathlib, sys
root = pathlib.Path(sys.argv[1])
receipt = json.loads((root / 'bundle-receipt.json').read_text())
assert receipt['status'] == 'complete'
assert receipt['go_version'].split()[2] == 'go1.27.5'
assert receipt['baselines']['v070']['commit'] == 'f67b8e839327f08565f7ef953eefd39c08a8627f'
assert receipt['baselines']['public-main']['commit'] == '26118eae783e12a3d9f5f24bcae9908a5eaaedcc'
assert receipt['baselines']['v080']['commit'] == '93bcedb456e5d2c13c36d83747ee93e503928bce'
assert receipt['v080_prepare']['production_commit'] == receipt['baselines']['v080']['commit']
assert receipt['baselines']['v080']['sql_count'] == 84
assert receipt['candidate_migration_tip'] == 116
required = {'migrate', 'migration-rehearsal', 'menu-seed-tests', 'v080-menu-seed-tests',
            'public-menus-fixture.sql', 'test-public-upgrade.sh'}
assert required <= receipt['artifacts'].keys()
assert hashlib.sha256(pathlib.Path(sys.argv[2]).read_bytes()).hexdigest() == receipt['artifacts']['test-public-upgrade.sh']['sha256']
for name, expected in receipt['artifacts'].items():
    path = root / name
    assert not path.is_symlink() and path.resolve().is_relative_to(root.resolve()), name
    assert hashlib.sha256(path.read_bytes()).hexdigest() == expected['sha256'], name
for directory in ('migrations', 'v070', 'public-main', 'v080'):
    actual = {p.relative_to(root).as_posix() for p in (root / directory).rglob('*') if p.is_file()}
    recorded = {p for p in receipt['artifacts'] if p.startswith(directory + '/')}
    assert actual == recorded, directory
print('PASS: bundle artifact hashes; candidate HEAD/tree/dirty and input snapshot:',
      json.dumps(receipt['candidate'], sort_keys=True))
print('Bundle receipt SHA-256:', hashlib.sha256((root / 'bundle-receipt.json').read_bytes()).hexdigest())
PY
TMP="$(mktemp -d /tmp/gopherforge-upgrade.XXXXXXXX)"
CID=''
cleanup() {
  local code=$?
  if [[ -n "$CID" ]]; then
    if ((code != 0)); then docker logs "$CID" || true; fi
    docker rm -f "$CID" >/dev/null || code=1
    echo 'CLEANUP: isolated database container removed'
  fi
  rm -rf -- "$TMP"
  exit "$code"
}
trap cleanup EXIT
IMAGE="$(docker image inspect "${POSTGRES_IMAGE:-pgvector/pgvector:0.8.7-pg18}" --format '{{.Id}}')"
echo "PostgreSQL image: $IMAGE"
CID="$(docker run -d --rm --network none --memory 768m --cpus 2 --pids-limit 128 \
  --tmpfs /var/lib/postgresql:rw --label gopherforge.test=public-upgrade \
  -e PGDATA=/var/lib/postgresql/test-data -e POSTGRES_PASSWORD=isolated-test-only "$IMAGE")"
# The image's temporary initialization server accepts Unix sockets before it
# restarts. Probe TCP so readiness means the final database server is available.
for ((i=0; i<60; i++)); do
  if docker exec "$CID" pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1; then break; fi
  sleep 1
done
docker exec "$CID" pg_isready -h 127.0.0.1 -U postgres
docker exec "$CID" mkdir /release
docker cp "$BUNDLE/migrate" "$CID:/release/migrate"
docker cp "$BUNDLE/migration-rehearsal" "$CID:/release/migration-rehearsal"
docker cp "$BUNDLE/menu-seed-tests" "$CID:/release/menu-seed-tests"
docker cp "$BUNDLE/v080-menu-seed-tests" "$CID:/release/v080-menu-seed-tests"
for path in migrations v070 public-main v080; do docker cp "$BUNDLE/$path" "$CID:/release/$path"; done
printf '%s\n' 'app:' '  env: test' 'database:' '  driver: postgres' '  host: 127.0.0.1' \
  '  port: 5432' '  user: postgres' '  password: isolated-test-only' '  sslmode: disable' \
  'upload:' '  storage_type: local' > "$TMP/config.yaml"
docker cp "$TMP/config.yaml" "$CID:/release/config.yaml"
run_migration() {
  docker exec -e DB_NAME="$1" "$CID" /release/migrate -config /release/config.yaml -dir "/release/$2" "${3:-up}"
}
sql() { docker exec -i "$CID" psql -X -v ON_ERROR_STOP=1 -U postgres -d "$1"; }
data_digest() {
  # PostgreSQL 18 adds randomized psql restrict keys; omit only these non-data lines.
  docker exec "$CID" pg_dump -U postgres --data-only "$1" | grep -vE '^\\(un)?restrict ' | sha256sum
}
v080_menu() {
  local binary=menu-seed-tests
  if [[ "$1" == prepare ]]; then binary=v080-menu-seed-tests; fi
  docker exec -e GAK_RELEASE_TEST_CONFIRM=isolated-release-database \
    -e 'GAK_RELEASE_TEST_DSN=host=127.0.0.1 port=5432 user=postgres password=isolated-test-only dbname=v080 sslmode=disable' \
    -e "GAK_RELEASE_V080_PHASE=$1" "$CID" "/release/$binary" \
    -test.run '^TestReleaseV080MenuUpgradePostgres$' -test.v -test.timeout 90s
}
prepare_v080_data() {
  sql v080 <<'SQL'
-- All business objects below already exist in the fixed v0.8.0 migrations.
-- No legacy menu fixture, fabricated BPM schema or ID 122 insertion is used.
INSERT INTO public.tenants(id,code,name) VALUES (99001,'release-v080-tenant','V080 tenant');
INSERT INTO public.users(id,tenant_id,username,password,nickname) VALUES (99001,99001,'release-v080-user','test-only-v080','preserve-v080');
INSERT INTO public.roles(id,tenant_id,name,code) VALUES (99001,99001,'V080 role','release-v080-role');
INSERT INTO public.user_roles(id,user_id,role_id) VALUES (99001,99001,99001);
INSERT INTO public.permissions(id,name,code,type) VALUES (99001,'V080 permission','release:v080',2);
INSERT INTO public.role_permissions(id,role_id,permission_id) VALUES (99001,99001,99001);
INSERT INTO public.menus(id,name,title,path) VALUES (99001,'release-v080-custom','Preserve custom v080','/release-v080-custom');
INSERT INTO public.menu_permissions(id,menu_id,permission_id) VALUES (99001,99001,99001);
INSERT INTO ai_svc.ai_conversations(id,tenant_id,user_id,title) VALUES (99001,99001,99001,'preserve-v080-conversation');
INSERT INTO ai_svc.ai_messages(id,conversation_id,role,content) VALUES (99001,99001,'user','preserve-v080-message');
INSERT INTO monitor_svc.ops_task_runs(id,run_id,task_key,service,status,started_at,message)
VALUES (99001,'release-v080-history','release.v080','monitor','succeeded',NOW(),'preserve-v080-task');
INSERT INTO monitor_svc.monitor_alert_rules(id,name,metric,operator,threshold)
VALUES (99001,'release-v080-rule','system.cpu.used_percent','gt',80);
INSERT INTO monitor_svc.monitor_alert_events(id,rule_id,rule_name,metric,severity,status,value,threshold,message,notify_status)
VALUES (99001,99001,'release-v080-rule','system.cpu.used_percent','warning','firing',90,80,'preserve-v080-event','failed');
SELECT setval(pg_get_serial_sequence('public.menus','id'),200000,true);
INSERT INTO public.menus(name,title,path) VALUES ('v080-deleted-menu','deleted','/v080-deleted-menu');
DELETE FROM public.menus WHERE name='v080-deleted-menu';
SELECT setval(pg_get_serial_sequence('ai_svc.ai_conversations','id'),240000,true);
INSERT INTO ai_svc.ai_conversations(tenant_id,user_id,title) VALUES (99001,99001,'v080-deleted-conversation');
DELETE FROM ai_svc.ai_conversations WHERE title='v080-deleted-conversation';
SELECT setval(pg_get_serial_sequence('monitor_svc.ops_task_runs','id'),230000,true);
INSERT INTO monitor_svc.ops_task_runs(run_id,task_key,service,status,started_at)
VALUES ('v080-deleted-task','release.v080','monitor','succeeded',NOW());
DELETE FROM monitor_svc.ops_task_runs WHERE run_id='v080-deleted-task';
-- The published LIKE copy shares the public sequence without owning it.
-- Resolve the live default dependency; pg_get_serial_sequence on the copy is NULL.
DO $$ DECLARE sequence_oid REGCLASS; consumed_id BIGINT; BEGIN
  SELECT seq.oid::regclass INTO STRICT sequence_oid
  FROM pg_attrdef def
  JOIN pg_attribute col ON col.attrelid=def.adrelid AND col.attnum=def.adnum
  JOIN pg_depend dep ON dep.classid='pg_attrdef'::regclass AND dep.objid=def.oid
                    AND dep.refclassid='pg_class'::regclass
  JOIN pg_class seq ON seq.oid=dep.refobjid AND seq.relkind='S'
  WHERE def.adrelid='monitor_svc.monitor_metric_samples'::regclass AND col.attname='id';
  IF sequence_oid IS DISTINCT FROM pg_get_serial_sequence('public.monitor_metric_samples','id')::regclass THEN
    RAISE EXCEPTION 'v080 metric fixture must use the preserved shared public sequence';
  END IF;
  PERFORM setval(sequence_oid,220000,true);
  INSERT INTO monitor_svc.monitor_metric_samples(category,metric,value)
  VALUES ('test','v080-deleted-metric',1) RETURNING id INTO consumed_id;
  IF consumed_id<>220001 THEN
    RAISE EXCEPTION 'v080 metric fixture did not consume the intended high-water ID';
  END IF;
  DELETE FROM monitor_svc.monitor_metric_samples WHERE id=consumed_id;
END $$;
CREATE SCHEMA release_probe;
CREATE TABLE release_probe.v080_menu_links(menu_id BIGINT REFERENCES public.menus(id));
INSERT INTO release_probe.v080_menu_links VALUES (99001);
INSERT INTO release_probe.v080_menu_links SELECT id FROM public.menus WHERE name='bpm' AND path='/bpm';
CREATE TABLE release_probe.v080_menus AS SELECT * FROM public.menus;
CREATE TABLE release_probe.v080_menu_permissions AS SELECT * FROM public.menu_permissions;
CREATE TABLE release_probe.v080_rows(relation TEXT PRIMARY KEY, original JSONB NOT NULL);
CREATE TABLE release_probe.v080_identities(relation TEXT PRIMARY KEY, table_oid OID NOT NULL);
DO $$ DECLARE relation TEXT; original JSONB; BEGIN
  FOREACH relation IN ARRAY ARRAY['public.tenants','public.users','public.roles','public.user_roles',
    'public.permissions','public.role_permissions','public.menus','public.menu_permissions',
    'ai_svc.ai_conversations','ai_svc.ai_messages','monitor_svc.ops_task_runs',
    'monitor_svc.monitor_alert_rules','monitor_svc.monitor_alert_events'] LOOP
    EXECUTE format('SELECT to_jsonb(t) FROM %s t WHERE id=99001',relation::regclass) INTO original;
    INSERT INTO release_probe.v080_rows VALUES (relation,original);
    INSERT INTO release_probe.v080_identities VALUES (relation,to_regclass(relation)::oid);
  END LOOP;
END $$;
CREATE TABLE release_probe.v080_fks AS
SELECT oid,conrelid,confrelid,pg_get_constraintdef(oid) AS definition FROM pg_constraint
WHERE contype='f' AND conrelid IN ('ai_svc.ai_messages'::regclass,'release_probe.v080_menu_links'::regclass);
SQL
}
verify_v080_data() {
  sql v080 <<'SQL'
DO $$ DECLARE saved RECORD; actual JSONB; next_id BIGINT; BEGIN
  FOR saved IN SELECT * FROM release_probe.v080_rows LOOP
    EXECUTE format('SELECT to_jsonb(t) FROM %s t WHERE id=99001',saved.relation::regclass) INTO actual;
    -- New alert delivery columns are permitted; every original column must survive.
    IF actual IS NULL OR NOT actual @> saved.original THEN
      RAISE EXCEPTION 'v080 sentinel changed: %',saved.relation;
    END IF;
  END LOOP;
  IF EXISTS (SELECT 1 FROM release_probe.v080_identities WHERE table_oid IS DISTINCT FROM to_regclass(relation)::oid) THEN
    RAISE EXCEPTION 'v080 table OID changed';
  END IF;
  IF (SELECT COUNT(*) FROM release_probe.v080_fks) < 2 OR EXISTS (
    SELECT 1 FROM release_probe.v080_fks old LEFT JOIN pg_constraint now ON now.oid=old.oid
    WHERE now.oid IS NULL OR now.conrelid<>old.conrelid OR now.confrelid<>old.confrelid
      OR pg_get_constraintdef(now.oid)<>old.definition) THEN
    RAISE EXCEPTION 'v080 foreign key identity changed';
  END IF;
  BEGIN
    INSERT INTO ai_svc.ai_messages(conversation_id,role,content) VALUES (-1,'user','must fail');
    RAISE EXCEPTION 'v080 AI foreign key lost';
  EXCEPTION WHEN foreign_key_violation THEN NULL;
  END;
  IF NOT EXISTS (SELECT 1 FROM monitor_svc.monitor_alert_events WHERE id=99001
    AND next_notify_at IS NULL AND notify_attempts=0 AND detached_rule_id IS NULL
    AND notify_channels='[]' AND delivered_channels='[]') THEN
    RAISE EXCEPTION 'v080 historical alert was scheduled for replay or lost defaults';
  END IF;
  IF to_regclass('public.gateway_revisions') IS NULL OR NOT EXISTS (SELECT 1 FROM public.gateway_state WHERE id=1) THEN
    RAISE EXCEPTION 'gateway governance not installed';
  END IF;
  INSERT INTO public.menus(name,title,path) VALUES ('v080-after-menu','after','/v080-after-menu') RETURNING id INTO next_id;
  IF next_id<=200001 THEN RAISE EXCEPTION 'v080 menu sequence rewound'; END IF;
  INSERT INTO ai_svc.ai_conversations(tenant_id,user_id,title) VALUES (99001,99001,'v080-after-conversation') RETURNING id INTO next_id;
  IF next_id<=240001 THEN RAISE EXCEPTION 'v080 AI sequence rewound'; END IF;
  INSERT INTO monitor_svc.ops_task_runs(run_id,task_key,service,status,started_at)
  VALUES ('v080-after-task','release.v080','monitor','succeeded',NOW()) RETURNING id INTO next_id;
  IF next_id<=230001 THEN RAISE EXCEPTION 'v080 task sequence rewound'; END IF;
  INSERT INTO monitor_svc.monitor_metric_samples(category,metric,value) VALUES ('test','v080-after-metric',1) RETURNING id INTO next_id;
  IF next_id<=220001 THEN RAISE EXCEPTION 'v080 shared metric sequence rewound'; END IF;
END $$;
SQL
}
for route in fresh v070 public_main v080; do
  echo "=== upgrade route: $route ==="
  docker exec "$CID" createdb -U postgres "$route"
  if [[ "$route" == v080 ]]; then
    run_migration "$route" v080
    v080_menu prepare
    prepare_v080_data
  elif [[ "$route" != fresh ]]; then
    baseline="${route//_/-}"
    run_migration "$route" "$baseline"
    sql "$route" < "$BUNDLE/public-menus-fixture.sql"
    sql "$route" <<'SQL'
INSERT INTO tenants (id,code,name) VALUES (99001,'release-tenant','Release sentinel');
INSERT INTO users (id,tenant_id,username,password,nickname) VALUES (99001,99001,'release-user','test-only-sentinel','preserve-me');
INSERT INTO roles (id,tenant_id,name,code) VALUES (99001,99001,'Release role','release-role');
INSERT INTO permissions (id,name,code,type) VALUES (99001,'Custom permission','release:custom',2);
INSERT INTO role_permissions (role_id,permission_id) VALUES (99001,99001);
INSERT INTO menus (id,name,title,path) VALUES (99001,'CustomMenu','Custom menu','/release-custom');
INSERT INTO ops_task_runs (id,run_id,task_key,service,status,started_at,message) VALUES (99001,'release-history','release.task','monitor','succeeded',NOW(),'preserve-task-history');
-- Minimal relational fixtures exercise ownership/FK preservation, not service AutoMigrate acceptance.
CREATE TABLE bpm_process_definition(id BIGSERIAL PRIMARY KEY, tenant_id BIGINT NOT NULL, name TEXT NOT NULL);
CREATE TABLE bpm_process_instance(id BIGSERIAL PRIMARY KEY, definition_id BIGINT REFERENCES bpm_process_definition(id));
INSERT INTO bpm_process_definition(id,tenant_id,name) VALUES (99001,99001,'preserve-definition');
INSERT INTO bpm_process_instance(id,definition_id) VALUES (99001,99001);
-- Consume then delete higher IDs: MAX(id) alone must never rewind any allocator.
SELECT setval(pg_get_serial_sequence('menus','id'), 200000, true);
INSERT INTO menus(name,title,path) VALUES ('release-deleted-menu','deleted','/release-deleted');
DELETE FROM menus WHERE name='release-deleted-menu';
SELECT setval(pg_get_serial_sequence('bpm_process_definition','id'), 210000, true);
INSERT INTO bpm_process_definition(tenant_id,name) VALUES (99001,'release-deleted-definition');
DELETE FROM bpm_process_definition WHERE name='release-deleted-definition';
SELECT setval(pg_get_serial_sequence('public.monitor_metric_samples','id'), 220000, true);
INSERT INTO public.monitor_metric_samples(category,metric,value) VALUES ('test','release-deleted-metric',1);
DELETE FROM public.monitor_metric_samples WHERE metric='release-deleted-metric';
SELECT setval(pg_get_serial_sequence('ops_task_runs','id'), 230000, true);
INSERT INTO ops_task_runs(run_id,task_key,service,status,started_at) VALUES ('release-deleted-task','release.task','monitor','succeeded',NOW());
DELETE FROM ops_task_runs WHERE run_id='release-deleted-task';
-- Missing default with an existing unowned repaired sequence must preserve that high-water too.
CREATE TABLE bpm_task(id BIGINT PRIMARY KEY);
INSERT INTO bpm_task VALUES (99001);
CREATE SCHEMA IF NOT EXISTS bpm_svc;
CREATE SEQUENCE bpm_svc.bpm_task_id_seq_repaired;
SELECT setval('bpm_svc.bpm_task_id_seq_repaired', 260000, true);
CREATE SCHEMA release_probe;
CREATE TABLE release_probe.identities AS SELECT 'public.ops_task_runs'::regclass::oid AS task_oid, 'public.bpm_process_definition'::regclass::oid AS definition_oid;
SQL
  fi
  run_migration "$route" migrations
  before_repeat="$(data_digest "$route")"
  run_migration "$route" migrations
  [[ "$before_repeat" == "$(data_digest "$route")" ]] || { echo 'Repeated up changed data, sequences or migration ledger' >&2; exit 1; }
  sql "$route" <<'SQL'
DO $$ BEGIN
  IF (SELECT MAX(version_id) FROM goose_db_version WHERE is_applied) <> 116 THEN
    RAISE EXCEPTION 'wrong migration head';
  END IF;
  IF to_regclass('ai_svc.agent_definitions') IS NULL OR to_regclass('monitor_svc.ops_task_runs') IS NULL THEN
    RAISE EXCEPTION 'missing full-product tables';
  END IF;
END $$;
SQL
  if [[ "$route" == v080 ]]; then
    verify_v080_data
  elif [[ "$route" != fresh ]]; then
    sql "$route" <<'SQL'
DO $$ DECLARE next_id BIGINT; BEGIN
  IF NOT EXISTS (SELECT 1 FROM users WHERE id=99001 AND tenant_id=99001 AND nickname='preserve-me' AND password='test-only-sentinel') THEN
    RAISE EXCEPTION 'user/tenant data changed';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM role_permissions WHERE role_id=99001 AND permission_id=99001)
     OR NOT EXISTS (SELECT 1 FROM permissions WHERE id=99001 AND code='release:custom')
     OR NOT EXISTS (SELECT 1 FROM menus WHERE id=99001 AND path='/release-custom') THEN
    RAISE EXCEPTION 'custom permission/menu changed';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM monitor_svc.ops_task_runs WHERE id=99001 AND run_id='release-history' AND message='preserve-task-history') THEN
    RAISE EXCEPTION 'task history lost';
  END IF;
  IF 'monitor_svc.ops_task_runs'::regclass::oid <> (SELECT task_oid FROM release_probe.identities)
     OR 'bpm_svc.bpm_process_definition'::regclass::oid <> (SELECT definition_oid FROM release_probe.identities) THEN
    RAISE EXCEPTION 'table identity changed';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM bpm_svc.bpm_process_definition WHERE tenant_id=99001 AND name='preserve-definition') THEN
    RAISE EXCEPTION 'business data changed';
  END IF;
  BEGIN
    INSERT INTO bpm_svc.bpm_process_instance(definition_id) VALUES (-1);
    RAISE EXCEPTION 'foreign key lost';
  EXCEPTION WHEN foreign_key_violation THEN NULL;
  END;
  INSERT INTO bpm_svc.bpm_process_definition(tenant_id,name) VALUES (99001,'new-definition') RETURNING id INTO next_id;
  IF next_id <= 210001 THEN RAISE EXCEPTION 'owned business sequence rewound'; END IF;
  INSERT INTO menus(name,title,path) VALUES ('release-after-menu','after','/release-after') RETURNING id INTO next_id;
  IF next_id <= 200001 THEN RAISE EXCEPTION 'menu sequence rewound'; END IF;
  INSERT INTO monitor_svc.monitor_metric_samples(category,metric,value) VALUES ('test','release-after',1) RETURNING id INTO next_id;
  IF next_id <= 220001 THEN RAISE EXCEPTION 'shared unowned sequence rewound'; END IF;
  INSERT INTO bpm_svc.bpm_task DEFAULT VALUES RETURNING id INTO next_id;
  IF next_id <= 260000 THEN RAISE EXCEPTION 'existing repaired sequence rewound'; END IF;
  INSERT INTO monitor_svc.ops_task_runs(run_id,task_key,service,status,started_at) VALUES ('release-after','release.task','monitor','succeeded',NOW()) RETURNING id INTO next_id;
  IF next_id <= 230001 THEN RAISE EXCEPTION 'task sequence rewound'; END IF;
END $$;
SQL
  fi
  before_down="$(data_digest "$route")"
  if run_migration "$route" migrations down > "$TMP/down.log" 2>&1; then
    echo 'Unsafe downgrade unexpectedly succeeded' >&2; exit 1
  fi
  grep -Fq 'Full product upgrade is forward-only; restore the pre-upgrade backup' "$TMP/down.log"
  grep -Fq 'SQLSTATE P0001' "$TMP/down.log"
  [[ "$before_down" == "$(data_digest "$route")" ]] || { echo 'Rejected downgrade changed data or sequences' >&2; exit 1; }
  echo "PASS: $route migrations/idempotence/data/constraints/sequences/rollback-guard"
  if [[ "$route" == v080 ]]; then
    v080_menu verify
  else
    docker exec -e GAK_RELEASE_TEST_CONFIRM=isolated-release-database \
      -e "GAK_RELEASE_TEST_DSN=host=127.0.0.1 port=5432 user=postgres password=isolated-test-only dbname=$route sslmode=disable" \
      "$CID" /release/menu-seed-tests -test.run '^TestReleaseMenuBootstrapPostgres$' -test.v -test.timeout 90s
  fi
  echo "PASS: $route real PostgreSQL default menu bootstrap"
done

# Exercise the exact rehearsal binary used by CI, including its unchanged legacy mode.
for mode in legacy forward; do
  args=(); dir=v070
  if [[ "$mode" == forward ]]; then args=(-forward-only); dir=migrations; fi
  docker exec "$CID" /release/migration-rehearsal -config /release/config.yaml \
    -dir "/release/$dir" -database "release_rehearsal_$mode" "${args[@]}"
  echo "PASS: CI rehearsal $mode"
done

# Existing custom menus must fail before AI insertion, without silently losing/reparenting them.
for menu_id in 900 901 902; do
  db="menu_conflict_$menu_id"
  docker exec "$CID" createdb -U postgres "$db"
  run_migration "$db" public-main
  printf "INSERT INTO menus(id,name,title,path) VALUES (%s,'release-collision','custom','/release-custom');\n" "$menu_id" | sql "$db"
  before="$(data_digest "$db")"
  if run_migration "$db" migrations > "$TMP/conflict.log" 2>&1; then
    echo "Menu ID $menu_id conflict unexpectedly accepted" >&2; exit 1
  fi
  grep -q 'AI menu identity conflict' "$TMP/conflict.log"
  [[ "$before" == "$(data_digest "$db")" ]] || { echo 'Rejected conflict changed database data' >&2; exit 1; }
  echo "PASS: menu conflict $menu_id refused without changing data"
done
