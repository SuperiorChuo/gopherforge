// Package search provides a pluggable tenant-scoped IM message search abstraction:
//   - pg (default S/M tier): PostgreSQL query (accelerated by pg_trgm GIN index when enabled)
//   - opensearch (L tier):   OpenSearch + IK Chinese analyzer with automatic PG fallback
package search

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/store/im"
)

const (
	BackendPG         = "pg"
	BackendOpenSearch = "opensearch"
)

// Searcher executes tenant-isolated full-text message search.
type Searcher interface {
	Name() string
	Search(ctx context.Context, tenantID uint64, keyword string, limit int) ([]store.MessageHit, error)
}

// PGSearcher delegates search to PostgreSQL / SQLite via store.Store.
type PGSearcher struct {
	Store *store.Store
}

func (p *PGSearcher) Name() string { return BackendPG }

func (p *PGSearcher) Search(_ context.Context, tenantID uint64, keyword string, limit int) ([]store.MessageHit, error) {
	if p == nil || p.Store == nil {
		return nil, errors.New("search store not configured")
	}
	return p.Store.SearchMessages(tenantID, keyword, limit)
}

// OpenSearchConfig configures the OpenSearch HTTP search & indexing client.
type OpenSearchConfig struct {
	BaseURL    string
	Index      string
	APIKey     string
	HTTPClient *http.Client
	Fallback   Searcher
}

// OpenSearchClient queries an OpenSearch cluster (with IK Chinese analyzer) scoped by tenant_id.
// If OpenSearch is temporarily unreachable and Fallback is configured, queries degrade gracefully to PG.
type OpenSearchClient struct {
	baseURL  string
	index    string
	apiKey   string
	client   *http.Client
	fallback Searcher
}

func NewOpenSearchClient(cfg OpenSearchConfig) *OpenSearchClient {
	cli := cfg.HTTPClient
	if cli == nil {
		cli = &http.Client{Timeout: 3 * time.Second}
	}
	idx := strings.TrimSpace(cfg.Index)
	if idx == "" {
		idx = "im-messages"
	}
	return &OpenSearchClient{
		baseURL:  strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		index:    idx,
		apiKey:   strings.TrimSpace(cfg.APIKey),
		client:   cli,
		fallback: cfg.Fallback,
	}
}

func (o *OpenSearchClient) Name() string { return BackendOpenSearch }

// IndexDoc is the document schema indexed into OpenSearch by the async IM_EVENTS consumer.
type IndexDoc struct {
	ID                   uint64    `json:"id"`
	TenantID             uint64    `json:"tenant_id"`
	ConversationID       uint64    `json:"conversation_id"`
	ConversationPublicID string    `json:"conversation_public_id"`
	ConversationStatus   string    `json:"conversation_status"`
	SenderType           string    `json:"sender_type"`
	SenderID             *uint64   `json:"sender_id,omitempty"`
	MsgType              string    `json:"msg_type"`
	Visibility           string    `json:"visibility"`
	Content              string    `json:"content"`
	ContentText          string    `json:"content_text"`
	Seq                  int64     `json:"seq"`
	CreatedAt            time.Time `json:"created_at"`
}

// IndexMessage writes a single message document into OpenSearch (idempotent by message ID).
func (o *OpenSearchClient) IndexMessage(ctx context.Context, doc IndexDoc) error {
	if o == nil || o.baseURL == "" || doc.ID == 0 {
		return errors.New("opensearch client not configured")
	}
	payload, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	endpoint := fmt.Sprintf("%s/%s/_doc/%d", o.baseURL, o.index, doc.ID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	o.applyAuth(req)
	resp, err := o.client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("opensearch index status %d", resp.StatusCode)
	}
	return nil
}

func (o *OpenSearchClient) Search(ctx context.Context, tenantID uint64, keyword string, limit int) ([]store.MessageHit, error) {
	if tenantID == 0 {
		return nil, errors.New("tenant_id is required")
	}
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, errors.New("keyword is required")
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	if o == nil || o.baseURL == "" {
		if o != nil && o.fallback != nil {
			return o.fallback.Search(ctx, tenantID, keyword, limit)
		}
		return nil, errors.New("opensearch url is not configured")
	}

	query := map[string]any{
		"size": limit,
		"sort": []map[string]any{{"created_at": map[string]string{"order": "desc"}}},
		"query": map[string]any{
			"bool": map[string]any{
				"filter": []map[string]any{
					{"term": map[string]any{"tenant_id": tenantID}},
					{"term": map[string]any{"msg_type": "text"}},
				},
				"must": []map[string]any{
					{"match": map[string]any{"content_text": map[string]any{"query": keyword, "operator": "and"}}},
				},
			},
		},
	}
	raw, err := json.Marshal(query)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("%s/%s/_search", o.baseURL, o.index)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return o.fallbackOrErr(ctx, tenantID, keyword, limit, err)
	}
	req.Header.Set("Content-Type", "application/json")
	o.applyAuth(req)

	resp, err := o.client.Do(req)
	if err != nil {
		return o.fallbackOrErr(ctx, tenantID, keyword, limit, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return o.fallbackOrErr(ctx, tenantID, keyword, limit, fmt.Errorf("opensearch status %d", resp.StatusCode))
	}

	var parsed struct {
		Hits struct {
			Hits []struct {
				Source IndexDoc `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&parsed); err != nil {
		return o.fallbackOrErr(ctx, tenantID, keyword, limit, err)
	}
	hits := make([]store.MessageHit, 0, len(parsed.Hits.Hits))
	for _, h := range parsed.Hits.Hits {
		src := h.Source
		// Defense-in-depth: strictly reject any hit whose tenant_id does not match caller tenant.
		if src.TenantID != tenantID {
			continue
		}
		hits = append(hits, store.MessageHit{
			Message: model.Message{
				ID:             src.ID,
				ConversationID: src.ConversationID,
				SenderType:     src.SenderType,
				SenderID:       src.SenderID,
				MsgType:        src.MsgType,
				Visibility:     src.Visibility,
				Content:        src.Content,
				Seq:            src.Seq,
				CreatedAt:      src.CreatedAt,
			},
			ConversationPublicID: src.ConversationPublicID,
			ConversationStatus:   src.ConversationStatus,
		})
	}
	return hits, nil
}

func (o *OpenSearchClient) applyAuth(req *http.Request) {
	if o.apiKey == "" {
		return
	}
	if strings.Contains(o.apiKey, " ") {
		req.Header.Set("Authorization", o.apiKey)
	} else {
		req.Header.Set("Authorization", "Bearer "+o.apiKey)
	}
}

func (o *OpenSearchClient) fallbackOrErr(ctx context.Context, tenantID uint64, keyword string, limit int, err error) ([]store.MessageHit, error) {
	if o.fallback != nil {
		log.Printf("im search: opensearch failed, falling back to %s: %v", o.fallback.Name(), err)
		return o.fallback.Search(ctx, tenantID, keyword, limit)
	}
	return nil, err
}
