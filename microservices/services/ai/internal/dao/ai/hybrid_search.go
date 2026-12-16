package ai

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

const (
	defaultSearchTopK   = 5
	maxSearchTopK       = 20
	maxSearchTerms      = 12
	defaultSnippetRunes = 220
	rrfRankConstant     = 60.0
)

var searchStopWords = map[string]struct{}{
	"a": {}, "an": {}, "and": {}, "are": {}, "as": {}, "at": {}, "be": {}, "by": {},
	"can": {}, "do": {}, "for": {}, "from": {}, "how": {}, "in": {}, "is": {}, "it": {},
	"of": {}, "on": {}, "or": {}, "that": {}, "the": {}, "this": {}, "to": {}, "was": {},
	"what": {}, "when": {}, "where": {}, "which": {}, "who": {}, "why": {}, "with": {}, "you": {},
	"什么": {}, "如何": {}, "怎么": {}, "为什么": {}, "请问": {}, "一下": {}, "哪些": {}, "可以": {},
	"是不是": {}, "有没有": {}, "这个": {}, "那个": {}, "我们": {}, "你们": {}, "他们": {}, "以及": {},
}

// NormalizeSearchMode returns one of SearchModeHybrid/Vector/Keyword.
func NormalizeSearchMode(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", SearchModeHybrid:
		return SearchModeHybrid, nil
	case SearchModeVector:
		return SearchModeVector, nil
	case SearchModeKeyword:
		return SearchModeKeyword, nil
	default:
		return "", fmt.Errorf("unsupported search mode %q (want hybrid, vector, or keyword)", mode)
	}
}

// ClampTopK normalizes topK to [1, maxSearchTopK], defaulting to 5.
func ClampTopK(topK int) int {
	if topK <= 0 {
		return defaultSearchTopK
	}
	if topK > maxSearchTopK {
		return maxSearchTopK
	}
	return topK
}

// FormatCitation formats a stable human- and model-readable citation badge.
func FormatCitation(docID uint, title string, chunkIndex int) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(title)), " ")
	if clean == "" {
		clean = fmt.Sprintf("文档 #%d", docID)
	}
	runes := []rune(clean)
	if len(runes) > 48 {
		clean = string(runes[:48]) + "…"
	}
	return fmt.Sprintf("[Doc#%d · %s · #%d]", docID, clean, chunkIndex)
}

// ExtractSearchTerms tokenizes a mixed Chinese/English/symbol query into a
// bounded, deduplicated list of lowercase search terms.
func ExtractSearchTerms(query string) []string {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil
	}

	var rawTerms []string
	var asciiBuf strings.Builder
	var hanBuf []rune

	flushASCII := func() {
		if asciiBuf.Len() == 0 {
			return
		}
		tok := strings.Trim(strings.ToLower(asciiBuf.String()), "-_./")
		asciiBuf.Reset()
		if utf8.RuneCountInString(tok) >= 2 {
			rawTerms = append(rawTerms, tok)
		}
	}

	flushHan := func() {
		// Split on high-frequency Chinese particles/question markers so trailing
		// particles like "是什么" don't fuse into the noun phrase ("退款流程").
		segments := splitHanNoise(string(hanBuf))
		for _, seg := range segments {
			runes := []rune(seg)
			n := len(runes)
			if n == 0 {
				continue
			}
			if n >= 2 && n <= 8 {
				rawTerms = append(rawTerms, seg)
			}
			// Generate overlapping CJK bigrams so unspaced Chinese compound queries
			// ("退款申请流程") still recall substrings ("申请退款"/"退款流程").
			for i := 0; i+1 < n; i++ {
				rawTerms = append(rawTerms, string(runes[i:i+2]))
			}
			if n == 1 {
				rawTerms = append(rawTerms, seg)
			}
		}
		hanBuf = hanBuf[:0]
	}

	for _, r := range trimmed {
		switch {
		case unicode.Is(unicode.Han, r):
			flushASCII()
			hanBuf = append(hanBuf, r)
		case isSearchASCIIRune(r):
			flushHan()
			asciiBuf.WriteRune(r)
		default:
			flushASCII()
			flushHan()
		}
	}
	flushASCII()
	flushHan()

	filtered := dedupeTerms(rawTerms, true)
	if len(filtered) == 0 {
		filtered = dedupeTerms(rawTerms, false)
	}
	if len(filtered) == 0 {
		filtered = []string{strings.ToLower(trimmed)}
	}
	if len(filtered) > maxSearchTerms {
		filtered = filtered[:maxSearchTerms]
	}
	return filtered
}

var hanSplitMarkers = []string{
	"是什么", "为什么", "有哪些", "怎么样", "请问", "如何", "怎么", "哪些", "可以", "是否",
	"的", "了", "吗", "呢", "啊", "吧", "与", "及", "和", "或",
}

func splitHanNoise(seg string) []string {
	if seg == "" {
		return nil
	}
	// Replace longer markers first using space separator, then split.
	replacerPairs := make([]string, 0, len(hanSplitMarkers)*2)
	for _, m := range hanSplitMarkers {
		replacerPairs = append(replacerPairs, m, " ")
	}
	cleaned := strings.NewReplacer(replacerPairs...).Replace(seg)
	parts := strings.Fields(cleaned)
	if len(parts) == 0 {
		return []string{seg}
	}
	return parts
}

func isSearchASCIIRune(r rune) bool {
	return (r >= 'a' && r <= 'z') ||
		(r >= 'A' && r <= 'Z') ||
		(r >= '0' && r <= '9') ||
		r == '_' || r == '-' || r == '.' || r == '/' || r == '%'
}

func dedupeTerms(terms []string, dropStopWords bool) []string {
	seen := make(map[string]struct{}, len(terms))
	out := make([]string, 0, len(terms))
	for _, t := range terms {
		if t == "" {
			continue
		}
		if dropStopWords {
			if _, skip := searchStopWords[t]; skip {
				continue
			}
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out
}

func escapeLikePattern(term string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(term)
}

// KeywordSearchChunksContext searches the current tenant's KB chunks via
// full-text / substring matching, scoring candidates deterministically in Go.
func (d *DocumentDAO) KeywordSearchChunksContext(ctx context.Context, query string, topK int) ([]ChunkMatch, error) {
	return d.KeywordSearchChunksFilteredContext(ctx, query, topK, nil)
}

// KeywordSearchChunksFilteredContext runs lexical chunk search optionally
// restricted to a single knowledge-base collection.
func (d *DocumentDAO) KeywordSearchChunksFilteredContext(ctx context.Context, query string, topK int, collectionID *uint) ([]ChunkMatch, error) {
	topK = ClampTopK(topK)
	terms := ExtractSearchTerms(query)
	if len(terms) == 0 {
		return nil, nil
	}

	candLimit := topK * 4
	if candLimit < 20 {
		candLimit = 20
	}
	if candLimit > 80 {
		candLimit = 80
	}

	tenantID := tenant.FromContextOrDefault(ctx)
	dialect := ""
	if d.db != nil && d.db.Dialector != nil {
		dialect = d.db.Name()
	}

	var rows []ChunkMatch
	var err error
	if dialect == "postgres" {
		rows, err = d.keywordCandidatesPostgres(ctx, tenantID, collectionID, terms, candLimit)
	} else {
		rows, err = d.keywordCandidatesGeneric(ctx, tenantID, collectionID, terms, candLimit)
	}
	if err != nil {
		return nil, err
	}

	return rankKeywordMatches(rows, query, terms, topK), nil
}

func buildPostgresFTSQuery(hasCollection bool) string {
	collectionClause := ""
	limitPlaceholder := "$3"
	if hasCollection {
		collectionClause = " AND d.collection_id = $3"
		limitPlaceholder = "$4"
	}
	return fmt.Sprintf(
		`SELECT c.id AS chunk_id, c.document_id, d.title, c.chunk_index, c.content,
		        COALESCE(ts_rank_cd(c.tsv, plainto_tsquery('simple', $1)), 0) AS score
		 FROM ai_document_chunks c
		 JOIN ai_documents d ON d.id = c.document_id
		 WHERE d.tenant_id = $2%s AND (c.tsv @@ plainto_tsquery('simple', $1))
		 ORDER BY score DESC, c.id ASC
		 LIMIT %s`,
		collectionClause, limitPlaceholder,
	)
}

func (d *DocumentDAO) keywordCandidatesPostgres(ctx context.Context, tenantID uint, collectionID *uint, terms []string, limit int) ([]ChunkMatch, error) {
	tsQueryInput := strings.Join(terms, " ")
	args := make([]any, 0, 4)
	args = append(args, tsQueryInput, tenantID)
	if collectionID != nil {
		args = append(args, *collectionID)
	}
	args = append(args, limit)

	// GORM's Raw(sql, args...) routes any SQL containing "@" (such as Postgres "@@")
	// through NamedExpr, which drops positional $1..$N vars. Bind Statement.Vars
	// explicitly so PostgreSQL receives all positional arguments cleanly.
	tx := d.dbWithContext(ctx).Raw(buildPostgresFTSQuery(collectionID != nil))
	tx.Statement.Vars = args
	var rows []ChunkMatch
	if err := tx.Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		return rows, nil
	}
	return d.keywordCandidatesPostgresFallback(ctx, tenantID, collectionID, terms, limit)
}

// keywordCandidatesPostgresFallback runs only when the GIN-backed FTS query
// returns zero hits (for example unspaced CJK phrases or title-only terms) so
// cross-table ILIKE predicates never defeat idx_ai_document_chunks_tsv.
func (d *DocumentDAO) keywordCandidatesPostgresFallback(ctx context.Context, tenantID uint, collectionID *uint, terms []string, limit int) ([]ChunkMatch, error) {
	conds := make([]string, 0, len(terms)*2)
	args := make([]any, 0, 3+len(terms)*2)
	args = append(args, tenantID)
	collectionClause := ""
	if collectionID != nil {
		collectionClause = " AND d.collection_id = ?"
		args = append(args, *collectionID)
	}
	for _, term := range terms {
		pat := "%" + escapeLikePattern(term) + "%"
		conds = append(conds, `c.content ILIKE ? ESCAPE '\'`)
		args = append(args, pat)
		conds = append(conds, `d.title ILIKE ? ESCAPE '\'`)
		args = append(args, pat)
	}
	args = append(args, limit)

	sqlStr := fmt.Sprintf(
		`SELECT c.id AS chunk_id, c.document_id, d.title, c.chunk_index, c.content, 0 AS score
		 FROM ai_document_chunks c
		 JOIN ai_documents d ON d.id = c.document_id
		 WHERE d.tenant_id = ?%s AND (%s)
		 ORDER BY c.document_id ASC, c.chunk_index ASC
		 LIMIT ?`,
		collectionClause, strings.Join(conds, " OR "),
	)
	var rows []ChunkMatch
	err := d.dbWithContext(ctx).Raw(sqlStr, args...).Scan(&rows).Error
	return rows, err
}

func (d *DocumentDAO) keywordCandidatesGeneric(ctx context.Context, tenantID uint, collectionID *uint, terms []string, limit int) ([]ChunkMatch, error) {
	conds := make([]string, 0, len(terms)*2)
	args := make([]any, 0, 3+len(terms)*2)
	args = append(args, tenantID)
	collectionClause := ""
	if collectionID != nil {
		collectionClause = " AND d.collection_id = ?"
		args = append(args, *collectionID)
	}
	for _, term := range terms {
		pat := "%" + escapeLikePattern(term) + "%"
		conds = append(conds, `LOWER(c.content) LIKE ? ESCAPE '\'`)
		args = append(args, pat)
		conds = append(conds, `LOWER(d.title) LIKE ? ESCAPE '\'`)
		args = append(args, pat)
	}
	args = append(args, limit)

	sqlStr := fmt.Sprintf(
		`SELECT c.id AS chunk_id, c.document_id, d.title, c.chunk_index, c.content, 0 AS score
		 FROM ai_document_chunks c
		 JOIN ai_documents d ON d.id = c.document_id
		 WHERE d.tenant_id = ?%s AND (%s)
		 ORDER BY c.document_id ASC, c.chunk_index ASC
		 LIMIT ?`,
		collectionClause, strings.Join(conds, " OR "),
	)
	var rows []ChunkMatch
	err := d.dbWithContext(ctx).Raw(sqlStr, args...).Scan(&rows).Error
	return rows, err
}

func rankKeywordMatches(candidates []ChunkMatch, rawQuery string, terms []string, topK int) []ChunkMatch {
	ranked := make([]ChunkMatch, 0, len(candidates))
	for _, cand := range candidates {
		score, matched := ScoreKeywordMatch(cand.Title, cand.Content, rawQuery, terms)
		if score <= 0 {
			continue
		}
		cand.Score = score
		cand.KeywordScore = score
		cand.MatchType = MatchTypeKeyword
		cand.MatchedTerms = matched
		cand.Snippet = BuildChunkSnippet(cand.Content, matched, defaultSnippetRunes)
		cand.Citation = FormatCitation(cand.DocumentID, cand.Title, cand.ChunkIndex)
		ranked = append(ranked, cand)
	}

	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].Score != ranked[j].Score {
			return ranked[i].Score > ranked[j].Score
		}
		if ranked[i].DocumentID != ranked[j].DocumentID {
			return ranked[i].DocumentID < ranked[j].DocumentID
		}
		return ranked[i].ChunkIndex < ranked[j].ChunkIndex
	})
	if len(ranked) > topK {
		ranked = ranked[:topK]
	}
	return ranked
}

// ScoreKeywordMatch computes a normalized [0, 1] keyword relevance score plus the
// matched terms discovered in either the document title or chunk body.
func ScoreKeywordMatch(title, content, rawQuery string, terms []string) (float64, []string) {
	titleLower := strings.ToLower(title)
	contentLower := strings.ToLower(content)
	queryLower := strings.ToLower(strings.TrimSpace(rawQuery))

	matched := make([]string, 0, len(terms))
	var rawPoints float64
	for _, term := range terms {
		tHits := strings.Count(titleLower, term)
		cHits := strings.Count(contentLower, term)
		if tHits == 0 && cHits == 0 {
			continue
		}
		matched = append(matched, term)
		// Longer exact phrases and title matches carry stronger lexical signal.
		runeWeight := 1.0 + math.Min(1.5, float64(utf8.RuneCountInString(term))/6.0)
		titleBoost := math.Min(2.0, float64(tHits)) * 1.4
		bodyBoost := math.Min(3.0, float64(cHits)) * 0.7
		rawPoints += runeWeight * (titleBoost + bodyBoost)
	}

	if len(matched) == 0 {
		return 0, nil
	}

	phraseBonus := 0.0
	if queryLower != "" && (strings.Contains(contentLower, queryLower) || strings.Contains(titleLower, queryLower)) {
		phraseBonus = 0.22
	}

	coverage := float64(len(matched)) / float64(len(terms))
	density := rawPoints / (rawPoints + 3.0)
	score := math.Min(1.0, 0.50*coverage+0.35*density+phraseBonus)
	score = math.Round(score*10000) / 10000
	return score, matched
}

// BuildChunkSnippet extracts a compact UTF-8 snippet centered around the earliest
// matching term so operators and agents can inspect citation evidence directly.
func BuildChunkSnippet(content string, terms []string, maxRunes int) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(content)), " ")
	if clean == "" {
		return ""
	}
	if maxRunes <= 0 {
		maxRunes = defaultSnippetRunes
	}
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}

	bestByteIdx := -1
	cleanLower := strings.ToLower(clean)
	// Prefer longer matched terms first so compound keywords win over bigrams.
	orderedTerms := append([]string(nil), terms...)
	sort.SliceStable(orderedTerms, func(i, j int) bool {
		return utf8.RuneCountInString(orderedTerms[i]) > utf8.RuneCountInString(orderedTerms[j])
	})
	for _, term := range orderedTerms {
		if term == "" {
			continue
		}
		if idx := strings.Index(cleanLower, strings.ToLower(term)); idx >= 0 {
			bestByteIdx = idx
			break
		}
	}

	startRune := 0
	if bestByteIdx > 0 {
		hitRune := utf8.RuneCountInString(clean[:bestByteIdx])
		startRune = hitRune - maxRunes/3
		if startRune < 0 {
			startRune = 0
		}
	}
	endRune := startRune + maxRunes
	if endRune > len(runes) {
		endRune = len(runes)
		startRune = endRune - maxRunes
		if startRune < 0 {
			startRune = 0
		}
	}

	snippet := string(runes[startRune:endRune])
	if startRune > 0 {
		snippet = "…" + snippet
	}
	if endRune < len(runes) {
		snippet += "…"
	}
	return snippet
}

type chunkKey struct {
	documentID uint
	chunkIndex int
}

type rrfBucket struct {
	match    ChunkMatch
	rrfScore float64
}

// FuseHybridMatches combines semantic vector hits and lexical keyword hits via
// Reciprocal Rank Fusion (RRF), deduplicates by (document_id, chunk_index), and
// enriches each hit with snippet/term/citation metadata.
func FuseHybridMatches(vectorMatches, keywordMatches []ChunkMatch, rawQuery string, terms []string, topK int) []ChunkMatch {
	topK = ClampTopK(topK)
	if len(terms) == 0 && rawQuery != "" {
		terms = ExtractSearchTerms(rawQuery)
	}

	if len(vectorMatches) == 0 && len(keywordMatches) == 0 {
		return nil
	}

	// Single-channel fast path preserves native similarity / lexical score while
	// still hydrating citation & snippet metadata.
	if len(keywordMatches) == 0 {
		out := make([]ChunkMatch, 0, len(vectorMatches))
		for _, m := range vectorMatches {
			out = append(out, enrichSingleChannelMatch(m, MatchTypeVector, rawQuery, terms))
		}
		if len(out) > topK {
			out = out[:topK]
		}
		return out
	}
	if len(vectorMatches) == 0 {
		out := make([]ChunkMatch, 0, len(keywordMatches))
		for _, m := range keywordMatches {
			out = append(out, enrichSingleChannelMatch(m, MatchTypeKeyword, rawQuery, terms))
		}
		if len(out) > topK {
			out = out[:topK]
		}
		return out
	}

	buckets := make(map[chunkKey]*rrfBucket, len(vectorMatches)+len(keywordMatches))
	order := make([]chunkKey, 0, len(vectorMatches)+len(keywordMatches))

	for idx, m := range vectorMatches {
		key := chunkKey{documentID: m.DocumentID, chunkIndex: m.ChunkIndex}
		vecScore := clampScore(m.Score)
		b, ok := buckets[key]
		if !ok {
			copyMatch := m
			copyMatch.VectorScore = vecScore
			copyMatch.MatchType = MatchTypeVector
			b = &rrfBucket{match: copyMatch}
			buckets[key] = b
			order = append(order, key)
		} else {
			if vecScore > b.match.VectorScore {
				b.match.VectorScore = vecScore
			}
		}
		b.rrfScore += 1.0 / (rrfRankConstant + float64(idx+1))
	}

	for idx, m := range keywordMatches {
		key := chunkKey{documentID: m.DocumentID, chunkIndex: m.ChunkIndex}
		kwScore := m.KeywordScore
		if kwScore == 0 {
			kwScore = clampScore(m.Score)
		}
		b, ok := buckets[key]
		if !ok {
			copyMatch := m
			copyMatch.KeywordScore = kwScore
			copyMatch.MatchType = MatchTypeKeyword
			b = &rrfBucket{match: copyMatch}
			buckets[key] = b
			order = append(order, key)
		} else {
			b.match.ChunkID = firstNonZeroUint(b.match.ChunkID, m.ChunkID)
			b.match.KeywordScore = math.Max(b.match.KeywordScore, kwScore)
			b.match.MatchType = MatchTypeHybrid
			if len(m.MatchedTerms) > 0 {
				b.match.MatchedTerms = m.MatchedTerms
			}
			if m.Snippet != "" {
				b.match.Snippet = m.Snippet
			}
		}
		b.rrfScore += 1.0 / (rrfRankConstant + float64(idx+1))
	}

	maxRRF := 2.0 / (rrfRankConstant + 1.0)
	merged := make([]*rrfBucket, 0, len(order))
	for _, k := range order {
		b := buckets[k]
		b.match.Score = math.Round(clampScore(b.rrfScore/maxRRF)*10000) / 10000
		b.match = hydrateMatchEvidence(b.match, rawQuery, terms)
		merged = append(merged, b)
	}

	sort.SliceStable(merged, func(i, j int) bool {
		if merged[i].rrfScore != merged[j].rrfScore {
			return merged[i].rrfScore > merged[j].rrfScore
		}
		si := math.Max(merged[i].match.VectorScore, merged[i].match.KeywordScore)
		sj := math.Max(merged[j].match.VectorScore, merged[j].match.KeywordScore)
		if si != sj {
			return si > sj
		}
		if merged[i].match.DocumentID != merged[j].match.DocumentID {
			return merged[i].match.DocumentID < merged[j].match.DocumentID
		}
		return merged[i].match.ChunkIndex < merged[j].match.ChunkIndex
	})

	if len(merged) > topK {
		merged = merged[:topK]
	}
	out := make([]ChunkMatch, len(merged))
	for i, b := range merged {
		out[i] = b.match
	}
	return out
}

func enrichSingleChannelMatch(m ChunkMatch, matchType, rawQuery string, terms []string) ChunkMatch {
	score := clampScore(m.Score)
	m.Score = math.Round(score*10000) / 10000
	if matchType == MatchTypeVector {
		if m.MatchType == "" {
			m.MatchType = MatchTypeVector
		}
		if m.VectorScore == 0 {
			m.VectorScore = m.Score
		}
	} else {
		if m.MatchType == "" {
			m.MatchType = MatchTypeKeyword
		}
		if m.KeywordScore == 0 {
			m.KeywordScore = m.Score
		}
	}
	return hydrateMatchEvidence(m, rawQuery, terms)
}

func hydrateMatchEvidence(m ChunkMatch, rawQuery string, terms []string) ChunkMatch {
	if len(m.MatchedTerms) == 0 && len(terms) > 0 {
		_, matched := ScoreKeywordMatch(m.Title, m.Content, rawQuery, terms)
		m.MatchedTerms = matched
	}
	if m.Snippet == "" {
		hintTerms := m.MatchedTerms
		if len(hintTerms) == 0 {
			hintTerms = terms
		}
		m.Snippet = BuildChunkSnippet(m.Content, hintTerms, defaultSnippetRunes)
	}
	if m.Citation == "" {
		m.Citation = FormatCitation(m.DocumentID, m.Title, m.ChunkIndex)
	}
	return m
}

func clampScore(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func firstNonZeroUint(a, b uint) uint {
	if a != 0 {
		return a
	}
	return b
}
