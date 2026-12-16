package auth

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type mockOTPSender struct {
	mu           sync.Mutex
	emailReady   bool
	smsReady     bool
	lastEmailTo  string
	lastEmailOTP string
	lastSMSPhone string
	lastSMSOTP   string
	sendCount    int
}

func (m *mockOTPSender) ChannelReady(_ context.Context, channel string) bool {
	if channel == OTPChannelEmail {
		return m.emailReady
	}
	if channel == OTPChannelSMS {
		return m.smsReady
	}
	return false
}

func (m *mockOTPSender) SendEmailOTP(_ context.Context, to, _ string, code string, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastEmailTo = to
	m.lastEmailOTP = code
	m.sendCount++
	return nil
}

func (m *mockOTPSender) SendSMSOTP(_ context.Context, _ uint, phone, _ string, code string, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastSMSPhone = phone
	m.lastSMSOTP = code
	m.sendCount++
	return nil
}

func setupOTPTestDB(t *testing.T) (*gorm.DB, *model.User) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&localmodel.Tenant{},
		&model.User{},
		&model.Role{},
		&model.PasswordHistory{},
		&model.ConsoleSession{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	t.Cleanup(jwt.SetConfig(jwt.JWTConfig{
		Secret:               "test-jwt-secret-for-otp-unit-tests-32b",
		Issuer:               "test-issuer",
		AccessTokenExpire:    3600,
		RefreshTokenExpire:   7200,
		RefreshTokenRotation: true,
	}))
	db.Create(&localmodel.Tenant{ID: 1, Code: "default", Name: "Default", Status: 1})

	hashed, _ := HashPassword("OldPass!1234")
	now := time.Now()
	user := &model.User{
		TenantID:          1,
		Username:          "otpuser",
		Password:          hashed,
		Nickname:          "OTP User",
		Email:             "otp@example.com",
		Phone:             "13800138000",
		Status:            1,
		PasswordChangedAt: &now,
	}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return db, user
}

func TestOTPUnconfiguredChannelAndAntiEnumeration(t *testing.T) {
	db, _ := setupOTPTestDB(t)
	sender := &mockOTPSender{emailReady: false, smsReady: false}
	svc := NewOTPServiceWithDB(db, nil).WithSender(sender)

	if _, err := svc.SendOTPContext(context.Background(), "203.0.113.1", OTPSendRequest{
		Channel: OTPChannelEmail,
		Purpose: OTPPurposeLogin,
		Target:  "otp@example.com",
	}); !errors.Is(err, ErrOTPChannelNotConfigured) {
		t.Fatalf("expected ErrOTPChannelNotConfigured, got %v", err)
	}

	// Enable email channel and test anti-enumeration on unknown email.
	sender.emailReady = true
	res, err := svc.SendOTPContext(context.Background(), "203.0.113.1", OTPSendRequest{
		Channel: OTPChannelEmail,
		Purpose: OTPPurposeLogin,
		Target:  "nobody@example.com",
	})
	if err != nil || res.ExpiresIn != 300 || res.CooldownSeconds != 60 {
		t.Fatalf("unknown email should return generic 200 shape, got %+v, %v", res, err)
	}
	if sender.sendCount != 0 {
		t.Fatalf("expected 0 emails sent for unknown user, got %d", sender.sendCount)
	}

	// Cooldown is still enforced on unknown targets to prevent enumeration via timing/rate.
	var cdErr OTPCooldownError
	if _, err := svc.SendOTPContext(context.Background(), "203.0.113.1", OTPSendRequest{
		Channel: OTPChannelEmail,
		Purpose: OTPPurposeLogin,
		Target:  "nobody@example.com",
	}); !errors.As(err, &cdErr) {
		t.Fatalf("expected OTPCooldownError, got %v", err)
	}
}

func TestOTPLoginAttemptsLockoutOneTimeAndRateLimits(t *testing.T) {
	db, _ := setupOTPTestDB(t)
	sender := &mockOTPSender{emailReady: true, smsReady: true}
	now := time.Now()
	svc := NewOTPServiceWithDB(db, nil).WithSender(sender).WithNow(func() time.Time { return now })

	// Send OTP via SMS.
	if _, err := svc.SendOTPContext(context.Background(), "203.0.113.10", OTPSendRequest{
		Channel: OTPChannelSMS,
		Purpose: OTPPurposeLogin,
		Target:  "13800138000",
	}); err != nil {
		t.Fatalf("SendOTPContext: %v", err)
	}
	if len(sender.lastSMSOTP) != 6 {
		t.Fatalf("expected 6-digit OTP, got %q", sender.lastSMSOTP)
	}

	// 4 wrong attempts return ErrOTPInvalid, 5th locks out & invalidates the code.
	wrongCode := "000000"
	if sender.lastSMSOTP == wrongCode {
		wrongCode = "999999"
	}
	for i := 1; i <= 4; i++ {
		if _, err := svc.LoginWithOTPContext(context.Background(), OTPLoginRequest{
			Channel: OTPChannelSMS,
			Target:  "13800138000",
			Code:    wrongCode,
		}); !errors.Is(err, ErrOTPInvalid) {
			t.Fatalf("attempt %d: expected ErrOTPInvalid, got %v", i, err)
		}
	}
	if _, err := svc.LoginWithOTPContext(context.Background(), OTPLoginRequest{
		Channel: OTPChannelSMS,
		Target:  "13800138000",
		Code:    wrongCode,
	}); !errors.Is(err, ErrOTPAttemptsExceeded) {
		t.Fatalf("5th attempt: expected ErrOTPAttemptsExceeded, got %v", err)
	}

	// Even the previously valid code is now burned.
	if _, err := svc.LoginWithOTPContext(context.Background(), OTPLoginRequest{
		Channel: OTPChannelSMS,
		Target:  "13800138000",
		Code:    sender.lastSMSOTP,
	}); !errors.Is(err, ErrOTPInvalid) {
		t.Fatalf("expected burned code to fail with ErrOTPInvalid, got %v", err)
	}

	// Advance clock past 60s cooldown, resend, and succeed once (replay fails).
	now = now.Add(65 * time.Second)
	if _, err := svc.SendOTPContext(context.Background(), "203.0.113.10", OTPSendRequest{
		Channel: OTPChannelSMS,
		Purpose: OTPPurposeLogin,
		Target:  "13800138000",
	}); err != nil {
		t.Fatalf("second SendOTPContext: %v", err)
	}
	loginResp, err := svc.LoginWithOTPContext(context.Background(), OTPLoginRequest{
		Channel: OTPChannelSMS,
		Target:  "13800138000",
		Code:    sender.lastSMSOTP,
	})
	if err != nil || loginResp.AccessToken == "" || loginResp.RefreshToken == "" {
		t.Fatalf("LoginWithOTPContext failed: %+v, %v", loginResp, err)
	}
	// Replay must fail (one-time consumption).
	if _, err := svc.LoginWithOTPContext(context.Background(), OTPLoginRequest{
		Channel: OTPChannelSMS,
		Target:  "13800138000",
		Code:    sender.lastSMSOTP,
	}); !errors.Is(err, ErrOTPInvalid) {
		t.Fatalf("expected ErrOTPInvalid on OTP replay, got %v", err)
	}

	// Verify hourly cap (10 sends per hour per target).
	for i := 2; i < otpTargetHourlyMax; i++ {
		now = now.Add(65 * time.Second)
		if _, err := svc.SendOTPContext(context.Background(), "203.0.113.10", OTPSendRequest{
			Channel: OTPChannelSMS,
			Purpose: OTPPurposeLogin,
			Target:  "13800138000",
		}); err != nil {
			t.Fatalf("send #%d failed unexpectedly: %v", i+1, err)
		}
	}
	now = now.Add(65 * time.Second)
	if _, err := svc.SendOTPContext(context.Background(), "203.0.113.10", OTPSendRequest{
		Channel: OTPChannelSMS,
		Purpose: OTPPurposeLogin,
		Target:  "13800138000",
	}); !errors.Is(err, ErrOTPRateLimited) {
		t.Fatalf("11th send within hour should hit ErrOTPRateLimited, got %v", err)
	}
}

func TestOTPResetPasswordArgon2idAndRevokesSessions(t *testing.T) {
	db, user := setupOTPTestDB(t)
	sender := &mockOTPSender{emailReady: true}
	svc := NewOTPServiceWithDB(db, nil).WithSender(sender)

	// Seed an active console session for the user.
	activeSess := &model.ConsoleSession{
		SessionID: "test-sess-otp-reset-1",
		Username:  user.Username,
		ExpiresAt: time.Now().Add(time.Hour),
	}
	if err := db.Create(activeSess).Error; err != nil {
		t.Fatalf("seed console session: %v", err)
	}

	if _, err := svc.SendOTPContext(context.Background(), "203.0.113.20", OTPSendRequest{
		Channel: OTPChannelEmail,
		Purpose: OTPPurposeResetPassword,
		Target:  "otp@example.com",
	}); err != nil {
		t.Fatalf("SendOTPContext: %v", err)
	}

	// Weak password must be rejected WITHOUT consuming the OTP!
	var pwdErr PasswordValidationError
	if _, err := svc.ResetPasswordWithOTPContext(context.Background(), OTPResetPasswordRequest{
		Channel:     OTPChannelEmail,
		Target:      "otp@example.com",
		Code:        sender.lastEmailOTP,
		NewPassword: "short",
	}); !errors.As(err, &pwdErr) {
		t.Fatalf("expected PasswordValidationError, got %v", err)
	}

	// Valid 80-char password succeeds using the same OTP, stores Argon2id hash, revokes console sessions.
	longPass := "ValidReset!2026" + strings.Repeat("aB9#", 16)
	updatedUser, err := svc.ResetPasswordWithOTPContext(context.Background(), OTPResetPasswordRequest{
		Channel:     OTPChannelEmail,
		Target:      "otp@example.com",
		Code:        sender.lastEmailOTP,
		NewPassword: longPass,
	})
	if err != nil || updatedUser == nil {
		t.Fatalf("ResetPasswordWithOTPContext failed: %v", err)
	}

	var reloaded model.User
	db.First(&reloaded, user.ID)
	if !strings.HasPrefix(reloaded.Password, "$argon2id$") {
		t.Fatalf("expected Argon2id hash, got %q", reloaded.Password)
	}
	if err := VerifyPasswordHash(reloaded.Password, longPass); err != nil {
		t.Fatalf("VerifyPasswordHash failed after OTP reset: %v", err)
	}

	var sessReloaded model.ConsoleSession
	db.Where("session_id = ?", activeSess.SessionID).First(&sessReloaded)
	if sessReloaded.RevokedAt == nil {
		t.Fatal("expected console session to be revoked after OTP password reset")
	}
}

func TestOTPRedisLuaAtomicLockoutAndSingleUseUnderConcurrency(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	db, _ := setupOTPTestDB(t)
	sender := &mockOTPSender{emailReady: true, smsReady: true}
	now := time.Now()
	svc := NewOTPServiceWithDB(db, rdb).WithSender(sender).WithNow(func() time.Time { return now })

	// 1. Concurrent brute-force wrong guesses must trigger exact 5-attempt lockout atomically.
	if _, err := svc.SendOTPContext(context.Background(), "203.0.113.50", OTPSendRequest{
		Channel: OTPChannelEmail,
		Purpose: OTPPurposeLogin,
		Target:  "otp@example.com",
	}); err != nil {
		t.Fatalf("SendOTPContext: %v", err)
	}
	validCode := sender.lastEmailOTP
	wrongCode := "111111"
	if validCode == wrongCode {
		wrongCode = "222222"
	}

	const workers = 20
	var (
		wg            sync.WaitGroup
		mu            sync.Mutex
		lockoutCount  int
		invalidCount  int
		unexpectedErr error
	)
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := svc.verifyAndConsumeOTP(context.Background(), 1, OTPChannelEmail, OTPPurposeLogin, "otp@example.com", wrongCode)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case errors.Is(err, ErrOTPAttemptsExceeded):
				lockoutCount++
			case errors.Is(err, ErrOTPInvalid):
				invalidCount++
			default:
				unexpectedErr = err
			}
		}()
	}
	close(start)
	wg.Wait()

	if unexpectedErr != nil {
		t.Fatalf("unexpected error during concurrent wrong guesses: %v", unexpectedErr)
	}
	if lockoutCount != 1 {
		t.Fatalf("expected exactly 1 atomic ErrOTPAttemptsExceeded, got %d (invalid=%d)", lockoutCount, invalidCount)
	}
	// After lockout, the valid code MUST be burned in Redis.
	if err := svc.verifyAndConsumeOTP(context.Background(), 1, OTPChannelEmail, OTPPurposeLogin, "otp@example.com", validCode); !errors.Is(err, ErrOTPInvalid) {
		t.Fatalf("expected burned code after atomic lockout, got %v", err)
	}

	// 2. Concurrent valid submissions must allow EXACTLY one consumption (no double-consume race).
	mr.FlushAll()
	now = now.Add(2 * time.Minute)
	if _, err := svc.SendOTPContext(context.Background(), "203.0.113.51", OTPSendRequest{
		Channel: OTPChannelEmail,
		Purpose: OTPPurposeLogin,
		Target:  "otp@example.com",
	}); err != nil {
		t.Fatalf("second SendOTPContext: %v", err)
	}
	freshCode := sender.lastEmailOTP

	var successCount int
	invalidCount = 0
	unexpectedErr = nil
	start2 := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start2
			err := svc.verifyAndConsumeOTP(context.Background(), 1, OTPChannelEmail, OTPPurposeLogin, "otp@example.com", freshCode)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successCount++
			case errors.Is(err, ErrOTPInvalid):
				invalidCount++
			default:
				unexpectedErr = err
			}
		}()
	}
	close(start2)
	wg.Wait()

	if unexpectedErr != nil {
		t.Fatalf("unexpected error during concurrent valid verify: %v", unexpectedErr)
	}
	if successCount != 1 || invalidCount != workers-1 {
		t.Fatalf("expected exactly 1 success and %d invalid, got success=%d invalid=%d", workers-1, successCount, invalidCount)
	}
}
