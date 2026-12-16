package auth

import (
	"slices"
	"testing"
)

func TestNormalizeAndPrivilegedPATScopesBlockBlankEscalation(t *testing.T) {
	blankInputs := [][]string{
		nil,
		{},
		{""},
		{" "},
		{","},
		{" , \t "},
		{"", "  ", ","},
	}
	for _, input := range blankInputs {
		got := NormalizePATScopes(input)
		if !slices.Equal(got, []string{"*"}) {
			t.Fatalf("NormalizePATScopes(%q) = %q, want [*]", input, got)
		}
		if !IsPrivilegedPATScopes(input) {
			t.Fatalf("IsPrivilegedPATScopes(%q) = false, want true", input)
		}
	}

	privilegedInputs := [][]string{
		{"*"},
		{"*:*"},
		{"*:*:*"},
		{"ticket:read,*"},
		{"ticket:create"},
		{"ticket:update"},
		{"ticket:write"},
		{"ticket:delete"},
		{"ticket:reset"},
		{"crm.write"},
		{"ai:model:list"},
		{"system:user:list"},
		{"auth:session:read"},
		{"admin:audit:read"},
	}
	for _, input := range privilegedInputs {
		if !IsPrivilegedPATScopes(input) {
			t.Fatalf("IsPrivilegedPATScopes(%q) = false, want true", input)
		}
	}

	readOnlyInputs := [][]string{
		{"ticket:read"},
		{"ticket:read", "ai:models:read"},
		{" ticket:read , crm:list "},
	}
	for _, input := range readOnlyInputs {
		if IsPrivilegedPATScopes(input) {
			t.Fatalf("IsPrivilegedPATScopes(%q) = true, want false", input)
		}
	}

	if HasWildcardPATScope(nil) {
		t.Fatal("HasWildcardPATScope(nil) = true, want false")
	}
	if HasWildcardPATScope([]string{"ticket:read"}) {
		t.Fatal("HasWildcardPATScope([ticket:read]) = true, want false")
	}
	if !HasWildcardPATScope([]string{"*"}) || !HasWildcardPATScope([]string{"ticket:read,*"}) {
		t.Fatal("HasWildcardPATScope wildcard = false, want true")
	}
}
