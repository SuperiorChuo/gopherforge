package ai

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-admin-kit/services/ai/internal/agentadapter"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

const (
	maxMemoryContentRunes = 4000
	maxMemoryScanLimit    = 500
	maxMemoryTopK         = 20
	defaultMemoryTopK     = 5
)

var (
	ErrMemoryValidation = errors.New("invalid agent memory input")
	ErrMemoryNotFound   = errors.New("agent memory not found")
	ErrMemoryForbidden  = errors.New("agent memory access denied")
)

// SaveMemoryInput specifies a durable long-term memory entry to create or refresh.
type SaveMemoryInput struct {
	Scope             string  `json:"scope"`
	UserID            uint64  `json:"user_id"`
	AgentDefinitionID uint64  `json:"agent_definition_id"`
	Category          string  `json:"category"`
	Content           string  `json:"content"`
	Importance        int     `json:"importance"`
	SourceRunID       *uint64 `json:"source_run_id,omitempty"`
}

// SearchMemoryRequest configures tenant- and scope-isolated hybrid memory recall.
type SearchMemoryRequest struct {
	Query             string `json:"query"`
	Scope             string `json:"scope,omitempty"`
	UserID            uint64 `json:"user_id,omitempty"`
	AgentDefinitionID uint64 `json:"agent_definition_id,omitempty"`
	TopK              int    `json:"top_k,omitempty"`
}

// SearchMemoryHit pairs a recalled memory entry with its normalized relevance score.
type SearchMemoryHit struct {
	Memory localmodel.AgentMemory `json:"memory"`
	Score  float64                `json:"score"`
}

// ListMemoriesRequest filters durable memories for management APIs.
type ListMemoriesRequest struct {
	Scope             string
	UserID            uint64
	AgentDefinitionID uint64
	Category          string
	Query             string
	AllowAll          bool
	Page              int
	PageSize          int
}

// MemoryService manages tenant-scoped durable long-term Agent memories with
// hybrid semantic (embedding cosine) + lexical (word & CJK bigram) recall.
type MemoryService struct {
	db     *gorm.DB
	router *ModelRouter
}

// NewMemoryService constructs a durable Agent memory store.
func NewMemoryService(db *gorm.DB, router *ModelRouter) *MemoryService {
	return &MemoryService{db: db, router: router}
}

func normalizeMemoryScope(scope string) (string, error) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	if scope == "" {
		return localmodel.AgentMemoryScopeUser, nil
	}
	switch scope {
	case localmodel.AgentMemoryScopeUser, localmodel.AgentMemoryScopeAgent, localmodel.AgentMemoryScopeTenant:
		return scope, nil
	default:
		return "", fmt.Errorf("%w: unsupported scope %q", ErrMemoryValidation, scope)
	}
}

func normalizeMemoryCategory(category string) (string, error) {
	category = strings.ToLower(strings.TrimSpace(category))
	if category == "" {
		return "fact", nil
	}
	switch category {
	case "fact", "preference", "procedure", "episode":
		return category, nil
	default:
		return "", fmt.Errorf("%w: unsupported category %q", ErrMemoryValidation, category)
	}
}

// SaveMemory validates, deduplicates within scope, optionally embeds, and persists an AgentMemory row.
func (s *MemoryService) SaveMemory(ctx context.Context, input SaveMemoryInput) (*localmodel.AgentMemory, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("memory service not initialized")
	}
	tenantID, err := tenant.Require(ctx)
	if err != nil {
		return nil, err
	}
	scope, err := normalizeMemoryScope(input.Scope)
	if err != nil {
		return nil, err
	}
	category, err := normalizeMemoryCategory(input.Category)
	if err != nil {
		return nil, err
	}
	content := strings.TrimSpace(input.Content)
	if content == "" || utf8.RuneCountInString(content) > maxMemoryContentRunes {
		return nil, fmt.Errorf("%w: content must be 1..%d characters", ErrMemoryValidation, maxMemoryContentRunes)
	}
	importance := input.Importance
	if importance == 0 {
		importance = 5
	}
	if importance < 1 {
		importance = 1
	} else if importance > 10 {
		importance = 10
	}

	var userID, agentDefID uint64
	switch scope {
	case localmodel.AgentMemoryScopeUser:
		if input.UserID == 0 {
			return nil, fmt.Errorf("%w: user scope requires user_id", ErrMemoryValidation)
		}
		userID = input.UserID
	case localmodel.AgentMemoryScopeAgent:
		if input.AgentDefinitionID == 0 {
			return nil, fmt.Errorf("%w: agent scope requires agent_definition_id", ErrMemoryValidation)
		}
		agentDefID = input.AgentDefinitionID
	case localmodel.AgentMemoryScopeTenant:
		// Tenant-wide memory is shared across all users and agents in this tenant.
	}

	var existing localmodel.AgentMemory
	dupErr := s.db.WithContext(ctx).
		Where("tenant_id = ? AND scope = ? AND user_id = ? AND agent_definition_id = ? AND content = ?",
			tenantID, scope, userID, agentDefID, content).
		First(&existing).Error
	if dupErr == nil {
		updates := map[string]any{"category": category}
		if importance > existing.Importance {
			existing.Importance = importance
			updates["importance"] = importance
		}
		if input.SourceRunID != nil {
			existing.SourceRunID = input.SourceRunID
			updates["source_run_id"] = input.SourceRunID
		}
		existing.Category = category
		if len(existing.EmbeddingJSON) == 0 {
			if emb := s.computeEmbedding(ctx, content); len(emb) > 0 {
				existing.EmbeddingJSON = emb
				updates["embedding_json"] = emb
			}
		}
		if err := s.db.WithContext(ctx).Model(&existing).Updates(updates).Error; err != nil {
			return nil, err
		}
		return &existing, nil
	}
	if !errors.Is(dupErr, gorm.ErrRecordNotFound) {
		return nil, dupErr
	}

	row := &localmodel.AgentMemory{
		TenantID:          tenantID,
		Scope:             scope,
		UserID:            userID,
		AgentDefinitionID: agentDefID,
		Category:          category,
		Content:           content,
		Importance:        importance,
		SourceRunID:       input.SourceRunID,
		EmbeddingJSON:     s.computeEmbedding(ctx, content),
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

// SearchMemories performs tenant- and scope-isolated hybrid recall over stored memories.
func (s *MemoryService) SearchMemories(ctx context.Context, req SearchMemoryRequest) ([]SearchMemoryHit, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	tenantID, err := tenant.Require(ctx)
	if err != nil {
		return nil, err
	}
	topK := req.TopK
	if topK <= 0 {
		topK = defaultMemoryTopK
	} else if topK > maxMemoryTopK {
		topK = maxMemoryTopK
	}

	dbq := s.db.WithContext(ctx).Model(&localmodel.AgentMemory{}).Where("tenant_id = ?", tenantID)
	scopeFilter := strings.ToLower(strings.TrimSpace(req.Scope))
	if scopeFilter != "" {
		switch scopeFilter {
		case localmodel.AgentMemoryScopeUser:
			if req.UserID == 0 {
				return nil, nil
			}
			dbq = dbq.Where("scope = ? AND user_id = ?", localmodel.AgentMemoryScopeUser, req.UserID)
		case localmodel.AgentMemoryScopeAgent:
			if req.AgentDefinitionID == 0 {
				return nil, nil
			}
			dbq = dbq.Where("scope = ? AND agent_definition_id = ?", localmodel.AgentMemoryScopeAgent, req.AgentDefinitionID)
		case localmodel.AgentMemoryScopeTenant:
			dbq = dbq.Where("scope = ?", localmodel.AgentMemoryScopeTenant)
		default:
			return nil, fmt.Errorf("%w: unsupported scope %q", ErrMemoryValidation, scopeFilter)
		}
	} else {
		// Combine all eligible scopes for this actor/agent within the tenant.
		clauses := []string{"scope = ?"}
		args := []any{localmodel.AgentMemoryScopeTenant}
		if req.UserID > 0 {
			clauses = append(clauses, "(scope = ? AND user_id = ?)")
			args = append(args, localmodel.AgentMemoryScopeUser, req.UserID)
		}
		if req.AgentDefinitionID > 0 {
			clauses = append(clauses, "(scope = ? AND agent_definition_id = ?)")
			args = append(args, localmodel.AgentMemoryScopeAgent, req.AgentDefinitionID)
		}
		dbq = dbq.Where("("+strings.Join(clauses, " OR ")+")", args...)
	}

	var candidates []localmodel.AgentMemory
	if err := dbq.Order("importance DESC, updated_at DESC").Limit(maxMemoryScanLimit).Find(&candidates).Error; err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	query := strings.TrimSpace(req.Query)
	if query == "" {
		hits := make([]SearchMemoryHit, 0, min(len(candidates), topK))
		for i := 0; i < len(candidates) && i < topK; i++ {
			hits = append(hits, SearchMemoryHit{
				Memory: candidates[i],
				Score:  roundMemoryScore(float64(candidates[i].Importance) / 10.0),
			})
		}
		return hits, nil
	}

	var queryVec []float32
	for i := range candidates {
		if len(candidates[i].EmbeddingJSON) > 0 {
			queryVec = s.computeEmbedding(ctx, query)
			break
		}
	}
	queryTokens := tokenizeMemoryText(query)
	queryLower := strings.ToLower(query)

	hits := make([]SearchMemoryHit, 0, len(candidates))
	for _, m := range candidates {
		lex := memoryLexicalScore(queryLower, queryTokens, m.Content)
		vec := 0.0
		hasVec := len(queryVec) > 0 && len(m.EmbeddingJSON) == len(queryVec)
		if hasVec {
			vec = memoryCosineSimilarity(queryVec, m.EmbeddingJSON)
			if vec < 0 {
				vec = 0
			}
		}
		if lex <= 0 && (!hasVec || vec <= 0.15) {
			continue
		}
		impBoost := (float64(m.Importance) / 10.0) * 0.12
		var score float64
		if hasVec {
			score = 0.62*vec + 0.26*lex + impBoost
		} else {
			score = 0.88*lex + impBoost
		}
		hits = append(hits, SearchMemoryHit{
			Memory: m,
			Score:  roundMemoryScore(score),
		})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].Memory.Importance != hits[j].Memory.Importance {
			return hits[i].Memory.Importance > hits[j].Memory.Importance
		}
		return hits[i].Memory.UpdatedAt.After(hits[j].Memory.UpdatedAt)
	})
	if len(hits) > topK {
		hits = hits[:topK]
	}
	return hits, nil
}

// RecallForRun implements agentcore.MemoryRecallProvider, returning concise
// formatted snippets for injection into the Agent's system instructions.
func (s *MemoryService) RecallForRun(ctx context.Context, agentDefinitionID, actorID uint64, query string, topK int) ([]string, error) {
	hits, err := s.SearchMemories(ctx, SearchMemoryRequest{
		Query:             query,
		UserID:            actorID,
		AgentDefinitionID: agentDefinitionID,
		TopK:              topK,
	})
	if err != nil || len(hits) == 0 {
		return nil, err
	}
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		content := strings.TrimSpace(h.Memory.Content)
		if runes := []rune(content); len(runes) > 400 {
			content = string(runes[:400]) + "..."
		}
		out = append(out, fmt.Sprintf("[%s/%s] %s", h.Memory.Scope, h.Memory.Category, content))
	}
	return out, nil
}

// ListMemories returns paginated memories visible to the current caller.
func (s *MemoryService) ListMemories(ctx context.Context, req ListMemoriesRequest) ([]localmodel.AgentMemory, int64, error) {
	if s == nil || s.db == nil {
		return nil, 0, nil
	}
	tenantID, err := tenant.Require(ctx)
	if err != nil {
		return nil, 0, err
	}
	page := req.Page
	if page < 1 {
		page = 1
	}
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 20
	} else if pageSize > 100 {
		pageSize = 100
	}

	dbq := s.db.WithContext(ctx).Model(&localmodel.AgentMemory{}).Where("tenant_id = ?", tenantID)
	if !req.AllowAll {
		dbq = dbq.Where("(scope = ? AND user_id = ?) OR scope IN (?, ?)",
			localmodel.AgentMemoryScopeUser, req.UserID,
			localmodel.AgentMemoryScopeAgent, localmodel.AgentMemoryScopeTenant)
	}
	if scope := strings.ToLower(strings.TrimSpace(req.Scope)); scope != "" {
		dbq = dbq.Where("scope = ?", scope)
	}
	if req.AgentDefinitionID > 0 {
		dbq = dbq.Where("agent_definition_id = ?", req.AgentDefinitionID)
	}
	if cat := strings.ToLower(strings.TrimSpace(req.Category)); cat != "" {
		dbq = dbq.Where("category = ?", cat)
	}
	if q := strings.TrimSpace(req.Query); q != "" {
		dbq = dbq.Where("LOWER(content) LIKE ?", "%"+strings.ToLower(q)+"%")
	}

	var total int64
	if err := dbq.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []localmodel.AgentMemory
	if err := dbq.Order("importance DESC, updated_at DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// DeleteMemory deletes a memory entry after verifying tenant and ownership/admin rules.
func (s *MemoryService) DeleteMemory(ctx context.Context, id, actorID uint64, allowAll bool) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("memory service not initialized")
	}
	if id == 0 {
		return ErrMemoryValidation
	}
	tenantID, err := tenant.Require(ctx)
	if err != nil {
		return err
	}
	var row localmodel.AgentMemory
	if err := s.db.WithContext(ctx).Where("id = ? AND tenant_id = ?", id, tenantID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrMemoryNotFound
		}
		return err
	}
	if !allowAll {
		if row.Scope != localmodel.AgentMemoryScopeUser || row.UserID != actorID {
			return ErrMemoryForbidden
		}
	}
	return s.db.WithContext(ctx).Delete(&row).Error
}

func (s *MemoryService) computeEmbedding(ctx context.Context, text string) []float32 {
	if s == nil || s.router == nil {
		return nil
	}
	if !s.router.HasConfiguredModel(ctx, localmodel.AIOperationEmbed) {
		return nil
	}
	prov, _, err := s.router.ResolveProvider(ctx, 0, "", localmodel.AIOperationEmbed)
	if err != nil || prov == nil {
		return nil
	}
	vecs, err := prov.Embed(ctx, []string{text})
	if err != nil || len(vecs) == 0 || len(vecs[0]) == 0 {
		return nil
	}
	return vecs[0]
}

func tokenizeMemoryText(s string) map[string]struct{} {
	tokens := make(map[string]struct{})
	var latinBuf strings.Builder
	var cjkRunes []rune
	flushLatin := func() {
		if latinBuf.Len() >= 2 {
			tokens[latinBuf.String()] = struct{}{}
		}
		latinBuf.Reset()
	}
	flushCJK := func() {
		for i, r := range cjkRunes {
			tokens[string(r)] = struct{}{}
			if i+1 < len(cjkRunes) {
				tokens[string([]rune{r, cjkRunes[i+1]})] = struct{}{}
			}
		}
		cjkRunes = cjkRunes[:0]
	}
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.Is(unicode.Han, r):
			flushLatin()
			cjkRunes = append(cjkRunes, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-':
			flushCJK()
			latinBuf.WriteRune(r)
		default:
			flushLatin()
			flushCJK()
		}
	}
	flushLatin()
	flushCJK()
	return tokens
}

func memoryLexicalScore(queryLower string, queryTokens map[string]struct{}, content string) float64 {
	contentLower := strings.ToLower(content)
	if len(queryTokens) == 0 {
		if queryLower != "" && strings.Contains(contentLower, queryLower) {
			return 1.0
		}
		return 0
	}
	contentTokens := tokenizeMemoryText(contentLower)
	matched := 0
	for tok := range queryTokens {
		if _, ok := contentTokens[tok]; ok {
			matched++
		}
	}
	overlap := float64(matched) / float64(len(queryTokens))
	if queryLower != "" && strings.Contains(contentLower, queryLower) {
		overlap = math.Min(1.0, overlap+0.25)
	}
	return overlap
}

func memoryCosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		fa, fb := float64(a[i]), float64(b[i])
		dot += fa * fb
		normA += fa * fa
		normB += fb * fb
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

func roundMemoryScore(v float64) float64 {
	return math.Round(v*10000) / 10000
}

// SearchToolMemories implements agentadapter.MemoryToolStore.
func (s *MemoryService) SearchToolMemories(ctx context.Context, scope string, userID, agentDefinitionID uint64, query string, topK int) ([]agentadapter.MemoryToolHit, error) {
	hits, err := s.SearchMemories(ctx, SearchMemoryRequest{
		Query:             query,
		Scope:             scope,
		UserID:            userID,
		AgentDefinitionID: agentDefinitionID,
		TopK:              topK,
	})
	if err != nil {
		return nil, err
	}
	out := make([]agentadapter.MemoryToolHit, 0, len(hits))
	for _, h := range hits {
		out = append(out, agentadapter.MemoryToolHit{
			ID:         h.Memory.ID,
			Scope:      h.Memory.Scope,
			Category:   h.Memory.Category,
			Content:    h.Memory.Content,
			Importance: h.Memory.Importance,
			Score:      h.Score,
		})
	}
	return out, nil
}

// SaveToolMemory implements agentadapter.MemoryToolStore.
func (s *MemoryService) SaveToolMemory(ctx context.Context, req agentadapter.MemoryToolSaveRequest) (*agentadapter.MemoryToolSaveResult, error) {
	saved, err := s.SaveMemory(ctx, SaveMemoryInput{
		Scope:             req.Scope,
		UserID:            req.UserID,
		AgentDefinitionID: req.AgentDefinitionID,
		Category:          req.Category,
		Content:           req.Content,
		Importance:        req.Importance,
		SourceRunID:       req.SourceRunID,
	})
	if err != nil {
		return nil, err
	}
	return &agentadapter.MemoryToolSaveResult{
		ID:         saved.ID,
		Scope:      saved.Scope,
		Category:   saved.Category,
		Importance: saved.Importance,
	}, nil
}
