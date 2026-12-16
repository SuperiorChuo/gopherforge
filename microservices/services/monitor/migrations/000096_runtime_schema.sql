-- +goose Up
-- Complete the service-owned objects previously created at process startup.
-- Existing tables retain their data, identity/serial definitions and additional
-- columns. The explicit column additions cover both clean and legacy baselines.
CREATE SCHEMA IF NOT EXISTS ai_svc;
CREATE SCHEMA IF NOT EXISTS bpm_svc;
CREATE SCHEMA IF NOT EXISTS cc_svc;
CREATE SCHEMA IF NOT EXISTS im_svc;
CREATE SCHEMA IF NOT EXISTS notify_svc;
CREATE SCHEMA IF NOT EXISTS ticket_svc;

CREATE TABLE IF NOT EXISTS ai_svc.ai_agent_eval_runs (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE ai_svc.ai_agent_eval_runs
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "suite_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "agent_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "version_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "status" varchar(24) NOT NULL DEFAULT 'running'::character varying,
    ADD COLUMN IF NOT EXISTS "total_cases" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "passed_cases" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "pass_rate" numeric NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "avg_latency_ms" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "total_tokens" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "results_json" text NOT NULL DEFAULT '[]'::text,
    ADD COLUMN IF NOT EXISTS "error_msg" text NOT NULL DEFAULT ''::text,
    ADD COLUMN IF NOT EXISTS "created_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "started_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "finished_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_ai_agent_eval_runs_agent_id ON ai_svc.ai_agent_eval_runs USING btree (agent_id);
CREATE INDEX IF NOT EXISTS idx_ai_agent_eval_runs_suite_id ON ai_svc.ai_agent_eval_runs USING btree (suite_id);
CREATE INDEX IF NOT EXISTS idx_ai_agent_eval_runs_tenant_id ON ai_svc.ai_agent_eval_runs USING btree (tenant_id);

CREATE TABLE IF NOT EXISTS ai_svc.ai_agent_eval_suites (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE ai_svc.ai_agent_eval_suites
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "agent_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "name" varchar(120) NOT NULL,
    ADD COLUMN IF NOT EXISTS "description" text NOT NULL DEFAULT ''::text,
    ADD COLUMN IF NOT EXISTS "cases_json" text NOT NULL DEFAULT '[]'::text,
    ADD COLUMN IF NOT EXISTS "created_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_ai_agent_eval_suites_agent_id ON ai_svc.ai_agent_eval_suites USING btree (agent_id);
CREATE INDEX IF NOT EXISTS idx_ai_agent_eval_suites_tenant_id ON ai_svc.ai_agent_eval_suites USING btree (tenant_id);

CREATE TABLE IF NOT EXISTS ai_svc.ai_agent_triggers (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE ai_svc.ai_agent_triggers
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "agent_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "name" varchar(120) NOT NULL,
    ADD COLUMN IF NOT EXISTS "description" varchar(255) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "trigger_type" varchar(24) NOT NULL DEFAULT 'schedule'::character varying,
    ADD COLUMN IF NOT EXISTS "interval_minutes" bigint NOT NULL DEFAULT 60,
    ADD COLUMN IF NOT EXISTS "webhook_token" varchar(96) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "input_template" text NOT NULL DEFAULT ''::text,
    ADD COLUMN IF NOT EXISTS "enabled" boolean NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS "last_triggered_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "next_run_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "last_run_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "trigger_count" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_ai_agent_triggers_agent_id ON ai_svc.ai_agent_triggers USING btree (agent_id);
CREATE INDEX IF NOT EXISTS idx_ai_agent_triggers_tenant_id ON ai_svc.ai_agent_triggers USING btree (tenant_id);
CREATE INDEX IF NOT EXISTS idx_ai_agent_triggers_webhook_token ON ai_svc.ai_agent_triggers USING btree (webhook_token);

CREATE TABLE IF NOT EXISTS ai_svc.ai_generated_images (
    "id" varchar(36) NOT NULL,
    PRIMARY KEY ("id")
);
ALTER TABLE ai_svc.ai_generated_images
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "user_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "conversation_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "model_name" varchar(100) DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "prompt" text DEFAULT ''::text,
    ADD COLUMN IF NOT EXISTS "mime_type" varchar(64) DEFAULT 'image/png'::character varying,
    ADD COLUMN IF NOT EXISTS "data" bytea NOT NULL,
    ADD COLUMN IF NOT EXISTS "source_url" text DEFAULT ''::text,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_ai_generated_images_conversation_id ON ai_svc.ai_generated_images USING btree (conversation_id);
CREATE INDEX IF NOT EXISTS idx_ai_generated_images_tenant_id ON ai_svc.ai_generated_images USING btree (tenant_id);

CREATE TABLE IF NOT EXISTS bpm_svc.bpm_callback_jobs (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE bpm_svc.bpm_callback_jobs
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "instance_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "attempts" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "next_at" timestamptz NOT NULL,
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL DEFAULT 'pending'::character varying,
    ADD COLUMN IF NOT EXISTS "last_error" varchar(500),
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_bpm_callback_due ON bpm_svc.bpm_callback_jobs USING btree (status, next_at, id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_bpm_callback_jobs_instance_id ON bpm_svc.bpm_callback_jobs USING btree (instance_id);
CREATE INDEX IF NOT EXISTS idx_bpm_callback_jobs_next_at ON bpm_svc.bpm_callback_jobs USING btree (next_at);
CREATE INDEX IF NOT EXISTS idx_bpm_callback_jobs_status ON bpm_svc.bpm_callback_jobs USING btree (status);
CREATE INDEX IF NOT EXISTS idx_bpm_callback_jobs_tenant_id ON bpm_svc.bpm_callback_jobs USING btree (tenant_id);

CREATE TABLE IF NOT EXISTS bpm_svc.bpm_cc_record (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE bpm_svc.bpm_cc_record
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "instance_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "node_id" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "node_name" varchar(128) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "user_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "read_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_bpm_cc_record_instance_id ON bpm_svc.bpm_cc_record USING btree (instance_id);
CREATE INDEX IF NOT EXISTS idx_bpm_cc_tenant_id ON bpm_svc.bpm_cc_record USING btree (tenant_id, id DESC);
CREATE INDEX IF NOT EXISTS ix_bpm_cc_user ON bpm_svc.bpm_cc_record USING btree (tenant_id, user_id);

CREATE TABLE IF NOT EXISTS bpm_svc.bpm_delegation_rule (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE bpm_svc.bpm_delegation_rule
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "principal_user_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "proxy_user_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "definition_key" varchar(64) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "start_at" timestamptz NOT NULL,
    ADD COLUMN IF NOT EXISTS "end_at" timestamptz NOT NULL,
    ADD COLUMN IF NOT EXISTS "reason" varchar(255) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "enabled" boolean NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS "created_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_bpm_delegation_lookup ON bpm_svc.bpm_delegation_rule USING btree (tenant_id, principal_user_id, enabled, start_at, end_at);
CREATE INDEX IF NOT EXISTS idx_bpm_delegation_proxy ON bpm_svc.bpm_delegation_rule USING btree (tenant_id, proxy_user_id);
CREATE INDEX IF NOT EXISTS idx_bpm_delegation_rule_proxy_user_id ON bpm_svc.bpm_delegation_rule USING btree (proxy_user_id);

CREATE TABLE IF NOT EXISTS bpm_svc.bpm_idempotency_key (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE bpm_svc.bpm_idempotency_key
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "key" varchar(128) NOT NULL,
    ADD COLUMN IF NOT EXISTS "request_hash" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "instance_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS ux_bpm_idempotency_tenant_key ON bpm_svc.bpm_idempotency_key USING btree (tenant_id, key);

CREATE TABLE IF NOT EXISTS bpm_svc.bpm_process_definition (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE bpm_svc.bpm_process_definition
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "key" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "version" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "name" varchar(128) NOT NULL,
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL DEFAULT 'draft'::character varying,
    ADD COLUMN IF NOT EXISTS "node_tree" jsonb NOT NULL,
    ADD COLUMN IF NOT EXISTS "form_schema" jsonb,
    ADD COLUMN IF NOT EXISTS "biz_type" varchar(32),
    ADD COLUMN IF NOT EXISTS "remark" varchar(256),
    ADD COLUMN IF NOT EXISTS "created_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_bpm_def_tenant_id ON bpm_svc.bpm_process_definition USING btree (tenant_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_bpm_process_definition_biz_type ON bpm_svc.bpm_process_definition USING btree (biz_type);
CREATE INDEX IF NOT EXISTS idx_bpm_process_definition_status ON bpm_svc.bpm_process_definition USING btree (status);
CREATE INDEX IF NOT EXISTS idx_bpm_process_definition_tenant_id ON bpm_svc.bpm_process_definition USING btree (tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_bpm_def_key_ver ON bpm_svc.bpm_process_definition USING btree (tenant_id, key, version);

CREATE TABLE IF NOT EXISTS bpm_svc.bpm_process_instance (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE bpm_svc.bpm_process_instance
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "definition_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "definition_key" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "title" varchar(256) NOT NULL,
    ADD COLUMN IF NOT EXISTS "biz_type" varchar(32) NOT NULL,
    ADD COLUMN IF NOT EXISTS "biz_id" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL DEFAULT 'running'::character varying,
    ADD COLUMN IF NOT EXISTS "current_node_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "form_snapshot" jsonb NOT NULL,
    ADD COLUMN IF NOT EXISTS "variables" jsonb,
    ADD COLUMN IF NOT EXISTS "initiator_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "initiator_dept" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "finished_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_bpm_inst_tenant_created ON bpm_svc.bpm_process_instance USING btree (tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_bpm_inst_tenant_def_status ON bpm_svc.bpm_process_instance USING btree (tenant_id, definition_key, status);
CREATE INDEX IF NOT EXISTS idx_bpm_inst_tenant_finished ON bpm_svc.bpm_process_instance USING btree (tenant_id, definition_key) WHERE (finished_at IS NOT NULL);
CREATE INDEX IF NOT EXISTS idx_bpm_inst_tenant_id ON bpm_svc.bpm_process_instance USING btree (tenant_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_bpm_inst_tenant_status_id ON bpm_svc.bpm_process_instance USING btree (tenant_id, status, id DESC);
CREATE INDEX IF NOT EXISTS idx_bpm_process_instance_definition_key ON bpm_svc.bpm_process_instance USING btree (definition_key);
CREATE INDEX IF NOT EXISTS ix_bpm_inst_initiator ON bpm_svc.bpm_process_instance USING btree (tenant_id, initiator_id, status);
CREATE INDEX IF NOT EXISTS ix_bpm_inst_tenant ON bpm_svc.bpm_process_instance USING btree (tenant_id, status);
CREATE UNIQUE INDEX IF NOT EXISTS ux_bpm_inst_biz_running ON bpm_svc.bpm_process_instance USING btree (tenant_id, biz_type, biz_id) WHERE ((status)::text = 'running'::text);

CREATE TABLE IF NOT EXISTS bpm_svc.bpm_process_log (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE bpm_svc.bpm_process_log
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "instance_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "node_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "task_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "action" varchar(32) NOT NULL,
    ADD COLUMN IF NOT EXISTS "operator_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "detail" jsonb,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_bpm_log_inst_id ON bpm_svc.bpm_process_log USING btree (instance_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_bpm_process_log_tenant_id ON bpm_svc.bpm_process_log USING btree (tenant_id);
CREATE INDEX IF NOT EXISTS ix_bpm_log_inst ON bpm_svc.bpm_process_log USING btree (instance_id, created_at);

CREATE TABLE IF NOT EXISTS bpm_svc.bpm_task (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE bpm_svc.bpm_task
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "instance_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "node_id" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "node_name" varchar(128) NOT NULL,
    ADD COLUMN IF NOT EXISTS "round" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "assignee_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "origin_assignee" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "add_sign_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "delegated_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "delegate_resolved_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "multi_mode" varchar(8) NOT NULL DEFAULT 'OR'::character varying,
    ADD COLUMN IF NOT EXISTS "seq_order" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL DEFAULT 'pending'::character varying,
    ADD COLUMN IF NOT EXISTS "comment" varchar(512),
    ADD COLUMN IF NOT EXISTS "timeout_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "reminded_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "acted_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_bpm_task_delegate_resolved_by ON bpm_svc.bpm_task USING btree (delegate_resolved_by);
CREATE INDEX IF NOT EXISTS idx_bpm_task_delegated_by ON bpm_svc.bpm_task USING btree (delegated_by);
CREATE INDEX IF NOT EXISTS idx_bpm_task_origin_assignee ON bpm_svc.bpm_task USING btree (origin_assignee);
CREATE INDEX IF NOT EXISTS idx_bpm_task_tenant_id ON bpm_svc.bpm_task USING btree (tenant_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_bpm_task_tenant_node_acted ON bpm_svc.bpm_task USING btree (tenant_id, node_name) WHERE (acted_at IS NOT NULL);
CREATE INDEX IF NOT EXISTS idx_bpm_task_tenant_status_id ON bpm_svc.bpm_task USING btree (tenant_id, status, id DESC);
CREATE INDEX IF NOT EXISTS ix_bpm_task_inst ON bpm_svc.bpm_task USING btree (instance_id, node_id, round);
CREATE INDEX IF NOT EXISTS ix_bpm_task_todo ON bpm_svc.bpm_task USING btree (tenant_id, assignee_id, status);

CREATE TABLE IF NOT EXISTS cc_svc.cc_account_txns (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_account_txns
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "kind" varchar(16) NOT NULL,
    ADD COLUMN IF NOT EXISTS "amount" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "balance_after" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "operator_id" bigint,
    ADD COLUMN IF NOT EXISTS "remark" varchar(256),
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_cc_account_txns_created_at ON cc_svc.cc_account_txns USING btree (created_at);
CREATE INDEX IF NOT EXISTS idx_cc_account_txns_tenant_id_desc ON cc_svc.cc_account_txns USING btree (tenant_id, id DESC);

CREATE TABLE IF NOT EXISTS cc_svc.cc_agent_status_logs (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_agent_status_logs
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "agent_ext" varchar(32) NOT NULL,
    ADD COLUMN IF NOT EXISTS "user_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "status" varchar(24) NOT NULL,
    ADD COLUMN IF NOT EXISTS "started_at" timestamptz NOT NULL,
    ADD COLUMN IF NOT EXISTS "ended_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "duration_sec" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_cc_agent_status_logs_agent_ext ON cc_svc.cc_agent_status_logs USING btree (agent_ext);
CREATE INDEX IF NOT EXISTS idx_cc_agent_status_logs_lookup ON cc_svc.cc_agent_status_logs USING btree (tenant_id, agent_ext, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_cc_agent_status_logs_started_at ON cc_svc.cc_agent_status_logs USING btree (started_at);
CREATE INDEX IF NOT EXISTS idx_cc_agent_status_logs_tenant_id ON cc_svc.cc_agent_status_logs USING btree (tenant_id);
CREATE INDEX IF NOT EXISTS idx_cc_agent_status_logs_tenant_started ON cc_svc.cc_agent_status_logs USING btree (tenant_id, started_at);

CREATE TABLE IF NOT EXISTS cc_svc.cc_agents (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_agents
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "user_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "extension" varchar(32) NOT NULL,
    ADD COLUMN IF NOT EXISTS "display_name" varchar(64),
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_agents_extension ON cc_svc.cc_agents USING btree (extension);
CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_agents_tenant_user ON cc_svc.cc_agents USING btree (tenant_id, user_id);

CREATE TABLE IF NOT EXISTS cc_svc.cc_billing_accounts (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_billing_accounts
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "balance" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "credit_limit" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL DEFAULT 'normal'::character varying,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_cc_billing_accounts_status_tenant ON cc_svc.cc_billing_accounts USING btree (status, tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_cc_billing_accounts_tenant_id ON cc_svc.cc_billing_accounts USING btree (tenant_id);

CREATE TABLE IF NOT EXISTS cc_svc.cc_bills (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_bills
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "period" varchar(7) NOT NULL,
    ADD COLUMN IF NOT EXISTS "call_count" bigint,
    ADD COLUMN IF NOT EXISTS "total_bill_sec" bigint,
    ADD COLUMN IF NOT EXISTS "total_amount" bigint,
    ADD COLUMN IF NOT EXISTS "generated_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_bills_tenant_period ON cc_svc.cc_bills USING btree (tenant_id, period);

CREATE TABLE IF NOT EXISTS cc_svc.cc_call_charges (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_call_charges
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "call_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "caller" varchar(64),
    ADD COLUMN IF NOT EXISTS "callee" varchar(64),
    ADD COLUMN IF NOT EXISTS "bill_sec" bigint,
    ADD COLUMN IF NOT EXISTS "rate_id" bigint,
    ADD COLUMN IF NOT EXISTS "amount" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "balance_after" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS idx_cc_call_charges_call_id ON cc_svc.cc_call_charges USING btree (call_id);
CREATE INDEX IF NOT EXISTS idx_cc_call_charges_tenant_created ON cc_svc.cc_call_charges USING btree (tenant_id, created_at);
CREATE INDEX IF NOT EXISTS idx_cc_call_charges_tenant_id_desc ON cc_svc.cc_call_charges USING btree (tenant_id, id DESC);

CREATE TABLE IF NOT EXISTS cc_svc.cc_call_settlements (
    "call_id" varchar(64) NOT NULL,
    PRIMARY KEY ("call_id")
);
ALTER TABLE cc_svc.cc_call_settlements
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "direction" varchar(16),
    ADD COLUMN IF NOT EXISTS "caller" varchar(64),
    ADD COLUMN IF NOT EXISTS "callee" varchar(64),
    ADD COLUMN IF NOT EXISTS "bill_sec" bigint,
    ADD COLUMN IF NOT EXISTS "rate_id" bigint,
    ADD COLUMN IF NOT EXISTS "amount" bigint,
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL,
    ADD COLUMN IF NOT EXISTS "attempts" bigint,
    ADD COLUMN IF NOT EXISTS "next_attempt" timestamptz NOT NULL,
    ADD COLUMN IF NOT EXISTS "last_error" text,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_cc_call_settlements_tenant_id ON cc_svc.cc_call_settlements USING btree (tenant_id);
CREATE INDEX IF NOT EXISTS idx_cc_due_settlements ON cc_svc.cc_call_settlements USING btree (status, next_attempt);

CREATE TABLE IF NOT EXISTS cc_svc.cc_calls (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_calls
    ADD COLUMN IF NOT EXISTS "settlement_version" smallint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "call_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "direction" varchar(16),
    ADD COLUMN IF NOT EXISTS "caller" varchar(64),
    ADD COLUMN IF NOT EXISTS "callee" varchar(64),
    ADD COLUMN IF NOT EXISTS "agent_ext" varchar(32),
    ADD COLUMN IF NOT EXISTS "agent_user_id" bigint,
    ADD COLUMN IF NOT EXISTS "queue" varchar(64),
    ADD COLUMN IF NOT EXISTS "status" varchar(32),
    ADD COLUMN IF NOT EXISTS "hangup_cause" varchar(64),
    ADD COLUMN IF NOT EXISTS "hangup_class" varchar(16),
    ADD COLUMN IF NOT EXISTS "duration_sec" bigint,
    ADD COLUMN IF NOT EXISTS "recording" varchar(512),
    ADD COLUMN IF NOT EXISTS "collected_digits" varchar(64),
    ADD COLUMN IF NOT EXISTS "disposition" varchar(32) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "wrap_up_note" text NOT NULL DEFAULT ''::text,
    ADD COLUMN IF NOT EXISTS "tags_json" text NOT NULL DEFAULT '[]'::text,
    ADD COLUMN IF NOT EXISTS "callback_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "wrap_up_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "wrap_up_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "started_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "answered_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "ended_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_cc_calls_agent_ext ON cc_svc.cc_calls USING btree (agent_ext);
CREATE INDEX IF NOT EXISTS idx_cc_calls_agent_user_id ON cc_svc.cc_calls USING btree (agent_user_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_cc_calls_call_id ON cc_svc.cc_calls USING btree (call_id);
CREATE INDEX IF NOT EXISTS idx_cc_calls_caller ON cc_svc.cc_calls USING btree (caller);
CREATE INDEX IF NOT EXISTS idx_cc_calls_tenant_created ON cc_svc.cc_calls USING btree (tenant_id, created_at);
CREATE INDEX IF NOT EXISTS idx_cc_calls_tenant_disposition ON cc_svc.cc_calls USING btree (tenant_id, disposition) WHERE ((disposition)::text <> ''::text);
CREATE INDEX IF NOT EXISTS idx_cc_calls_tenant_id_desc ON cc_svc.cc_calls USING btree (tenant_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_cc_calls_tenant_started ON cc_svc.cc_calls USING btree (tenant_id, started_at);
CREATE INDEX IF NOT EXISTS idx_cc_calls_tenant_status_id ON cc_svc.cc_calls USING btree (tenant_id, status, id DESC);

CREATE TABLE IF NOT EXISTS cc_svc.cc_campaign_leads (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_campaign_leads
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "campaign_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "phone" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "customer_name" varchar(128) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "extra_note" varchar(255) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL DEFAULT 'pending'::character varying,
    ADD COLUMN IF NOT EXISTS "disposition" varchar(32) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "attempts" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "assigned_ext" varchar(32) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "assigned_user_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "last_call_id" varchar(64) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "last_dialed_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "remark" text NOT NULL DEFAULT ''::text,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_cc_campaign_leads_campaign_id ON cc_svc.cc_campaign_leads USING btree (campaign_id);
CREATE INDEX IF NOT EXISTS idx_cc_campaign_leads_claim ON cc_svc.cc_campaign_leads USING btree (tenant_id, campaign_id, status, id);
CREATE INDEX IF NOT EXISTS idx_cc_campaign_leads_status ON cc_svc.cc_campaign_leads USING btree (status);
CREATE INDEX IF NOT EXISTS idx_cc_campaign_leads_tenant_id ON cc_svc.cc_campaign_leads USING btree (tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_campaign_leads_camp_phone ON cc_svc.cc_campaign_leads USING btree (campaign_id, phone);

CREATE TABLE IF NOT EXISTS cc_svc.cc_campaigns (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_campaigns
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "name" varchar(128) NOT NULL,
    ADD COLUMN IF NOT EXISTS "description" varchar(255) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "script" text NOT NULL DEFAULT ''::text,
    ADD COLUMN IF NOT EXISTS "caller_ext" varchar(32) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL DEFAULT 'draft'::character varying,
    ADD COLUMN IF NOT EXISTS "total_leads" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "dialed_count" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "connected_count" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_cc_campaigns_tenant_id ON cc_svc.cc_campaigns USING btree (tenant_id);
CREATE INDEX IF NOT EXISTS idx_cc_campaigns_tenant_id_desc ON cc_svc.cc_campaigns USING btree (tenant_id, id DESC);

CREATE TABLE IF NOT EXISTS cc_svc.cc_contacts (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_contacts
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "number" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "name" varchar(128) NOT NULL,
    ADD COLUMN IF NOT EXISTS "remark" varchar(256),
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_contacts_tenant_num ON cc_svc.cc_contacts USING btree (tenant_id, number);

CREATE TABLE IF NOT EXISTS cc_svc.cc_prepaid_holds (
    "tenant_id" bigint NOT NULL,
    "call_id" varchar(64) NOT NULL,
    PRIMARY KEY ("tenant_id", "call_id")
);
ALTER TABLE cc_svc.cc_prepaid_holds
    ADD COLUMN IF NOT EXISTS "amount_fen" bigint,
    ADD COLUMN IF NOT EXISTS "max_duration" bigint,
    ADD COLUMN IF NOT EXISTS "active" boolean NOT NULL,
    ADD COLUMN IF NOT EXISTS "ended" boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS "pending" boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS "expires_at" timestamptz NOT NULL;
CREATE INDEX IF NOT EXISTS idx_cc_live_holds ON cc_svc.cc_prepaid_holds USING btree (tenant_id, active, expires_at);
CREATE INDEX IF NOT EXISTS idx_cc_prepaid_holds_expires_at ON cc_svc.cc_prepaid_holds USING btree (expires_at);

CREATE TABLE IF NOT EXISTS cc_svc.cc_qc_keywords (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_qc_keywords
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "word" varchar(128),
    ADD COLUMN IF NOT EXISTS "type" varchar(16),
    ADD COLUMN IF NOT EXISTS "remark" varchar(256),
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_cc_qc_keywords_tenant_id ON cc_svc.cc_qc_keywords USING btree (tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_cc_qc_keyword_tenant_word ON cc_svc.cc_qc_keywords USING btree (tenant_id, word);

CREATE TABLE IF NOT EXISTS cc_svc.cc_qc_results (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_qc_results
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "call_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "score" bigint,
    ADD COLUMN IF NOT EXISTS "hits" jsonb,
    ADD COLUMN IF NOT EXISTS "qc_mode" varchar(32) DEFAULT 'keyword'::character varying,
    ADD COLUMN IF NOT EXISTS "llm_score" bigint,
    ADD COLUMN IF NOT EXISTS "llm_summary" text,
    ADD COLUMN IF NOT EXISTS "speaker_analysis_json" jsonb,
    ADD COLUMN IF NOT EXISTS "review_status" varchar(16) NOT NULL DEFAULT 'unreviewed'::character varying,
    ADD COLUMN IF NOT EXISTS "manual_score" bigint,
    ADD COLUMN IF NOT EXISTS "scorecard_json" jsonb NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS "review_comment" text NOT NULL DEFAULT ''::text,
    ADD COLUMN IF NOT EXISTS "reviewed_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "reviewed_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "appeal_reason" text NOT NULL DEFAULT ''::text,
    ADD COLUMN IF NOT EXISTS "appealed_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "appealed_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS idx_cc_qc_results_call_id ON cc_svc.cc_qc_results USING btree (call_id);
CREATE INDEX IF NOT EXISTS idx_cc_qc_results_tenant_created ON cc_svc.cc_qc_results USING btree (tenant_id, created_at);
CREATE INDEX IF NOT EXISTS idx_cc_qc_results_tenant_id_desc ON cc_svc.cc_qc_results USING btree (tenant_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_cc_qc_results_tenant_review ON cc_svc.cc_qc_results USING btree (tenant_id, review_status, id DESC);

CREATE TABLE IF NOT EXISTS cc_svc.cc_rate_versions (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_rate_versions
    ADD COLUMN IF NOT EXISTS "rate_id" bigint,
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "prefix" varchar(32) NOT NULL,
    ADD COLUMN IF NOT EXISTS "rate_per_min" bigint,
    ADD COLUMN IF NOT EXISTS "billing_step" bigint,
    ADD COLUMN IF NOT EXISTS "connect_fee" bigint,
    ADD COLUMN IF NOT EXISTS "valid_from" timestamptz,
    ADD COLUMN IF NOT EXISTS "valid_until" timestamptz NOT NULL;
CREATE INDEX IF NOT EXISTS idx_cc_tariff_interval ON cc_svc.cc_rate_versions USING btree (tenant_id, valid_until);

CREATE TABLE IF NOT EXISTS cc_svc.cc_rates (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_rates
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "prefix" varchar(32) NOT NULL,
    ADD COLUMN IF NOT EXISTS "name" varchar(64),
    ADD COLUMN IF NOT EXISTS "rate_per_min" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "billing_step" bigint NOT NULL DEFAULT 60,
    ADD COLUMN IF NOT EXISTS "connect_fee" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_rates_tenant_prefix ON cc_svc.cc_rates USING btree (tenant_id, prefix);

CREATE TABLE IF NOT EXISTS cc_svc.cc_risk_attempts (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_risk_attempts
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "from_ext" varchar(32),
    ADD COLUMN IF NOT EXISTS "callee" varchar(64),
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_cc_risk_attempts_callee ON cc_svc.cc_risk_attempts USING btree (callee);
CREATE INDEX IF NOT EXISTS idx_cc_risk_attempts_created_at ON cc_svc.cc_risk_attempts USING btree (created_at);
CREATE INDEX IF NOT EXISTS idx_cc_risk_attempts_from_ext ON cc_svc.cc_risk_attempts USING btree (from_ext);
CREATE INDEX IF NOT EXISTS idx_cc_risk_attempts_tenant_callee_created ON cc_svc.cc_risk_attempts USING btree (tenant_id, callee, created_at);
CREATE INDEX IF NOT EXISTS idx_cc_risk_attempts_tenant_created ON cc_svc.cc_risk_attempts USING btree (tenant_id, created_at);
CREATE INDEX IF NOT EXISTS idx_cc_risk_attempts_tenant_ext_created ON cc_svc.cc_risk_attempts USING btree (tenant_id, from_ext, created_at);
CREATE INDEX IF NOT EXISTS idx_cc_risk_attempts_tenant_id ON cc_svc.cc_risk_attempts USING btree (tenant_id);

CREATE TABLE IF NOT EXISTS cc_svc.cc_risk_list_entries (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_risk_list_entries
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "number" varchar(32) NOT NULL,
    ADD COLUMN IF NOT EXISTS "match" varchar(8) NOT NULL,
    ADD COLUMN IF NOT EXISTS "list_type" varchar(8) NOT NULL,
    ADD COLUMN IF NOT EXISTS "remark" varchar(128),
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_cc_risk_lists_tenant_id_desc ON cc_svc.cc_risk_list_entries USING btree (tenant_id, id DESC);
CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_risk_lists_tenant_number_type ON cc_svc.cc_risk_list_entries USING btree (tenant_id, number, list_type);

CREATE TABLE IF NOT EXISTS cc_svc.cc_risk_policies (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_risk_policies
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "outbound_start" varchar(8),
    ADD COLUMN IF NOT EXISTS "outbound_end" varchar(8),
    ADD COLUMN IF NOT EXISTS "outbound_weekdays" varchar(32),
    ADD COLUMN IF NOT EXISTS "max_calls_per_number_per_hour" bigint,
    ADD COLUMN IF NOT EXISTS "max_calls_per_agent_per_hour" bigint,
    ADD COLUMN IF NOT EXISTS "max_calls_per_tenant_per_min" bigint,
    ADD COLUMN IF NOT EXISTS "blocked_prefixes" varchar(256),
    ADD COLUMN IF NOT EXISTS "max_rate_per_min" bigint,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS idx_cc_risk_policies_tenant_id ON cc_svc.cc_risk_policies USING btree (tenant_id);

CREATE TABLE IF NOT EXISTS cc_svc.cc_transcribe_jobs (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_transcribe_jobs
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "call_id" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "recording_file" varchar(160) NOT NULL,
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL DEFAULT 'pending'::character varying,
    ADD COLUMN IF NOT EXISTS "attempts" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "max_attempts" bigint NOT NULL DEFAULT 3,
    ADD COLUMN IF NOT EXISTS "error" varchar(512),
    ADD COLUMN IF NOT EXISTS "requested_by" bigint,
    ADD COLUMN IF NOT EXISTS "score" bigint,
    ADD COLUMN IF NOT EXISTS "started_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "finished_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_cc_transcribe_jobs_status_id ON cc_svc.cc_transcribe_jobs USING btree (status, id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_transcribe_jobs_tenant_call ON cc_svc.cc_transcribe_jobs USING btree (tenant_id, call_id);

CREATE TABLE IF NOT EXISTS cc_svc.cc_transcripts (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_transcripts
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "call_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "text" text,
    ADD COLUMN IF NOT EXISTS "segments" jsonb,
    ADD COLUMN IF NOT EXISTS "status" varchar(16),
    ADD COLUMN IF NOT EXISTS "error" varchar(512),
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS idx_cc_transcripts_call_id ON cc_svc.cc_transcripts USING btree (call_id);
CREATE INDEX IF NOT EXISTS idx_cc_transcripts_tenant_id ON cc_svc.cc_transcripts USING btree (tenant_id);

CREATE TABLE IF NOT EXISTS cc_svc.cc_voice_notifies (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_voice_notifies
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "to" varchar(32) NOT NULL,
    ADD COLUMN IF NOT EXISTS "text" varchar(512) NOT NULL,
    ADD COLUMN IF NOT EXISTS "gateway" varchar(64),
    ADD COLUMN IF NOT EXISTS "prompt_file" varchar(128),
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL,
    ADD COLUMN IF NOT EXISTS "error" varchar(512),
    ADD COLUMN IF NOT EXISTS "reply" varchar(256),
    ADD COLUMN IF NOT EXISTS "call_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "hangup_class" varchar(16),
    ADD COLUMN IF NOT EXISTS "operator_id" bigint,
    ADD COLUMN IF NOT EXISTS "ref_type" varchar(32),
    ADD COLUMN IF NOT EXISTS "ref_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "started_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "finished_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_cc_voice_notifies_call_id ON cc_svc.cc_voice_notifies USING btree (call_id);
CREATE INDEX IF NOT EXISTS idx_cc_voice_notifies_ref_id ON cc_svc.cc_voice_notifies USING btree (ref_id);
CREATE INDEX IF NOT EXISTS idx_cc_voice_notifies_ref_type ON cc_svc.cc_voice_notifies USING btree (ref_type);
CREATE INDEX IF NOT EXISTS idx_cc_voice_notifies_status ON cc_svc.cc_voice_notifies USING btree (status);
CREATE INDEX IF NOT EXISTS idx_cc_voice_notifies_status_id ON cc_svc.cc_voice_notifies USING btree (status, id);
CREATE INDEX IF NOT EXISTS idx_cc_voice_notifies_tenant_id ON cc_svc.cc_voice_notifies USING btree (tenant_id);
CREATE INDEX IF NOT EXISTS idx_cc_voice_notifies_tenant_id_desc ON cc_svc.cc_voice_notifies USING btree (tenant_id, id DESC);

CREATE TABLE IF NOT EXISTS cc_svc.cc_webhook_logs (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE cc_svc.cc_webhook_logs
    ADD COLUMN IF NOT EXISTS "event" varchar(64),
    ADD COLUMN IF NOT EXISTS "call_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "body" text,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_cc_webhook_logs_call_id ON cc_svc.cc_webhook_logs USING btree (call_id);
CREATE INDEX IF NOT EXISTS idx_cc_webhook_logs_created ON cc_svc.cc_webhook_logs USING btree (created_at);
CREATE INDEX IF NOT EXISTS idx_cc_webhook_logs_event ON cc_svc.cc_webhook_logs USING btree (event);

CREATE TABLE IF NOT EXISTS im_svc.im_agent_presence (
    "agent_user_id" bigserial,
    PRIMARY KEY ("agent_user_id")
);
ALTER TABLE im_svc.im_agent_presence
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL DEFAULT 'offline'::character varying,
    ADD COLUMN IF NOT EXISTS "display_name" varchar(128),
    ADD COLUMN IF NOT EXISTS "last_seen_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_im_agent_presence_status ON im_svc.im_agent_presence USING btree (status);

CREATE TABLE IF NOT EXISTS im_svc.im_agent_skills (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE im_svc.im_agent_skills
    ADD COLUMN IF NOT EXISTS "agent_user_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "skill_group_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "max_concurrent" bigint NOT NULL DEFAULT 5,
    ADD COLUMN IF NOT EXISTS "status" smallint DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_im_agent_skills_agent_user_id ON im_svc.im_agent_skills USING btree (agent_user_id);
CREATE INDEX IF NOT EXISTS idx_im_agent_skills_skill_group_id ON im_svc.im_agent_skills USING btree (skill_group_id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_agent_skill ON im_svc.im_agent_skills USING btree (agent_user_id, skill_group_id);

CREATE TABLE IF NOT EXISTS im_svc.im_conversations (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE im_svc.im_conversations
    ADD COLUMN IF NOT EXISTS "public_id" uuid NOT NULL,
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "site_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "channel" varchar(32) NOT NULL DEFAULT 'h5'::character varying,
    ADD COLUMN IF NOT EXISTS "visitor_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "agent_user_id" bigint,
    ADD COLUMN IF NOT EXISTS "skill_group_id" bigint,
    ADD COLUMN IF NOT EXISTS "status" varchar(32) NOT NULL DEFAULT 'queued'::character varying,
    ADD COLUMN IF NOT EXISTS "context" text,
    ADD COLUMN IF NOT EXISTS "close_reason" varchar(64),
    ADD COLUMN IF NOT EXISTS "summary" text,
    ADD COLUMN IF NOT EXISTS "queued_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "assigned_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "first_agent_reply_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "closed_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "human_transferred" boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS "has_offline_message" boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS "qa_score" smallint,
    ADD COLUMN IF NOT EXISTS "qa_risk_level" varchar(16) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "qa_report" text NOT NULL DEFAULT ''::text,
    ADD COLUMN IF NOT EXISTS "last_message_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "last_message_preview" varchar(256),
    ADD COLUMN IF NOT EXISTS "last_seq" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "agent_last_read_seq" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "visitor_last_read_seq" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "rating_score" smallint,
    ADD COLUMN IF NOT EXISTS "rating_comment" varchar(512),
    ADD COLUMN IF NOT EXISTS "rated_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_im_conversations_agent_status ON im_svc.im_conversations USING btree (agent_user_id, status);
CREATE INDEX IF NOT EXISTS idx_im_conversations_closed_cleanup ON im_svc.im_conversations USING btree (closed_at) WHERE ((status)::text = 'closed'::text);
CREATE UNIQUE INDEX IF NOT EXISTS idx_im_conversations_public_id ON im_svc.im_conversations USING btree (public_id);
CREATE INDEX IF NOT EXISTS idx_im_conversations_site_id ON im_svc.im_conversations USING btree (site_id);
CREATE INDEX IF NOT EXISTS idx_im_conversations_skill_group_id ON im_svc.im_conversations USING btree (skill_group_id);
CREATE INDEX IF NOT EXISTS idx_im_conversations_visitor_id ON im_svc.im_conversations USING btree (visitor_id);
CREATE INDEX IF NOT EXISTS idx_im_conversations_wb_list ON im_svc.im_conversations USING btree (tenant_id, status, last_message_at DESC NULLS LAST);

CREATE TABLE IF NOT EXISTS im_svc.im_kb_daily_stats (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE im_svc.im_kb_daily_stats
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "day" varchar(10) NOT NULL,
    ADD COLUMN IF NOT EXISTS "hits" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "misses" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "vector_hits" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "keyword_hits" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "vector_errors" bigint NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX IF NOT EXISTS ux_im_kb_stat_day ON im_svc.im_kb_daily_stats USING btree (tenant_id, day);

CREATE TABLE IF NOT EXISTS im_svc.im_kb_misses (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE im_svc.im_kb_misses
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "site_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "conversation_public_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "visitor_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "question" text NOT NULL,
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL DEFAULT 'open'::character varying,
    ADD COLUMN IF NOT EXISTS "note" text,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_im_kb_misses_conversation_public_id ON im_svc.im_kb_misses USING btree (conversation_public_id);
CREATE INDEX IF NOT EXISTS idx_im_kb_misses_site_id ON im_svc.im_kb_misses USING btree (site_id);
CREATE INDEX IF NOT EXISTS idx_im_kb_misses_status ON im_svc.im_kb_misses USING btree (status);
CREATE INDEX IF NOT EXISTS idx_im_kb_misses_tenant_id ON im_svc.im_kb_misses USING btree (tenant_id);
CREATE INDEX IF NOT EXISTS idx_im_kb_misses_visitor_id ON im_svc.im_kb_misses USING btree (visitor_id);

CREATE TABLE IF NOT EXISTS im_svc.im_messages (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE im_svc.im_messages
    ADD COLUMN IF NOT EXISTS "conversation_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "client_msg_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "sender_type" varchar(16) NOT NULL,
    ADD COLUMN IF NOT EXISTS "sender_id" bigint,
    ADD COLUMN IF NOT EXISTS "msg_type" varchar(32) NOT NULL DEFAULT 'text'::character varying,
    ADD COLUMN IF NOT EXISTS "content" text NOT NULL,
    ADD COLUMN IF NOT EXISTS "visibility" varchar(16) NOT NULL DEFAULT 'public'::character varying,
    ADD COLUMN IF NOT EXISTS "feedback" varchar(16) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "seq" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_im_messages_conv_client ON im_svc.im_messages USING btree (conversation_id, client_msg_id) WHERE (client_msg_id IS NOT NULL);
CREATE UNIQUE INDEX IF NOT EXISTS ux_im_messages_conv_seq ON im_svc.im_messages USING btree (conversation_id, seq);

CREATE TABLE IF NOT EXISTS im_svc.im_quick_replies (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE im_svc.im_quick_replies
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "title" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "content" text NOT NULL,
    ADD COLUMN IF NOT EXISTS "category" varchar(64) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "scope" varchar(16) NOT NULL DEFAULT 'team'::character varying,
    ADD COLUMN IF NOT EXISTS "sort" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_im_quick_replies_tenant_id ON im_svc.im_quick_replies USING btree (tenant_id);

CREATE TABLE IF NOT EXISTS im_svc.im_sensitive_words (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE im_svc.im_sensitive_words
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "word" varchar(128) NOT NULL,
    ADD COLUMN IF NOT EXISTS "action" varchar(16) NOT NULL DEFAULT 'mask'::character varying,
    ADD COLUMN IF NOT EXISTS "tag" varchar(64),
    ADD COLUMN IF NOT EXISTS "status" smallint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "created_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS ux_im_sensitive_tenant_word ON im_svc.im_sensitive_words USING btree (tenant_id, word);

CREATE TABLE IF NOT EXISTS im_svc.im_sites (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE im_svc.im_sites
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "app_key" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "app_secret" varchar(128) NOT NULL,
    ADD COLUMN IF NOT EXISTS "name" varchar(128) NOT NULL,
    ADD COLUMN IF NOT EXISTS "allowed_origins" text,
    ADD COLUMN IF NOT EXISTS "welcome_text" text,
    ADD COLUMN IF NOT EXISTS "status" smallint DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "bot_enabled" boolean DEFAULT true,
    ADD COLUMN IF NOT EXISTS "bot_system_prompt" text,
    ADD COLUMN IF NOT EXISTS "bot_kb_enabled" boolean NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS "bot_model_id" bigint,
    ADD COLUMN IF NOT EXISTS "kb_collection_id" bigint,
    ADD COLUMN IF NOT EXISTS "auto_transfer_miss_count" bigint NOT NULL DEFAULT 3,
    ADD COLUMN IF NOT EXISTS "bot_tools_enabled" boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS "intent_routing_rules" text NOT NULL DEFAULT ''::text,
    ADD COLUMN IF NOT EXISTS "sla_queue_seconds" bigint NOT NULL DEFAULT 60,
    ADD COLUMN IF NOT EXISTS "sla_reply_seconds" bigint NOT NULL DEFAULT 90,
    ADD COLUMN IF NOT EXISTS "auto_qa_enabled" boolean NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS "hmac_secret_enabled" boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS "default_skill_group_id" bigint,
    ADD COLUMN IF NOT EXISTS "business_hours" text,
    ADD COLUMN IF NOT EXISTS "widget_config" text,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS idx_im_sites_app_key ON im_svc.im_sites USING btree (app_key);
CREATE INDEX IF NOT EXISTS idx_im_sites_tenant_id ON im_svc.im_sites USING btree (tenant_id);

CREATE TABLE IF NOT EXISTS im_svc.im_skill_groups (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE im_svc.im_skill_groups
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "name" varchar(128) NOT NULL,
    ADD COLUMN IF NOT EXISTS "code" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "strategy" varchar(32) NOT NULL DEFAULT 'round_robin'::character varying,
    ADD COLUMN IF NOT EXISTS "status" smallint DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "rr_cursor" bigint DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_im_skill_groups_tenant_id ON im_svc.im_skill_groups USING btree (tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_im_skill_groups_tenant_code ON im_svc.im_skill_groups USING btree (tenant_id, code);

CREATE TABLE IF NOT EXISTS im_svc.im_visitors (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE im_svc.im_visitors
    ADD COLUMN IF NOT EXISTS "site_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "guest_key" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "user_id" bigint,
    ADD COLUMN IF NOT EXISTS "display_name" varchar(128),
    ADD COLUMN IF NOT EXISTS "phone" varchar(32),
    ADD COLUMN IF NOT EXISTS "email" varchar(128),
    ADD COLUMN IF NOT EXISTS "wechat" varchar(64),
    ADD COLUMN IF NOT EXISTS "meta" text,
    ADD COLUMN IF NOT EXISTS "note" text,
    ADD COLUMN IF NOT EXISTS "tags" text NOT NULL DEFAULT '[]'::text,
    ADD COLUMN IF NOT EXISTS "banned" boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS "last_seen_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS ux_site_guest ON im_svc.im_visitors USING btree (site_id, guest_key);

-- The existing 109 layout stores its notification data in public. Fresh
-- installations own these tables in notify_svc. Patch the actual relation in
-- place and never create an empty shadow table in front of existing rows.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION pg_temp.gak_notify_schema_96(relation_name text, statements text[])
RETURNS void LANGUAGE plpgsql AS $fn$
DECLARE
    target_schema text := 'notify_svc';
    ddl text;
BEGIN
    IF to_regclass(format('public.%I', relation_name)) IS NOT NULL THEN
        IF to_regclass(format('notify_svc.%I', relation_name)) IS NOT NULL THEN
            RAISE EXCEPTION 'notification relation % exists in both public and notify_svc; resolve ownership before migration 96', relation_name;
        END IF;
        target_schema := 'public';
    END IF;
    FOREACH ddl IN ARRAY statements LOOP
        EXECUTE replace(ddl, 'notify_svc.', target_schema || '.');
    END LOOP;
END
$fn$;
-- +goose StatementEnd

SELECT pg_temp.gak_notify_schema_96('notify_delivery_logs', ARRAY[
    $ddl$CREATE TABLE IF NOT EXISTS notify_svc.notify_delivery_logs (
    "id" bigserial,
    PRIMARY KEY ("id")
)$ddl$,
    $ddl$ALTER TABLE notify_svc.notify_delivery_logs
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "user_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "message_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "template_code" varchar(64),
    ADD COLUMN IF NOT EXISTS "channel" varchar(16) NOT NULL,
    ADD COLUMN IF NOT EXISTS "target" varchar(256),
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL,
    ADD COLUMN IF NOT EXISTS "detail" varchar(512),
    ADD COLUMN IF NOT EXISTS "ref_type" varchar(32),
    ADD COLUMN IF NOT EXISTS "ref_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_delivery_logs_channel ON notify_svc.notify_delivery_logs USING btree (channel)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_delivery_logs_message_id ON notify_svc.notify_delivery_logs USING btree (message_id)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_delivery_logs_ref_id ON notify_svc.notify_delivery_logs USING btree (ref_id)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_delivery_logs_ref_type ON notify_svc.notify_delivery_logs USING btree (ref_type)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_delivery_logs_status ON notify_svc.notify_delivery_logs USING btree (status)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_delivery_logs_template_code ON notify_svc.notify_delivery_logs USING btree (template_code)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_delivery_logs_tenant_id ON notify_svc.notify_delivery_logs USING btree (tenant_id)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_delivery_logs_user_id ON notify_svc.notify_delivery_logs USING btree (user_id)$ddl$
]);

SELECT pg_temp.gak_notify_schema_96('notify_messages', ARRAY[
    $ddl$CREATE TABLE IF NOT EXISTS notify_svc.notify_messages (
    "id" bigserial,
    PRIMARY KEY ("id")
)$ddl$,
    $ddl$ALTER TABLE notify_svc.notify_messages
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "user_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "template_code" varchar(64),
    ADD COLUMN IF NOT EXISTS "title" varchar(256) NOT NULL,
    ADD COLUMN IF NOT EXISTS "content" text NOT NULL,
    ADD COLUMN IF NOT EXISTS "link" varchar(512),
    ADD COLUMN IF NOT EXISTS "type" varchar(32) NOT NULL DEFAULT 'notice'::character varying,
    ADD COLUMN IF NOT EXISTS "ref_type" varchar(32),
    ADD COLUMN IF NOT EXISTS "ref_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "read_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_messages_created_at ON notify_svc.notify_messages USING btree (created_at)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_messages_dedupe ON notify_svc.notify_messages USING btree (tenant_id, user_id, ref_type, ref_id, created_at)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_messages_list ON notify_svc.notify_messages USING btree (tenant_id, user_id, id DESC)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_messages_template_code ON notify_svc.notify_messages USING btree (template_code)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_messages_type ON notify_svc.notify_messages USING btree (type)$ddl$
]);

SELECT pg_temp.gak_notify_schema_96('notify_outbox_jobs', ARRAY[
    $ddl$CREATE TABLE IF NOT EXISTS notify_svc.notify_outbox_jobs (
    "id" bigserial,
    PRIMARY KEY ("id")
)$ddl$,
    $ddl$ALTER TABLE notify_svc.notify_outbox_jobs
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "user_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "message_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "template_code" varchar(64),
    ADD COLUMN IF NOT EXISTS "ref_type" varchar(32),
    ADD COLUMN IF NOT EXISTS "ref_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "channels" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "contact_email" varchar(256),
    ADD COLUMN IF NOT EXISTS "contact_phone" varchar(64),
    ADD COLUMN IF NOT EXISTS "payload_json" text NOT NULL,
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL DEFAULT 'pending'::character varying,
    ADD COLUMN IF NOT EXISTS "attempts" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "max_attempts" bigint NOT NULL DEFAULT 5,
    ADD COLUMN IF NOT EXISTS "next_at" timestamptz NOT NULL,
    ADD COLUMN IF NOT EXISTS "last_error" varchar(512),
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_outbox_jobs_claim ON notify_svc.notify_outbox_jobs USING btree (status, next_at, id)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_outbox_jobs_message_id ON notify_svc.notify_outbox_jobs USING btree (message_id)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_outbox_jobs_next_at ON notify_svc.notify_outbox_jobs USING btree (next_at)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_outbox_jobs_status ON notify_svc.notify_outbox_jobs USING btree (status)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_outbox_jobs_tenant_id ON notify_svc.notify_outbox_jobs USING btree (tenant_id)$ddl$,
    $ddl$CREATE INDEX IF NOT EXISTS idx_notify_outbox_jobs_user_id ON notify_svc.notify_outbox_jobs USING btree (user_id)$ddl$
]);

SELECT pg_temp.gak_notify_schema_96('notify_templates', ARRAY[
    $ddl$CREATE TABLE IF NOT EXISTS notify_svc.notify_templates (
    "id" bigserial,
    PRIMARY KEY ("id")
)$ddl$,
    $ddl$ALTER TABLE notify_svc.notify_templates
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "code" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "title_tpl" varchar(256) NOT NULL,
    ADD COLUMN IF NOT EXISTS "body_tpl" text NOT NULL,
    ADD COLUMN IF NOT EXISTS "link_tpl" varchar(512),
    ADD COLUMN IF NOT EXISTS "channel" varchar(16) NOT NULL DEFAULT 'inbox'::character varying,
    ADD COLUMN IF NOT EXISTS "channels" varchar(64) NOT NULL DEFAULT 'inbox'::character varying,
    ADD COLUMN IF NOT EXISTS "enabled" boolean NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz$ddl$,
    $ddl$CREATE UNIQUE INDEX IF NOT EXISTS ux_notify_tpl_code ON notify_svc.notify_templates USING btree (tenant_id, code)$ddl$
]);

SELECT pg_temp.gak_notify_schema_96('notify_user_preferences', ARRAY[
    $ddl$CREATE TABLE IF NOT EXISTS notify_svc.notify_user_preferences (
    "id" bigserial,
    PRIMARY KEY ("id")
)$ddl$,
    $ddl$ALTER TABLE notify_svc.notify_user_preferences
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "user_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "muted_types_json" text NOT NULL DEFAULT '[]'::text,
    ADD COLUMN IF NOT EXISTS "disabled_channels_json" text NOT NULL DEFAULT '[]'::text,
    ADD COLUMN IF NOT EXISTS "dnd_enabled" boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS "dnd_start" varchar(8) NOT NULL DEFAULT '22:00'::character varying,
    ADD COLUMN IF NOT EXISTS "dnd_end" varchar(8) NOT NULL DEFAULT '08:00'::character varying,
    ADD COLUMN IF NOT EXISTS "dnd_timezone" varchar(64) NOT NULL DEFAULT 'Asia/Shanghai'::character varying,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz$ddl$,
    $ddl$CREATE UNIQUE INDEX IF NOT EXISTS ux_notify_user_pref_tenant_user ON notify_svc.notify_user_preferences USING btree (tenant_id, user_id)$ddl$
]);

CREATE TABLE IF NOT EXISTS ticket_svc.ticket_events (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE ticket_svc.ticket_events
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "ticket_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "kind" varchar(32) NOT NULL,
    ADD COLUMN IF NOT EXISTS "content" text,
    ADD COLUMN IF NOT EXISTS "is_internal" boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS "attachments_json" text NOT NULL DEFAULT '[]'::text,
    ADD COLUMN IF NOT EXISTS "from_status" varchar(32),
    ADD COLUMN IF NOT EXISTS "to_status" varchar(32),
    ADD COLUMN IF NOT EXISTS "by_user_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_ticket_events_by_user_id ON ticket_svc.ticket_events USING btree (by_user_id);
CREATE INDEX IF NOT EXISTS idx_ticket_events_is_internal ON ticket_svc.ticket_events USING btree (is_internal);
CREATE INDEX IF NOT EXISTS idx_ticket_events_kind ON ticket_svc.ticket_events USING btree (kind);
CREATE INDEX IF NOT EXISTS idx_ticket_events_tenant_id ON ticket_svc.ticket_events USING btree (tenant_id);
CREATE INDEX IF NOT EXISTS idx_ticket_events_ticket_id ON ticket_svc.ticket_events USING btree (ticket_id);

CREATE TABLE IF NOT EXISTS ticket_svc.ticket_macros (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE ticket_svc.ticket_macros
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "name" varchar(120) NOT NULL,
    ADD COLUMN IF NOT EXISTS "description" varchar(255) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "reply_content" text NOT NULL DEFAULT ''::text,
    ADD COLUMN IF NOT EXISTS "is_internal" boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS "set_status" varchar(32) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "set_priority" varchar(16) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "set_category" varchar(64) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "add_tags_json" text NOT NULL DEFAULT '[]'::text,
    ADD COLUMN IF NOT EXISTS "assign_user_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "scope" varchar(16) NOT NULL DEFAULT 'team'::character varying,
    ADD COLUMN IF NOT EXISTS "sort" bigint NOT NULL DEFAULT 100,
    ADD COLUMN IF NOT EXISTS "created_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_ticket_macros_tenant_id ON ticket_svc.ticket_macros USING btree (tenant_id);

CREATE TABLE IF NOT EXISTS ticket_svc.ticket_notification_jobs (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE ticket_svc.ticket_notification_jobs
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "dedupe_key" varchar(160) NOT NULL,
    ADD COLUMN IF NOT EXISTS "user_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "template_code" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "ref_type" varchar(64) NOT NULL,
    ADD COLUMN IF NOT EXISTS "ref_id" varchar(96) NOT NULL,
    ADD COLUMN IF NOT EXISTS "vars_json" jsonb NOT NULL,
    ADD COLUMN IF NOT EXISTS "status" varchar(16) NOT NULL DEFAULT 'pending'::character varying,
    ADD COLUMN IF NOT EXISTS "attempts" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "next_at" timestamptz NOT NULL,
    ADD COLUMN IF NOT EXISTS "last_error" varchar(512),
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS idx_ticket_notification_jobs_dedupe_key ON ticket_svc.ticket_notification_jobs USING btree (dedupe_key);
CREATE INDEX IF NOT EXISTS idx_ticket_notification_jobs_tenant_id ON ticket_svc.ticket_notification_jobs USING btree (tenant_id);
CREATE INDEX IF NOT EXISTS idx_ticket_notify_due ON ticket_svc.ticket_notification_jobs USING btree (status, next_at);

CREATE TABLE IF NOT EXISTS ticket_svc.ticket_routing_rules (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE ticket_svc.ticket_routing_rules
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "name" varchar(120) NOT NULL,
    ADD COLUMN IF NOT EXISTS "priority_filter" varchar(16) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "category_filter" varchar(64) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "source_filter" varchar(32) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "keyword_contains" varchar(128) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "assign_user_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "sort" bigint NOT NULL DEFAULT 100,
    ADD COLUMN IF NOT EXISTS "enabled" boolean NOT NULL,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_ticket_routing_rules_tenant_id ON ticket_svc.ticket_routing_rules USING btree (tenant_id);

CREATE TABLE IF NOT EXISTS ticket_svc.ticket_sla_policies (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE ticket_svc.ticket_sla_policies
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "priority" varchar(16) NOT NULL,
    ADD COLUMN IF NOT EXISTS "frt_minutes" bigint NOT NULL DEFAULT 60,
    ADD COLUMN IF NOT EXISTS "resolution_minutes" bigint NOT NULL DEFAULT 1440,
    ADD COLUMN IF NOT EXISTS "business_hours_only" boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS "escalate_to_user_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "enabled" boolean NOT NULL,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS uk_ticket_sla_tenant_priority ON ticket_svc.ticket_sla_policies USING btree (tenant_id, priority);

CREATE TABLE IF NOT EXISTS ticket_svc.ticket_templates (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE ticket_svc.ticket_templates
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "name" varchar(120) NOT NULL,
    ADD COLUMN IF NOT EXISTS "description" varchar(255) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "default_title" varchar(256) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "default_body" text NOT NULL DEFAULT ''::text,
    ADD COLUMN IF NOT EXISTS "default_priority" varchar(16) NOT NULL DEFAULT 'normal'::character varying,
    ADD COLUMN IF NOT EXISTS "default_category" varchar(64) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "default_tags_json" text NOT NULL DEFAULT '[]'::text,
    ADD COLUMN IF NOT EXISTS "default_assignee_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "sort" bigint NOT NULL DEFAULT 100,
    ADD COLUMN IF NOT EXISTS "enabled" boolean NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS "created_by" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_ticket_templates_tenant_id ON ticket_svc.ticket_templates USING btree (tenant_id);

CREATE TABLE IF NOT EXISTS ticket_svc.ticket_tickets (
    "id" bigserial,
    PRIMARY KEY ("id")
);
ALTER TABLE ticket_svc.ticket_tickets
    ADD COLUMN IF NOT EXISTS "tenant_id" bigint NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS "ticket_no" varchar(32) NOT NULL,
    ADD COLUMN IF NOT EXISTS "title" varchar(256) NOT NULL,
    ADD COLUMN IF NOT EXISTS "description" text,
    ADD COLUMN IF NOT EXISTS "status" varchar(32) NOT NULL DEFAULT 'open'::character varying,
    ADD COLUMN IF NOT EXISTS "priority" varchar(16) NOT NULL DEFAULT 'normal'::character varying,
    ADD COLUMN IF NOT EXISTS "category" varchar(64) NOT NULL DEFAULT ''::character varying,
    ADD COLUMN IF NOT EXISTS "source" varchar(32) NOT NULL DEFAULT 'manual'::character varying,
    ADD COLUMN IF NOT EXISTS "creator_user_id" bigint NOT NULL,
    ADD COLUMN IF NOT EXISTS "assignee_user_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "customer_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "conversation_public_id" varchar(64),
    ADD COLUMN IF NOT EXISTS "im_visitor_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "contact_name" varchar(128),
    ADD COLUMN IF NOT EXISTS "contact_phone" varchar(32),
    ADD COLUMN IF NOT EXISTS "due_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "first_response_due_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "first_response_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "escalated_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "escalated_to_user_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "resolved_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "closed_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "resolve_note" text,
    ADD COLUMN IF NOT EXISTS "tags_json" text NOT NULL DEFAULT '[]'::text,
    ADD COLUMN IF NOT EXISTS "parent_ticket_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "merged_into_id" bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS "rating_score" smallint,
    ADD COLUMN IF NOT EXISTS "rating_comment" text,
    ADD COLUMN IF NOT EXISTS "rated_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "ai_summary" text,
    ADD COLUMN IF NOT EXISTS "created_at" timestamptz,
    ADD COLUMN IF NOT EXISTS "updated_at" timestamptz;
CREATE INDEX IF NOT EXISTS idx_ticket_tickets_assignee_user_id ON ticket_svc.ticket_tickets USING btree (assignee_user_id);
CREATE INDEX IF NOT EXISTS idx_ticket_tickets_category ON ticket_svc.ticket_tickets USING btree (category);
CREATE INDEX IF NOT EXISTS idx_ticket_tickets_contact_phone ON ticket_svc.ticket_tickets USING btree (contact_phone);
CREATE INDEX IF NOT EXISTS idx_ticket_tickets_conversation_public_id ON ticket_svc.ticket_tickets USING btree (conversation_public_id);
CREATE INDEX IF NOT EXISTS idx_ticket_tickets_creator_user_id ON ticket_svc.ticket_tickets USING btree (creator_user_id);
CREATE INDEX IF NOT EXISTS idx_ticket_tickets_customer_id ON ticket_svc.ticket_tickets USING btree (customer_id);
CREATE INDEX IF NOT EXISTS idx_ticket_tickets_im_visitor_id ON ticket_svc.ticket_tickets USING btree (im_visitor_id);
CREATE INDEX IF NOT EXISTS idx_ticket_tickets_merged_into_id ON ticket_svc.ticket_tickets USING btree (merged_into_id);
CREATE INDEX IF NOT EXISTS idx_ticket_tickets_parent_ticket_id ON ticket_svc.ticket_tickets USING btree (parent_ticket_id);
CREATE INDEX IF NOT EXISTS idx_ticket_tickets_priority ON ticket_svc.ticket_tickets USING btree (priority);
CREATE INDEX IF NOT EXISTS idx_ticket_tickets_source ON ticket_svc.ticket_tickets USING btree (source);
CREATE INDEX IF NOT EXISTS idx_ticket_tickets_status ON ticket_svc.ticket_tickets USING btree (status);
CREATE INDEX IF NOT EXISTS idx_ticket_tickets_tenant_id ON ticket_svc.ticket_tickets USING btree (tenant_id);
CREATE INDEX IF NOT EXISTS idx_ticket_tickets_ticket_no ON ticket_svc.ticket_tickets USING btree (ticket_no);
DROP INDEX IF EXISTS cc_svc.idx_cc_calls_tenant_id;
DROP INDEX IF EXISTS cc_svc.idx_cc_calls_status;
DROP INDEX IF EXISTS cc_svc.idx_cc_call_charges_tenant_id;
DROP INDEX IF EXISTS cc_svc.idx_cc_call_charges_created_at;
DROP INDEX IF EXISTS cc_svc.idx_cc_account_txns_tenant_id;
DROP INDEX IF EXISTS cc_svc.idx_cc_qc_results_tenant_id;
DROP INDEX IF EXISTS cc_svc.idx_cc_transcribe_jobs_status;
DROP INDEX IF EXISTS cc_svc.idx_cc_qc_keywords_word;
DROP INDEX IF EXISTS cc_svc.ux_cc_agents_tenant_ext;
DROP INDEX IF EXISTS im_svc.idx_conv_seq;
DROP INDEX IF EXISTS im_svc.idx_im_conversations_tenant_id;
DROP INDEX IF EXISTS im_svc.idx_im_conversations_status;
DROP INDEX IF EXISTS im_svc.idx_im_conversations_agent_user_id;
DROP INDEX IF EXISTS im_svc.idx_im_conversations_tenant_status;
DROP INDEX IF EXISTS notify_svc.idx_notify_messages_tenant_id;
DROP INDEX IF EXISTS public.idx_notify_messages_tenant_id;
DROP INDEX IF EXISTS notify_svc.idx_notify_messages_user_id;
DROP INDEX IF EXISTS public.idx_notify_messages_user_id;
DROP INDEX IF EXISTS notify_svc.idx_notify_messages_ref_type;
DROP INDEX IF EXISTS public.idx_notify_messages_ref_type;
DROP INDEX IF EXISTS notify_svc.idx_notify_messages_ref_id;
DROP INDEX IF EXISTS public.idx_notify_messages_ref_id;

-- Historic installations already own telemetry in monitor_svc. Move the
-- public baseline tables with their sequences, indexes and rows intact.
CREATE SCHEMA IF NOT EXISTS monitor_svc;
-- +goose StatementBegin
DO $$
DECLARE
    relation_name text;
BEGIN
    FOREACH relation_name IN ARRAY ARRAY['ops_job_heartbeats','ops_task_runs'] LOOP
        IF to_regclass(format('public.%I', relation_name)) IS NOT NULL THEN
            IF to_regclass(format('monitor_svc.%I', relation_name)) IS NOT NULL THEN
                RAISE EXCEPTION 'telemetry relation % exists in both public and monitor_svc; resolve ownership before migration 96', relation_name;
            END IF;
            EXECUTE format('ALTER TABLE public.%I SET SCHEMA monitor_svc', relation_name);
        ELSIF to_regclass(format('monitor_svc.%I', relation_name)) IS NULL THEN
            RAISE EXCEPTION 'required telemetry relation % is missing in both schemas', relation_name;
        END IF;
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
-- Runtime binaries from the previous release use these same tables. Reverting
-- the startup contract retains business data, indexes and pending work.
SELECT 1;
