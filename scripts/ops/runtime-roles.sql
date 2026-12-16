-- Applied by the privileged release job after Goose, never by the application.
-- Only existing active schemas are managed. Deliberately exclude retired domains.
DO $provision$
DECLARE
    t record;
    role_name text;
    seq_name text;
    predicate text;
    read_predicate text;
    scope_expr constant text := $p$(current_setting('gak.scope',true) = 'worker'
        OR tenant_id = CASE WHEN current_setting('gak.scope',true) ~ '^[1-9][0-9]*$'
        THEN current_setting('gak.scope',true)::bigint END)$p$;
    allowed constant text := 'gak_rt_core, gak_rt_ai, gak_rt_notify, gak_rt_im, gak_rt_cc, gak_rt_bpm, gak_rt_ticket';
BEGIN
    IF NOT coalesce((SELECT is_applied FROM public.goose_db_version WHERE version_id=96 ORDER BY id DESC LIMIT 1),false) THEN
        RAISE EXCEPTION 'run Goose migration 96 first';
    END IF;
    IF has_schema_privilege('gak_rt_ticket','public','CREATE') THEN
        RAISE EXCEPTION 'public is writable by runtime roles; review public schema privileges';
    END IF;
    FOR t IN
        SELECT n.nspname AS ns, c.relname AS tab, c.oid AS oid,
               format('%I.%I', n.nspname,c.relname) AS relation, c.relrowsecurity AS protected,
               EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attname='tenant_id' AND NOT a.attisdropped) AS scoped
        FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
        WHERE n.nspname IN ('ai_svc','audit_svc','bpm_svc','cc_svc','im_svc','monitor_svc','notify_svc','public','ticket_svc')
          AND c.relkind IN ('r','p') AND c.relname NOT IN ('goose_db_version','schema_migrations')
          AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid='pg_class'::regclass AND d.objid=c.oid AND d.deptype='e')
        ORDER BY n.nspname,c.relname
    LOOP
        role_name := CASE
            WHEN t.ns='public' AND t.tab LIKE 'notify\_%' THEN 'gak_rt_notify'
            WHEN t.ns IN ('public','audit_svc','monitor_svc') THEN 'gak_rt_core'
            ELSE 'gak_rt_'||split_part(t.ns,'_',1) END;
        EXECUTE format('GRANT USAGE ON SCHEMA %I TO %I', t.ns, role_name);
        EXECUTE format('GRANT SELECT,INSERT,UPDATE,DELETE ON %s TO %I', t.relation, role_name);
        FOR seq_name IN
            SELECT pg_get_serial_sequence(t.relation,a.attname) FROM pg_attribute a
             WHERE a.attrelid=t.oid AND a.attnum>0 AND NOT a.attisdropped AND (a.atthasdef OR a.attidentity<>'')
        LOOP
            IF seq_name IS NOT NULL THEN
                EXECUTE format('GRANT USAGE, SELECT ON SEQUENCE %s TO %I',seq_name,role_name);
            END IF;
        END LOOP;
        IF NOT t.scoped AND t.relation <> 'public.system_settings' THEN CONTINUE; END IF;
        IF EXISTS (SELECT 1 FROM pg_policy WHERE polrelid=t.oid AND polname NOT IN ('gak_scope_v1','gak_global_read_v1')) THEN
            RAISE EXCEPTION 'Review pre-existing RLS on %', t.relation;
        END IF;
        predicate := scope_expr;
        read_predicate := NULL;
        IF t.relation='public.system_settings' THEN
            predicate := $p$(current_user='gak_rt_core' OR (current_user='gak_rt_notify' AND setting_key='notification.webhooks'))$p$;
            read_predicate := $p$(
              (current_user='gak_rt_ai' AND setting_key IN ('security.policy','ai.provider')) OR
              (current_user='gak_rt_cc' AND setting_key IN ('cc.tts','cc.asr','cc.webphone','cc.qc_llm','ai.provider')) OR
              (current_user='gak_rt_notify' AND setting_key IN ('notification.email','notification.smtp')) OR
              (current_user='gak_rt_im' AND setting_key='ai.provider'))$p$;
        ELSIF t.relation='public.tenant_settings' THEN
            predicate := scope_expr || $p$ AND (current_user='gak_rt_core' OR setting_key='ai.provider')$p$;
        ELSIF t.relation='public.oauth2_clients' THEN
            read_predicate := $p$tenant_id=0 AND current_setting('gak.scope',true) ~ '^[1-9][0-9]*$'$p$;
        END IF;
        IF NOT t.protected THEN
            EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',t.relation);
        END IF;
        IF NOT EXISTS (SELECT 1 FROM pg_policy WHERE polrelid=t.oid AND polname='gak_scope_v1') THEN
            EXECUTE format('CREATE POLICY gak_scope_v1 ON %s TO %s USING (%s) WITH CHECK (%s)',
                    t.relation,allowed,predicate,predicate);
        END IF;
        IF read_predicate IS NOT NULL AND NOT EXISTS (SELECT 1 FROM pg_policy WHERE polrelid=t.oid AND polname='gak_global_read_v1') THEN
            EXECUTE format('CREATE POLICY gak_global_read_v1 ON %s FOR SELECT TO %s USING (%s)',t.relation,allowed,read_predicate);
        END IF;
    END LOOP;
    EXECUTE 'GRANT USAGE ON SCHEMA public TO ' || allowed;
    EXECUTE 'GRANT SELECT ON public.goose_db_version TO ' || allowed;
    GRANT SELECT ON public.users,public.user_roles,public.roles,public.permissions,public.role_permissions,
        public.departments,public.role_data_scope_departments,public.console_sessions,public.login_logs,public.operation_logs
        TO gak_rt_ai;
    GRANT UPDATE(last_seen_at) ON public.console_sessions TO gak_rt_ai;
    GRANT INSERT ON public.operation_logs TO gak_rt_ai;
    GRANT SELECT ON public.tenant_settings TO gak_rt_cc,gak_rt_ai;
    GRANT SELECT ON public.system_settings TO gak_rt_ai,gak_rt_cc,gak_rt_im,gak_rt_notify;
    GRANT INSERT(setting_key,value_json,updated_at),UPDATE(value_json,updated_at) ON public.system_settings TO gak_rt_notify;
    GRANT INSERT,SELECT(id) ON public.outbox_events TO gak_rt_bpm,gak_rt_cc,gak_rt_im,gak_rt_notify,gak_rt_ticket;
    GRANT USAGE ON SCHEMA monitor_svc TO gak_rt_bpm,gak_rt_cc,gak_rt_ticket;
    GRANT SELECT,INSERT,UPDATE ON monitor_svc.ops_job_heartbeats,monitor_svc.ops_task_runs TO gak_rt_bpm,gak_rt_cc,gak_rt_ticket;
    FOR t IN SELECT * FROM (VALUES
      ('public.outbox_events','gak_rt_bpm,gak_rt_cc,gak_rt_im,gak_rt_notify,gak_rt_ticket'),
      ('public.operation_logs','gak_rt_ai'),('monitor_svc.ops_task_runs','gak_rt_bpm,gak_rt_cc,gak_rt_ticket'),
      ('monitor_svc.ops_job_heartbeats','gak_rt_bpm,gak_rt_cc,gak_rt_ticket')
    ) AS exceptions(relation,grantees)
    LOOP
        IF EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid=t.relation::regclass AND attname='id') THEN
            seq_name := pg_get_serial_sequence(t.relation,'id');
            IF seq_name IS NOT NULL THEN
                EXECUTE format('GRANT USAGE ON SEQUENCE %s TO %s',seq_name,t.grantees);
            END IF;
        END IF;
    END LOOP;
END
$provision$;
