package openapi

func gatewaySchemas() map[string]Schema {
	nullableNumber := Schema{AnyOf: []Schema{numberSchema(), {Type: "null"}}}
	nullableMarker := Schema{AnyOf: []Schema{refSchema("GatewayReplayMarker"), {Type: "null"}}}
	schemas := map[string]Schema{
		"GatewayReplayMarker": objectSchema(map[string]Schema{
			"id": integerSchema(), "created_at": dateTimeSchema(), "value": numberSchema(), "threshold": numberSchema(),
		}, []string{"id", "created_at", "value", "threshold"}),
		"GatewayAlertReplay": objectSchema(map[string]Schema{
			"metric": {Type: "string", Enum: []string{"gateway.service.error_percent", "gateway.service.p99_ms"}},
			"target": stringSchema(), "firing": nullableMarker, "resolved": nullableMarker,
			"trends": {AnyOf: []Schema{refSchema("GatewayTrends"), {Type: "null"}}},
		}, []string{"metric", "target", "firing", "resolved", "trends"}),
		"GatewayTrendPoint":         objectSchema(map[string]Schema{"timestamp": integerSchema(), "qps": nullableNumber, "error_percent": nullableNumber, "p99_ms": nullableNumber}, []string{"timestamp", "qps", "error_percent", "p99_ms"}),
		"GatewayTrends":             objectSchema(map[string]Schema{"service": stringSchema(), "range": Schema{Type: "string", Enum: []string{"1h", "6h", "24h"}}, "start": integerSchema(), "end": integerSchema(), "step_seconds": integerSchema(), "points": arraySchema(refSchema("GatewayTrendPoint"))}, []string{"service", "range", "start", "end", "step_seconds", "points"}),
		"GatewayAlertTargets":       objectSchema(map[string]Schema{"list": arraySchema(objectSchema(map[string]Schema{"value": stringSchema(), "label": stringSchema()}, []string{"value", "label"}))}, []string{"list"}),
		"GatewayAlertEventEnvelope": envelopeFor(refSchema("MonitorAlertEvent")),
		"GatewayPolicy":             objectSchema(map[string]Schema{"router": stringSchema(), "enabled": booleanSchema(), "requests_per_second": integerSchema(), "burst": integerSchema(), "allow_cidrs": arraySchema(stringSchema()), "deny_cidrs": arraySchema(stringSchema()), "maintenance": booleanSchema()}, []string{"router", "enabled", "requests_per_second", "burst", "allow_cidrs", "deny_cidrs", "maintenance"}),
		"GatewayState":              objectSchema(map[string]Schema{"desired_version": integerSchema(), "applied_version": integerSchema(), "status": stringSchema(), "error": stringSchema(), "updated_at": dateTimeSchema()}, nil),
		"GatewayRoute":              objectSchema(map[string]Schema{"router": stringSchema(), "rule": stringSchema(), "service": stringSchema(), "entrypoints": arraySchema(stringSchema()), "middlewares": arraySchema(stringSchema()), "priority": integerSchema(), "status": stringSchema(), "managed": booleanSchema(), "protected": booleanSchema(), "instances": integerSchema(), "healthy_instances": integerSchema()}, nil),
		"GatewayRevision":           objectSchema(map[string]Schema{"id": integerSchema(), "actor_id": integerSchema(), "created_at": dateTimeSchema(), "reason": stringSchema(), "status": stringSchema(), "error": stringSchema()}, nil),
		"GatewayPublication":        objectSchema(map[string]Schema{"expected_version": integerSchema(), "policies": arraySchema(refSchema("GatewayPolicy")), "reason": stringSchema(), "rollback_version": integerSchema()}, []string{"expected_version", "reason"}),
		"GatewayOverview":           objectSchema(map[string]Schema{"checked_at": dateTimeSchema(), "routes": arraySchema(refSchema("GatewayRoute")), "metrics": mapOfSchema(mapOfSchema(numberSchema())), "warnings": arraySchema(stringSchema()), "state": refSchema("GatewayState"), "policies": arraySchema(refSchema("GatewayPolicy")), "writable": booleanSchema()}, nil),
		"GatewayHistory":            objectSchema(map[string]Schema{"list": arraySchema(refSchema("GatewayRevision"))}, []string{"list"}),
		"GatewayDiagnosticRequest":  objectSchema(map[string]Schema{"url": stringSchema(), "method": stringSchema()}, []string{"url"}),
		"GatewayDiagnostic":         objectSchema(map[string]Schema{"matches": arraySchema(refSchema("GatewayRoute")), "unsupported": arraySchema(stringSchema()), "ambiguous": booleanSchema()}, nil),
	}
	for _, name := range []string{"GatewayOverview", "GatewayHistory", "GatewayRevision", "GatewayDiagnostic", "GatewayAlertTargets", "GatewayTrends", "GatewayAlertReplay"} {
		schemas[name+"Envelope"] = envelopeFor(refSchema(name))
	}
	return schemas
}
func gatewayContract(method, path string) (routeContract, bool) {
	contracts := map[string]routeContract{
		"GET /api/v1/monitor/gateway/trends":                     {ResponseSchema: "GatewayTrendsEnvelope", QueryParams: []Parameter{queryParam("service", stringSchema()), queryParam("range", Schema{Type: "string", Enum: []string{"1h", "6h", "24h"}})}},
		"GET /api/v1/monitor/gateway/alert-metrics":              {ResponseSchema: "AlertMetricListEnvelope"},
		"GET /api/v1/monitor/gateway/alert-summary":              {ResponseSchema: "AlertSummaryEnvelope"},
		"GET /api/v1/monitor/gateway/alert-targets":              {ResponseSchema: "GatewayAlertTargetsEnvelope"},
		"GET /api/v1/monitor/gateway/alert-rules":                {ResponseSchema: "AlertRuleListEnvelope", QueryParams: alertRuleQueryParams()},
		"POST /api/v1/monitor/gateway/alert-rules":               {RequestSchema: "SaveAlertRuleRequest", ResponseSchema: "AlertRuleEnvelope"},
		"PUT /api/v1/monitor/gateway/alert-rules/{id}":           {RequestSchema: "SaveAlertRuleRequest", ResponseSchema: "AlertRuleEnvelope"},
		"DELETE /api/v1/monitor/gateway/alert-rules/{id}":        {ResponseSchema: "EmptyEnvelope"},
		"POST /api/v1/monitor/gateway/alert-rules/{id}/evaluate": {ResponseSchema: "AlertEvaluationEnvelope", NoRequestBody: true},
		"GET /api/v1/monitor/gateway/alert-events":               {ResponseSchema: "AlertEventListEnvelope", QueryParams: alertEventQueryParams()},
		"GET /api/v1/monitor/gateway/alert-events/{id}/replay":   {ResponseSchema: "GatewayAlertReplayEnvelope"},
		"POST /api/v1/monitor/gateway/alert-events/{id}/retry":   {ResponseSchema: "GatewayAlertEventEnvelope", NoRequestBody: true},
		"GET /api/v1/monitor/gateway":                            {ResponseSchema: "GatewayOverviewEnvelope"},
		"GET /api/v1/monitor/gateway/revisions":                  {ResponseSchema: "GatewayHistoryEnvelope", QueryParams: []Parameter{queryParam("before", integerSchema())}},
		"POST /api/v1/monitor/gateway/revisions":                 {RequestSchema: "GatewayPublication", ResponseSchema: "GatewayRevisionEnvelope"},
		"POST /api/v1/monitor/gateway/diagnose":                  {RequestSchema: "GatewayDiagnosticRequest", ResponseSchema: "GatewayDiagnosticEnvelope"},
	}
	contract, ok := contracts[method+" "+path]
	return contract, ok
}
