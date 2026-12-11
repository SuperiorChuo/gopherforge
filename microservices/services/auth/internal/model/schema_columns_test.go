package localmodel

import (
	"reflect"
	"sync"
	"testing"

	"gorm.io/gorm/schema"
)

func gormColumnNames(t *testing.T, model any) []string {
	t.Helper()
	s, err := schema.Parse(model, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatalf("schema.Parse(%T): %v", model, err)
	}
	cols := make([]string, 0, len(s.Fields))
	for _, f := range s.Fields {
		if f.DBName != "" {
			cols = append(cols, f.DBName)
		}
	}
	return cols
}

func TestPhase2And3ModelColumnsMatchSQLMigrations(t *testing.T) {
	cases := []struct {
		name  string
		model any
		want  []string
	}{
		{
			name:  "000008_auth_identity_providers",
			model: &AuthIdentityProvider{},
			want: []string{
				"id", "tenant_id", "slug", "name", "provider_type", "enabled",
				"issuer_url", "auth_url", "token_url", "userinfo_url", "jwks_url",
				"client_id", "client_secret_enc", "scopes", "jit_enabled",
				"default_role_id", "role_mapping_json", "icon", "sort_order",
				"created_at", "updated_at",
			},
		},
		{
			name:  "000008_oauth2_device_codes",
			model: &OAuth2DeviceCode{},
			want: []string{
				"id", "tenant_id", "client_id", "device_code_hash", "user_code",
				"scopes", "status", "user_id", "expires_at", "interval_seconds",
				"last_polled_at", "created_at", "updated_at",
			},
		},
		{
			name:  "000009_user_webauthn_credentials",
			model: &UserWebAuthnCredential{},
			want: []string{
				"id", "tenant_id", "user_id", "credential_id", "public_key",
				"attestation_type", "aaguid", "sign_count", "clone_warning",
				"transports", "backup_eligible", "backup_state", "name",
				"last_used_at", "created_at", "updated_at",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := gormColumnNames(t, tc.model)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("GORM columns mismatch SQL migration:\ngot:  %v\nwant: %v", got, tc.want)
			}
		})
	}
}
