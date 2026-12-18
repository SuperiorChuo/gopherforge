package config

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestWebPhoneReaderHierarchyAndEmptyICEOverride(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&systemSettingRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// 1) 无 DB 无 env：回落默认 STUN（包含非 Google STUN 备选）
	r0 := NewWebPhoneReader(db, "", "", "")
	got0 := r0.Settings(context.Background())
	if got0.HasICEServers {
		t.Fatalf("expected HasICEServers=false when unconfigured")
	}
	if len(got0.EffectiveICEServers()) == 0 {
		t.Fatalf("expected default ICE servers fallback")
	}

	// 2) env 显式设 "[]"：禁用公共 STUN（内网部署场景），绝不强塞 Google STUN
	r1 := NewWebPhoneReader(db, "env.pbx.local", "wss://env.pbx.local:7443", "[]")
	got1 := r1.Settings(context.Background())
	if !got1.HasICEServers || len(got1.EffectiveICEServers()) != 0 {
		t.Fatalf("env empty ICE override failed: has=%v ice=%v", got1.HasICEServers, got1.EffectiveICEServers())
	}
	if got1.SIPDomain != "env.pbx.local" || got1.SIPWSSURL != "wss://env.pbx.local:7443" {
		t.Fatalf("env sip fields mismatch: %+v", got1)
	}

	// 3) system_settings['cc.webphone'] 热覆盖 env（支持 TURN 数组）
	if err := db.Create(&systemSettingRow{
		SettingKey: CCWebPhoneSettingKey,
		ValueJSON: map[string]any{
			"sip_domain": "db.pbx.local",
			"wss_url":    "wss://db.pbx.local:7443",
			"ice_servers": []any{
				map[string]any{
					"urls":       []any{"turn:turn.internal:3478"},
					"username":   "u",
					"credential": "p",
				},
			},
		},
	}).Error; err != nil {
		t.Fatalf("seed system_settings: %v", err)
	}
	r2 := NewWebPhoneReader(db, "env.pbx.local", "wss://env.pbx.local:7443", "[]")
	got2 := r2.Settings(context.Background())
	if got2.SIPDomain != "db.pbx.local" || got2.SIPWSSURL != "wss://db.pbx.local:7443" {
		t.Fatalf("DB override sip fields failed: %+v", got2)
	}
	eff2 := got2.EffectiveICEServers()
	if len(eff2) != 1 || eff2[0]["username"] != "u" {
		t.Fatalf("DB override ice_servers failed: %+v", eff2)
	}

	// 4) system_settings['cc.webphone'] 中 ice_servers 为字符串 "[]"（表单保存形态）
	if err := db.Save(&systemSettingRow{
		SettingKey: CCWebPhoneSettingKey,
		ValueJSON:  map[string]any{"ice_servers": "[]"},
	}).Error; err != nil {
		t.Fatalf("update system_settings: %v", err)
	}
	r3 := NewWebPhoneReader(db, "", "", `[{"urls":["stun:old.example:3478"]}]`)
	got3 := r3.Settings(context.Background())
	if !got3.HasICEServers || len(got3.EffectiveICEServers()) != 0 {
		t.Fatalf("DB stringified [] override failed: has=%v ice=%v", got3.HasICEServers, got3.EffectiveICEServers())
	}
}

func TestBuildICEServersRFCHMACAndFallback(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()

	// 1. Missing URLs or secret returns empty non-nil slice.
	for name, cfg := range map[string]WebPhoneConfig{
		"empty":         {},
		"urls_only":     {TurnURLs: []string{"turn:turn.example.com:3478"}},
		"secret_only":   {TurnSecret: "shared-secret"},
		"blank_urls":    {TurnURLs: []string{"   ", ""}, TurnSecret: "shared-secret"},
		"blank_secret":  {TurnURLs: []string{"turn:turn.example.com:3478"}, TurnSecret: "   "},
	} {
		got := cfg.BuildICEServers("1001", now)
		if got == nil || len(got) != 0 {
			t.Fatalf("%s: BuildICEServers = %#v, want empty non-nil slice", name, got)
		}
	}

	// 2. Valid TURN config computes RFC TURN REST HMAC-SHA1 with default 3600s TTL.
	cfg := WebPhoneConfig{
		TurnURLs:   ParseTurnURLs(" turn:turn.example.com:3478?transport=udp , turns:turn.example.com:5349?transport=tcp "),
		TurnSecret: "coturn-static-auth-secret",
	}
	servers := cfg.BuildICEServers("1001", now)
	if len(servers) != 1 {
		t.Fatalf("len(servers) = %d, want 1", len(servers))
	}
	s := servers[0]
	wantUser := strconv.FormatInt(now.Add(DefaultTurnTTL).Unix(), 10) + ":1001"
	if s.Username != wantUser {
		t.Fatalf("username = %q, want %q", s.Username, wantUser)
	}
	mac := hmac.New(sha1.New, []byte("coturn-static-auth-secret"))
	_, _ = mac.Write([]byte(wantUser))
	wantCred := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if s.Credential != wantCred {
		t.Fatalf("credential = %q, want %q", s.Credential, wantCred)
	}
	if len(s.URLs) != 2 || s.URLs[0] != "turn:turn.example.com:3478?transport=udp" || s.URLs[1] != "turns:turn.example.com:5349?transport=tcp" {
		t.Fatalf("urls = %#v", s.URLs)
	}

	// 3. Custom TTL and empty ext fallback.
	cfg.TurnTTL = 10 * time.Minute
	servers2 := cfg.BuildICEServers("", now)
	wantUser2 := strconv.FormatInt(now.Add(10*time.Minute).Unix(), 10) + ":webphone"
	if len(servers2) != 1 || servers2[0].Username != wantUser2 {
		t.Fatalf("custom TTL / empty ext = %#v, want username %q", servers2, wantUser2)
	}

	// 4. WebPhoneReader.WithTurn + DB hot override.
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&systemSettingRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	reader := NewWebPhoneReader(db, "", "", "").WithTurn([]string{"turn:env.example:3478"}, "env-secret", 1800*time.Second)
	envSet := reader.Settings(context.Background())
	if len(envSet.TurnURLs) != 1 || envSet.TurnSecret != "env-secret" || envSet.TurnTTL != 1800*time.Second {
		t.Fatalf("env turn settings = %+v", envSet)
	}
	if err := db.Create(&systemSettingRow{
		SettingKey: CCWebPhoneSettingKey,
		ValueJSON: map[string]any{
			"turn_urls":        "turn:db.example:3478",
			"turn_secret":      "db-secret",
			"turn_ttl_seconds": float64(7200),
		},
	}).Error; err != nil {
		t.Fatalf("seed db turn settings: %v", err)
	}
	reader2 := NewWebPhoneReader(db, "", "", "").WithTurn([]string{"turn:env.example:3478"}, "env-secret", 1800*time.Second)
	dbSet := reader2.Settings(context.Background())
	if len(dbSet.TurnURLs) != 1 || dbSet.TurnURLs[0] != "turn:db.example:3478" || dbSet.TurnSecret != "db-secret" || dbSet.TurnTTL != 7200*time.Second {
		t.Fatalf("db override turn settings = %+v", dbSet)
	}
	if built := dbSet.BuildICEServers("2001", now); len(built) != 1 || !strings.HasSuffix(built[0].Username, ":2001") {
		t.Fatalf("db built ice = %#v", built)
	}
}
