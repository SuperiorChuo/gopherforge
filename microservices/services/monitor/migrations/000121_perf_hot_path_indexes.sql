-- +goose Up
-- 第一性原理性能热路径索引与表膨胀治理：
-- 1) outbox_events 部分索引覆盖 pending 轮询与 sending 租约回收；
-- 2) operation_logs (tenant_id, created_at DESC) 消除 COUNT(*) 全表扫描（53.6ms -> <1ms）；
-- 3) ai_svc.agent_runs 部分索引消除活跃任务 ClaimNext 全表扫描；
-- 4) monitor_metric_samples 调紧 autovacuum 防止 500x 死元组膨胀。

CREATE INDEX IF NOT EXISTS idx_outbox_pending_poll
  ON public.outbox_events (next_at, id)
  WHERE status = 'pending';

CREATE INDEX IF NOT EXISTS idx_outbox_sending_lease
  ON public.outbox_events (updated_at, id)
  WHERE status = 'sending';

CREATE INDEX IF NOT EXISTS idx_operation_logs_tenant_created
  ON public.operation_logs (tenant_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_agent_runs_active_claim
  ON ai_svc.agent_runs (id)
  WHERE status IN ('queued', 'running', 'cancelling');

ALTER TABLE monitor_svc.monitor_metric_samples
  SET (autovacuum_vacuum_scale_factor = 0.05, autovacuum_analyze_scale_factor = 0.05);

-- +goose Down
ALTER TABLE monitor_svc.monitor_metric_samples
  RESET (autovacuum_vacuum_scale_factor, autovacuum_analyze_scale_factor);

DROP INDEX IF EXISTS ai_svc.idx_agent_runs_active_claim;
DROP INDEX IF EXISTS public.idx_operation_logs_tenant_created;
DROP INDEX IF EXISTS public.idx_outbox_sending_lease;
DROP INDEX IF EXISTS public.idx_outbox_pending_poll;
