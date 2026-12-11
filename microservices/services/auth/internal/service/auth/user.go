package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/go-admin-kit/services/auth/internal/config"
	"github.com/go-admin-kit/services/auth/internal/dao/auth"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/auth/internal/pkg/runtimeconfig"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/captcha"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// UserService handles user authentication.
type UserService struct {
	userDAO      auth.UserDAO
	inviteDAO    *auth.InviteDAO
	policyReader runtimeconfig.SecurityPolicyReader
	redis        goredis.Cmdable
}

// NewUserServiceWithDB builds a UserService backed by an injected database handle.
func NewUserServiceWithDB(db *gorm.DB) UserService {
	return UserService{userDAO: *auth.NewUserDAO(db), inviteDAO: auth.NewInviteDAO(db)}
}

// WithRedis attaches an explicit Redis client (used for TOTP replay tracking).
func (s UserService) WithRedis(client goredis.Cmdable) UserService {
	s.redis = client
	return s
}

// LoginRequest is the login request payload.
type LoginRequest struct {
	Username    string `json:"username" binding:"required"`
	Password    string `json:"password" binding:"required"`
	CaptchaID   string `json:"captcha_id" binding:"required"`
	CaptchaCode string `json:"captcha_code" binding:"required"`
	// TenantCode selects SaaS tenant; empty means "default".
	TenantCode string `json:"tenant_code"`
	// DeviceID is the anonymous device fingerprint from X-Device-ID (or body);
	// recorded in login logs for new-device detection.
	DeviceID string `json:"device_id,omitempty"`
}

// LoginResponse is the login response payload.
type LoginResponse struct {
	User            model.User `json:"user"`
	AccessToken     string     `json:"access_token"`
	RefreshToken    string     `json:"refresh_token"`
	RequiresTOTP    bool       `json:"requires_totp"`
	TOTPChallengeID string     `json:"totp_challenge_id,omitempty"`
}

// RegisterRequest is the registration request payload.
type RegisterRequest struct {
	Username    string `json:"username" binding:"required"`
	Password    string `json:"password" binding:"required"`
	Email       string `json:"email" binding:"required,email"`
	InviteToken string `json:"invite_token" binding:"required"` // invite-only: requests without a valid token are rejected
}

// ChangePasswordRequest is the password change request payload.
type ChangePasswordRequest struct {
	OldPassword string `json:"old_password" binding:"required"`
	NewPassword string `json:"new_password" binding:"required"`
}

// UpdateProfileRequest updates the current user's profile.
type UpdateProfileRequest struct {
	Nickname *string `json:"nickname"`
	Email    *string `json:"email"`
	Phone    *string `json:"phone"`
	Avatar   *string `json:"avatar"`
}

var (
	// ErrInvalidCaptcha indicates an invalid or expired captcha.
	ErrInvalidCaptcha = errors.New("captcha is invalid or expired")
	// ErrInvalidCredentials indicates an invalid username/password pair.
	ErrInvalidCredentials = errors.New("invalid username or password")
	// ErrUserDisabled indicates a disabled user account.
	ErrUserDisabled = errors.New("user is disabled")
	// ErrTenantDisabled indicates the actor's tenant was suspended.
	ErrTenantDisabled = errors.New("tenant is disabled")
	// ErrUserNotFound indicates the current user does not exist.
	ErrUserNotFound = errors.New("user not found")
	// ErrOldPasswordIncorrect indicates the old password did not match.
	ErrOldPasswordIncorrect = errors.New("old password is incorrect")
	// ErrPasswordRecentlyUsed indicates the requested password appears in recent history.
	ErrPasswordRecentlyUsed = errors.New("new password was recently used")
	// ErrUsernameAlreadyExists indicates the username is already registered.
	ErrUsernameAlreadyExists = errors.New("username already exists")
	// ErrEmailAlreadyExists indicates the email is used by another user.
	ErrEmailAlreadyExists = errors.New("email already exists")
	// ErrInviteInvalid indicates the invite token is missing/invalid/used/expired/revoked.
	ErrInviteInvalid = errors.New("invite link is invalid or already used")
	// ErrPhoneAlreadyExists indicates the phone number is used by another user.
	ErrPhoneAlreadyExists = errors.New("phone already exists")
)

// ProfileValidationError reports invalid profile input.
type ProfileValidationError struct {
	Message string
}

func (e ProfileValidationError) Error() string {
	return e.Message
}

// PasswordValidationError reports invalid password input.
type PasswordValidationError struct {
	Message string
}

func (e PasswordValidationError) Error() string {
	return e.Message
}

func (s *UserService) LoginContext(ctx context.Context, req LoginRequest) (*LoginResponse, error) {
	if !captcha.CheckTextCaptchaContext(ctx, req.CaptchaID, req.CaptchaCode) {
		return nil, ErrInvalidCaptcha
	}

	return s.LoginPasswordWithTenantContext(ctx, req.Username, req.Password, req.TenantCode, 0)
}

func (s *UserService) LoginPasswordContext(ctx context.Context, username, password string) (*LoginResponse, error) {
	return s.LoginPasswordWithTenantContext(ctx, username, password, "", 0)
}

func (s *UserService) LoginPasswordWithAccessTTLContext(ctx context.Context, username, password string, accessTTL time.Duration) (*LoginResponse, error) {
	return s.LoginPasswordWithTenantContext(ctx, username, password, "", accessTTL)
}

// EnsureTenantActiveContext returns ErrTenantDisabled when the tenant is
// suspended (status != 1). Missing tenants row is treated as active for
// pre-migration compatibility. Used to gate refresh so disabled tenants lose
// access within one access-token TTL without a global session store.
func (s *UserService) EnsureTenantActiveContext(ctx context.Context, tenantID uint) error {
	tenant, err := s.userDAO.GetTenantByIDContext(ctx, tenantID)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		// Pre-migration DBs without a tenants row: treat as active.
		return nil
	}
	if tenant.Status != 1 {
		return ErrTenantDisabled
	}
	return nil
}

// ResolveTenantIDByCodeContext maps a tenant code to its ID for event
// attribution. Empty code means default; unknown codes fall back to the
// default tenant (1) so best-effort event publishing never fails.
func (s *UserService) ResolveTenantIDByCodeContext(ctx context.Context, tenantCode string) uint {
	if s == nil {
		return 1
	}
	if tenantCode == "" {
		tenantCode = "default"
	}
	tenant, err := s.userDAO.GetTenantByCodeContext(ctx, tenantCode)
	if err != nil || tenant == nil {
		return 1
	}
	return tenant.ID
}

func (s *UserService) LoginPasswordWithTenantContext(ctx context.Context, username, password, tenantCode string, accessTTL time.Duration) (*LoginResponse, error) {
	if tenantCode == "" {
		tenantCode = "default"
	}
	tenant, err := s.userDAO.GetTenantByCodeContext(ctx, tenantCode)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		// Fallback: pre-migration DBs without tenants table still log into default user lookup
		if tenantCode != "default" {
			return nil, ErrInvalidCredentials
		}
		tenant = &localmodel.Tenant{ID: 1, Code: "default", Status: 1}
	}

	user, err := s.userDAO.GetUserByTenantUsernameContext(ctx, tenant.ID, username)
	if err != nil {
		// Compatibility: if tenant_id column missing/unfilled, try global username for default tenant only
		if tenant.ID == 1 {
			user, err = s.userDAO.GetUserByUsernameLegacyContext(ctx, username)
		}
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			return nil, ErrInvalidCredentials
		}
	}

	if user.Status != 1 {
		return nil, ErrUserDisabled
	}

	if err := VerifyPasswordHash(user.Password, password); err != nil {
		return nil, ErrInvalidCredentials
	}
	// Transparently upgrade verified bcrypt hashes when Argon2id is enabled.
	if NeedsPasswordRehash(user.Password) {
		if upgraded, hashErr := HashPassword(password); hashErr == nil {
			if upErr := s.userDAO.UpdatePasswordHashContext(ctx, user.ID, user.Password, upgraded); upErr == nil {
				user.Password = upgraded
			}
		}
	}
	tenantID := user.TenantID
	if tenantID == 0 {
		tenantID = tenant.ID
	}
	ctx = sharedaudit.WithTenantID(sharedaudit.WithActor(ctx, "user", user.Username), tenantID)

	policy := s.securityPolicy(ctx)
	passwordChangeRequired := shouldMarkDefaultAdminPassword(user, password) ||
		isPasswordExpired(user, time.Now(), policy.PasswordMaxAgeDays)
	if passwordChangeRequired && !user.MustChangePassword {
		if err := s.userDAO.MarkPasswordChangeRequiredContext(ctx, user.ID); err != nil {
			return nil, err
		}
		user.MustChangePassword = true
	}

	userWithRoles, err := s.userDAO.GetUserWithRolesAndPermissionsContext(ctx, user.ID)
	if err == nil {
		user = userWithRoles
	}
	if passwordChangeRequired {
		user.MustChangePassword = true
	}
	if user.TOTPEnabled {
		challengeID, err := jwt.GenerateTOTPChallengeWithTenant(user.ID, user.Username, tenantID, 5*time.Minute)
		if err != nil {
			return nil, err
		}
		return &LoginResponse{
			User:            *user,
			RequiresTOTP:    true,
			TOTPChallengeID: challengeID,
		}, nil
	}

	accessToken, refreshToken, err := jwt.GenerateTokenWithTenantPlatformAndAccessTTL(
		user.ID, user.Username, tenantID, user.IsPlatformAdmin, accessTTL,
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

func (s *UserService) RegisterContext(ctx context.Context, req RegisterRequest) (*model.User, error) {
	// Invite-only: a valid invite token is required (no public self-registration).
	invite, err := s.consumeInvite(ctx, req.InviteToken)
	if err != nil {
		return nil, err
	}
	tenantID := invite.TenantID
	ctx = sharedaudit.WithTenantID(sharedaudit.WithActor(ctx, "anonymous", "invited-registration"), tenantID)

	// Username uniqueness is per tenant (ux_users_tenant_username); check inside the invite's tenant.
	_, err = s.userDAO.GetUserByTenantUsernameContext(ctx, tenantID, req.Username)
	if err == nil {
		return nil, ErrUsernameAlreadyExists
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	_, err = s.userDAO.GetUserByEmailContext(ctx, req.Email)
	if err == nil {
		return nil, ErrEmailAlreadyExists
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	if err := validatePasswordStrength(req.Password); err != nil {
		return nil, err
	}

	hashedPassword, err := HashPassword(req.Password)
	if err != nil {
		return nil, errors.New("password hashing failed")
	}

	now := time.Now()
	user := &model.User{
		TenantID:           tenantID,
		Username:           req.Username,
		Password:           hashedPassword,
		Email:              req.Email,
		Status:             1,
		MustChangePassword: true, // force password change on first login
		PasswordChangedAt:  &now,
	}

	if err := s.userDAO.CreateUserContext(ctx, user); err != nil {
		return nil, err
	}
	if invite.RoleID > 0 {
		if err := s.inviteDAO.AssignRoleContext(ctx, user.ID, invite.RoleID, tenantID); err != nil {
			return nil, err
		}
	}

	return user, nil
}

// consumeInvite validates the invite token and consumes it atomically (only one of concurrent uses succeeds).
func (s *UserService) consumeInvite(ctx context.Context, token string) (*model.Invite, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrInviteInvalid
	}
	hash := sha256.Sum256([]byte(token))
	inv, err := s.inviteDAO.GetByTokenHashContext(ctx, fmt.Sprintf("%x", hash[:]))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrInviteInvalid
		}
		return nil, err
	}
	now := time.Now()
	if inv.UsedAt != nil || inv.RevokedAt != nil || now.After(inv.ExpiresAt) {
		return nil, ErrInviteInvalid
	}
	// Atomic consumption: conditional update (unused/unrevoked/unexpired); only one concurrent use succeeds.
	if err := s.inviteDAO.MarkUsedContext(ctx, inv.ID); err != nil {
		return nil, ErrInviteInvalid
	}
	return inv, nil
}

func (s *UserService) GetUserWithRolesContext(ctx context.Context, id uint) (*model.User, error) {
	return s.userDAO.GetUserWithRolesContext(ctx, id)
}

func (s *UserService) ChangePasswordContext(ctx context.Context, userID uint, req ChangePasswordRequest) error {
	user, err := s.userDAO.GetUserByIDContext(ctx, userID)
	if err != nil {
		return ErrUserNotFound
	}

	if err := VerifyPasswordHash(user.Password, req.OldPassword); err != nil {
		return ErrOldPasswordIncorrect
	}

	if err := validatePasswordStrength(req.NewPassword); err != nil {
		return err
	}

	historyCount := s.securityPolicy(ctx).PasswordHistoryCount
	if err := s.ensurePasswordNotRecentlyUsed(ctx, user, req.NewPassword, historyCount); err != nil {
		return err
	}

	hashedPassword, err := HashPassword(req.NewPassword)
	if err != nil {
		return err
	}

	now := time.Now()
	previousHash := user.Password
	err = s.userDAO.UpdatePasswordWithHistoryContext(ctx, user.ID, previousHash, hashedPassword, now, historyCount)
	if err != nil {
		return mapPasswordUpdateError(err)
	}
	return nil
}

func (s *UserService) UpdateProfileContext(ctx context.Context, userID uint, req UpdateProfileRequest) (*model.User, error) {
	user, err := s.userDAO.GetUserByIDContext(ctx, userID)
	if err != nil {
		return nil, ErrUserNotFound
	}

	updates := make(map[string]any)

	if req.Nickname != nil {
		nickname := strings.TrimSpace(*req.Nickname)
		if len([]rune(nickname)) > 50 {
			return nil, ProfileValidationError{Message: "nickname must be no more than 50 characters"}
		}
		updates["nickname"] = nickname
	}

	if req.Email != nil {
		email := strings.ToLower(strings.TrimSpace(*req.Email))
		if len(email) > 100 {
			return nil, ProfileValidationError{Message: "email must be no more than 100 characters"}
		}
		if email != "" {
			if err := validateProfileEmail(email); err != nil {
				return nil, err
			}
			if !strings.EqualFold(email, user.Email) {
				existing, err := s.userDAO.GetUserByEmailContext(ctx, email)
				if err == nil && existing.ID != userID {
					return nil, ErrEmailAlreadyExists
				}
				if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, err
				}
			}
			updates["email"] = email
		} else {
			updates["email"] = nil
		}
	}

	if req.Phone != nil {
		phone := strings.TrimSpace(*req.Phone)
		if len(phone) > 20 {
			return nil, ProfileValidationError{Message: "phone must be no more than 20 characters"}
		}
		if phone != "" {
			if err := validateProfilePhone(phone); err != nil {
				return nil, err
			}
			if phone != user.Phone {
				existing, err := s.userDAO.GetUserByPhoneContext(ctx, phone)
				if err == nil && existing.ID != userID {
					return nil, ErrPhoneAlreadyExists
				}
				if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, err
				}
			}
			updates["phone"] = phone
		} else {
			updates["phone"] = nil
		}
	}

	if req.Avatar != nil {
		avatar := strings.TrimSpace(*req.Avatar)
		if len(avatar) > 255 {
			return nil, ProfileValidationError{Message: "avatar must be no more than 255 characters"}
		}
		if avatar != "" && !strings.HasPrefix(avatar, "/api/v1/files/avatars/") && !strings.HasPrefix(avatar, "https://") {
			return nil, ProfileValidationError{Message: "avatar must be a managed upload or HTTPS URL"}
		}
		updates["avatar"] = avatar
	}

	if len(updates) > 0 {
		if err := s.userDAO.UpdateUserProfileContext(ctx, userID, updates); err != nil {
			return nil, err
		}
	}

	return s.userDAO.GetUserWithRolesAndPermissionsContext(ctx, userID)
}

func shouldMarkDefaultAdminPassword(user *model.User, plainPassword string) bool {
	defaultAdmin := config.Cfg.Security.DefaultAdmin
	if !defaultAdmin.ForceChangePassword {
		return false
	}
	username := defaultAdmin.DefaultUsername
	if username == "" {
		username = "admin"
	}
	return user.Username == username && !user.MustChangePassword && plainPassword == "admin123"
}

func hasDefaultAdminPassword(user *model.User) bool {
	defaultAdmin := config.Cfg.Security.DefaultAdmin
	if !defaultAdmin.ForceChangePassword || user == nil || user.MustChangePassword {
		return false
	}
	username := defaultAdmin.DefaultUsername
	if username == "" {
		username = "admin"
	}
	return user.Username == username && VerifyPasswordHash(user.Password, "admin123") == nil
}

func isPasswordExpired(user *model.User, now time.Time, maxAgeDays int) bool {
	if maxAgeDays <= 0 || user == nil {
		return false
	}
	if user.PasswordChangedAt == nil || user.PasswordChangedAt.IsZero() {
		return true
	}
	expiresAt := user.PasswordChangedAt.AddDate(0, 0, maxAgeDays)
	return !expiresAt.After(now)
}

func (s *UserService) ensurePasswordNotRecentlyUsed(ctx context.Context, user *model.User, newPassword string, historyCount int) error {
	if user == nil {
		return ErrUserNotFound
	}
	if VerifyPasswordHash(user.Password, newPassword) == nil {
		return ErrPasswordRecentlyUsed
	}
	if historyCount <= 0 {
		return nil
	}

	history, err := s.userDAO.ListRecentPasswordHistoryContext(ctx, user.ID, historyCount)
	if err != nil {
		return err
	}
	for _, item := range history {
		if VerifyPasswordHash(item.PasswordHash, newPassword) == nil {
			return ErrPasswordRecentlyUsed
		}
	}
	return nil
}

func (s *UserService) securityPolicy(ctx context.Context) runtimeconfig.SecurityPolicy {
	if s != nil && s.policyReader != nil {
		return s.policyReader.SecurityPolicy(ctx)
	}
	return runtimeconfig.DefaultSecurityPolicyReader().SecurityPolicy(ctx)
}

func mapPasswordUpdateError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrOldPasswordIncorrect
	}
	return err
}

func (s *UserService) GetUserWithRolesAndPermissionsContext(ctx context.Context, id uint) (*model.User, error) {
	return s.userDAO.GetUserWithRolesAndPermissionsContext(ctx, id)
}

// GetUserPermissions returns a deduplicated list of permission codes.
func (s *UserService) GetUserPermissions(user *model.User) []string {
	permissionMap := make(map[string]bool)

	for _, role := range user.Roles {
		for _, perm := range role.Permissions {
			permissionMap[perm.Code] = true
		}
	}

	permissions := make([]string, 0, len(permissionMap))
	for code := range permissionMap {
		permissions = append(permissions, code)
	}

	return permissions
}

// ValidatePasswordStrength validates password strength.
func ValidatePasswordStrength(password string) error {
	if len(password) < 8 {
		return PasswordValidationError{Message: "password must be at least 8 characters"}
	}
	if len(password) > 128 {
		return PasswordValidationError{Message: "password must be no more than 128 characters"}
	}

	hasUpper := false
	hasLower := false
	hasDigit := false

	for _, char := range password {
		switch {
		case char >= 'A' && char <= 'Z':
			hasUpper = true
		case char >= 'a' && char <= 'z':
			hasLower = true
		case char >= '0' && char <= '9':
			hasDigit = true
		}
	}

	if !hasUpper || !hasLower || !hasDigit {
		return PasswordValidationError{Message: "password must contain uppercase, lowercase and digit"}
	}

	return nil
}

func validatePasswordStrength(password string) error {
	return ValidatePasswordStrength(password)
}

func validateProfileEmail(email string) error {
	if email == "" {
		return nil
	}
	local, domain, found := strings.CutLast(email, "@")
	if !found || local == "" || domain == "" {
		return ProfileValidationError{Message: "invalid email format"}
	}
	if !strings.Contains(domain, ".") {
		return ProfileValidationError{Message: "invalid email format"}
	}
	for _, label := range strings.Split(domain, ".") {
		if label == "" || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return ProfileValidationError{Message: "invalid email format"}
		}
	}
	if strings.ContainsAny(email, " \t\r\n") {
		return ProfileValidationError{Message: "invalid email format"}
	}
	return nil
}

func validateProfilePhone(phone string) error {
	if phone == "" {
		return nil
	}

	digitCount := 0
	for i, r := range phone {
		switch {
		case unicode.IsDigit(r):
			digitCount++
		case r == '+' && i == 0:
		case r == '-' || r == ' ' || r == '(' || r == ')':
		default:
			return ProfileValidationError{Message: "invalid phone format"}
		}
	}

	if digitCount < 5 || digitCount > 20 {
		return ProfileValidationError{Message: "invalid phone format"}
	}

	return nil
}
