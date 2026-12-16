package openapi

func commonAndMonitorExtraSchemas() map[string]Schema {
	schemas := map[string]Schema{
		"HealthRuntimeInfo": objectSchema(map[string]Schema{
			"go_version": stringSchema(),
			"os":         stringSchema(),
			"arch":       stringSchema(),
			"compiler":   stringSchema(),
		}, []string{"go_version", "os", "arch", "compiler"}),
		"HealthBasic": objectSchema(map[string]Schema{
			"status":  stringSchema(),
			"time":    dateTimeSchema(),
			"runtime": refSchema("HealthRuntimeInfo"),
		}, []string{"status"}),
		"HealthDependencyStatus": objectSchema(map[string]Schema{
			"status":          stringSchema(),
			"error":           stringSchema(),
			"ping_latency_ms": numberSchema(),
			"pool":            anyObjectSchema(),
		}, []string{"status"}),
		"HealthReady": objectSchema(map[string]Schema{
			"status":    stringSchema(),
			"timestamp": dateTimeSchema(),
			"runtime":   refSchema("HealthRuntimeInfo"),
			"services":  mapOfSchema(refSchema("HealthDependencyStatus")),
		}, []string{"status"}),
		"IPInfo": objectSchema(map[string]Schema{
			"ip":       stringSchema(),
			"country":  stringSchema(),
			"region":   stringSchema(),
			"province": stringSchema(),
			"city":     stringSchema(),
			"isp":      stringSchema(),
			"location": stringSchema(),
		}, []string{"ip"}),
		"IPLocation": objectSchema(map[string]Schema{
			"ip":       stringSchema(),
			"location": stringSchema(),
		}, []string{"ip", "location"}),
		"MyIPInfo": objectSchema(map[string]Schema{
			"ip":       stringSchema(),
			"location": stringSchema(),
			"detail":   refSchema("IPInfo"),
		}, []string{"ip", "location"}),
		"MetricsSnapshot": objectSchema(map[string]Schema{
			"uptime_seconds":  numberSchema(),
			"total_requests":  integerSchema(),
			"error_requests":  integerSchema(),
			"avg_latency_ms":  numberSchema(),
			"status_counts":   mapOfSchema(integerSchema()),
			"route_metrics":   anyObjectSchema(),
		}, nil),
		"OpenAPIDocumentResponse": objectSchema(map[string]Schema{
			"openapi":    stringSchema(),
			"info":       anyObjectSchema(),
			"servers":    arraySchema(anyObjectSchema()),
			"tags":       arraySchema(anyObjectSchema()),
			"paths":      anyObjectSchema(),
			"components": anyObjectSchema(),
		}, []string{"openapi", "info", "paths"}),

		"AlertEventAckRequest": objectSchema(map[string]Schema{
			"ack_status": stringEnumSchema("unacked", "acked", "resolved"),
			"ack_note":   stringSchema(),
		}, []string{"ack_status"}),
		"AlertRuleSilenceRequest": objectSchema(map[string]Schema{
			"duration_minutes": minimumIntegerSchema(1),
		}, []string{"duration_minutes"}),
		"MonitorAlertSilence": objectSchema(map[string]Schema{
			"id":              integerSchema(),
			"name":            stringSchema(),
			"metric_pattern":  stringSchema(),
			"target_pattern":  stringSchema(),
			"severity":        stringSchema(),
			"starts_at":       dateTimeSchema(),
			"ends_at":         dateTimeSchema(),
			"comment":         stringSchema(),
			"enabled":         booleanSchema(),
			"created_by":      integerSchema(),
			"created_by_name": stringSchema(),
			"created_at":      dateTimeSchema(),
			"updated_at":      dateTimeSchema(),
		}, []string{"id", "name", "starts_at", "ends_at", "enabled", "created_at"}),
		"AlertSilenceList": listTotalSchema(refSchema("MonitorAlertSilence")),
		"SaveAlertSilenceRequest": objectSchema(map[string]Schema{
			"name":           stringSchema(),
			"metric_pattern": stringSchema(),
			"target_pattern": stringSchema(),
			"severity":       stringSchema(),
			"starts_at":      dateTimeSchema(),
			"ends_at":        dateTimeSchema(),
			"comment":        stringSchema(),
			"enabled":        booleanSchema(),
		}, []string{"name", "starts_at", "ends_at"}),
		"ScheduledJobLog": objectSchema(map[string]Schema{
			"id":         integerSchema(),
			"job_id":     integerSchema(),
			"job_name":   stringSchema(),
			"status":     integerSchema(),
			"message":    stringSchema(),
			"duration":   integerSchema(),
			"created_at": dateTimeSchema(),
		}, []string{"id", "job_id", "job_name", "status", "duration", "created_at"}),
		"JobLogList": pageSchema(refSchema("ScheduledJobLog")),
		"JobTarget": objectSchema(map[string]Schema{
			"target":      stringSchema(),
			"title":       stringSchema(),
			"description": stringSchema(),
		}, []string{"target", "title", "description"}),
		"JobTargetList": listSchema(refSchema("JobTarget")),
		"MetricTrendPoint": objectSchema(map[string]Schema{
			"t":     integerSchema(),
			"value": numberSchema(),
		}, []string{"t", "value"}),
		"MetricTrend": objectSchema(map[string]Schema{
			"metric": stringSchema(),
			"range":  stringEnumSchema("1h", "24h", "7d"),
			"unit":   stringSchema(),
			"points": arraySchema(refSchema("MetricTrendPoint")),
		}, []string{"metric", "range", "unit", "points"}),
	}

	registerEnvelopes(schemas,
		"HealthBasic",
		"HealthReady",
		"IPInfo",
		"IPLocation",
		"MyIPInfo",
		"MetricsSnapshot",
		"MonitorAlertEvent",
		"MonitorAlertSilence",
		"AlertSilenceList",
		"JobLogList",
		"JobTargetList",
		"MetricTrend",
	)
	return schemas
}

func commonAndMonitorExtraContracts() map[string]routeContract {
	return map[string]routeContract{
		"GET /api/v1/health":       {ResponseSchema: "HealthBasicEnvelope"},
		"GET /api/v1/health/check": {ResponseSchema: "HealthReadyEnvelope"},
		"GET /api/v1/health/live":  {ResponseSchema: "HealthBasicEnvelope"},
		"GET /api/v1/health/ready": {ResponseSchema: "HealthReadyEnvelope", UnavailableResponse: true},
		"GET /api/v1/ip/info": {
			ResponseSchema: "IPInfoEnvelope",
			QueryParams:    []Parameter{queryParam("ip", stringSchema())},
		},
		"GET /api/v1/ip/location": {
			ResponseSchema: "IPLocationEnvelope",
			QueryParams:    []Parameter{queryParam("ip", stringSchema())},
		},
		"GET /api/v1/ip/me":        {ResponseSchema: "MyIPInfoEnvelope"},
		"GET /api/v1/metrics/json": {ResponseSchema: "MetricsSnapshotEnvelope"},
		"GET /api/v1/openapi.json": {ResponseSchema: "OpenAPIDocumentResponse"},

		"POST /api/v1/monitor/alert-events/{id}/ack":          {RequestSchema: "AlertEventAckRequest", ResponseSchema: "MonitorAlertEventEnvelope", NotFoundResponse: true},
		"POST /api/v1/monitor/alert-events/{id}/retry":        {ResponseSchema: "MonitorAlertEventEnvelope", NoRequestBody: true, NotFoundResponse: true},
		"POST /api/v1/monitor/alert-rules/{id}/silence":       {RequestSchema: "AlertRuleSilenceRequest", ResponseSchema: "AlertRuleEnvelope", NotFoundResponse: true},
		"GET /api/v1/monitor/alert-silences":                  {ResponseSchema: "AlertSilenceListEnvelope"},
		"POST /api/v1/monitor/alert-silences":                 {RequestSchema: "SaveAlertSilenceRequest", ResponseSchema: "MonitorAlertSilenceEnvelope"},
		"DELETE /api/v1/monitor/alert-silences/{id}":          {ResponseSchema: "DeletedCountResultEnvelope", NotFoundResponse: true},
		"PUT /api/v1/monitor/alert-silences/{id}":             {RequestSchema: "SaveAlertSilenceRequest", ResponseSchema: "MonitorAlertSilenceEnvelope", NotFoundResponse: true},
		"POST /api/v1/monitor/gateway/alert-events/{id}/ack":  {RequestSchema: "AlertEventAckRequest", ResponseSchema: "MonitorAlertEventEnvelope", NotFoundResponse: true},
		"POST /api/v1/monitor/gateway/alert-rules/{id}/silence": {RequestSchema: "AlertRuleSilenceRequest", ResponseSchema: "AlertRuleEnvelope", NotFoundResponse: true},
		"GET /api/v1/monitor/job-logs": {
			ResponseSchema:      "JobLogListEnvelope",
			QueryParams:         pagingQueryParams("job_id", "status"),
			UnavailableResponse: true,
		},
		"GET /api/v1/monitor/jobs/targets": {ResponseSchema: "JobTargetListEnvelope"},
		"GET /api/v1/monitor/metrics/trends": {
			ResponseSchema: "MetricTrendEnvelope",
			QueryParams: []Parameter{
				queryParam("metric", stringSchema()),
				queryParam("range", stringEnumSchema("1h", "24h", "7d")),
			},
		},
	}
}
