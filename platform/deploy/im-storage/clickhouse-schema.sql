-- ============================================================================
-- Milestone 4: ClickHouse OLAP Schema for IM Analytics
-- Consumes JetStream IM_EVENTS (im.evt.message.created / im.evt.conversation.*)
-- so heavy statistical aggregations (stats.go) never hit OLTP PostgreSQL.
-- ============================================================================

CREATE DATABASE IF NOT EXISTS im_analytics;

CREATE TABLE IF NOT EXISTS im_analytics.im_message_events
(
    event_time              DateTime64(3, 'UTC'),
    tenant_id               UInt64,
    conversation_id         UInt64,
    conversation_public_id  String,
    message_id              UInt64,
    seq                     Int64,
    sender_type             LowCardinality(String),
    sender_id               UInt64,
    msg_type                LowCardinality(String),
    visibility              LowCardinality(String)
)
ENGINE = MergeTree
PARTITION BY toYYYYMM(event_time)
ORDER BY (tenant_id, event_time, conversation_id, seq)
TTL toDateTime(event_time) + INTERVAL 365 DAY;

CREATE TABLE IF NOT EXISTS im_analytics.im_conversation_events
(
    event_time              DateTime64(3, 'UTC'),
    event_type              LowCardinality(String), -- conversation.closed | conversation.rated | qa.scored
    tenant_id               UInt64,
    conversation_id         UInt64,
    conversation_public_id  String,
    agent_user_id           UInt64,
    skill_group_id          UInt64,
    close_reason            LowCardinality(String),
    first_reply_seconds     Float32,
    duration_seconds        Float32,
    rating_score            Int16,
    qa_score                Int16,
    qa_risk_level           LowCardinality(String)
)
ENGINE = MergeTree
PARTITION BY toYYYYMM(event_time)
ORDER BY (tenant_id, event_time, agent_user_id, conversation_id)
TTL toDateTime(event_time) + INTERVAL 730 DAY;

-- Pre-aggregated daily tenant message volume rollup (sub-10ms dashboard queries)
CREATE TABLE IF NOT EXISTS im_analytics.im_daily_tenant_messages
(
    day          Date,
    tenant_id    UInt64,
    sender_type  LowCardinality(String),
    msg_count    AggregateFunction(count, UInt64)
)
ENGINE = AggregatingMergeTree
PARTITION BY toYYYYMM(day)
ORDER BY (tenant_id, day, sender_type);

CREATE MATERIALIZED VIEW IF NOT EXISTS im_analytics.im_daily_tenant_messages_mv
TO im_analytics.im_daily_tenant_messages
AS
SELECT
    toDate(event_time) AS day,
    tenant_id,
    sender_type,
    countState(message_id) AS msg_count
FROM im_analytics.im_message_events
WHERE visibility != 'internal'
GROUP BY day, tenant_id, sender_type;

-- Pre-aggregated hourly agent SLA & CSAT rollup
CREATE TABLE IF NOT EXISTS im_analytics.im_agent_sla_hourly
(
    hour                 DateTime,
    tenant_id            UInt64,
    agent_user_id        UInt64,
    closed_count         AggregateFunction(count, UInt64),
    avg_first_reply_sec  AggregateFunction(avg, Float32),
    avg_rating           AggregateFunction(avgIf, Int16, UInt8),
    avg_qa_score         AggregateFunction(avgIf, Int16, UInt8)
)
ENGINE = AggregatingMergeTree
PARTITION BY toYYYYMM(hour)
ORDER BY (tenant_id, hour, agent_user_id);

CREATE MATERIALIZED VIEW IF NOT EXISTS im_analytics.im_agent_sla_hourly_mv
TO im_analytics.im_agent_sla_hourly
AS
SELECT
    toStartOfHour(event_time) AS hour,
    tenant_id,
    agent_user_id,
    countState(conversation_id) AS closed_count,
    avgState(first_reply_seconds) AS avg_first_reply_sec,
    avgIfState(rating_score, rating_score > 0) AS avg_rating,
    avgIfState(qa_score, qa_score >= 0) AS avg_qa_score
FROM im_analytics.im_conversation_events
GROUP BY hour, tenant_id, agent_user_id;
