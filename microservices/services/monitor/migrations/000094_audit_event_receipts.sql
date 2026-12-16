-- +goose Up
-- Ledger for JetStream delivery identity, including the business and operation consumers.
-- Existing historical logs have no reliable source identity and require no backfill.
CREATE TABLE IF NOT EXISTS public.audit_event_receipts (
    consumer text NOT NULL,
    event_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (consumer, event_id)
);

-- +goose Down
-- Keep receipts on binary rollback so subsequent replay stays idempotent.
SELECT 1;
