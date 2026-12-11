package config

import (
	"context"
	"testing"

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
