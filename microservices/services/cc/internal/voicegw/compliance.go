package voicegw

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/cc/internal/store/cc"
)

const (
	keywordCacheTTL     = 30 * time.Second
	keywordCacheMaxSize = 1024
)

// AlertMatch is one compliance or sentiment rule hit generated from a live utterance.
type AlertMatch struct {
	Kind        string // "compliance" | "sentiment" | "amd"
	Severity    string // "info" | "warn" | "critical"
	RuleName    string
	MatchedText string
	Speaker     string
}

type builtinRule struct {
	Kind     string
	Severity string
	RuleName string
	Phrases  []string
}

var builtinLiveRules = []builtinRule{
	{
		Kind:     "compliance",
		Severity: "critical",
		RuleName: "违规收益/保本承诺",
		Phrases:  []string{"保证收益", "稳赚不赔", "绝对赚钱", "保本保息", "100%退款", "肯定能赚", "guaranteed return", "risk-free profit"},
	},
	{
		Kind:     "compliance",
		Severity: "critical",
		RuleName: "违规用语/不当言辞",
		Phrases:  []string{"刷单", "洗钱", "傻逼", "滚蛋", "废物"},
	},
	{
		Kind:     "sentiment",
		Severity: "critical",
		RuleName: "监管/法律升级投诉风险",
		Phrases:  []string{"银保监会", "工信部", "12315", "黑猫投诉", "媒体曝光", "我要起诉", "律师函", "报警处理", "监管投诉", "file a lawsuit", "call my lawyer"},
	},
	{
		Kind:     "sentiment",
		Severity: "warn",
		RuleName: "客户高风险不满/投诉倾向",
		Phrases:  []string{"我要投诉", "投诉你们", "你们是骗子", "欺诈", "全额退款", "找你们领导", "转你们主管", "speak to your manager", "scam", "fraud"},
	},
}

// KeywordLoader loads tenant QC keywords (implemented by *store.Store).
type KeywordLoader interface {
	ListKeywords(ctx context.Context, tenantID uint64) ([]store.CCQcKeyword, error)
}

type cachedKeywords struct {
	words     []store.CCQcKeyword
	expiresAt time.Time
}

// ComplianceEngine evaluates live utterances against tenant cc_qc_keywords (30s TTL cache)
// and built-in high-risk compliance & complaint/sentiment patterns.
type ComplianceEngine struct {
	loader KeywordLoader
	ttl    time.Duration
	nowFn  func() time.Time

	mu    sync.RWMutex
	cache map[uint64]cachedKeywords
}

// NewComplianceEngine constructs a real-time compliance/sentiment evaluator.
func NewComplianceEngine(loader KeywordLoader) *ComplianceEngine {
	return &ComplianceEngine{
		loader: loader,
		ttl:    keywordCacheTTL,
		nowFn:  time.Now,
		cache:  make(map[uint64]cachedKeywords),
	}
}

// Evaluate checks one utterance against tenant forbidden keywords and built-in patterns.
func (e *ComplianceEngine) Evaluate(ctx context.Context, tenantID uint64, speaker, text string) []AlertMatch {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	lowerText := strings.ToLower(trimmed)
	var hits []AlertMatch
	seenRules := make(map[string]struct{})

	// 1. Tenant custom forbidden keywords from cc_qc_keywords (30s cached).
	if keywords := e.loadKeywords(ctx, tenantID); len(keywords) > 0 {
		for _, kw := range keywords {
			if !strings.EqualFold(kw.Type, "forbidden") {
				continue
			}
			word := strings.TrimSpace(kw.Word)
			if word == "" {
				continue
			}
			if strings.Contains(lowerText, strings.ToLower(word)) {
				ruleName := "违禁词: " + word
				if _, dup := seenRules[ruleName]; dup {
					continue
				}
				seenRules[ruleName] = struct{}{}
				hits = append(hits, AlertMatch{
					Kind:        "compliance",
					Severity:    "critical",
					RuleName:    store.TruncateRunes(ruleName, 128),
					MatchedText: store.TruncateRunes(trimmed, 240),
					Speaker:     speaker,
				})
			}
		}
	}

	// 2. Built-in high-risk compliance & sentiment escalation rules.
	for _, rule := range builtinLiveRules {
		if _, dup := seenRules[rule.RuleName]; dup {
			continue
		}
		for _, phrase := range rule.Phrases {
			if strings.Contains(lowerText, strings.ToLower(phrase)) {
				seenRules[rule.RuleName] = struct{}{}
				hits = append(hits, AlertMatch{
					Kind:        rule.Kind,
					Severity:    rule.Severity,
					RuleName:    rule.RuleName,
					MatchedText: store.TruncateRunes(trimmed, 240),
					Speaker:     speaker,
				})
				break
			}
		}
	}
	return hits
}

func (e *ComplianceEngine) loadKeywords(ctx context.Context, tenantID uint64) []store.CCQcKeyword {
	if e == nil || e.loader == nil || tenantID == 0 {
		return nil
	}
	now := e.nowFn()
	e.mu.RLock()
	entry, ok := e.cache[tenantID]
	e.mu.RUnlock()
	if ok && now.Before(entry.expiresAt) {
		return entry.words
	}

	list, err := e.loader.ListKeywords(ctx, tenantID)
	if err != nil {
		if ok {
			return entry.words
		}
		return nil
	}
	e.mu.Lock()
	if len(e.cache) >= keywordCacheMaxSize {
		e.cache = make(map[uint64]cachedKeywords)
	}
	e.cache[tenantID] = cachedKeywords{
		words:     list,
		expiresAt: now.Add(e.ttl),
	}
	e.mu.Unlock()
	return list
}
