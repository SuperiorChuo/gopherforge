// Package authsecret manages the AES-256-GCM secretbox keyring used by auth
// to encrypt sensitive persistent secrets at rest (OIDC RSA private keys,
// user TOTP secrets, and tenant external IdP client secrets).
package authsecret

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/go-admin-kit/services/shared/pkg/secretbox"
)

const (
	defaultKeyID   = "v1"
	derivedKeyID   = "derived-v1"
	deriveDomain   = "gopherforge:auth-secretbox:v1:"
	oidcKeyAAD     = "auth:oidc:signing-key"
	envelopePrefix = "v1."
)

var (
	mu             sync.RWMutex
	defaultKeyring *secretbox.Keyring
)

// Configure initializes the package-level keyring from explicit key material
// (preferred in production) or derives a domain-separated AES-256 key from
// fallbackSecret when no dedicated encryption key is configured.
//
// previousEntries supports entries formatted as "<keyID>:<base64Key>" for
// zero-downtime decryption of previously sealed values during key rotation.
func Configure(keyID, currentBase64 string, previousEntries []string, fallbackSecret string) error {
	kr, err := BuildKeyring(keyID, currentBase64, previousEntries, fallbackSecret)
	if err != nil {
		return err
	}
	SetKeyring(kr)
	return nil
}

// BuildKeyring constructs a secretbox.Keyring without mutating global state.
func BuildKeyring(keyID, currentBase64 string, previousEntries []string, fallbackSecret string) (*secretbox.Keyring, error) {
	currentBase64 = strings.TrimSpace(currentBase64)
	var current secretbox.Key
	var previous []secretbox.Key

	if currentBase64 != "" {
		raw, err := decodeKeyMaterial(currentBase64)
		if err != nil {
			return nil, fmt.Errorf("authsecret: invalid current encryption key: %w", err)
		}
		id := strings.TrimSpace(keyID)
		if id == "" {
			id = defaultKeyID
		}
		current = secretbox.Key{ID: id, Material: raw}
		// Keep derived fallback as a previous key when fallbackSecret is present so
		// upgrades from implicit derived encryption to an explicit key decrypt smoothly.
		if fb := strings.TrimSpace(fallbackSecret); fb != "" && id != derivedKeyID {
			previous = append(previous, secretbox.Key{ID: derivedKeyID, Material: deriveKey(fb)})
		}
	} else {
		fb := strings.TrimSpace(fallbackSecret)
		if fb == "" {
			fb = "local-dev-auth-secretbox-fallback-key"
		}
		current = secretbox.Key{ID: derivedKeyID, Material: deriveKey(fb)}
	}

	seen := map[string]struct{}{current.ID: {}}
	for _, k := range previous {
		seen[k.ID] = struct{}{}
	}
	for _, entry := range previousEntries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		id, b64, ok := strings.Cut(entry, ":")
		id = strings.TrimSpace(id)
		b64 = strings.TrimSpace(b64)
		if !ok || id == "" || b64 == "" {
			return nil, fmt.Errorf("authsecret: previous key entry must be formatted as <id>:<base64>")
		}
		if _, dup := seen[id]; dup {
			continue
		}
		raw, err := decodeKeyMaterial(b64)
		if err != nil {
			return nil, fmt.Errorf("authsecret: invalid previous key %q: %w", id, err)
		}
		seen[id] = struct{}{}
		previous = append(previous, secretbox.Key{ID: id, Material: raw})
	}

	return secretbox.NewKeyring(current, previous...)
}

// SetKeyring swaps the active package-level keyring and returns a restore function.
func SetKeyring(kr *secretbox.Keyring) func() {
	mu.Lock()
	prev := defaultKeyring
	defaultKeyring = kr
	mu.Unlock()
	return func() {
		mu.Lock()
		defaultKeyring = prev
		mu.Unlock()
	}
}

func activeKeyring() (*secretbox.Keyring, error) {
	mu.RLock()
	kr := defaultKeyring
	mu.RUnlock()
	if kr != nil {
		return kr, nil
	}
	kr, err := BuildKeyring("", "", nil, "")
	if err != nil {
		return nil, err
	}
	mu.Lock()
	if defaultKeyring == nil {
		defaultKeyring = kr
	} else {
		kr = defaultKeyring
	}
	mu.Unlock()
	return kr, nil
}

// IsEncrypted reports whether value looks like a secretbox v1 envelope.
func IsEncrypted(value string) bool {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, envelopePrefix) {
		return false
	}
	parts := strings.Split(value, ".")
	return len(parts) == 4 && parts[1] != "" && parts[2] != "" && parts[3] != ""
}

// SealOIDCKey encrypts an OIDC RSA private key PEM block.
func SealOIDCKey(pemText string) (string, error) {
	if strings.TrimSpace(pemText) == "" {
		return "", errors.New("authsecret: empty OIDC PEM")
	}
	kr, err := activeKeyring()
	if err != nil {
		return "", err
	}
	return kr.Seal([]byte(pemText), oidcKeyAAD)
}

// OpenOIDCKey decrypts a sealed OIDC PEM or passes through legacy plaintext PEM.
func OpenOIDCKey(raw string) (plaintext string, wasPlaintext bool, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false, errors.New("authsecret: empty OIDC key value")
	}
	if !IsEncrypted(trimmed) {
		return trimmed, true, nil
	}
	kr, err := activeKeyring()
	if err != nil {
		return "", false, err
	}
	plain, _, err := kr.Open(trimmed, oidcKeyAAD)
	if err != nil {
		return "", false, err
	}
	return string(plain), false, nil
}

func totpAAD(userID uint) string {
	return fmt.Sprintf("auth:user:%d:totp-secret", userID)
}

// SealTOTPSecret encrypts a user's Base32 TOTP secret bound to userID.
func SealTOTPSecret(userID uint, secret string) (string, error) {
	secret = strings.TrimSpace(secret)
	if userID == 0 || secret == "" {
		return "", errors.New("authsecret: userID and TOTP secret are required")
	}
	kr, err := activeKeyring()
	if err != nil {
		return "", err
	}
	return kr.Seal([]byte(secret), totpAAD(userID))
}

// OpenTOTPSecret decrypts a sealed TOTP secret or passes through legacy plaintext Base32.
func OpenTOTPSecret(userID uint, raw string) (plaintext string, wasPlaintext bool, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false, nil
	}
	if !IsEncrypted(trimmed) {
		return trimmed, true, nil
	}
	if userID == 0 {
		return "", false, errors.New("authsecret: userID is required to decrypt TOTP secret")
	}
	kr, err := activeKeyring()
	if err != nil {
		return "", false, err
	}
	plain, _, err := kr.Open(trimmed, totpAAD(userID))
	if err != nil {
		return "", false, err
	}
	return string(plain), false, nil
}

func providerSecretAAD(tenantID uint, providerKey string) string {
	return fmt.Sprintf("auth:tenant:%d:idp:%s:client-secret", tenantID, strings.ToLower(strings.TrimSpace(providerKey)))
}

// SealProviderSecret encrypts an external IdP client secret bound to tenant and provider key.
func SealProviderSecret(tenantID uint, providerKey, secret string) (string, error) {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return "", nil
	}
	kr, err := activeKeyring()
	if err != nil {
		return "", err
	}
	return kr.Seal([]byte(secret), providerSecretAAD(tenantID, providerKey))
}

// OpenProviderSecret decrypts an external IdP client secret (or passes through plaintext if unsealed).
func OpenProviderSecret(tenantID uint, providerKey, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if !IsEncrypted(trimmed) {
		return trimmed, nil
	}
	kr, err := activeKeyring()
	if err != nil {
		return "", err
	}
	plain, _, err := kr.Open(trimmed, providerSecretAAD(tenantID, providerKey))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func deriveKey(secret string) []byte {
	sum := sha256.Sum256([]byte(deriveDomain + secret))
	return sum[:]
}

func decodeKeyMaterial(encoded string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if raw, err := enc.DecodeString(encoded); err == nil && len(raw) == 32 {
			return raw, nil
		}
	}
	return nil, errors.New("key must base64-decode to exactly 32 bytes")
}
