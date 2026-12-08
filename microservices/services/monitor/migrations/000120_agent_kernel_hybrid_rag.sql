-- +goose Up
-- Agent Kernel v3：知识库混合检索（pgvector + 全文 tsvector/GIN）索引增强。
ALTER TABLE ai_svc.ai_document_chunks
  ADD COLUMN IF NOT EXISTS tsv tsvector
  GENERATED ALWAYS AS (to_tsvector('simple', coalesce(content, ''))) STORED;

CREATE INDEX IF NOT EXISTS idx_ai_document_chunks_tsv
  ON ai_svc.ai_document_chunks USING GIN (tsv);

-- +goose Down
DROP INDEX IF EXISTS ai_svc.idx_ai_document_chunks_tsv;

ALTER TABLE ai_svc.ai_document_chunks
  DROP COLUMN IF EXISTS tsv;
