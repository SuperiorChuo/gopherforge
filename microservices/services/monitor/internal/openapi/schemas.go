package openapi

import "sync"

type routeContract struct {
	RequestSchema       string
	ResponseSchema      string
	RequestContentType  string
	ResponseContentType string
	ResponseDescription string
	QueryParams         []Parameter
	NoRequestBody       bool
	OptionalRequestBody bool
	UnavailableResponse bool
	NotFoundResponse    bool
}

func coreSchemas() map[string]Schema {
	schemas := map[string]Schema{
		"EmptyResponse": objectSchema(map[string]Schema{}, nil),
		"AlertMetricDefinition": objectSchema(map[string]Schema{
			"key":              stringSchema(),
			"title":            stringSchema(),
			"unit":             stringSchema(),
			"description":      stringSchema(),
			"operators":        arraySchema(stringSchema()),
			"requires_target":  booleanSchema(),
			"requires_samples": booleanSchema(),
		}, []string{"key", "title", "unit", "description", "operators"}),
		"AlertMetricList": objectSchema(map[string]Schema{
			"list": arraySchema(refSchema("AlertMetricDefinition")),
		}, []string{"list"}),
		"MonitorAlertSummary": objectSchema(map[string]Schema{
			"total":      integerSchema(),
			"enabled":    integerSchema(),
			"firing":     integerSchema(),
			"pending":    integerSchema(),
			"no_data":    integerSchema(),
			"error":      integerSchema(),
			"checked_at": dateTimeSchema(),
		}, []string{"total", "enabled", "firing", "pending", "error", "checked_at"}),
		"MonitorAlertRule": objectSchema(map[string]Schema{
			"id":                integerSchema(),
			"name":              stringSchema(),
			"metric":            stringSchema(),
			"target":            stringSchema(),
			"min_requests":      integerSchema(),
			"notify_channels":   arraySchema(stringSchema()),
			"silence_until":     dateTimeSchema(),
			"operator":          stringSchema(),
			"threshold":         numberSchema(),
			"duration_seconds":  integerSchema(),
			"severity":          stringSchema(),
			"enabled":           booleanSchema(),
			"notify_on_resolve": booleanSchema(),
			"state":             stringSchema(),
			"pending_since":     dateTimeSchema(),
			"firing_since":      dateTimeSchema(),
			"last_value":        numberSchema(),
			"last_evaluated_at": dateTimeSchema(),
			"last_error":        stringSchema(),
			"created_at":        dateTimeSchema(),
			"updated_at":        dateTimeSchema(),
		}, []string{"id", "name", "metric", "operator", "threshold", "duration_seconds", "severity", "enabled", "notify_on_resolve", "state", "created_at", "updated_at"}),
		"SaveAlertRuleRequest": objectSchema(map[string]Schema{
			"name":              stringSchema(),
			"metric":            stringSchema(),
			"target":            stringSchema(),
			"min_requests":      integerSchema(),
			"notify_channels":   arraySchema(stringSchema()),
			"silence_until":     dateTimeSchema(),
			"operator":          stringSchema(),
			"threshold":         numberSchema(),
			"duration_seconds":  integerSchema(),
			"severity":          stringSchema(),
			"enabled":           booleanSchema(),
			"notify_on_resolve": booleanSchema(),
		}, []string{"name", "metric", "operator", "threshold"}),
		"AlertRuleListResponse": pageSchema(refSchema("MonitorAlertRule")),
		"MonitorAlertEvent": objectSchema(map[string]Schema{
			"id":                 integerSchema(),
			"rule_id":            integerSchema(),
			"rule_name":          stringSchema(),
			"metric":             stringSchema(),
			"severity":           stringSchema(),
			"status":             stringSchema(),
			"value":              numberSchema(),
			"threshold":          numberSchema(),
			"message":            stringSchema(),
			"notify_status":      stringSchema(),
			"notify_error":       stringSchema(),
			"target":             stringSchema(),
			"notify_channels":    arraySchema(stringSchema()),
			"delivered_channels": arraySchema(stringSchema()),
			"notify_attempts":    integerSchema(),
			"next_notify_at":     dateTimeSchema(),
			"notified_at":        dateTimeSchema(),
			"created_at":         dateTimeSchema(),
		}, []string{"id", "rule_name", "metric", "severity", "status", "value", "threshold", "message", "notify_status", "created_at"}),
		"AlertEventListResponse": pageSchema(refSchema("MonitorAlertEvent")),
		"AlertEvaluationResult": objectSchema(map[string]Schema{
			"rule":  refSchema("MonitorAlertRule"),
			"event": refSchema("MonitorAlertEvent"),
		}, []string{"rule"}),
		"ScheduledJob": objectSchema(map[string]Schema{
			"id":              integerSchema(),
			"name":            stringSchema(),
			"group_name":      stringSchema(),
			"cron_expression": stringSchema(),
			"invoke_target":   stringSchema(),
			"description":     stringSchema(),
			"status":          integerSchema(),
			"concurrent":      integerSchema(),
			"last_run_time":   dateTimeSchema(),
			"next_run_time":   dateTimeSchema(),
			"created_at":      dateTimeSchema(),
			"updated_at":      dateTimeSchema(),
		}, []string{"id", "name", "cron_expression", "status"}),
		"JobListResponse": pageSchema(refSchema("ScheduledJob")),
		"SaveJobRequest": objectSchema(map[string]Schema{
			"name":            stringSchema(),
			"group_name":      stringSchema(),
			"cron_expression": stringSchema(),
			"invoke_target":   stringSchema(),
			"description":     stringSchema(),
			"status":          integerSchema(),
			"concurrent":      integerSchema(),
		}, []string{"name", "cron_expression", "invoke_target"}),
		"JobLogCleanupRequest": objectSchema(map[string]Schema{
			"retention_days": minimumIntegerSchema(1),
		}, nil),
		"JobLogCleanupResult": objectSchema(map[string]Schema{
			"retention_days":    integerSchema(),
			"cutoff_time":       dateTimeSchema(),
			"deleted_rows":      integerSchema(),
			"deleted_job_logs":  integerSchema(),
			"deleted_task_runs": integerSchema(),
		}, []string{"retention_days", "cutoff_time", "deleted_rows", "deleted_job_logs", "deleted_task_runs"}),
		"OpsTaskRun": objectSchema(map[string]Schema{
			"id": integerSchema(), "run_id": stringSchema(), "task_key": stringSchema(),
			"service": stringSchema(), "description": stringSchema(), "source": stringSchema(),
			"trigger_type": stringSchema(), "status": stringSchema(), "attempt": integerSchema(),
			"correlation_id": stringSchema(), "started_at": dateTimeSchema(), "finished_at": dateTimeSchema(),
			"duration_ms": integerSchema(), "message": stringSchema(), "error_message": stringSchema(),
			"created_at": dateTimeSchema(),
		}, []string{"id", "run_id", "task_key", "service", "source", "trigger_type", "status", "attempt", "started_at", "duration_ms", "created_at"}),
		"TaskRunListResponse": pageSchema(refSchema("OpsTaskRun")),
		"TaskRunSummary": objectSchema(map[string]Schema{
			"total": integerSchema(), "running": integerSchema(), "succeeded": integerSchema(),
			"failed": integerSchema(), "cancelled": integerSchema(), "services": integerSchema(),
			"success_rate": numberSchema(), "average_duration_ms": numberSchema(),
			"latest_run_time": dateTimeSchema(), "window_hours": integerSchema(), "checked_at": dateTimeSchema(),
		}, []string{"total", "running", "succeeded", "failed", "cancelled", "services", "success_rate", "average_duration_ms", "window_hours", "checked_at"}),
		"JobAbnormalStatus": objectSchema(map[string]Schema{
			"id":                   integerSchema(),
			"name":                 stringSchema(),
			"group_name":           stringSchema(),
			"status":               integerSchema(),
			"reason":               stringSchema(),
			"last_run_time":        dateTimeSchema(),
			"last_failure_time":    dateTimeSchema(),
			"last_failure_message": stringSchema(),
		}, []string{"id", "name", "status", "reason"}),
		"JobHealthCheck": objectSchema(map[string]Schema{
			"total":         integerSchema(),
			"enabled":       integerSchema(),
			"paused":        integerSchema(),
			"recent_failed": integerSchema(),
			"last_run_time": dateTimeSchema(),
			"abnormal_jobs": arraySchema(refSchema("JobAbnormalStatus")),
			"window_hours":  integerSchema(),
			"checked_at":    dateTimeSchema(),
		}, []string{"total", "enabled", "paused", "recent_failed", "abnormal_jobs", "window_hours", "checked_at"}),
		"JobHeartbeat": objectSchema(map[string]Schema{
			"id":               integerSchema(),
			"job_key":          stringSchema(),
			"service":          stringSchema(),
			"description":      stringSchema(),
			"interval_sec":     integerSchema(),
			"last_run_at":      dateTimeSchema(),
			"last_status":      stringSchema(),
			"last_error":       stringSchema(),
			"last_duration_ms": integerSchema(),
			"runs":             integerSchema(),
			"fails":            integerSchema(),
			"updated_at":       dateTimeSchema(),
			"stale":            booleanSchema(),
		}, []string{
			"id", "job_key", "service", "description", "interval_sec", "last_run_at",
			"last_status", "last_error", "last_duration_ms", "runs", "fails", "updated_at", "stale",
		}),
		"JobHeartbeatsResponse": objectSchema(map[string]Schema{
			"list":  arraySchema(refSchema("JobHeartbeat")),
			"total": integerSchema(),
		}, []string{"list", "total"}),
		"ServiceHealthRow": objectSchema(map[string]Schema{
			"name":       stringSchema(),
			"ok":         booleanSchema(),
			"http_code":  integerSchema(),
			"latency_ms": integerSchema(),
			"error":      stringSchema(),
		}, []string{"name", "ok", "http_code", "latency_ms"}),
		"ServicesHealthResponse": objectSchema(map[string]Schema{
			"list":       arraySchema(refSchema("ServiceHealthRow")),
			"total":      integerSchema(),
			"healthy":    integerSchema(),
			"checked_at": dateTimeSchema(),
		}, []string{"list", "total", "healthy", "checked_at"}),
		"ServerOSInfo": objectSchema(map[string]Schema{
			"go_os":         stringSchema(),
			"arch":          stringSchema(),
			"compiler":      stringSchema(),
			"go_version":    stringSchema(),
			"num_goroutine": integerSchema(),
			"hostname":      stringSchema(),
			"platform":      stringSchema(),
			"boot_time":     stringSchema(),
		}, []string{"go_os", "arch", "compiler", "go_version", "num_goroutine", "hostname", "platform", "boot_time"}),
		"ServerCPUInfo": objectSchema(map[string]Schema{
			"model_name":   stringSchema(),
			"cores":        integerSchema(),
			"used_percent": numberSchema(),
		}, []string{"model_name", "cores", "used_percent"}),
		"ServerMemoryInfo": objectSchema(map[string]Schema{
			"total":        integerSchema(),
			"used":         integerSchema(),
			"free":         integerSchema(),
			"used_percent": numberSchema(),
		}, []string{"total", "used", "free", "used_percent"}),
		"ServerDiskInfo": objectSchema(map[string]Schema{
			"total":        integerSchema(),
			"used":         integerSchema(),
			"free":         integerSchema(),
			"used_percent": numberSchema(),
		}, []string{"total", "used", "free", "used_percent"}),
		"ServerInfo": objectSchema(map[string]Schema{
			"os":      refSchema("ServerOSInfo"),
			"runtime": refSchema("ServerOSInfo"),
			"cpu":     refSchema("ServerCPUInfo"),
			"memory":  refSchema("ServerMemoryInfo"),
			"disk":    refSchema("ServerDiskInfo"),
		}, []string{"os", "cpu", "memory", "disk"}),
		"MySQLDatabaseInfo": objectSchema(map[string]Schema{
			"host":        stringSchema(),
			"port":        integerSchema(),
			"name":        stringSchema(),
			"charset":     stringSchema(),
			"collation":   stringSchema(),
			"table_count": integerSchema(),
			"size_bytes":  integerSchema(),
			"size":        stringSchema(),
		}, []string{"host", "port", "name", "table_count", "size_bytes", "size"}),
		"MySQLConnectionInfo": objectSchema(map[string]Schema{
			"max_open_conns":       integerSchema(),
			"open_conns":           integerSchema(),
			"in_use":               integerSchema(),
			"idle":                 integerSchema(),
			"wait_count":           integerSchema(),
			"wait_duration":        stringSchema(),
			"threads_connected":    integerSchema(),
			"threads_running":      integerSchema(),
			"max_connections":      integerSchema(),
			"max_used_connections": integerSchema(),
			"total_connections":    integerSchema(),
		}, []string{"max_open_conns", "open_conns", "in_use", "idle"}),
		"MySQLQueryInfo": objectSchema(map[string]Schema{
			"questions":    integerSchema(),
			"qps":          numberSchema(),
			"slow_queries": integerSchema(),
			"selects":      integerSchema(),
			"inserts":      integerSchema(),
			"updates":      integerSchema(),
			"deletes":      integerSchema(),
		}, []string{"questions", "qps", "slow_queries"}),
		"MySQLTrafficInfo": objectSchema(map[string]Schema{
			"bytes_received":       integerSchema(),
			"bytes_sent":           integerSchema(),
			"bytes_received_human": stringSchema(),
			"bytes_sent_human":     stringSchema(),
		}, []string{"bytes_received", "bytes_sent", "bytes_received_human", "bytes_sent_human"}),
		"MySQLInfo": objectSchema(map[string]Schema{
			"status":         stringSchema(),
			"version":        stringSchema(),
			"uptime":         stringSchema(),
			"uptime_seconds": integerSchema(),
			"database":       refSchema("MySQLDatabaseInfo"),
			"connections":    refSchema("MySQLConnectionInfo"),
			"queries":        refSchema("MySQLQueryInfo"),
			"traffic":        refSchema("MySQLTrafficInfo"),
		}, []string{"status", "version", "uptime", "uptime_seconds", "connections"}),
		"RedisServerInfo": objectSchema(map[string]Schema{
			"version":        stringSchema(),
			"os":             stringSchema(),
			"mode":           stringSchema(),
			"uptime":         stringSchema(),
			"uptime_seconds": integerSchema(),
			"arch_bits":      stringSchema(),
			"process_id":     integerSchema(),
			"tcp_port":       integerSchema(),
		}, []string{"version", "os", "mode", "uptime", "uptime_seconds"}),
		"RedisMemoryInfo": objectSchema(map[string]Schema{
			"used":          stringSchema(),
			"peak":          stringSchema(),
			"lua":           stringSchema(),
			"fragmentation": stringSchema(),
			"used_bytes":    integerSchema(),
			"peak_bytes":    integerSchema(),
			"rss":           stringSchema(),
			"maxmemory":     stringSchema(),
			"mem_allocator": stringSchema(),
			"dataset":       stringSchema(),
			"overhead":      stringSchema(),
		}, []string{"used", "peak", "lua", "fragmentation", "used_bytes", "peak_bytes"}),
		"RedisStatsInfo": objectSchema(map[string]Schema{
			"connections":                stringSchema(),
			"ops":                        stringSchema(),
			"keys":                       integerSchema(),
			"hit_rate":                   stringSchema(),
			"total_connections_received": integerSchema(),
			"total_commands_processed":   integerSchema(),
			"keyspace_hits":              integerSchema(),
			"keyspace_misses":            integerSchema(),
			"expired_keys":               integerSchema(),
			"evicted_keys":               integerSchema(),
		}, []string{"connections", "ops", "keys", "hit_rate"}),
		"RedisClientsInfo": objectSchema(map[string]Schema{
			"connected": integerSchema(),
			"blocked":   integerSchema(),
			"tracking":  integerSchema(),
		}, []string{"connected", "blocked", "tracking"}),
		"RedisPoolInfo": objectSchema(map[string]Schema{
			"hits":        integerSchema(),
			"misses":      integerSchema(),
			"timeouts":    integerSchema(),
			"total_conns": integerSchema(),
			"idle_conns":  integerSchema(),
			"stale_conns": integerSchema(),
		}, []string{"hits", "misses", "timeouts", "total_conns", "idle_conns", "stale_conns"}),
		"RedisKeyspaceInfo": objectSchema(map[string]Schema{
			"dbsize": integerSchema(),
			"dbs":    mapOfSchema(mapOfSchema(integerSchema())),
		}, []string{"dbsize", "dbs"}),
		"WebhookSubscription": objectSchema(map[string]Schema{
			"id": integerSchema(), "tenant_id": integerSchema(), "name": stringSchema(),
			"endpoint_url": stringSchema(), "event_actions": arraySchema(stringSchema()),
			"status": integerSchema(), "consecutive_failures": integerSchema(),
			"last_delivered_at": dateTimeSchema(), "last_error": stringSchema(),
			"created_at": dateTimeSchema(), "updated_at": dateTimeSchema(),
		}, []string{"id", "tenant_id", "name", "endpoint_url", "event_actions", "status", "consecutive_failures", "created_at", "updated_at"}),
		"WebhookDelivery": objectSchema(map[string]Schema{
			"id": integerSchema(), "subscription_id": integerSchema(), "event_id": stringSchema(),
			"event_action": stringSchema(), "status": stringSchema(), "attempts": integerSchema(),
			"response_status": integerSchema(), "response_body": stringSchema(), "last_error": stringSchema(),
			"delivered_at": dateTimeSchema(), "created_at": dateTimeSchema(),
		}, []string{"id", "subscription_id", "event_id", "event_action", "status", "attempts", "created_at"}),
		"WebhookMutationRequest": objectSchema(map[string]Schema{
			"name": stringSchema(), "endpoint_url": stringSchema(),
			"event_actions": arraySchema(stringSchema()), "status": integerSchema(),
		}, []string{"name", "endpoint_url", "event_actions", "status"}),
		"WebhookSecretResult": objectSchema(map[string]Schema{
			"subscription": refSchema("WebhookSubscription"), "secret": stringSchema(),
		}, []string{"subscription", "secret"}),
		"WebhookSubscriptionList": pageSchema(refSchema("WebhookSubscription")),
		"WebhookDeliveryList":     pageSchema(refSchema("WebhookDelivery")),
		"RedisInfo": objectSchema(map[string]Schema{
			"status":   stringSchema(),
			"server":   refSchema("RedisServerInfo"),
			"memory":   refSchema("RedisMemoryInfo"),
			"stats":    refSchema("RedisStatsInfo"),
			"clients":  refSchema("RedisClientsInfo"),
			"pool":     refSchema("RedisPoolInfo"),
			"keyspace": refSchema("RedisKeyspaceInfo"),
		}, []string{"status", "server", "memory", "stats", "keyspace"}),
	}

	for envelopeName, schemaName := range map[string]string{
		"EmptyEnvelope":                   "EmptyResponse",
		"AlertMetricListEnvelope":         "AlertMetricList",
		"AlertSummaryEnvelope":            "MonitorAlertSummary",
		"AlertRuleEnvelope":               "MonitorAlertRule",
		"AlertRuleListEnvelope":           "AlertRuleListResponse",
		"AlertEventListEnvelope":          "AlertEventListResponse",
		"AlertEvaluationEnvelope":         "AlertEvaluationResult",
		"JobEnvelope":                     "ScheduledJob",
		"JobListEnvelope":                 "JobListResponse",
		"JobHealthEnvelope":               "JobHealthCheck",
		"JobHeartbeatsEnvelope":           "JobHeartbeatsResponse",
		"JobLogCleanupResultEnvelope":     "JobLogCleanupResult",
		"TaskRunEnvelope":                 "OpsTaskRun",
		"TaskRunListEnvelope":             "TaskRunListResponse",
		"TaskRunSummaryEnvelope":          "TaskRunSummary",
		"ServicesHealthEnvelope":          "ServicesHealthResponse",
		"ServerInfoEnvelope":              "ServerInfo",
		"MySQLInfoEnvelope":               "MySQLInfo",
		"RedisInfoEnvelope":               "RedisInfo",
		"WebhookSubscriptionEnvelope":     "WebhookSubscription",
		"WebhookSecretEnvelope":           "WebhookSecretResult",
		"WebhookSubscriptionListEnvelope": "WebhookSubscriptionList",
		"WebhookDeliveryListEnvelope":     "WebhookDeliveryList",
	} {
		schemas[envelopeName] = envelopeFor(refSchema(schemaName))
	}

	for _, set := range domainSchemaSets() {
		for name, schema := range set {
			schemas[name] = schema
		}
	}
	return schemas
}

func sharedCommonSchemas() map[string]Schema {
	schemas := map[string]Schema{
		"BinaryFilePayload":     {Type: "string", Format: "binary", Description: "Binary file payload"},
		"PlainTextPayload":      {Type: "string", Description: "Plain text response body"},
		"CsvExportPayload":      {Type: "string", Description: "UTF-8 CSV export document"},
		"SSEEventStreamPayload": {Type: "string", Description: "Server-Sent Events text stream"},
		"WebSocketUpgradeResponse": objectSchema(map[string]Schema{
			"protocol": stringSchema(),
		}, nil),
		"DeletedResult": objectSchema(map[string]Schema{
			"deleted": booleanSchema(),
		}, []string{"deleted"}),
		"DeletedCountResult": objectSchema(map[string]Schema{
			"deleted": integerSchema(),
		}, []string{"deleted"}),
		"OkResult": objectSchema(map[string]Schema{
			"ok": booleanSchema(),
		}, []string{"ok"}),
		"IdResult": objectSchema(map[string]Schema{
			"id": integerSchema(),
		}, []string{"id"}),
		"MessageResult": objectSchema(map[string]Schema{
			"message": stringSchema(),
		}, []string{"message"}),
		"StatusUpdateRequest": objectSchema(map[string]Schema{
			"status": integerSchema(),
		}, []string{"status"}),
		"BatchIdsRequest": objectSchema(map[string]Schema{
			"ids": arraySchema(integerSchema()),
		}, []string{"ids"}),
		"FileUploadMultipartRequest": objectSchema(map[string]Schema{
			"file": {Type: "string", Format: "binary"},
		}, []string{"file"}),
		"MultiFileUploadMultipartRequest": objectSchema(map[string]Schema{
			"files": arraySchema(Schema{Type: "string", Format: "binary"}),
		}, []string{"files"}),
		"ChunkUploadMultipartRequest": objectSchema(map[string]Schema{
			"chunk": {Type: "string", Format: "binary"},
		}, []string{"chunk"}),
	}
	registerEnvelopes(schemas,
		"DeletedResult",
		"DeletedCountResult",
		"OkResult",
		"IdResult",
		"MessageResult",
	)
	return schemas
}

func domainSchemaSets() []map[string]Schema {
	return []map[string]Schema{
		gatewaySchemas(),
		sharedCommonSchemas(),
		commonAndMonitorExtraSchemas(),
		authSchemas(),
		identitySchemas(),
		systemSchemas(),
		auditAndFileSchemas(),
		bpmAndTicketSchemas(),
		aiSchemas(),
		imSchemas(),
		ccSchemas(),
		notifySchemas(),
	}
}

var (
	allContractsOnce sync.Once
	allContractsMap  map[string]routeContract
)

func monitorAndWebhookContracts() map[string]routeContract {
	return map[string]routeContract{
		"GET /api/v1/monitor/server":                     {ResponseSchema: "ServerInfoEnvelope"},
		"GET /api/v1/monitor/mysql":                      {ResponseSchema: "MySQLInfoEnvelope", UnavailableResponse: true},
		"GET /api/v1/monitor/redis":                      {ResponseSchema: "RedisInfoEnvelope"},
		"GET /api/v1/monitor/alert-metrics":              {ResponseSchema: "AlertMetricListEnvelope"},
		"GET /api/v1/monitor/alert-summary":              {ResponseSchema: "AlertSummaryEnvelope"},
		"GET /api/v1/monitor/alert-rules":                {ResponseSchema: "AlertRuleListEnvelope", QueryParams: alertRuleQueryParams()},
		"POST /api/v1/monitor/alert-rules":               {RequestSchema: "SaveAlertRuleRequest", ResponseSchema: "AlertRuleEnvelope"},
		"PUT /api/v1/monitor/alert-rules/{id}":           {RequestSchema: "SaveAlertRuleRequest", ResponseSchema: "AlertRuleEnvelope", NotFoundResponse: true},
		"DELETE /api/v1/monitor/alert-rules/{id}":        {ResponseSchema: "EmptyEnvelope", NotFoundResponse: true},
		"POST /api/v1/monitor/alert-rules/{id}/evaluate": {ResponseSchema: "AlertEvaluationEnvelope", NoRequestBody: true, UnavailableResponse: true, NotFoundResponse: true},
		"GET /api/v1/monitor/alert-events":               {ResponseSchema: "AlertEventListEnvelope", QueryParams: alertEventQueryParams()},
		"GET /api/v1/monitor/jobs":                       {ResponseSchema: "JobListEnvelope", QueryParams: pagingQueryParams("name", "status"), UnavailableResponse: true},
		"GET /api/v1/monitor/jobs/health":                {ResponseSchema: "JobHealthEnvelope", QueryParams: []Parameter{queryParam("window_hours", minimumIntegerSchema(1))}, UnavailableResponse: true},
		"GET /api/v1/monitor/jobs/heartbeats":            {ResponseSchema: "JobHeartbeatsEnvelope", UnavailableResponse: true},
		"GET /api/v1/monitor/services":                   {ResponseSchema: "ServicesHealthEnvelope"},
		"POST /api/v1/monitor/jobs":                      {RequestSchema: "SaveJobRequest", ResponseSchema: "JobEnvelope", UnavailableResponse: true},
		"PUT /api/v1/monitor/jobs/{id}":                  {RequestSchema: "SaveJobRequest", ResponseSchema: "JobEnvelope", UnavailableResponse: true, NotFoundResponse: true},
		"DELETE /api/v1/monitor/jobs/{id}":               {ResponseSchema: "EmptyEnvelope", UnavailableResponse: true, NotFoundResponse: true},
		"POST /api/v1/monitor/jobs/{id}/start":           {ResponseSchema: "EmptyEnvelope", NoRequestBody: true, UnavailableResponse: true, NotFoundResponse: true},
		"POST /api/v1/monitor/jobs/{id}/stop":            {ResponseSchema: "EmptyEnvelope", NoRequestBody: true, UnavailableResponse: true, NotFoundResponse: true},
		"POST /api/v1/monitor/jobs/{id}/run":             {ResponseSchema: "EmptyEnvelope", NoRequestBody: true, UnavailableResponse: true, NotFoundResponse: true},
		"POST /api/v1/monitor/job-logs/cleanup":          {RequestSchema: "JobLogCleanupRequest", ResponseSchema: "JobLogCleanupResultEnvelope", QueryParams: []Parameter{queryParam("retention_days", minimumIntegerSchema(1))}, OptionalRequestBody: true, UnavailableResponse: true},
		"GET /api/v1/monitor/task-runs":                  {ResponseSchema: "TaskRunListEnvelope", QueryParams: taskRunQueryParams(), UnavailableResponse: true},
		"GET /api/v1/monitor/task-runs/summary":          {ResponseSchema: "TaskRunSummaryEnvelope", QueryParams: []Parameter{queryParam("window_hours", minimumIntegerSchema(1))}, UnavailableResponse: true},
		"GET /api/v1/monitor/task-runs/{id}":             {ResponseSchema: "TaskRunEnvelope", UnavailableResponse: true, NotFoundResponse: true},
		"GET /api/v1/webhooks":                           {ResponseSchema: "WebhookSubscriptionListEnvelope", QueryParams: pagingQueryParams()},
		"POST /api/v1/webhooks":                          {RequestSchema: "WebhookMutationRequest", ResponseSchema: "WebhookSecretEnvelope"},
		"PUT /api/v1/webhooks/{id}":                      {RequestSchema: "WebhookMutationRequest", ResponseSchema: "WebhookSubscriptionEnvelope"},
		"DELETE /api/v1/webhooks/{id}":                   {ResponseSchema: "EmptyEnvelope"},
		"POST /api/v1/webhooks/{id}/reset-secret":        {ResponseSchema: "WebhookSecretEnvelope", NoRequestBody: true},
		"GET /api/v1/webhook-deliveries":                 {ResponseSchema: "WebhookDeliveryListEnvelope", QueryParams: pagingQueryParams("subscription_id")},
	}
}

func domainContractSets() []map[string]routeContract {
	return []map[string]routeContract{
		monitorAndWebhookContracts(),
		commonAndMonitorExtraContracts(),
		authContracts(),
		identityContracts(),
		systemContracts(),
		auditAndFileContracts(),
		bpmAndTicketContracts(),
		aiContracts(),
		imContracts(),
		ccContracts(),
		notifyContracts(),
	}
}

func contractFor(method, path string) (routeContract, bool) {
	if contract, ok := gatewayContract(method, path); ok {
		return contract, true
	}
	allContractsOnce.Do(func() {
		merged := make(map[string]routeContract, 800)
		for _, set := range domainContractSets() {
			for k, v := range set {
				merged[k] = v
			}
		}
		allContractsMap = merged
	})
	contract, ok := allContractsMap[method+" "+path]
	return contract, ok
}

func envelopeFor(data Schema) Schema {
	return objectSchema(map[string]Schema{
		"code":    integerSchema(),
		"message": stringSchema(),
		"data":    data,
	}, []string{"code", "message", "data"})
}

func registerEnvelopes(schemas map[string]Schema, names ...string) {
	for _, name := range names {
		schemas[name+"Envelope"] = envelopeFor(refSchema(name))
	}
}

func objectSchema(properties map[string]Schema, required []string) Schema {
	return Schema{Type: "object", Properties: properties, Required: required}
}

func anySchema() Schema {
	return Schema{Description: "Arbitrary JSON value"}
}

func anyObjectSchema() Schema {
	return Schema{Type: "object", AdditionalProperties: true}
}

func nullableSchema(inner Schema) Schema {
	return Schema{AnyOf: []Schema{inner, {Type: "null"}}}
}

func mapOfSchema(value Schema) Schema {
	return Schema{Type: "object", AdditionalProperties: value}
}

func listSchema(item Schema) Schema {
	return objectSchema(map[string]Schema{
		"list": arraySchema(item),
	}, []string{"list"})
}

func listTotalSchema(item Schema) Schema {
	return objectSchema(map[string]Schema{
		"list":  arraySchema(item),
		"total": integerSchema(),
	}, []string{"list", "total"})
}

func itemsSchema(item Schema) Schema {
	return objectSchema(map[string]Schema{
		"items": arraySchema(item),
	}, []string{"items"})
}

func stringEnumSchema(values ...string) Schema {
	return Schema{Type: "string", Enum: values}
}

func pageSchema(item Schema) Schema {
	return objectSchema(map[string]Schema{
		"list":      arraySchema(item),
		"total":     integerSchema(),
		"page":      integerSchema(),
		"page_size": integerSchema(),
	}, []string{"list", "total", "page", "page_size"})
}

func refSchema(name string) Schema {
	return Schema{Ref: "#/components/schemas/" + name}
}

func stringSchema() Schema {
	return Schema{Type: "string"}
}

func dateTimeSchema() Schema {
	return Schema{Type: "string", Format: "date-time"}
}

func integerSchema() Schema {
	return Schema{Type: "integer", Format: "int64"}
}

func integerEnumSchema(values ...int) Schema {
	return Schema{Type: "integer", Format: "int64", Enum: values}
}

func minimumIntegerSchema(minimum int) Schema {
	return Schema{Type: "integer", Format: "int64", Minimum: &minimum}
}

func numberSchema() Schema {
	return Schema{Type: "number", Format: "double"}
}

func booleanSchema() Schema {
	return Schema{Type: "boolean"}
}

func arraySchema(item Schema) Schema {
	return Schema{Type: "array", Items: &item}
}

func queryParam(name string, schema Schema) Parameter {
	return Parameter{Name: name, In: "query", Required: false, Schema: schema}
}

func pagingQueryParams(names ...string) []Parameter {
	params := []Parameter{
		queryParam("page", integerSchema()),
		queryParam("page_size", integerSchema()),
	}
	for _, name := range names {
		schema := stringSchema()
		switch name {
		case "status":
			schema = integerEnumSchema(0, 1)
		case "subscription_id":
			schema = minimumIntegerSchema(1)
		}
		params = append(params, queryParam(name, schema))
	}
	return params
}

func taskRunQueryParams() []Parameter {
	return []Parameter{
		queryParam("page", integerSchema()), queryParam("page_size", integerSchema()),
		queryParam("keyword", stringSchema()), queryParam("service", stringSchema()),
		queryParam("status", stringSchema()), queryParam("source", stringSchema()),
		queryParam("start_time", dateTimeSchema()), queryParam("end_time", dateTimeSchema()),
	}
}

func alertRuleQueryParams() []Parameter {
	return []Parameter{
		queryParam("page", integerSchema()),
		queryParam("page_size", integerSchema()),
		queryParam("name", stringSchema()),
		queryParam("metric", stringSchema()),
		queryParam("state", stringSchema()),
		queryParam("enabled", booleanSchema()),
	}
}

func alertEventQueryParams() []Parameter {
	return []Parameter{
		queryParam("page", integerSchema()),
		queryParam("page_size", integerSchema()),
		queryParam("rule_id", minimumIntegerSchema(1)),
		queryParam("rule_name", stringSchema()),
		queryParam("status", stringSchema()),
		queryParam("severity", stringSchema()),
		queryParam("notify_status", stringSchema()),
	}
}
