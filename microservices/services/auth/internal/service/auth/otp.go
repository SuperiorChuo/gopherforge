package auth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/auth/internal/config"
	authdao "github.com/go-admin-kit/services/auth/internal/dao/auth"
	"github.com/go-admin-kit/services/auth/internal/pkg/runtimeconfig"
	systemsvc "github.com/go-admin-kit/services/auth/internal/service/system"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/captcha"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/shared/pkg/mailer"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/observability"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

const (
	OTPChannelEmail = "email"
	OTPChannelSMS   = "sms"

	OTPPurposeLogin         = "login"
	OTPPurposeResetPassword = "reset_password"

	otpCodeTTL            = 5 * time.Minute
	otpSendCooldown       = 60 * time.Second
	otpTargetHourlyWindow = time.Hour
	otpTargetHourlyMax    = 10
	otpIPWindow           = 10 * time.Minute
	otpIPMaxRequests      = 20
	otpMaxVerifyAttempts  = 5

	otpKeyPrefix = "auth:otp:"
)

var (
	ErrOTPChannelNotConfigured = errors.New("otp delivery channel is not configured")
	ErrOTPInvalid              = errors.New("verification code is invalid or expired")
	ErrOTPAttemptsExceeded     = errors.New("too many invalid verification attempts, please request a new code")
	ErrOTPRateLimited          = errors.New("too many verification code requests, please try again later")
)

// OTPCooldownError reports that a target must wait before requesting another OTP.
type OTPCooldownError struct {
	RetryAfter time.Duration
}

func (e OTPCooldownError) Error() string {
	return fmt.Sprintf("please wait %d seconds before requesting another verification code", int(e.RetryAfter.Seconds()+0.5))
}

// OTPValidationError represents invalid OTP request input.
type OTPValidationError struct {
	Message string
}

func (e OTPValidationError) Error() string { return e.Message }

// OTPSender abstracts email and SMS verification code delivery for clean testing.
type OTPSender interface {
	ChannelReady(ctx context.Context, channel string) bool
	SendEmailOTP(ctx context.Context, to, purpose, code string, ttl time.Duration) error
	SendSMSOTP(ctx context.Context, tenantID uint, phone, purpose, code string, ttl time.Duration) error
}

// OTPSendRequest is the input for POST /api/v1/auth/otp/send.
type OTPSendRequest struct {
	Channel     string `json:"channel" binding:"required"`
	Purpose     string `json:"purpose" binding:"required"`
	Target      string `json:"target" binding:"required"`
	TenantID    uint   `json:"tenant_id,omitempty"`
	TenantCode  string `json:"tenant_code,omitempty"`
	CaptchaID   string `json:"captcha_id,omitempty"`
	CaptchaCode string `json:"captcha_code,omitempty"`
}

// OTPSendResult is returned by POST /api/v1/auth/otp/send.
type OTPSendResult struct {
	ExpiresIn       int `json:"expires_in"`
	CooldownSeconds int `json:"cooldown_seconds"`
}

// OTPLoginRequest is the input for POST /api/v1/auth/otp/login.
type OTPLoginRequest struct {
	Channel    string `json:"channel" binding:"required"`
	Target     string `json:"target" binding:"required"`
	Code       string `json:"code" binding:"required"`
	TenantID   uint   `json:"tenant_id,omitempty"`
	TenantCode string `json:"tenant_code,omitempty"`
	DeviceID   string `json:"device_id,omitempty"`
}

// OTPResetPasswordRequest is the input for POST /api/v1/auth/otp/reset-password.
type OTPResetPasswordRequest struct {
	Channel     string `json:"channel" binding:"required"`
	Target      string `json:"target" binding:"required"`
	Code        string `json:"code" binding:"required"`
	NewPassword string `json:"new_password" binding:"required"`
	TenantID    uint   `json:"tenant_id,omitempty"`
	TenantCode  string `json:"tenant_code,omitempty"`
}

type otpStoredRecord struct {
	CodeHash  string `json:"code_hash"`
	Attempts  int    `json:"attempts"`
	ExpiresAt int64  `json:"expires_at"`
}

type otpMemCounter struct {
	count     int
	expiresAt time.Time
}

type otpMemRecord struct {
	rec       otpStoredRecord
	expiresAt time.Time
}

// OTPService implements Email/SMS OTP passwordless login and password reset.
type OTPService struct {
	userDAO        *authdao.UserDAO
	consoleSession ConsoleSessionService
	onlineUsers    *systemsvc.OnlineUserService
	policyReader   runtimeconfig.SecurityPolicyReader
	sender         OTPSender
	redis          goredis.Cmdable
	now            func() time.Time

	memMu        sync.Mutex
	memCodes     map[string]otpMemRecord
	memCooldowns map[string]time.Time
	memCounters  map[string]otpMemCounter
}

func NewOTPServiceWithDB(db *gorm.DB, redis goredis.Cmdable) *OTPService {
	var onlineSvc *systemsvc.OnlineUserService
	if isUsableRedis(redis) {
		onlineSvc = systemsvc.NewOnlineUserServiceWithClient(redis)
	} else {
		onlineSvc = systemsvc.NewOnlineUserService()
	}
	return &OTPService{
		userDAO:        authdao.NewUserDAO(db),
		consoleSession: NewConsoleSessionServiceWithDB(db),
		onlineUsers:    onlineSvc,
		sender:         newDefaultOTPSender(runtimeconfig.DefaultEmailNotificationReader()),
		redis:          redis,
		now:            time.Now,
		memCodes:       make(map[string]otpMemRecord),
		memCooldowns:   make(map[string]time.Time),
		memCounters:    make(map[string]otpMemCounter),
	}
}

func (s *OTPService) WithSender(sender OTPSender) *OTPService {
	if s != nil && sender != nil {
		s.sender = sender
	}
	return s
}

func (s *OTPService) WithNow(fn func() time.Time) *OTPService {
	if s != nil && fn != nil {
		s.now = fn
	}
	return s
}

func (s *OTPService) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *OTPService) securityPolicy(ctx context.Context) runtimeconfig.SecurityPolicy {
	if s != nil && s.policyReader != nil {
		return s.policyReader.SecurityPolicy(ctx)
	}
	return runtimeconfig.DefaultSecurityPolicyReader().SecurityPolicy(ctx)
}

// SendOTPContext validates inputs, enforces per-IP and per-target rate limits & cooldown,
// and dispatches a 6-digit CSPRNG OTP when an eligible user exists (anti-enumeration safe).
func (s *OTPService) SendOTPContext(ctx context.Context, clientIP string, req OTPSendRequest) (*OTPSendResult, error) {
	channel, purpose, target, err := normalizeAndValidateOTPRequest(req.Channel, req.Purpose, req.Target)
	if err != nil {
		return nil, err
	}

	// Optional captcha verification (enforced if provided or if OTP_REQUIRE_CAPTCHA=true).
	requireCaptcha := strings.EqualFold(strings.TrimSpace(os.Getenv("OTP_REQUIRE_CAPTCHA")), "true")
	if requireCaptcha || strings.TrimSpace(req.CaptchaID) != "" || strings.TrimSpace(req.CaptchaCode) != "" {
		if !captcha.CheckTextCaptchaContext(ctx, req.CaptchaID, req.CaptchaCode) {
			return nil, ErrInvalidCaptcha
		}
	}

	if s.sender == nil || !s.sender.ChannelReady(ctx, channel) {
		return nil, ErrOTPChannelNotConfigured
	}

	tenantID, tenantOK := s.resolveTenantForOTP(ctx, req.TenantID, req.TenantCode)
	targetHash := hashOTPKeyPart(fmt.Sprintf("%d|%s|%s", tenantID, channel, target))

	// Dual rate limits: per-IP window + per-target 60s cooldown + per-target hourly cap.
	if err := s.checkAndBumpSendLimits(ctx, clientIP, targetHash); err != nil {
		return nil, err
	}

	res := &OTPSendResult{
		ExpiresIn:       int(otpCodeTTL.Seconds()),
		CooldownSeconds: int(otpSendCooldown.Seconds()),
	}

	// Anti-enumeration: if tenant/user does not exist or is disabled, return the
	// same 200 shape without leaking account existence.
	if !tenantOK {
		return res, nil
	}
	user, err := s.lookupUserByTarget(ctx, tenantID, channel, target)
	if err != nil || user == nil || user.ID == 0 || user.Status != 1 {
		return res, nil
	}

	code, err := generateNumericOTP6()
	if err != nil {
		return nil, err
	}

	codeKey := otpRecordKey(tenantID, channel, purpose, target)
	record := otpStoredRecord{
		CodeHash:  hmacOTPHash(tenantID, channel, purpose, target, code),
		Attempts:  0,
		ExpiresAt: s.currentTime().Add(otpCodeTTL).Unix(),
	}
	if err := s.storeOTPRecord(ctx, codeKey, record, otpCodeTTL); err != nil {
		return nil, err
	}

	switch channel {
	case OTPChannelEmail:
		if err := s.sender.SendEmailOTP(ctx, target, purpose, code, otpCodeTTL); err != nil {
			s.deleteOTPRecord(ctx, codeKey)
			return nil, err
		}
	case OTPChannelSMS:
		if err := s.sender.SendSMSOTP(ctx, tenantID, target, purpose, code, otpCodeTTL); err != nil {
			s.deleteOTPRecord(ctx, codeKey)
			return nil, err
		}
	}

	return res, nil
}

// LoginWithOTPContext verifies a login OTP and completes user authentication identically
// to password login (tenant status check, TOTP challenge if enabled, JWT + refresh token pair).
func (s *OTPService) LoginWithOTPContext(ctx context.Context, req OTPLoginRequest) (*LoginResponse, error) {
	channel, _, target, err := normalizeAndValidateOTPRequest(req.Channel, OTPPurposeLogin, req.Target)
	if err != nil {
		return nil, err
	}
	code := strings.TrimSpace(req.Code)
	if len(code) != 6 {
		return nil, ErrOTPInvalid
	}

	tenantID, tenantOK := s.resolveTenantForOTP(ctx, req.TenantID, req.TenantCode)
	if !tenantOK {
		return nil, ErrOTPInvalid
	}

	if err := s.verifyAndConsumeOTP(ctx, tenantID, channel, OTPPurposeLogin, target, code); err != nil {
		return nil, err
	}

	user, err := s.lookupUserByTarget(ctx, tenantID, channel, target)
	if err != nil || user == nil {
		return nil, ErrOTPInvalid
	}
	if user.Status != 1 {
		return nil, ErrUserDisabled
	}

	effectiveTenantID := user.TenantID
	if effectiveTenantID == 0 {
		effectiveTenantID = tenantID
	}
	if s.userDAO != nil {
		if t, tErr := s.userDAO.GetTenantByIDContext(ctx, effectiveTenantID); tErr == nil && t != nil && t.Status != 1 {
			return nil, ErrTenantDisabled
		}
	}

	ctx = sharedaudit.WithTenantID(sharedaudit.WithActor(ctx, "user", user.Username), effectiveTenantID)

	policy := s.securityPolicy(ctx)
	passwordChangeRequired := isPasswordExpired(user, s.currentTime(), policy.PasswordMaxAgeDays)
	if passwordChangeRequired && !user.MustChangePassword {
		if err := s.userDAO.MarkPasswordChangeRequiredContext(ctx, user.ID); err != nil {
			return nil, err
		}
		user.MustChangePassword = true
	}

	if withRoles, loadErr := s.userDAO.GetUserWithRolesAndPermissionsContext(ctx, user.ID); loadErr == nil {
		user = withRoles
	}
	if passwordChangeRequired {
		user.MustChangePassword = true
	}

	if user.TOTPEnabled {
		challengeID, chErr := jwt.GenerateTOTPChallengeWithTenant(user.ID, user.Username, effectiveTenantID, 5*time.Minute)
		if chErr != nil {
			return nil, chErr
		}
		return &LoginResponse{
			User:            *user,
			RequiresTOTP:    true,
			TOTPChallengeID: challengeID,
		}, nil
	}

	accessToken, refreshToken, err := jwt.GenerateTokenWithTenantPlatformAndAccessTTL(
		user.ID, user.Username, effectiveTenantID, user.IsPlatformAdmin, 0,
	)
	if err != nil {
		return nil, err
	}
	return &LoginResponse{
		User:         *user,
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
	}, nil
}

// ResetPasswordWithOTPContext validates password strength, verifies & consumes the reset OTP,
// updates password with Argon2id, and revokes ALL active sessions & console sessions.
func (s *OTPService) ResetPasswordWithOTPContext(ctx context.Context, req OTPResetPasswordRequest) (*model.User, error) {
	channel, _, target, err := normalizeAndValidateOTPRequest(req.Channel, OTPPurposeResetPassword, req.Target)
	if err != nil {
		return nil, err
	}
	code := strings.TrimSpace(req.Code)
	if len(code) != 6 {
		return nil, ErrOTPInvalid
	}

	// Validate password strength BEFORE consuming the OTP so a weak password does not burn the code.
	if err := validatePasswordStrength(req.NewPassword); err != nil {
		return nil, err
	}

	tenantID, tenantOK := s.resolveTenantForOTP(ctx, req.TenantID, req.TenantCode)
	if !tenantOK {
		return nil, ErrOTPInvalid
	}

	if err := s.verifyAndConsumeOTP(ctx, tenantID, channel, OTPPurposeResetPassword, target, code); err != nil {
		return nil, err
	}

	user, err := s.lookupUserByTarget(ctx, tenantID, channel, target)
	if err != nil || user == nil {
		return nil, ErrOTPInvalid
	}
	if user.Status != 1 {
		return nil, ErrUserDisabled
	}

	historyCount := s.securityPolicy(ctx).PasswordHistoryCount
	if historyCount < 1 {
		historyCount = 1
	}
	if VerifyPasswordHash(user.Password, req.NewPassword) == nil {
		return nil, ErrPasswordRecentlyUsed
	}
	if historyCount > 1 {
		if recent, hErr := s.userDAO.ListRecentPasswordHistoryContext(ctx, user.ID, historyCount-1); hErr == nil {
			for _, item := range recent {
				if VerifyPasswordHash(item.PasswordHash, req.NewPassword) == nil {
					return nil, ErrPasswordRecentlyUsed
				}
			}
		}
	}

	hashed, err := HashPassword(req.NewPassword)
	if err != nil {
		return nil, errors.New("password hashing failed")
	}

	now := s.currentTime().UTC()
	if err := s.userDAO.UpdatePasswordWithHistoryContext(ctx, user.ID, user.Password, hashed, now, historyCount); err != nil {
		return nil, mapPasswordUpdateError(err)
	}

	// Revoke all active access/refresh sessions and console sessions immediately.
	if s.onlineUsers != nil {
		_ = s.onlineUsers.RevokeUserTokensContext(ctx, user.ID)
	}
	_ = s.consoleSession.RevokeAllByUserIDContext(ctx, user.ID, "")
	return user, nil
}

// ---------- Validation & Helpers ----------

func normalizeAndValidateOTPRequest(channel, purpose, target string) (string, string, string, error) {
	channel = strings.ToLower(strings.TrimSpace(channel))
	purpose = strings.ToLower(strings.TrimSpace(purpose))
	target = strings.TrimSpace(target)

	if purpose != OTPPurposeLogin && purpose != OTPPurposeResetPassword {
		return "", "", "", OTPValidationError{Message: "purpose must be 'login' or 'reset_password'"}
	}
	switch channel {
	case OTPChannelEmail:
		target = strings.ToLower(target)
		if target == "" || len(target) > 100 || validateProfileEmail(target) != nil {
			return "", "", "", OTPValidationError{Message: "a valid email address is required"}
		}
	case OTPChannelSMS:
		if target == "" || len(target) > 20 || validateProfilePhone(target) != nil {
			return "", "", "", OTPValidationError{Message: "a valid phone number is required"}
		}
	default:
		return "", "", "", OTPValidationError{Message: "channel must be 'email' or 'sms'"}
	}
	return channel, purpose, target, nil
}

func (s *OTPService) resolveTenantForOTP(ctx context.Context, tenantID uint, tenantCode string) (uint, bool) {
	if tenantID > 0 {
		if s.userDAO != nil {
			if t, err := s.userDAO.GetTenantByIDContext(ctx, tenantID); err == nil && t != nil {
				return t.ID, t.Status == 1
			}
		}
		return tenantID, true
	}
	code := strings.TrimSpace(tenantCode)
	if code == "" {
		code = "default"
	}
	if s.userDAO != nil {
		if t, err := s.userDAO.GetTenantByCodeContext(ctx, code); err == nil && t != nil {
			return t.ID, t.Status == 1
		}
		if code != "default" {
			return 0, false
		}
	}
	return 1, true
}

func (s *OTPService) lookupUserByTarget(ctx context.Context, tenantID uint, channel, target string) (*model.User, error) {
	if s.userDAO == nil {
		return nil, gorm.ErrRecordNotFound
	}
	switch channel {
	case OTPChannelEmail:
		return s.userDAO.GetUserByTenantEmailContext(ctx, tenantID, target)
	case OTPChannelSMS:
		return s.userDAO.GetUserByTenantPhoneContext(ctx, tenantID, target)
	default:
		return nil, gorm.ErrRecordNotFound
	}
}

func generateNumericOTP6() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func otpPepper() []byte {
	if sec := strings.TrimSpace(config.Cfg.JWT.Secret); sec != "" {
		return []byte("otp-hmac-v1:" + sec)
	}
	return []byte("otp-hmac-v1:default-local-fallback")
}

func hmacOTPHash(tenantID uint, channel, purpose, target, code string) string {
	mac := hmac.New(sha256.New, otpPepper())
	_, _ = fmt.Fprintf(mac, "%d|%s|%s|%s|%s", tenantID, channel, purpose, target, code)
	return hex.EncodeToString(mac.Sum(nil))
}

func hashOTPKeyPart(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:16])
}

func otpRecordKey(tenantID uint, channel, purpose, target string) string {
	return otpKeyPrefix + "code:" + hashOTPKeyPart(fmt.Sprintf("%d|%s|%s|%s", tenantID, channel, purpose, target))
}

func isUsableRedis(r goredis.Cmdable) bool {
	if r == nil {
		return false
	}
	if c, ok := r.(*goredis.Client); ok && c == nil {
		return false
	}
	return true
}

// ---------- Verification, Attempts & Dual Rate-Limit Storage ----------

// otpVerifyConsumeScript atomically validates expiry, enforces the maximum attempt
// lockout, verifies the HMAC digest in constant time, and deletes or increments
// the OTP record in a single Redis round-trip so concurrent guesses cannot race.
// Return values:
//
//	 1: verified and consumed (deleted)
//	 0: missing, malformed, or expired
//	-1: code mismatch, attempts incremented (still below lockout)
//	-2: attempts >= maxAttempts (deleted and locked out)
var otpVerifyConsumeScript = goredis.NewScript(`
local raw = redis.call('GET', KEYS[1])
if not raw then
	return 0
end
local ok, rec = pcall(cjson.decode, raw)
if not ok or type(rec) ~= 'table' then
	redis.call('DEL', KEYS[1])
	return 0
end
local now = tonumber(ARGV[2]) or 0
local maxAttempts = tonumber(ARGV[3]) or 5
local exp = tonumber(rec.expires_at) or 0
if exp > 0 and now > exp then
	redis.call('DEL', KEYS[1])
	return 0
end
local attempts = tonumber(rec.attempts) or 0
if attempts >= maxAttempts then
	redis.call('DEL', KEYS[1])
	return -2
end
local stored = rec.code_hash
local candidate = ARGV[1]
local matched = false
if type(stored) == 'string' and type(candidate) == 'string' and #stored == #candidate then
	local diff = 0
	for i = 1, #stored do
		if string.byte(stored, i) ~= string.byte(candidate, i) then
			diff = 1
		end
	end
	matched = (diff == 0)
end
if matched then
	redis.call('DEL', KEYS[1])
	return 1
end
attempts = attempts + 1
if attempts >= maxAttempts then
	redis.call('DEL', KEYS[1])
	return -2
end
rec.attempts = attempts
local ttlMs = redis.call('PTTL', KEYS[1])
if ttlMs <= 0 then
	if exp > now then
		ttlMs = (exp - now) * 1000
	else
		ttlMs = 1000
	end
end
redis.call('SET', KEYS[1], cjson.encode(rec), 'PX', ttlMs)
return -1
`)

func (s *OTPService) verifyAndConsumeOTP(ctx context.Context, tenantID uint, channel, purpose, target, code string) error {
	key := otpRecordKey(tenantID, channel, purpose, target)
	now := s.currentTime()
	candidateHash := hmacOTPHash(tenantID, channel, purpose, target, code)

	if isUsableRedis(s.redis) {
		res, err := otpVerifyConsumeScript.Run(ctx, s.redis, []string{key}, candidateHash, now.Unix(), otpMaxVerifyAttempts).Int64()
		if err == nil {
			switch res {
			case 1:
				return nil
			case -2:
				return ErrOTPAttemptsExceeded
			default:
				return ErrOTPInvalid
			}
		}
	}

	// Atomic in-memory fallback (for tests and Redis-less local runs).
	s.memMu.Lock()
	defer s.memMu.Unlock()
	entry, ok := s.memCodes[key]
	if !ok {
		return ErrOTPInvalid
	}
	if now.After(entry.expiresAt) || (entry.rec.ExpiresAt > 0 && now.Unix() > entry.rec.ExpiresAt) {
		delete(s.memCodes, key)
		return ErrOTPInvalid
	}
	if entry.rec.Attempts >= otpMaxVerifyAttempts {
		delete(s.memCodes, key)
		return ErrOTPAttemptsExceeded
	}
	if subtle.ConstantTimeCompare([]byte(candidateHash), []byte(entry.rec.CodeHash)) != 1 {
		entry.rec.Attempts++
		if entry.rec.Attempts >= otpMaxVerifyAttempts {
			delete(s.memCodes, key)
			return ErrOTPAttemptsExceeded
		}
		s.memCodes[key] = entry
		return ErrOTPInvalid
	}

	// One-time consumption: delete immediately upon match.
	delete(s.memCodes, key)
	return nil
}

func (s *OTPService) checkAndBumpSendLimits(ctx context.Context, clientIP, targetHash string) error {
	now := s.currentTime()
	ipKey := otpKeyPrefix + "rl:ip:" + hashOTPKeyPart(strings.TrimSpace(clientIP))
	cooldownKey := otpKeyPrefix + "cd:" + targetHash
	hourlyKey := otpKeyPrefix + "rl:hr:" + targetHash

	if isUsableRedis(s.redis) {
		// 1. Check 60s target cooldown first so users see accurate retry-after.
		if ttl, err := s.redis.TTL(ctx, cooldownKey).Result(); err == nil && ttl > 0 {
			return OTPCooldownError{RetryAfter: ttl}
		}
		// 2. Check per-IP window cap.
		ipCount, err := s.redis.Incr(ctx, ipKey).Result()
		if err == nil {
			if ipCount == 1 {
				_ = s.redis.Expire(ctx, ipKey, otpIPWindow).Err()
			}
			if ipCount > otpIPMaxRequests {
				return ErrOTPRateLimited
			}
		}
		// 3. Check per-target hourly cap.
		hrCount, err := s.redis.Incr(ctx, hourlyKey).Result()
		if err == nil {
			if hrCount == 1 {
				_ = s.redis.Expire(ctx, hourlyKey, otpTargetHourlyWindow).Err()
			}
			if hrCount > otpTargetHourlyMax {
				return ErrOTPRateLimited
			}
		}
		// 4. Arm 60s cooldown.
		_ = s.redis.Set(ctx, cooldownKey, "1", otpSendCooldown).Err()
		return nil
	}

	// In-memory fallback (for tests and Redis-less local runs).
	s.memMu.Lock()
	defer s.memMu.Unlock()
	if s.memCooldowns == nil {
		s.memCooldowns = make(map[string]time.Time)
	}
	if s.memCounters == nil {
		s.memCounters = make(map[string]otpMemCounter)
	}

	if until, ok := s.memCooldowns[cooldownKey]; ok && now.Before(until) {
		return OTPCooldownError{RetryAfter: until.Sub(now)}
	}
	ipEntry := s.memCounters[ipKey]
	if now.After(ipEntry.expiresAt) {
		ipEntry = otpMemCounter{count: 0, expiresAt: now.Add(otpIPWindow)}
	}
	if ipEntry.count >= otpIPMaxRequests {
		return ErrOTPRateLimited
	}
	hrEntry := s.memCounters[hourlyKey]
	if now.After(hrEntry.expiresAt) {
		hrEntry = otpMemCounter{count: 0, expiresAt: now.Add(otpTargetHourlyWindow)}
	}
	if hrEntry.count >= otpTargetHourlyMax {
		return ErrOTPRateLimited
	}

	ipEntry.count++
	hrEntry.count++
	s.memCounters[ipKey] = ipEntry
	s.memCounters[hourlyKey] = hrEntry
	s.memCooldowns[cooldownKey] = now.Add(otpSendCooldown)
	return nil
}

func (s *OTPService) storeOTPRecord(ctx context.Context, key string, rec otpStoredRecord, ttl time.Duration) error {
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if isUsableRedis(s.redis) {
		if err := s.redis.Set(ctx, key, string(raw), ttl).Err(); err == nil {
			return nil
		}
	}
	s.memMu.Lock()
	defer s.memMu.Unlock()
	if s.memCodes == nil {
		s.memCodes = make(map[string]otpMemRecord)
	}
	s.memCodes[key] = otpMemRecord{
		rec:       rec,
		expiresAt: s.currentTime().Add(ttl),
	}
	return nil
}

func (s *OTPService) deleteOTPRecord(ctx context.Context, key string) {
	if isUsableRedis(s.redis) {
		_ = s.redis.Del(ctx, key).Err()
	}
	s.memMu.Lock()
	delete(s.memCodes, key)
	s.memMu.Unlock()
}

// ---------- Default Email / SMS Sender ----------

type defaultOTPSender struct {
	emailReader runtimeconfig.EmailNotificationReader
	httpClient  *http.Client
}

func newDefaultOTPSender(emailReader runtimeconfig.EmailNotificationReader) *defaultOTPSender {
	return &defaultOTPSender{
		emailReader: emailReader,
		httpClient:  &http.Client{Timeout: 8 * time.Second, Transport: observability.WrapHTTPTransport(nil)},
	}
}

func (d *defaultOTPSender) smsEndpointConfig() (urlStr, internalToken, templateCode string) {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("SYSTEM_INTERNAL_URL")), "/")
	token := strings.TrimSpace(os.Getenv("SYSTEM_INTERNAL_TOKEN"))
	if token == "" {
		token = strings.TrimSpace(os.Getenv("INTERNAL_TOKEN"))
	}
	tpl := strings.TrimSpace(os.Getenv("SMS_OTP_TEMPLATE_CODE"))
	if tpl == "" {
		tpl = "auth_otp"
	}
	if base == "" || token == "" {
		return "", "", ""
	}
	return base + "/internal/v1/sms/send", token, tpl
}

func (d *defaultOTPSender) ChannelReady(ctx context.Context, channel string) bool {
	switch channel {
	case OTPChannelEmail:
		if d.emailReader == nil {
			return false
		}
		return d.emailReader.EmailNotification(ctx).Enabled
	case OTPChannelSMS:
		endpoint, token, _ := d.smsEndpointConfig()
		return endpoint != "" && token != ""
	default:
		return false
	}
}

func (d *defaultOTPSender) SendEmailOTP(ctx context.Context, to, purpose, code string, ttl time.Duration) error {
	if d.emailReader == nil {
		return ErrOTPChannelNotConfigured
	}
	policy := d.emailReader.EmailNotification(ctx)
	if !policy.Enabled {
		return ErrOTPChannelNotConfigured
	}
	sender := mailer.NewSMTPSender(mailer.SMTPConfig{
		Enabled:  policy.Enabled,
		SMTPHost: policy.SMTPHost,
		SMTPPort: policy.SMTPPort,
		Username: policy.Username,
		Password: policy.Password,
		Sender:   policy.Sender,
		UseTLS:   policy.UseTLS,
		StartTLS: policy.StartTLS,
	}, nil)
	from := policy.Sender
	if from == "" {
		from = "no-reply@localhost"
	}
	mins := int(ttl.Minutes())
	if mins < 1 {
		mins = 5
	}
	subject := "GopherForge 登录验证码"
	body := fmt.Sprintf("你的登录验证码为：%s（%d 分钟内有效，请勿泄露给他人）。", code, mins)
	if purpose == OTPPurposeResetPassword {
		subject = "GopherForge 重置密码验证码"
		body = fmt.Sprintf("你正在重置密码，验证码为：%s（%d 分钟内有效，如非本人操作请忽略）。", code, mins)
	}
	return sender.Send(ctx, mailer.Message{
		From:    from,
		To:      []string{to},
		Subject: subject,
		Body:    body,
	})
}

func (d *defaultOTPSender) SendSMSOTP(ctx context.Context, tenantID uint, phone, purpose, code string, ttl time.Duration) error {
	endpoint, token, tpl := d.smsEndpointConfig()
	if endpoint == "" || token == "" {
		return ErrOTPChannelNotConfigured
	}
	if tenantID == 0 {
		tenantID = 1
	}
	mins := int(ttl.Minutes())
	if mins < 1 {
		mins = 5
	}
	payload := map[string]any{
		"tenant_id":     tenantID,
		"template_code": tpl,
		"mobile":        phone,
		"params": map[string]string{
			"code":    code,
			"minutes": fmt.Sprintf("%d", mins),
			"purpose": purpose,
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Token", token)
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("internal sms service returned HTTP %d", resp.StatusCode)
	}
	return nil
}
