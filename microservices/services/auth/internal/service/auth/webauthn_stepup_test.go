package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/auth/internal/pkg/authsecret"
	"github.com/go-admin-kit/services/auth/internal/pkg/runtimeconfig"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/pquerna/otp/totp"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type staticWebAuthnSettings struct {
	s runtimeconfig.WebAuthnSettings
}

func (st staticWebAuthnSettings) WebAuthnSettings(context.Context) runtimeconfig.WebAuthnSettings {
	return st.s
}

// virtualAuthenticator simulates a real FIDO2/WebAuthn ES256 authenticator for end-to-end testing.
type virtualAuthenticator struct {
	rpID       string
	origin     string
	credID     []byte
	userHandle []byte
	priv       *ecdsa.PrivateKey
	signCount  uint32
}

func newVirtualAuthenticator(t *testing.T, rpID, origin string, userHandle []byte) *virtualAuthenticator {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ecdsa key: %v", err)
	}
	credID := make([]byte, 32)
	_, _ = rand.Read(credID)
	return &virtualAuthenticator{
		rpID:       rpID,
		origin:     origin,
		credID:     credID,
		userHandle: userHandle,
		priv:       priv,
	}
}

func (v *virtualAuthenticator) makeAttestationResponse(t *testing.T, challengeB64URL string) json.RawMessage {
	t.Helper()
	clientData, _ := json.Marshal(map[string]any{
		"type":        "webauthn.create",
		"challenge":   challengeB64URL,
		"origin":      v.origin,
		"crossOrigin": false,
	})

	// COSE EC2 P-256 public key map (kty=2, alg=-7, crv=1, x, y).
	rawPub, err := v.priv.PublicKey.Bytes()
	if err != nil || len(rawPub) != 65 {
		t.Fatalf("encode ec public key: len=%d err=%v", len(rawPub), err)
	}
	xBytes := rawPub[1:33]
	yBytes := rawPub[33:65]
	coseKey, err := cbor.Marshal(map[int]any{
		1:  2,
		3:  -7,
		-1: 1,
		-2: xBytes,
		-3: yBytes,
	})
	if err != nil {
		t.Fatalf("marshal cose key: %v", err)
	}

	rpHash := sha256.Sum256([]byte(v.rpID))
	// Flags: UP (0x01) | UV (0x04) | BE (0x08) | BS (0x10) | AT (0x40) = 0x5d
	flags := byte(0x01 | 0x04 | 0x08 | 0x10 | 0x40)
	var authData []byte
	authData = append(authData, rpHash[:]...)
	authData = append(authData, flags)
	authData = binary.BigEndian.AppendUint32(authData, v.signCount)
	authData = append(authData, make([]byte, 16)...) // AAGUID
	authData = binary.BigEndian.AppendUint16(authData, uint16(len(v.credID)))
	authData = append(authData, v.credID...)
	authData = append(authData, coseKey...)

	attObj, err := cbor.Marshal(map[string]any{
		"fmt":      "none",
		"attStmt":  map[string]any{},
		"authData": authData,
	})
	if err != nil {
		t.Fatalf("marshal attestation object: %v", err)
	}

	idStr := base64.RawURLEncoding.EncodeToString(v.credID)
	payload, _ := json.Marshal(map[string]any{
		"id":    idStr,
		"rawId": idStr,
		"type":  "public-key",
		"response": map[string]any{
			"attestationObject": base64.RawURLEncoding.EncodeToString(attObj),
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientData),
			"transports":        []string{"internal", "hybrid"},
		},
	})
	return payload
}

func (v *virtualAuthenticator) makeAssertionResponse(t *testing.T, challengeB64URL string, signCount uint32) json.RawMessage {
	t.Helper()
	v.signCount = signCount
	clientData, _ := json.Marshal(map[string]any{
		"type":        "webauthn.get",
		"challenge":   challengeB64URL,
		"origin":      v.origin,
		"crossOrigin": false,
	})
	clientDataHash := sha256.Sum256(clientData)

	rpHash := sha256.Sum256([]byte(v.rpID))
	// Flags: UP (0x01) | UV (0x04) | BE (0x08) | BS (0x10)
	flags := byte(0x01 | 0x04 | 0x08 | 0x10)
	var authData []byte
	authData = append(authData, rpHash[:]...)
	authData = append(authData, flags)
	authData = binary.BigEndian.AppendUint32(authData, signCount)

	signed := append(append([]byte{}, authData...), clientDataHash[:]...)
	digest := sha256.Sum256(signed)
	sig, err := ecdsa.SignASN1(rand.Reader, v.priv, digest[:])
	if err != nil {
		t.Fatalf("sign assertion: %v", err)
	}

	idStr := base64.RawURLEncoding.EncodeToString(v.credID)
	payload, _ := json.Marshal(map[string]any{
		"id":    idStr,
		"rawId": idStr,
		"type":  "public-key",
		"response": map[string]any{
			"authenticatorData": base64.RawURLEncoding.EncodeToString(authData),
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientData),
			"signature":         base64.RawURLEncoding.EncodeToString(sig),
			"userHandle":        base64.RawURLEncoding.EncodeToString(v.userHandle),
		},
	})
	return payload
}

func setupPhase3ServiceTestDB(t *testing.T) (*gorm.DB, *model.User, string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&localmodel.Tenant{},
		&model.User{},
		&model.Role{},
		&localmodel.UserWebAuthnCredential{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	_ = authsecret.Configure("v1", "", nil, "test-jwt-secret-phase3-service-32b!!")
	t.Cleanup(jwt.SetConfig(jwt.JWTConfig{
		Secret:               "test-jwt-secret-phase3-service-32b!!",
		Issuer:               "test-issuer",
		AccessTokenExpire:    3600,
		RefreshTokenExpire:   7200,
		RefreshTokenRotation: true,
	}))
	t.Cleanup(jwt.SetTokenBlacklistStore(newTOTPTestBlacklistStore()))
	db.Create(&localmodel.Tenant{ID: 1, Code: "default", Name: "Default", Status: 1})

	hashed, _ := HashPassword("PasskeyUser!2026")
	totpKey, _ := totp.Generate(totp.GenerateOpts{Issuer: "GopherForge", AccountName: "pkuser"})
	sealedTOTP, _ := authsecret.SealTOTPSecret(1, totpKey.Secret())
	now := time.Now()
	user := &model.User{
		TenantID:          1,
		Username:          "pkuser",
		Nickname:          "Passkey User",
		Email:             "pkuser@example.com",
		Password:          hashed,
		TOTPSecret:        sealedTOTP,
		TOTPEnabled:       true,
		Status:            1,
		PasswordChangedAt: &now,
	}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return db, user, totpKey.Secret()
}

func TestWebAuthnRegisterDiscoverableLogin2FAAndCloneDetection(t *testing.T) {
	db, user, _ := setupPhase3ServiceTestDB(t)
	waSvc := NewWebAuthnServiceWithDB(db, nil).WithSettingsReader(staticWebAuthnSettings{
		s: runtimeconfig.WebAuthnSettings{
			Enabled:       true,
			RPID:          "localhost",
			RPDisplayName: "GopherForge",
			RPOrigins:     []string{"http://localhost:8000"},
		},
	})

	// 1. Register Passkey via real ES256 attestation ceremony.
	beginReg, err := waSvc.BeginRegistrationContext(context.Background(), user.ID, 1)
	if err != nil {
		t.Fatalf("BeginRegistrationContext: %v", err)
	}
	authDev := newVirtualAuthenticator(t, "localhost", "http://localhost:8000", webAuthnUserHandle(user.ID))
	attPayload := authDev.makeAttestationResponse(t, beginReg.Options.Response.Challenge.String())
	view, err := waSvc.FinishRegistrationContext(context.Background(), user.ID, 1, beginReg.ChallengeID, "MacBook Touch ID", attPayload)
	if err != nil {
		t.Fatalf("FinishRegistrationContext: %v", err)
	}
	if view.Name != "MacBook Touch ID" || !view.BackupEligible {
		t.Fatalf("unexpected passkey view: %+v", view)
	}

	// Rename & list check.
	if err := waSvc.RenamePasskeyContext(context.Background(), user.ID, view.ID, "Work MacBook Pro"); err != nil {
		t.Fatalf("RenamePasskeyContext: %v", err)
	}
	list, err := waSvc.ListPasskeysContext(context.Background(), user.ID)
	if err != nil || len(list) != 1 || list[0].Name != "Work MacBook Pro" {
		t.Fatalf("ListPasskeysContext: %+v, %v", list, err)
	}

	// 2. Discoverable (usernameless) login with advancing signCount=1 succeeds!
	beginLogin, err := waSvc.BeginLoginContext(context.Background(), "", "")
	if err != nil {
		t.Fatalf("BeginLoginContext discoverable: %v", err)
	}
	assert1 := authDev.makeAssertionResponse(t, beginLogin.Options.Response.Challenge.String(), 1)
	loginResp, cred1, err := waSvc.FinishLoginContext(context.Background(), beginLogin.ChallengeID, assert1)
	if err != nil || loginResp.AccessToken == "" || cred1.SignCount != 1 {
		t.Fatalf("FinishLoginContext #1 failed: %+v, %+v, %v", loginResp, cred1, err)
	}

	// 3. Hardware 2FA ceremony using Passkey with advancing signCount=2 succeeds!
	totpChallenge, _ := jwt.GenerateTOTPChallengeWithTenant(user.ID, user.Username, 1, 5*time.Minute)
	begin2FA, err := waSvc.Begin2FAContext(context.Background(), totpChallenge)
	if err != nil {
		t.Fatalf("Begin2FAContext: %v", err)
	}
	assert2 := authDev.makeAssertionResponse(t, begin2FA.Options.Response.Challenge.String(), 2)
	resp2FA, cred2, err := waSvc.Finish2FAContext(context.Background(), begin2FA.ChallengeID, assert2)
	if err != nil || resp2FA.AccessToken == "" || cred2.SignCount != 2 {
		t.Fatalf("Finish2FAContext failed: %+v, %+v, %v", resp2FA, cred2, err)
	}

	// 4. SignCount clone detection: replaying signCount=2 (<= stored 2) MUST be rejected and flagged!
	beginClone, _ := waSvc.BeginLoginContext(context.Background(), user.Username, "default")
	assertClone := authDev.makeAssertionResponse(t, beginClone.Options.Response.Challenge.String(), 2)
	_, _, err = waSvc.FinishLoginContext(context.Background(), beginClone.ChallengeID, assertClone)
	if !errors.Is(err, ErrPasskeyCloneDetected) {
		t.Fatalf("expected ErrPasskeyCloneDetected on SignCount regression, got %v", err)
	}
	listAfter, _ := waSvc.ListPasskeysContext(context.Background(), user.ID)
	if len(listAfter) != 1 || !listAfter[0].CloneWarning {
		t.Fatalf("expected clone_warning=true in DB after clone detection, got %+v", listAfter)
	}

	// 5. Delete passkey (wrong user fails, owner succeeds).
	if err := waSvc.DeletePasskeyContext(context.Background(), user.ID+99, view.ID); !errors.Is(err, ErrPasskeyNotFound) {
		t.Fatalf("expected ErrPasskeyNotFound for wrong user delete, got %v", err)
	}
	if err := waSvc.DeletePasskeyContext(context.Background(), user.ID, view.ID); err != nil {
		t.Fatalf("DeletePasskeyContext: %v", err)
	}
}

func TestWebAuthnDisabledBlocksCeremoniesAndHidesPasskeyOption(t *testing.T) {
	db, user, _ := setupPhase3ServiceTestDB(t)
	enabled := true
	reader := &dynamicWebAuthnSettings{
		fn: func() runtimeconfig.WebAuthnSettings {
			return runtimeconfig.WebAuthnSettings{
				Enabled:       enabled,
				RPID:          "localhost",
				RPDisplayName: "GopherForge",
				RPOrigins:     []string{"http://localhost:8000"},
			}
		},
	}
	waSvc := NewWebAuthnServiceWithDB(db, nil).WithSettingsReader(reader)
	stepUp := NewStepUpServiceWithDB(db, nil, waSvc)

	// Register one passkey while enabled.
	beginReg, err := waSvc.BeginRegistrationContext(context.Background(), user.ID, 1)
	if err != nil {
		t.Fatalf("BeginRegistrationContext while enabled: %v", err)
	}
	authDev := newVirtualAuthenticator(t, "localhost", "http://localhost:8000", webAuthnUserHandle(user.ID))
	view, err := waSvc.FinishRegistrationContext(context.Background(), user.ID, 1, beginReg.ChallengeID, "Touch ID", authDev.makeAttestationResponse(t, beginReg.Options.Response.Challenge.String()))
	if err != nil {
		t.Fatalf("FinishRegistrationContext: %v", err)
	}

	// Now disable Passkeys.
	enabled = false
	if waSvc.IsEnabledContext(context.Background()) {
		t.Fatalf("expected IsEnabledContext=false")
	}
	if waSvc.HasPasskeysContext(context.Background(), user.ID) {
		t.Fatalf("expected HasPasskeysContext=false when disabled")
	}
	methods, err := stepUp.GetMethodsContext(context.Background(), user.ID)
	if err != nil || methods.HasPasskey {
		t.Fatalf("expected StepUp GetMethods HasPasskey=false when disabled, got %+v, %v", methods, err)
	}
	if _, err := waSvc.BeginRegistrationContext(context.Background(), user.ID, 1); !errors.Is(err, ErrPasskeyDisabled) {
		t.Fatalf("expected ErrPasskeyDisabled on BeginRegistration, got %v", err)
	}
	if _, err := waSvc.BeginLoginContext(context.Background(), "", ""); !errors.Is(err, ErrPasskeyDisabled) {
		t.Fatalf("expected ErrPasskeyDisabled on BeginLogin, got %v", err)
	}
	totpChallenge, _ := jwt.GenerateTOTPChallengeWithTenant(user.ID, user.Username, 1, 5*time.Minute)
	if _, err := waSvc.Begin2FAContext(context.Background(), totpChallenge); !errors.Is(err, ErrPasskeyDisabled) {
		t.Fatalf("expected ErrPasskeyDisabled on Begin2FA, got %v", err)
	}
	if _, err := stepUp.BeginPasskeyStepUpContext(context.Background(), user.ID, 1, StepUpScopeSSOProviderManage); !errors.Is(err, ErrPasskeyDisabled) {
		t.Fatalf("expected ErrPasskeyDisabled on BeginPasskeyStepUp, got %v", err)
	}
	// Existing passkeys remain visible and removable so users can clean up safely.
	list, err := waSvc.ListPasskeysContext(context.Background(), user.ID)
	if err != nil || len(list) != 1 || list[0].ID != view.ID {
		t.Fatalf("expected existing passkey to stay listable, got %+v, %v", list, err)
	}
	if err := waSvc.DeletePasskeyContext(context.Background(), user.ID, view.ID); err != nil {
		t.Fatalf("expected existing passkey to stay deletable, got %v", err)
	}
}

type dynamicWebAuthnSettings struct {
	fn func() runtimeconfig.WebAuthnSettings
}

func (d *dynamicWebAuthnSettings) WebAuthnSettings(context.Context) runtimeconfig.WebAuthnSettings {
	return d.fn()
}

func TestGeneralizedStepUpPasswordTOTPAndPasskeyAndScopes(t *testing.T) {
	db, user, totpSecret := setupPhase3ServiceTestDB(t)
	waSvc := NewWebAuthnServiceWithDB(db, nil).WithSettingsReader(staticWebAuthnSettings{
		s: runtimeconfig.WebAuthnSettings{
			Enabled:       true,
			RPID:          "localhost",
			RPDisplayName: "GopherForge",
			RPOrigins:     []string{"http://localhost:8000"},
		},
	})
	stepUp := NewStepUpServiceWithDB(db, nil, waSvc)

	// Register a passkey so methods include both passkey and password_totp.
	beginReg, _ := waSvc.BeginRegistrationContext(context.Background(), user.ID, 1)
	authDev := newVirtualAuthenticator(t, "localhost", "http://localhost:8000", webAuthnUserHandle(user.ID))
	_, err := waSvc.FinishRegistrationContext(context.Background(), user.ID, 1, beginReg.ChallengeID, "YubiKey", authDev.makeAttestationResponse(t, beginReg.Options.Response.Challenge.String()))
	if err != nil {
		t.Fatalf("register passkey: %v", err)
	}

	methods, err := stepUp.GetMethodsContext(context.Background(), user.ID)
	if err != nil || !methods.HasPasskey || !methods.HasTOTP || !methods.HasPassword {
		t.Fatalf("unexpected methods: %+v, %v", methods, err)
	}

	// Missing TOTP when TOTP is enabled must fail.
	if _, err := stepUp.VerifyPasswordContext(context.Background(), user.ID, 1, StepUpVerifyRequest{
		Scope:           StepUpScopeSSOProviderManage,
		CurrentPassword: "PasskeyUser!2026",
	}); !errors.Is(err, ErrStepUpVerificationFailed) {
		t.Fatalf("expected ErrStepUpVerificationFailed when TOTP missing, got %v", err)
	}

	// Valid Password + TOTP issues a single-use token.
	code, _ := totp.GenerateCode(totpSecret, time.Now())
	tokResp, err := stepUp.VerifyPasswordContext(context.Background(), user.ID, 1, StepUpVerifyRequest{
		Scope:           StepUpScopeSSOProviderManage,
		CurrentPassword: "PasskeyUser!2026",
		TOTPCode:        code,
	})
	if err != nil || tokResp.StepUpToken == "" || tokResp.Method != "password_totp" {
		t.Fatalf("VerifyPasswordContext failed: %+v, %v", tokResp, err)
	}

	// Wrong scope burns the token immediately!
	if err := stepUp.ConsumeTokenContext(context.Background(), tokResp.StepUpToken, user.ID, 1, StepUpScopeOAuth2ClientRotateSec); !errors.Is(err, ErrStepUpTokenInvalid) {
		t.Fatalf("expected ErrStepUpTokenInvalid for wrong scope, got %v", err)
	}
	// Even retrying with the right scope fails because wrong-scope probe burned it!
	if err := stepUp.ConsumeTokenContext(context.Background(), tokResp.StepUpToken, user.ID, 1, StepUpScopeSSOProviderManage); !errors.Is(err, ErrStepUpTokenInvalid) {
		t.Fatalf("expected burned token to fail on replay, got %v", err)
	}

	// Passkey Step-Up flow issues single-use token with method="passkey".
	beginSU, err := stepUp.BeginPasskeyStepUpContext(context.Background(), user.ID, 1, StepUpScopeTOTPDisable)
	if err != nil {
		t.Fatalf("BeginPasskeyStepUpContext: %v", err)
	}
	suResp, err := stepUp.FinishPasskeyStepUpContext(context.Background(), user.ID, 1, beginSU.ChallengeID, authDev.makeAssertionResponse(t, beginSU.Options.Response.Challenge.String(), 5))
	if err != nil || suResp.Method != "passkey" || suResp.Scope != StepUpScopeTOTPDisable {
		t.Fatalf("FinishPasskeyStepUpContext: %+v, %v", suResp, err)
	}
	if err := stepUp.ConsumeTokenContext(context.Background(), suResp.StepUpToken, user.ID, 1, StepUpScopeTOTPDisable); err != nil {
		t.Fatalf("ConsumeTokenContext valid passkey token: %v", err)
	}
	// Replay must fail.
	if err := stepUp.ConsumeTokenContext(context.Background(), suResp.StepUpToken, user.ID, 1, StepUpScopeTOTPDisable); !errors.Is(err, ErrStepUpTokenInvalid) {
		t.Fatalf("expected replay to fail, got %v", err)
	}

	// Privileged PAT scope predicate checks.
	if !IsPrivilegedPATScopes(nil) || !IsPrivilegedPATScopes([]string{"*"}) || !IsPrivilegedPATScopes([]string{"system:user:list"}) || !IsPrivilegedPATScopes([]string{"ticket:write"}) {
		t.Fatal("expected wildcard/system/write PAT scopes to be flagged privileged")
	}
	if IsPrivilegedPATScopes([]string{"ticket:read", "ai:models:read"}) {
		t.Fatal("expected narrow read-only PAT scopes not to require privileged step-up")
	}
}
