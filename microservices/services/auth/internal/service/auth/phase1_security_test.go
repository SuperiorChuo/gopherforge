package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/glebarez/sqlite"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/auth/internal/pkg/authsecret"
	"github.com/go-admin-kit/services/shared/pkg/cache"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	jwtlib "github.com/golang-jwt/jwt/v5"
	"github.com/pquerna/otp/totp"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func openPhase1TestSQLite(t *testing.T, models ...any) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if len(models) > 0 {
		if err := db.AutoMigrate(models...); err != nil {
			t.Fatalf("automigrate: %v", err)
		}
	}
	return db
}

func setupPhase1TestKeyring(t *testing.T) {
	t.Helper()
	keyMaterial := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	kr, err := authsecret.BuildKeyring("test-v1", keyMaterial, nil, "fallback-secret-at-least-32-chars!!")
	if err != nil {
		t.Fatalf("BuildKeyring: %v", err)
	}
	restore := authsecret.SetKeyring(kr)
	t.Cleanup(restore)
}

func verifyRS256WithJWKS(t *testing.T, tokenStr string, jwks map[string]any) {
	t.Helper()
	keys, _ := jwks["keys"].([]map[string]any)
	parsed, err := jwtlib.Parse(tokenStr, func(tok *jwtlib.Token) (any, error) {
		if _, ok := tok.Method.(*jwtlib.SigningMethodRSA); !ok {
			return nil, errors.New("unexpected alg")
		}
		kid, _ := tok.Header["kid"].(string)
		for _, k := range keys {
			if k["kid"] == kid {
				nBytes, _ := base64.RawURLEncoding.DecodeString(k["n"].(string))
				eBytes, _ := base64.RawURLEncoding.DecodeString(k["e"].(string))
				return &rsa.PublicKey{
					N: new(big.Int).SetBytes(nBytes),
					E: int(new(big.Int).SetBytes(eBytes).Int64()),
				}, nil
			}
		}
		return nil, errors.New("kid not found in jwks: " + kid)
	})
	if err != nil || !parsed.Valid {
		t.Fatalf("verify token with JWKS failed: %v", err)
	}
}

func TestOIDCServiceSecretboxEncryptionLegacyCompatAndMultiKIDRotation(t *testing.T) {
	setupPhase1TestKeyring(t)
	db := openPhase1TestSQLite(t, &model.SystemSetting{})
	ctx := context.Background()

	// 1. Fresh generation persists secretbox-encrypted PEM (never plaintext PEM).
	clock := time.Now().UTC().Truncate(time.Second)
	svc := NewOIDCService(db, "https://auth.example.test")
	svc.now = func() time.Time { return clock }

	tok1, err := svc.SignIDToken(ctx, IDTokenClaims{Subject: "10", Audience: "client-a", TTL: time.Hour})
	if err != nil {
		t.Fatalf("SignIDToken #1: %v", err)
	}
	var stored model.SystemSetting
	if err := db.Where("setting_key = ?", oidcSigningKeySetting).First(&stored).Error; err != nil {
		t.Fatalf("query stored setting: %v", err)
	}
	encPEM, _ := stored.ValueJSON["encrypted_pem"].(string)
	if !authsecret.IsEncrypted(encPEM) {
		t.Fatalf("expected secretbox envelope in encrypted_pem, got %q", encPEM)
	}
	if _, hasPlain := stored.ValueJSON["pem"]; hasPlain {
		t.Fatal("freshly generated OIDC key must not store plaintext pem")
	}

	// 2. Rotate key: JWKS exposes both new and previous kid; sibling OIDCService sees it immediately.
	sibling := NewOIDCService(db, "https://auth.example.test")
	sibling.now = func() time.Time { return clock }
	jwksBefore, err := sibling.JWKS(ctx)
	if err != nil {
		t.Fatalf("sibling JWKS before rotate: %v", err)
	}
	verifyRS256WithJWKS(t, tok1, jwksBefore)

	rotRes, err := svc.RotateKeyContext(ctx)
	if err != nil {
		t.Fatalf("RotateKeyContext: %v", err)
	}
	if len(rotRes.ActiveKids) != 2 || rotRes.ActiveKID != rotRes.ActiveKids[0] {
		t.Fatalf("unexpected RotateKeyContext result: %+v", rotRes)
	}

	tok2, err := svc.SignIDToken(ctx, IDTokenClaims{Subject: "10", Audience: "client-a", TTL: time.Hour})
	if err != nil {
		t.Fatalf("SignIDToken #2: %v", err)
	}

	// Sibling instance must immediately pick up the rotated multi-kid JWKS (epoch invalidation).
	jwksAfter, err := sibling.JWKS(ctx)
	if err != nil {
		t.Fatalf("sibling JWKS after rotate: %v", err)
	}
	if keys := jwksAfter["keys"].([]map[string]any); len(keys) != 2 {
		t.Fatalf("expected 2 JWKS keys after rotation, got %d", len(keys))
	}
	verifyRS256WithJWKS(t, tok1, jwksAfter)
	verifyRS256WithJWKS(t, tok2, jwksAfter)

	// 3. After 24h grace window expires, the retired previous key drops from JWKS.
	clock = clock.Add(oidcPreviousKeyGrace + time.Minute)
	jwksExpired, err := svc.JWKS(ctx)
	if err != nil {
		t.Fatalf("JWKS after grace expiry: %v", err)
	}
	if keys := jwksExpired["keys"].([]map[string]any); len(keys) != 1 || keys[0]["kid"] != rotRes.ActiveKID {
		t.Fatalf("expected only active kid %q after grace expiry, got %+v", rotRes.ActiveKID, keys)
	}

	// 4. Legacy plaintext PEM in system_settings still loads and transparently upgrades to encrypted_pem.
	legacyDB := openPhase1TestSQLite(t, &model.SystemSetting{})
	legacyPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	legacyPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(legacyPriv),
	}))
	if err := legacyDB.Create(&model.SystemSetting{
		SettingKey: oidcSigningKeySetting,
		ValueJSON:  map[string]any{"pem": legacyPEM},
	}).Error; err != nil {
		t.Fatalf("seed legacy plaintext setting: %v", err)
	}

	legacySvc := NewOIDCService(legacyDB, "https://auth.example.test")
	legacyTok, err := legacySvc.SignIDToken(ctx, IDTokenClaims{Subject: "99", Audience: "legacy-client", TTL: time.Hour})
	if err != nil {
		t.Fatalf("SignIDToken legacy: %v", err)
	}
	legacyJWKS, err := legacySvc.JWKS(ctx)
	if err != nil {
		t.Fatalf("JWKS legacy: %v", err)
	}
	verifyRS256WithJWKS(t, legacyTok, legacyJWKS)

	var upgraded model.SystemSetting
	if err := legacyDB.Where("setting_key = ?", oidcSigningKeySetting).First(&upgraded).Error; err != nil {
		t.Fatalf("reload upgraded setting: %v", err)
	}
	if enc, _ := upgraded.ValueJSON["encrypted_pem"].(string); !authsecret.IsEncrypted(enc) {
		t.Fatalf("expected legacy plaintext PEM to transparently upgrade to encrypted_pem, got %+v", upgraded.ValueJSON)
	}
}

func TestTOTPEncryptionAtRestAndTimeStepReplayProtection(t *testing.T) {
	setupPhase1TestKeyring(t)
	db := openPhase1TestSQLite(t, &model.User{}, &model.TOTPRecoveryCode{})

	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer mr.Close()
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer rdb.Close()

	hashedPwd, err := HashPassword("CurrentPass1!")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	user := model.User{TenantID: 1, Username: "totpuser", Password: hashedPwd, Status: 1}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}

	svc := NewUserServiceWithDB(db).WithRedis(rdb)
	ctx := context.Background()

	// Setup TOTP stores secretbox-encrypted secret in DB, while returning plaintext Base32 for QR onboarding.
	setup, err := (&svc).GenerateTOTPSetupContext(ctx, user.ID, TOTPSetupRequest{CurrentPassword: "CurrentPass1!"})
	if err != nil {
		t.Fatalf("GenerateTOTPSetupContext: %v", err)
	}
	var saved model.User
	if err := db.First(&saved, user.ID).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if !authsecret.IsEncrypted(saved.TOTPSecret) {
		t.Fatalf("expected encrypted totp_secret in DB, got %q", saved.TOTPSecret)
	}
	if saved.TOTPSecret == setup.Secret {
		t.Fatal("DB totp_secret must not be stored in plaintext")
	}

	// Deterministic clock for time_step replay checks.
	baseTime := time.Unix(1_700_000_010, 0).UTC() // step = 56666667
	origNow := totpNow
	curTime := baseTime
	totpNow = func() time.Time { return curTime }
	t.Cleanup(func() { totpNow = origNow })

	codeStep0, err := totp.GenerateCode(setup.Secret, baseTime)
	if err != nil {
		t.Fatalf("GenerateCode step0: %v", err)
	}
	codeStep1, err := totp.GenerateCode(setup.Secret, baseTime.Add(30*time.Second))
	if err != nil {
		t.Fatalf("GenerateCode step1: %v", err)
	}

	// First use at step 0 succeeds.
	if !validateUserTOTPCodeContext(ctx, user.ID, codeStep0, saved.TOTPSecret, rdb) {
		t.Fatal("expected first use of codeStep0 to succeed")
	}
	// Immediate replay in same step 0 is rejected.
	if validateUserTOTPCodeContext(ctx, user.ID, codeStep0, saved.TOTPSecret, rdb) {
		t.Fatal("expected immediate replay of codeStep0 to be rejected")
	}
	// Advancing clock by +30s (step 0 is still inside +-1 skew window): replaying codeStep0 MUST still be rejected!
	curTime = baseTime.Add(30 * time.Second)
	if validateUserTOTPCodeContext(ctx, user.ID, codeStep0, saved.TOTPSecret, rdb) {
		t.Fatal("expected replay of codeStep0 during next 30s window to be rejected by time_step guard")
	}
	// Fresh code for step 1 succeeds!
	if !validateUserTOTPCodeContext(ctx, user.ID, codeStep1, saved.TOTPSecret, rdb) {
		t.Fatal("expected fresh codeStep1 to succeed")
	}

	// Legacy plaintext TOTP secret remains readable and still enforces replay protection.
	legacySecret := "JBSWY3DPEHPK3PXP"
	legacyCode, err := totp.GenerateCode(legacySecret, curTime)
	if err != nil {
		t.Fatalf("GenerateCode legacy: %v", err)
	}
	if !validateUserTOTPCodeContext(ctx, user.ID+100, legacyCode, legacySecret, rdb) {
		t.Fatal("expected legacy plaintext TOTP secret to verify once")
	}
	if validateUserTOTPCodeContext(ctx, user.ID+100, legacyCode, legacySecret, rdb) {
		t.Fatal("expected legacy plaintext TOTP replay to be blocked")
	}

	// Redis unavailable/error when explicitly wired fails closed.
	brokenRedis := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1"})
	defer brokenRedis.Close()
	codeStep2, _ := totp.GenerateCode(setup.Secret, baseTime.Add(60*time.Second))
	curTime = baseTime.Add(60 * time.Second)
	if validateUserTOTPCodeContext(ctx, user.ID, codeStep2, saved.TOTPSecret, brokenRedis) {
		t.Fatal("expected fail-closed when wired Redis errors")
	}

	// Nil Redis (no Redis configured) degrades cleanly without panicking.
	if !validateUserTOTPCodeContext(ctx, user.ID, codeStep2, saved.TOTPSecret, nil) {
		t.Fatal("expected nil Redis fallback to validate TOTP cleanly")
	}
}

func TestPasswordLength128AndArgon2idAutoUpgradeOnLogin(t *testing.T) {
	// 1. ValidatePasswordStrength allows up to 128 chars and rejects <8 or >128.
	valid128 := "Ab1!" + strings.Repeat("x", 124)
	if err := ValidatePasswordStrength(valid128); err != nil {
		t.Fatalf("expected 128-char password to pass validation, got %v", err)
	}
	invalid129 := valid128 + "y"
	if err := ValidatePasswordStrength(invalid129); err == nil {
		t.Fatal("expected 129-char password to fail validation")
	}
	if err := ValidatePasswordStrength("Ab1!xyz"); err == nil {
		t.Fatal("expected 7-char password to fail validation")
	}

	// 2. Legacy bcrypt user transparently upgrades to Argon2id on login.
	db := openPhase1TestSQLite(t, &localmodel.Tenant{}, &model.User{}, &model.Role{}, &model.UserRole{})
	ctx := context.Background()
	if err := db.Create(&localmodel.Tenant{ID: 1, Code: "default", Name: "Default", Status: 1}).Error; err != nil {
		t.Fatalf("seed tenant: %v", err)
	}
	legacyBcrypt, err := bcrypt.GenerateFromPassword([]byte("LegacyPass123!"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	now := time.Now()
	user := model.User{
		TenantID:          1,
		Username:          "legacy-bob",
		Password:          string(legacyBcrypt),
		Status:            1,
		PasswordChangedAt: &now,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}

	svc := NewUserServiceWithDB(db)
	resp, err := (&svc).LoginPasswordContext(ctx, "legacy-bob", "LegacyPass123!")
	if err != nil {
		t.Fatalf("LoginPasswordContext legacy bcrypt: %v", err)
	}
	if resp.AccessToken == "" {
		t.Fatal("expected access token on legacy bcrypt login")
	}

	var refreshed model.User
	if err := db.First(&refreshed, user.ID).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if !strings.HasPrefix(refreshed.Password, "$argon2id$") {
		t.Fatalf("expected DB password hash to transparently upgrade to $argon2id$, got %q", refreshed.Password)
	}

	// Second login verifies seamlessly against the upgraded Argon2id hash.
	if _, err := (&svc).LoginPasswordContext(ctx, "legacy-bob", "LegacyPass123!"); err != nil {
		t.Fatalf("second login after Argon2id upgrade failed: %v", err)
	}
}

func TestPATServiceL1AndRedisL2CacheInvalidationAndAsyncTouch(t *testing.T) {
	db := openPhase1TestSQLite(t, &model.User{}, &model.PersonalAccessToken{})
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer mr.Close()
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer rdb.Close()

	cache.EnableL1AuthCache(true)
	t.Cleanup(func() { cache.EnableL1AuthCache(false) })

	user := model.User{TenantID: 1, Username: "pat-owner", Password: "x", Status: 1, IsPlatformAdmin: false}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}

	ctx := context.Background()
	patSvc := NewPATServiceWithDeps(db, rdb)
	created, err := patSvc.CreateContext(ctx, 1, user.ID, CreatePATRequest{
		Name:          "deploy-bot",
		Scopes:        []string{"ticket:read", "ticket:write"},
		ExpiresInDays: 7,
	})
	if err != nil {
		t.Fatalf("CreateContext: %v", err)
	}

	// First auth hits DB, populates Redis L2, and asynchronously touches last_used_at / last_used_ip.
	res1, err := patSvc.AuthenticateContext(ctx, created.Plain, "10.20.30.40")
	if err != nil {
		t.Fatalf("AuthenticateContext #1: %v", err)
	}
	if res1.UserID != user.ID || res1.Username != "pat-owner" || len(res1.Scopes) != 2 {
		t.Fatalf("unexpected PATAuthResult: %+v", res1)
	}

	// Wait briefly for bounded async last_used_at persistence.
	var storedPAT model.PersonalAccessToken
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_ = db.First(&storedPAT, created.Token.ID).Error
		if storedPAT.LastUsedAt != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if storedPAT.LastUsedAt == nil || storedPAT.LastUsedIP != "10.20.30.40" {
		t.Fatalf("expected async last_used_at/ip persisted, got last_used_at=%v ip=%q", storedPAT.LastUsedAt, storedPAT.LastUsedIP)
	}

	// Prove Redis L2 hit works even if DB row is temporarily altered without cache invalidation.
	if err := db.Model(&model.User{}).Where("id = ?", user.ID).Update("status", 0).Error; err != nil {
		t.Fatalf("ban user in DB: %v", err)
	}
	if _, err := patSvc.AuthenticateContext(ctx, created.Plain, "10.20.30.41"); err != nil {
		t.Fatalf("expected cached PAT hit before invalidation, got %v", err)
	}

	// User ban/disable invalidation evicts user's PATs from both L1 and Redis L2 immediately.
	cache.NewCacheServiceWithClient(rdb).InvalidateUserPATsContext(ctx, user.ID)
	if _, err := patSvc.AuthenticateContext(ctx, created.Plain, "10.20.30.42"); !errors.Is(err, ErrPATUserBanned) {
		t.Fatalf("expected ErrPATUserBanned after InvalidateUserPATsContext, got %v", err)
	}

	// Re-enable user, re-warm cache, then revoke PAT and verify immediate eviction.
	_ = db.Model(&model.User{}).Where("id = ?", user.ID).Update("status", 1).Error
	if _, err := patSvc.AuthenticateContext(ctx, created.Plain, "10.20.30.43"); err != nil {
		t.Fatalf("AuthenticateContext after re-enable: %v", err)
	}
	if err := patSvc.RevokeContext(ctx, 1, user.ID, created.Token.ID); err != nil {
		t.Fatalf("RevokeContext: %v", err)
	}
	if _, err := patSvc.AuthenticateContext(ctx, created.Plain, "10.20.30.44"); !errors.Is(err, ErrPATRevoked) {
		t.Fatalf("expected ErrPATRevoked after revoke, got %v", err)
	}

	// Expired PAT is rejected.
	expiredRes, err := patSvc.CreateContext(ctx, 1, user.ID, CreatePATRequest{Name: "expired", ExpiresInDays: 1})
	if err != nil {
		t.Fatalf("CreateContext expired: %v", err)
	}
	past := time.Now().Add(-time.Minute)
	_ = db.Model(&model.PersonalAccessToken{}).Where("id = ?", expiredRes.Token.ID).Update("expires_at", &past).Error
	if _, err := patSvc.AuthenticateContext(ctx, expiredRes.Plain, "10.0.0.1"); !errors.Is(err, ErrPATExpired) {
		t.Fatalf("expected ErrPATExpired, got %v", err)
	}
}
