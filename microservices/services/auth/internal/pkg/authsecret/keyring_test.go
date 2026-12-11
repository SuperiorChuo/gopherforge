package authsecret

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestSealAndOpenOIDCAndTOTPWithRotationAndAAD(t *testing.T) {
	k1 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x11}, 32))
	k2 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x22}, 32))

	kr1, err := BuildKeyring("k1", k1, nil, "jwt-fallback-secret-at-least-32-chars")
	if err != nil {
		t.Fatalf("BuildKeyring k1: %v", err)
	}
	restore := SetKeyring(kr1)
	t.Cleanup(restore)

	sealedPEM, err := SealOIDCKey("-----BEGIN TEST KEY-----\nabc\n-----END TEST KEY-----")
	if err != nil {
		t.Fatalf("SealOIDCKey: %v", err)
	}
	if !IsEncrypted(sealedPEM) {
		t.Fatalf("expected encrypted envelope, got %q", sealedPEM)
	}

	sealedTOTP, err := SealTOTPSecret(9, "JBSWY3DPEHPK3PXP")
	if err != nil {
		t.Fatalf("SealTOTPSecret: %v", err)
	}
	if !IsEncrypted(sealedTOTP) {
		t.Fatalf("expected encrypted TOTP envelope, got %q", sealedTOTP)
	}

	// Wrong userID must fail AAD verification.
	if _, _, err := OpenTOTPSecret(10, sealedTOTP); err == nil {
		t.Fatal("expected AAD mismatch for wrong userID")
	}

	// Rotate to k2 while keeping k1 in previous ring.
	kr2, err := BuildKeyring("k2", k2, []string{"k1:" + k1}, "jwt-fallback-secret-at-least-32-chars")
	if err != nil {
		t.Fatalf("BuildKeyring k2: %v", err)
	}
	SetKeyring(kr2)

	pemPlain, wasPlain, err := OpenOIDCKey(sealedPEM)
	if err != nil || wasPlain || pemPlain != "-----BEGIN TEST KEY-----\nabc\n-----END TEST KEY-----" {
		t.Fatalf("OpenOIDCKey after rotation: plain=%q wasPlain=%v err=%v", pemPlain, wasPlain, err)
	}
	totpPlain, wasPlain, err := OpenTOTPSecret(9, sealedTOTP)
	if err != nil || wasPlain || totpPlain != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("OpenTOTPSecret after rotation: plain=%q wasPlain=%v err=%v", totpPlain, wasPlain, err)
	}

	// Legacy plaintext values still open cleanly with wasPlain=true.
	legacyTOTP, wasPlain, err := OpenTOTPSecret(9, "LEGACYSECRETBASE32")
	if err != nil || !wasPlain || legacyTOTP != "LEGACYSECRETBASE32" {
		t.Fatalf("legacy OpenTOTPSecret: plain=%q wasPlain=%v err=%v", legacyTOTP, wasPlain, err)
	}

	// Provider secret round-trip + tenant isolation.
	sealedProvider, err := SealProviderSecret(3, "okta", "super-secret-value")
	if err != nil {
		t.Fatalf("SealProviderSecret: %v", err)
	}
	gotProvider, err := OpenProviderSecret(3, "okta", sealedProvider)
	if err != nil || gotProvider != "super-secret-value" {
		t.Fatalf("OpenProviderSecret: got=%q err=%v", gotProvider, err)
	}
	if _, err := OpenProviderSecret(4, "okta", sealedProvider); err == nil {
		t.Fatal("expected tenant mismatch on OpenProviderSecret")
	}
}
