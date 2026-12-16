-- The provisioning transaction runs as the database administrator. The core
-- service needs cluster-wide counts but has no access to other sessions' SQL.
CREATE OR REPLACE FUNCTION monitor_svc.gak_runtime_activity()
RETURNS TABLE (connections bigint, active_connections bigint, slow_queries bigint)
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
AS $activity$
    SELECT count(*),
           count(*) FILTER (WHERE state = 'active'),
           count(*) FILTER (WHERE state = 'active' AND query_start < now() - interval '10 seconds')
      FROM pg_catalog.pg_stat_activity
$activity$;
REVOKE ALL ON FUNCTION monitor_svc.gak_runtime_activity() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION monitor_svc.gak_runtime_activity() TO gak_rt_core;
