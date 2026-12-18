-- ============================================================================
-- Milestone 4: PostgreSQL Search Acceleration, Monthly Partitioning & Citus DDL
-- Target schema: im_svc (adjust search_path as needed before running)
-- ============================================================================

-- 1. S/M Tier Search Acceleration: pg_trgm GIN index (replaces full-table LIKE scans)
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_im_messages_content_trgm
    ON im_messages USING gin (content gin_trgm_ops)
    WHERE msg_type = 'text';

-- 2. M Tier: Declarative Monthly RANGE Partitioning for im_messages
--    Notes:
--      * Unique/Primary key on a partitioned table must include the partition key (created_at).
--      * Online migration: create im_messages_part -> dual-write or backfill -> rename swap in maintenance window.
CREATE TABLE IF NOT EXISTS im_messages_part (
    id              BIGINT NOT NULL,
    conversation_id BIGINT NOT NULL,
    client_msg_id   VARCHAR(64),
    sender_type     VARCHAR(16) NOT NULL,
    sender_id       BIGINT,
    msg_type        VARCHAR(32) NOT NULL DEFAULT 'text',
    content         TEXT NOT NULL,
    visibility      VARCHAR(16) NOT NULL DEFAULT 'public',
    feedback        VARCHAR(16) NOT NULL DEFAULT '',
    seq             BIGINT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (conversation_id, seq, created_at)
) PARTITION BY RANGE (created_at);

CREATE INDEX IF NOT EXISTS idx_im_messages_part_conv_sender_seq
    ON im_messages_part (conversation_id, sender_type, seq DESC);
CREATE INDEX IF NOT EXISTS idx_im_messages_part_conv_client
    ON im_messages_part (conversation_id, client_msg_id)
    WHERE client_msg_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_im_messages_part_bot_feedback
    ON im_messages_part (created_at DESC, conversation_id)
    WHERE sender_type = 'bot' AND feedback <> '';

-- Helper function: automatically pre-creates monthly partitions for the next N months.
-- Schedule monthly via pg_cron or Kubernetes CronJob: SELECT im_ensure_message_partitions(3);
CREATE OR REPLACE FUNCTION im_ensure_message_partitions(months_ahead INT DEFAULT 3)
RETURNS VOID
LANGUAGE plpgsql
AS $$
DECLARE
    m           INT;
    start_ts    TIMESTAMPTZ;
    end_ts      TIMESTAMPTZ;
    part_name   TEXT;
BEGIN
    FOR m IN 0..GREATEST(months_ahead, 1) LOOP
        start_ts  := date_trunc('month', NOW()) + (m || ' month')::INTERVAL;
        end_ts    := start_ts + INTERVAL '1 month';
        part_name := 'im_messages_p_' || to_char(start_ts, 'YYYY_MM');
        EXECUTE format(
            'CREATE TABLE IF NOT EXISTS %I PARTITION OF im_messages_part FOR VALUES FROM (%L) TO (%L)',
            part_name, start_ts, end_ts
        );
    END LOOP;
END;
$$;

-- 3. L Tier (Enterprise >= 1M connections): Citus Sharding by conversation_id
--    Run on Citus coordinator after installing the citus extension and adding worker nodes:
--
--    CREATE EXTENSION IF NOT EXISTS citus;
--    SELECT create_reference_table('im_sites');
--    SELECT create_reference_table('im_skill_groups');
--    SELECT create_distributed_table('im_conversations', 'id');
--    SELECT create_distributed_table('im_messages_part', 'conversation_id', colocate_with => 'im_conversations');
