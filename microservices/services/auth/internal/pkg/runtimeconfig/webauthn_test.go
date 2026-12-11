package runtimeconfig

import (
	"context"
	"reflect"
	"testing"
	"time"

	model "github.com/go-admin-kit/services/shared/pkg/model"
)

type stubWebAuthnStore struct {
	rows map[string]*model.SystemSetting
}

func (s *stubWebAuthnStore) GetByKeyContext(_ context.Context, key string) (*model.SystemSetting, error) {
	return s.rows[key], nil
}

func TestWebAuthnSettings_SecurityKeyPrecedenceAndMultilineOrigins(t *testing.T) {
	store := &stubWebAuthnStore{
		rows: map[string]*model.SystemSetting{
			LegacyWebAuthnSettingKey: {
				SettingKey: LegacyWebAuthnSettingKey,
				ValueJSON: map[string]any{
					"rp_id":           "legacy.example.com",
					"rp_display_name": "Legacy App",
					"rp_origins":      "https://legacy.example.com",
				},
			},
			WebAuthnSettingKey: {
				SettingKey: WebAuthnSettingKey,
				ValueJSON: map[string]any{
					"rp_id":      "admin.example.com",
					"rp_origins": "https://admin.example.com/\nhttp://localhost:8000, https://console.example.com",
				},
			},
		},
	}
	restore := SetWebAuthnStore(store)
	defer restore()

	reader := NewCachedWebAuthnSettingsReader(time.Minute)
	got := reader.WebAuthnSettings(context.Background())

	if got.RPID != "admin.example.com" {
		t.Fatalf("expected primary security.webauthn rp_id, got %q", got.RPID)
	}
	if got.RPDisplayName != "Legacy App" {
		t.Fatalf("expected fallback rp_display_name from legacy key, got %q", got.RPDisplayName)
	}
	wantOrigins := []string{"https://admin.example.com", "http://localhost:8000", "https://console.example.com"}
	if !reflect.DeepEqual(got.RPOrigins, wantOrigins) {
		t.Fatalf("expected origins %v, got %v", wantOrigins, got.RPOrigins)
	}

	// Verify default enabled is true, then verify explicit enabled=false overrides cleanly.
	if !got.Enabled {
		t.Fatalf("expected default Enabled=true, got false")
	}

	store.rows[LegacyWebAuthnSettingKey].ValueJSON["enabled"] = true
	store.rows[WebAuthnSettingKey].ValueJSON["enabled"] = false
	reader.Invalidate()
	if disabled := reader.WebAuthnSettings(context.Background()); disabled.Enabled {
		t.Fatalf("expected security.webauthn enabled=false to override legacy enabled=true")
	}

	// Update store and verify RefreshByKey invalidates default reader immediately.
	DefaultWebAuthnSettingsReader().Invalidate()
	_ = DefaultWebAuthnSettingsReader().WebAuthnSettings(context.Background())
	store.rows[WebAuthnSettingKey].ValueJSON["rp_id"] = "updated.example.com"
	if err := RefreshByKey(context.Background(), WebAuthnSettingKey); err != nil {
		t.Fatalf("RefreshByKey failed: %v", err)
	}
	if updated := DefaultWebAuthnSettingsReader().WebAuthnSettings(context.Background()); updated.RPID != "updated.example.com" {
		t.Fatalf("expected immediate reload after RefreshByKey, got %q", updated.RPID)
	}
	DefaultWebAuthnSettingsReader().Invalidate()
}
