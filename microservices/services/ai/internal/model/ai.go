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
	ID         uint   `gorm:"primaryKey" json:"id"`
	DocumentID uint   `gorm:"index" json:"document_id"`
	ChunkIndex int    `json:"chunk_index"`
	Content    string `gorm:"type:text" json:"content"`
}

// TableName maps AIDocumentChunk onto ai_document_chunks.
func (AIDocumentChunk) TableName() string {
	return "ai_document_chunks"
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
