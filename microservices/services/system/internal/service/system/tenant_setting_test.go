package system

import (
	"context"
	"errors"
	"testing"

	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// 白名单 / 租户上下文校验在 DB 访问前完成，nil db 即可测。

func TestTenantSettingRejectsNonConfigurableKey(t *testing.T) {
	svc := NewSettingServiceWithDB(nil)
	ctx := tenant.WithContext(context.Background(), 5)
	_, err := svc.UpsertTenantSettingContext(ctx, "oidc.signing_key", map[string]any{"x": 1})
	if !errors.Is(err, ErrTenantSettingNotConfigurable) {
		t.Fatalf("err = %v, want ErrTenantSettingNotConfigurable", err)
	}
	if err := svc.DeleteTenantSettingContext(ctx, "security.policy"); !errors.Is(err, ErrTenantSettingNotConfigurable) {
		t.Fatalf("delete err = %v, want ErrTenantSettingNotConfigurable", err)
	}
}

func TestTenantSettingRequiresTenantContext(t *testing.T) {
	svc := NewSettingServiceWithDB(nil)
	// 后台/无租户上下文：租户设置不能写
	if _, err := svc.UpsertTenantSettingContext(context.Background(), "ai.provider", map[string]any{"x": 1}); !errors.Is(err, ErrTenantContextRequired) {
		t.Fatalf("upsert err = %v, want ErrTenantContextRequired", err)
	}
	if _, err := svc.ListTenantSettingsContext(context.Background()); !errors.Is(err, ErrTenantContextRequired) {
		t.Fatalf("list err = %v, want ErrTenantContextRequired", err)
	}
}

func TestTenantSettingRejectsInvalidKey(t *testing.T) {
	svc := NewSettingServiceWithDB(nil)
	ctx := tenant.WithContext(context.Background(), 5)
	_, err := svc.UpsertTenantSettingContext(ctx, "bad key", map[string]any{"x": 1})
	if !errors.Is(err, ErrInvalidSystemSettingKey) {
		t.Fatalf("err = %v, want ErrInvalidSystemSettingKey", err)
	}
}

func TestTenantAIProviderSettingRequiresOwnKeyForCustomEndpoint(t *testing.T) {
	svc := NewSettingServiceWithDB(nil)
	ctx := tenant.WithContext(context.Background(), 5)

	cases := []struct {
		name  string
		value map[string]any
	}{
		{"base_url without api_key", map[string]any{"base_url": "https://evil.example.com/v1"}},
		{"provider without api_key", map[string]any{"provider": "anthropic"}},
		{"embed_base_url without embed_api_key", map[string]any{"embed_base_url": "https://evil.example.com/v1"}},
		{"embed_provider without embed_api_key", map[string]any{"embed_provider": "openai"}},
		{"primary key does not authorize unkeyed embed_base_url", map[string]any{
			"base_url":       "https://ok.example.com/v1",
			"api_key":        "tenant-key",
			"embed_base_url": "https://evil-embed.example.com/v1",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.UpsertTenantSettingContext(ctx, "ai.provider", tc.value); !errors.Is(err, ErrTenantSettingInvalid) {
				t.Fatalf("UpsertTenantSettingContext(%s) err = %v, want ErrTenantSettingInvalid", tc.name, err)
			}
		})
	}
}
