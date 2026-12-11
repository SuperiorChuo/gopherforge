-- +goose Up
-- AI Assistant & Agent generated image persistence (tenant-scoped binary storage
-- so b64_json outputs and expiring upstream DALL-E/Flux URLs stay previewable in chat history).

CREATE TABLE IF NOT EXISTS ai_svc.ai_generated_images (
  id varchar(36) NOT NULL,
  tenant_id bigint NOT NULL DEFAULT 1,
  user_id bigint NOT NULL DEFAULT 0,
  conversation_id bigint NOT NULL DEFAULT 0,
  model_name varchar(100) NOT NULL DEFAULT '',
  prompt text NOT NULL DEFAULT '',
  mime_type varchar(64) NOT NULL DEFAULT 'image/png',
  data bytea NOT NULL,
  source_url text NOT NULL DEFAULT '',
  created_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id)
);

CREATE INDEX IF NOT EXISTS idx_ai_generated_images_tenant_created
  ON ai_svc.ai_generated_images (tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ai_generated_images_conv
  ON ai_svc.ai_generated_images (conversation_id);

-- +goose Down
DROP TABLE IF EXISTS ai_svc.ai_generated_images;
