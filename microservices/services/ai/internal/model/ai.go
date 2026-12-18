package localmodel

import "time"

// AIConversation is one chat thread owned by a console user.
type AIConversation struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	TenantID  uint      `gorm:"not null;default:1;index;index:idx_ai_conversations_tenant_user,priority:1" json:"tenant_id"`
	UserID    uint      `gorm:"index;index:idx_ai_conversations_tenant_user,priority:2" json:"user_id"`
	Title     string    `gorm:"size:200" json:"title"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName maps AIConversation onto ai_conversations.
func (AIConversation) TableName() string {
	return "ai_conversations"
}

// AIMessage is one turn inside a conversation.
type AIMessage struct {
	ID             uint      `gorm:"primaryKey" json:"id"`
	ConversationID uint      `gorm:"index" json:"conversation_id"`
	Role           string    `gorm:"size:20" json:"role"`
	Content        string    `gorm:"type:text" json:"content"`
	CreatedAt      time.Time `json:"created_at"`
}

// TableName maps AIMessage onto ai_messages.
func (AIMessage) TableName() string {
	return "ai_messages"
}

// AIMessageFeedback stores per-message thumbs-up/down user feedback for quality tracking.
type AIMessageFeedback struct {
	ID             uint      `gorm:"primaryKey" json:"id"`
	TenantID       uint      `gorm:"not null;default:1;index" json:"tenant_id"`
	ConversationID uint      `gorm:"not null;index" json:"conversation_id"`
	MessageID      uint      `gorm:"not null;uniqueIndex:idx_ai_msg_feedback_user,priority:1" json:"message_id"`
	UserID         uint      `gorm:"not null;uniqueIndex:idx_ai_msg_feedback_user,priority:2" json:"user_id"`
	Rating         string    `gorm:"size:16;not null" json:"rating"` // up | down
	Comment        string    `gorm:"size:500;not null;default:''" json:"comment,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (AIMessageFeedback) TableName() string {
	return "ai_message_feedbacks"
}

// AIKBCollection groups knowledge-base documents into isolated datasets with
// per-collection chunking and reranking defaults.
type AIKBCollection struct {
	ID            uint      `gorm:"primaryKey" json:"id"`
	TenantID      uint      `gorm:"not null;default:1;index" json:"tenant_id"`
	Name          string    `gorm:"size:120;not null" json:"name"`
	Description   string    `gorm:"type:text;default:''" json:"description"`
	ChunkSize     int       `gorm:"default:500" json:"chunk_size"`
	ChunkOverlap  int       `gorm:"default:50" json:"chunk_overlap"`
	RerankEnabled bool      `gorm:"default:false" json:"rerank_enabled"`
	CreatedBy     uint      `gorm:"default:0" json:"created_by"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	DocumentCount int64     `gorm:"-" json:"document_count"`
}

// TableName maps AIKBCollection onto ai_kb_collections.
func (AIKBCollection) TableName() string {
	return "ai_kb_collections"
}

const (
	AIDocSourceText = "text"
	AIDocSourceFile = "file"
	AIDocSourceURL  = "url"

	AIDocStatusReady    = "ready"
	AIDocStatusIndexing = "indexing"
	AIDocStatusFailed   = "failed"
)

// AIDocument is one knowledge-base document.
type AIDocument struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	TenantID     uint      `gorm:"not null;default:1;index" json:"tenant_id"`
	CollectionID *uint     `gorm:"index" json:"collection_id,omitempty"`
	Title        string    `gorm:"size:200" json:"title"`
	Content      string    `gorm:"type:text" json:"content"`
	SourceType   string    `gorm:"size:32;default:'text'" json:"source_type"`
	SourceURI    string    `gorm:"type:text;default:''" json:"source_uri,omitempty"`
	Tags         []string  `gorm:"type:json;serializer:json" json:"tags,omitempty"`
	Status       string    `gorm:"size:20;default:'ready'" json:"status"`
	ErrorMsg     string    `gorm:"type:text;default:''" json:"error_msg,omitempty"`
	ChunkSize           int        `gorm:"default:500" json:"chunk_size"`
	ChunkOverlap        int        `gorm:"default:50" json:"chunk_overlap"`
	SyncIntervalMinutes int        `gorm:"not null;default:0" json:"sync_interval_minutes"`
	LastSyncedAt        *time.Time `json:"last_synced_at,omitempty"`
	ContentHash         string     `gorm:"size:64;not null;default:''" json:"content_hash,omitempty"`
	SyncStatus          string     `gorm:"size:24;not null;default:''" json:"sync_status,omitempty"`
	UploaderID          uint       `json:"uploader_id"`
	ChunkCount          int        `gorm:"default:0" json:"chunk_count"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// TableName maps AIDocument onto ai_documents.
func (AIDocument) TableName() string {
	return "ai_documents"
}

// AIDocumentChunk maps ai_document_chunks without the pgvector embedding
// column, which GORM cannot marshal; embedding reads and writes go through
// raw SQL in the DAO layer instead.
type AIDocumentChunk struct {
	ID            uint   `gorm:"primaryKey" json:"id"`
	DocumentID    uint   `gorm:"index" json:"document_id"`
	ChunkIndex    int    `json:"chunk_index"`
	Content       string `gorm:"type:text" json:"content"`
	ContentHash   string `gorm:"size:64;not null;default:''" json:"content_hash,omitempty"`
	HeadingPath   string `gorm:"size:512;not null;default:''" json:"heading_path,omitempty"`
	ContextPrefix string `gorm:"type:text;not null;default:''" json:"context_prefix,omitempty"`
	EmbedModel    string `gorm:"size:120;not null;default:''" json:"embed_model,omitempty"`
	EmbedDim      int    `gorm:"not null;default:0" json:"embed_dim,omitempty"`
	SearchTokens  string `gorm:"type:text;not null;default:''" json:"-"`
}

// TableName maps AIDocumentChunk onto ai_document_chunks.
func (AIDocumentChunk) TableName() string {
	return "ai_document_chunks"
}

const (
	KBIngestJobTypeIngest  = "ingest"
	KBIngestJobTypeReindex = "reindex"
	KBIngestJobTypeSyncURL = "sync_url"
	KBIngestJobTypeMigrate = "migrate_embeddings"

	KBIngestJobQueued    = "queued"
	KBIngestJobRunning   = "running"
	KBIngestJobSucceeded = "succeeded"
	KBIngestJobFailed    = "failed"
)

// AIKBIngestJob represents a durable, lease-fenced asynchronous knowledge-base
// ingestion, reindexing, URL sync, or embedding-migration job.
type AIKBIngestJob struct {
	ID                 uint64     `gorm:"primaryKey" json:"id"`
	TenantID           uint       `gorm:"not null;default:1;index" json:"tenant_id"`
	DocumentID         uint       `gorm:"not null;index" json:"document_id"`
	CollectionID       *uint      `gorm:"index" json:"collection_id,omitempty"`
	JobType            string     `gorm:"size:32;not null;default:'ingest'" json:"job_type"`
	Status             string     `gorm:"size:24;not null;default:'queued';index" json:"status"`
	Attempt            int        `gorm:"not null;default:0" json:"attempt"`
	MaxAttempts        int        `gorm:"not null;default:3" json:"max_attempts"`
	ChunkSize          int        `gorm:"not null;default:0" json:"chunk_size,omitempty"`
	ChunkOverlap       int        `gorm:"not null;default:0" json:"chunk_overlap,omitempty"`
	ContextualRetrieve bool       `gorm:"not null;default:false" json:"contextual_retrieval,omitempty"`
	ForceSync          bool       `gorm:"not null;default:false" json:"force_sync,omitempty"`
	TargetEmbedModel   string     `gorm:"size:120;not null;default:''" json:"target_embed_model,omitempty"`
	TotalChunks        int        `gorm:"not null;default:0" json:"total_chunks"`
	ReusedChunks       int        `gorm:"not null;default:0" json:"reused_chunks"`
	EmbeddedChunks     int        `gorm:"not null;default:0" json:"embedded_chunks"`
	ErrorMsg           string     `gorm:"type:text;not null;default:''" json:"error_msg,omitempty"`
	LeaseOwner         string     `gorm:"size:128;not null;default:''" json:"-"`
	LeaseExpiresAt     *time.Time `json:"lease_expires_at,omitempty"`
	StartedAt          *time.Time `json:"started_at,omitempty"`
	FinishedAt         *time.Time `json:"finished_at,omitempty"`
	CreatedBy          uint       `gorm:"not null;default:0" json:"created_by"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

// TableName maps AIKBIngestJob onto ai_kb_ingest_jobs.
func (AIKBIngestJob) TableName() string {
	return "ai_kb_ingest_jobs"
}

// AIGeneratedImage persists AI-generated raster images so b64_json outputs and
// short-lived upstream URLs remain previewable inside chat history.
type AIGeneratedImage struct {
	ID             string    `gorm:"primaryKey;size:36" json:"id"`
	TenantID       uint      `gorm:"not null;default:1;index" json:"tenant_id"`
	UserID         uint      `gorm:"not null;default:0" json:"user_id"`
	ConversationID uint      `gorm:"not null;default:0;index" json:"conversation_id"`
	ModelName      string    `gorm:"size:100;default:''" json:"model_name"`
	Prompt         string    `gorm:"type:text;default:''" json:"prompt"`
	MimeType       string    `gorm:"size:64;default:'image/png'" json:"mime_type"`
	Data           []byte    `gorm:"not null" json:"-"`
	SourceURL      string    `gorm:"type:text;default:''" json:"source_url,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// TableName maps AIGeneratedImage onto ai_generated_images.
func (AIGeneratedImage) TableName() string {
	return "ai_generated_images"
}
