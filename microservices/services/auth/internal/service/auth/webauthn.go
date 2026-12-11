package auth

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	authdao "github.com/go-admin-kit/services/auth/internal/dao/auth"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/auth/internal/pkg/runtimeconfig"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

const (
	webAuthnCeremonyTTL       = 5 * time.Minute
	webAuthnCeremonyKeyPrefix = "auth:webauthn:ceremony:v1:"

	ceremonyKindRegister = "register"
	ceremonyKindLogin    = "login"
	ceremonyKind2FA      = "2fa"
	ceremonyKindStepUp   = "step_up"
)

var (
	ErrPasskeyNotFound          = errors.New("passkey credential not found")
	ErrPasskeyCeremonyInvalid   = errors.New("passkey challenge is invalid or expired")
	ErrPasskeyVerificationError = errors.New("passkey verification failed")
	ErrPasskeyCloneDetected     = errors.New("passkey clone detected: authenticator sign counter did not advance")
	ErrPasskeyNoneRegistered    = errors.New("no passkeys registered for this account")
	ErrPasskeyDisabled          = errors.New("passkey authentication is disabled by administrator")
	ErrPasskeyValidation        = errors.New("invalid passkey input")
	ErrTOTPChallengeInvalid     = errors.New("2fa login challenge is invalid or expired")
)

// PasskeyCloneError wraps ErrPasskeyCloneDetected with credential context for security auditing.
type PasskeyCloneError struct {
	UserID         uint
	CredentialID   uint
	CredentialName string
	StoredCount    uint32
	ReceivedCount  uint32
}

func (e *PasskeyCloneError) Error() string { return ErrPasskeyCloneDetected.Error() }
func (e *PasskeyCloneError) Unwrap() error { return ErrPasskeyCloneDetected }

// PasskeyView is the safe DTO returned to users listing their registered Passkeys.
type PasskeyView struct {
	ID             uint       `json:"id"`
	Name           string     `json:"name"`
	AAGUID         string     `json:"aaguid"`
	Transports     []string   `json:"transports"`
	BackupEligible bool       `json:"backup_eligible"`
	BackupState    bool       `json:"backup_state"`
	SignCount      uint32     `json:"sign_count"`
	CloneWarning   bool       `json:"clone_warning"`
	LastUsedAt     *time.Time `json:"last_used_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// PasskeyBeginRegisterResult returns WebAuthn creation options plus ceremony handle.
type PasskeyBeginRegisterResult struct {
	ChallengeID string                       `json:"challenge_id"`
	Options     *protocol.CredentialCreation `json:"options"`
}

// PasskeyBeginLoginResult returns WebAuthn assertion options plus ceremony handle.
type PasskeyBeginLoginResult struct {
	ChallengeID string                        `json:"challenge_id"`
	Options     *protocol.CredentialAssertion `json:"options"`
}

// PasskeyAssertionResult captures the verified actor and credential on assertion ceremonies.
type PasskeyAssertionResult struct {
	User       *model.User
	Credential *localmodel.UserWebAuthnCredential
	Scope      string
}

type webAuthnCeremonyRecord struct {
	Kind           string               `json:"kind"`
	UserID         uint                 `json:"user_id,omitempty"`
	TenantID       uint                 `json:"tenant_id,omitempty"`
	Scope          string               `json:"scope,omitempty"`
	ChallengeToken string               `json:"challenge_token,omitempty"`
	Session        webauthn.SessionData `json:"session"`
	ExpiresAt      int64                `json:"expires_at"`
}

type memCeremonyEntry struct {
	raw       string
	expiresAt time.Time
}

// webAuthnUserAdapter bridges model.User + UserWebAuthnCredential rows to webauthn.User.
type webAuthnUserAdapter struct {
	user  *model.User
	creds []webauthn.Credential
}

func webAuthnUserHandle(userID uint) []byte {
	buf := make([]byte, 12)
	copy(buf[:4], "gaku")
	binary.BigEndian.PutUint64(buf[4:], uint64(userID))
	return buf
}

func (u *webAuthnUserAdapter) WebAuthnID() []byte { return webAuthnUserHandle(u.user.ID) }
func (u *webAuthnUserAdapter) WebAuthnName() string {
	if u.user.Email != "" {
		return u.user.Email
	}
	return u.user.Username
}
func (u *webAuthnUserAdapter) WebAuthnDisplayName() string {
	if strings.TrimSpace(u.user.Nickname) != "" {
		return u.user.Nickname
	}
	return u.user.Username
}
func (u *webAuthnUserAdapter) WebAuthnCredentials() []webauthn.Credential { return u.creds }

// WebAuthnService owns Passkey registration, management, passwordless login,
// hardware 2FA, and Passkey Step-Up verification.
type WebAuthnService struct {
	dao            authdao.WebAuthnDAO
	userDAO        *authdao.UserDAO
	redis          goredis.Cmdable
	settingsReader runtimeconfig.WebAuthnSettingsReader
	now            func() time.Time

	memMu         sync.Mutex
	memCeremonies map[string]memCeremonyEntry
}

func NewWebAuthnServiceWithDB(db *gorm.DB, redis goredis.Cmdable) *WebAuthnService {
	return &WebAuthnService{
		dao:            authdao.NewWebAuthnDAO(db),
		userDAO:        authdao.NewUserDAO(db),
		redis:          redis,
		settingsReader: runtimeconfig.DefaultWebAuthnSettingsReader(),
		now:            time.Now,
		memCeremonies:  make(map[string]memCeremonyEntry),
	}
}

func (s *WebAuthnService) WithSettingsReader(reader runtimeconfig.WebAuthnSettingsReader) *WebAuthnService {
	if s != nil && reader != nil {
		s.settingsReader = reader
	}
	return s
}

func (s *WebAuthnService) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *WebAuthnService) settings(ctx context.Context) runtimeconfig.WebAuthnSettings {
	if s != nil && s.settingsReader != nil {
		return s.settingsReader.WebAuthnSettings(ctx)
	}
	return runtimeconfig.DefaultWebAuthnSettingsReader().WebAuthnSettings(ctx)
}

// IsEnabledContext reports whether Passkey / WebAuthn authentication is enabled.
func (s *WebAuthnService) IsEnabledContext(ctx context.Context) bool {
	if s == nil {
		return false
	}
	return s.settings(ctx).Enabled
}

func (s *WebAuthnService) buildWebAuthn(ctx context.Context) (*webauthn.WebAuthn, error) {
	cfg := s.settings(ctx)
	if !cfg.Enabled {
		return nil, ErrPasskeyDisabled
	}
	return webauthn.New(&webauthn.Config{
		RPID:          cfg.RPID,
		RPDisplayName: cfg.RPDisplayName,
		RPOrigins:     cfg.RPOrigins,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementPreferred,
			RequireResidentKey: protocol.ResidentKeyNotRequired(),
			UserVerification:   protocol.VerificationPreferred,
		},
		AttestationPreference: protocol.PreferNoAttestation,
	})
}

func encodeCredentialID(raw []byte) string {
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCredentialID(encoded string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(encoded)
}

func toWebAuthnCredential(row localmodel.UserWebAuthnCredential) (webauthn.Credential, error) {
	rawID, err := decodeCredentialID(row.CredentialID)
	if err != nil {
		return webauthn.Credential{}, err
	}
	var transportStrings []string
	if row.Transports != "" {
		_ = json.Unmarshal([]byte(row.Transports), &transportStrings)
	}
	transports := make([]protocol.AuthenticatorTransport, 0, len(transportStrings))
	for _, tr := range transportStrings {
		transports = append(transports, protocol.AuthenticatorTransport(tr))
	}
	var aaguid []byte
	if row.AAGUID != "" {
		aaguid, _ = hex.DecodeString(strings.ReplaceAll(row.AAGUID, "-", ""))
	}
	return webauthn.Credential{
		ID:              rawID,
		PublicKey:       row.PublicKey,
		AttestationType: row.AttestationType,
		Transport:       transports,
		Flags: webauthn.CredentialFlags{
			UserPresent:    true,
			UserVerified:   true,
			BackupEligible: row.BackupEligible,
			BackupState:    row.BackupState,
		},
		Authenticator: webauthn.Authenticator{
			AAGUID:       aaguid,
			SignCount:    row.SignCount,
			CloneWarning: row.CloneWarning,
		},
	}, nil
}

func toPasskeyView(row localmodel.UserWebAuthnCredential) PasskeyView {
	var transports []string
	if row.Transports != "" {
		_ = json.Unmarshal([]byte(row.Transports), &transports)
	}
	if transports == nil {
		transports = []string{}
	}
	return PasskeyView{
		ID:             row.ID,
		Name:           row.Name,
		AAGUID:         row.AAGUID,
		Transports:     transports,
		BackupEligible: row.BackupEligible,
		BackupState:    row.BackupState,
		SignCount:      row.SignCount,
		CloneWarning:   row.CloneWarning,
		LastUsedAt:     row.LastUsedAt,
		CreatedAt:      row.CreatedAt,
	}
}

func (s *WebAuthnService) loadUserAdapter(ctx context.Context, userID uint) (*webAuthnUserAdapter, map[string]localmodel.UserWebAuthnCredential, error) {
	user, err := s.userDAO.GetUserByIDContext(ctx, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrUserNotFound
		}
		return nil, nil, err
	}
	rows, err := s.dao.ListByUserContext(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	creds := make([]webauthn.Credential, 0, len(rows))
	byID := make(map[string]localmodel.UserWebAuthnCredential, len(rows))
	for _, r := range rows {
		c, convErr := toWebAuthnCredential(r)
		if convErr != nil {
			continue
		}
		creds = append(creds, c)
		byID[r.CredentialID] = r
	}
	return &webAuthnUserAdapter{user: user, creds: creds}, byID, nil
}

// HasPasskeysContext reports whether userID has at least one registered Passkey
// while Passkey authentication is enabled.
func (s *WebAuthnService) HasPasskeysContext(ctx context.Context, userID uint) bool {
	if s == nil || userID == 0 || !s.IsEnabledContext(ctx) {
		return false
	}
	cnt, err := s.dao.CountByUserContext(ctx, userID)
	return err == nil && cnt > 0
}

// ---------- Management (Authenticated) ----------

func (s *WebAuthnService) ListPasskeysContext(ctx context.Context, userID uint) ([]PasskeyView, error) {
	rows, err := s.dao.ListByUserContext(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]PasskeyView, 0, len(rows))
	for _, r := range rows {
		out = append(out, toPasskeyView(r))
	}
	return out, nil
}

func (s *WebAuthnService) RenamePasskeyContext(ctx context.Context, userID, id uint, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 128 {
		return fmt.Errorf("%w: name must be 1-128 characters", ErrPasskeyValidation)
	}
	rows, err := s.dao.RenameContext(ctx, id, userID, name)
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrPasskeyNotFound
	}
	return nil
}

func (s *WebAuthnService) DeletePasskeyContext(ctx context.Context, userID, id uint) error {
	rows, err := s.dao.DeleteContext(ctx, id, userID)
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrPasskeyNotFound
	}
	return nil
}

// ---------- Registration Ceremony ----------

func (s *WebAuthnService) BeginRegistrationContext(ctx context.Context, userID, tenantID uint) (*PasskeyBeginRegisterResult, error) {
	wa, err := s.buildWebAuthn(ctx)
	if err != nil {
		return nil, err
	}
	adapter, _, err := s.loadUserAdapter(ctx, userID)
	if err != nil {
		return nil, err
	}
	if adapter.user.Status != 1 {
		return nil, ErrUserDisabled
	}

	excludes := make([]protocol.CredentialDescriptor, 0, len(adapter.creds))
	for _, c := range adapter.creds {
		excludes = append(excludes, c.Descriptor())
	}

	options, session, err := wa.BeginRegistration(
		adapter,
		webauthn.WithExclusions(excludes),
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementPreferred),
	)
	if err != nil {
		return nil, err
	}

	challengeID, err := s.storeCeremony(ctx, webAuthnCeremonyRecord{
		Kind:      ceremonyKindRegister,
		UserID:    userID,
		TenantID:  tenantID,
		Session:   *session,
		ExpiresAt: s.currentTime().Add(webAuthnCeremonyTTL).Unix(),
	})
	if err != nil {
		return nil, err
	}
	return &PasskeyBeginRegisterResult{
		ChallengeID: challengeID,
		Options:     options,
	}, nil
}

func (s *WebAuthnService) FinishRegistrationContext(ctx context.Context, userID, tenantID uint, challengeID, name string, rawCredential json.RawMessage) (*PasskeyView, error) {
	rec, err := s.consumeCeremony(ctx, challengeID, ceremonyKindRegister)
	if err != nil {
		return nil, err
	}
	if rec.UserID != userID {
		return nil, ErrPasskeyCeremonyInvalid
	}

	parsed, err := protocol.ParseCredentialCreationResponseBytes(rawCredential)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPasskeyVerificationError, err)
	}

	wa, err := s.buildWebAuthn(ctx)
	if err != nil {
		return nil, err
	}
	adapter, _, err := s.loadUserAdapter(ctx, userID)
	if err != nil {
		return nil, err
	}
	cred, err := wa.CreateCredential(adapter, rec.Session, parsed)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPasskeyVerificationError, err)
	}

	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		cleanName = "Passkey"
	}
	if len([]rune(cleanName)) > 128 {
		cleanName = string([]rune(cleanName)[:128])
	}
	transports := make([]string, 0, len(cred.Transport))
	for _, tr := range cred.Transport {
		transports = append(transports, string(tr))
	}
	transportsJSON, _ := json.Marshal(transports)
	if tenantID == 0 {
		tenantID = adapter.user.TenantID
	}
	if tenantID == 0 {
		tenantID = 1
	}

	row := &localmodel.UserWebAuthnCredential{
		TenantID:        tenantID,
		UserID:          userID,
		CredentialID:    encodeCredentialID(cred.ID),
		PublicKey:       cred.PublicKey,
		AttestationType: cred.AttestationType,
		AAGUID:          hex.EncodeToString(cred.Authenticator.AAGUID),
		SignCount:       cred.Authenticator.SignCount,
		CloneWarning:    false,
		Transports:      string(transportsJSON),
		BackupEligible:  cred.Flags.BackupEligible,
		BackupState:     cred.Flags.BackupState,
		Name:            cleanName,
	}
	if err := s.dao.CreateContext(ctx, row); err != nil {
		return nil, err
	}
	view := toPasskeyView(*row)
	return &view, nil
}

// ---------- Passwordless Login Ceremony ----------

// BeginLoginContext starts either a discoverable (usernameless) Passkey login when
// username is empty, or a targeted Passkey login for a specific (tenant, username).
func (s *WebAuthnService) BeginLoginContext(ctx context.Context, username, tenantCode string) (*PasskeyBeginLoginResult, error) {
	wa, err := s.buildWebAuthn(ctx)
	if err != nil {
		return nil, err
	}

	username = strings.TrimSpace(username)
	if username == "" {
		options, session, err := wa.BeginDiscoverableLogin(
			webauthn.WithUserVerification(protocol.VerificationPreferred),
		)
		if err != nil {
			return nil, err
		}
		challengeID, err := s.storeCeremony(ctx, webAuthnCeremonyRecord{
			Kind:      ceremonyKindLogin,
			Session:   *session,
			ExpiresAt: s.currentTime().Add(webAuthnCeremonyTTL).Unix(),
		})
		if err != nil {
			return nil, err
		}
		return &PasskeyBeginLoginResult{ChallengeID: challengeID, Options: options}, nil
	}

	tenantID := uint(1)
	if code := strings.TrimSpace(tenantCode); code != "" && code != "default" {
		t, tErr := s.userDAO.GetTenantByCodeContext(ctx, code)
		if tErr != nil || t == nil {
			return nil, ErrInvalidCredentials
		}
		tenantID = t.ID
	}
	user, err := s.userDAO.GetUserByTenantUsernameContext(ctx, tenantID, username)
	if err != nil {
		return nil, ErrInvalidCredentials
	}
	adapter, _, err := s.loadUserAdapter(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	if len(adapter.creds) == 0 {
		return nil, ErrPasskeyNoneRegistered
	}
	options, session, err := wa.BeginLogin(adapter, webauthn.WithUserVerification(protocol.VerificationPreferred))
	if err != nil {
		return nil, err
	}
	challengeID, err := s.storeCeremony(ctx, webAuthnCeremonyRecord{
		Kind:      ceremonyKindLogin,
		UserID:    user.ID,
		TenantID:  user.TenantID,
		Session:   *session,
		ExpiresAt: s.currentTime().Add(webAuthnCeremonyTTL).Unix(),
	})
	if err != nil {
		return nil, err
	}
	return &PasskeyBeginLoginResult{ChallengeID: challengeID, Options: options}, nil
}

// FinishLoginContext verifies the WebAuthn assertion, enforces SignCount clone detection,
// updates sign_count & last_used_at, checks account/tenant active status, and issues JWT+refresh tokens.
func (s *WebAuthnService) FinishLoginContext(ctx context.Context, challengeID string, rawCredential json.RawMessage) (*LoginResponse, *localmodel.UserWebAuthnCredential, error) {
	rec, err := s.consumeCeremony(ctx, challengeID, ceremonyKindLogin)
	if err != nil {
		return nil, nil, err
	}
	assertRes, err := s.verifyAssertion(ctx, rec, rawCredential)
	if err != nil {
		return nil, nil, err
	}

	loginResp, err := s.issuePasskeyLoginTokens(ctx, assertRes.User)
	if err != nil {
		return nil, nil, err
	}
	return loginResp, assertRes.Credential, nil
}

// ---------- Hardware 2FA Ceremony (Alternative to TOTP Code) ----------

func (s *WebAuthnService) Begin2FAContext(ctx context.Context, challengeToken string) (*PasskeyBeginLoginResult, error) {
	claims, err := jwt.ParseTOTPChallenge(strings.TrimSpace(challengeToken))
	if err != nil || claims == nil || claims.UserID == 0 {
		return nil, ErrTOTPChallengeInvalid
	}
	wa, err := s.buildWebAuthn(ctx)
	if err != nil {
		return nil, err
	}
	adapter, _, err := s.loadUserAdapter(ctx, claims.UserID)
	if err != nil {
		return nil, err
	}
	if adapter.user.Status != 1 {
		return nil, ErrUserDisabled
	}
	if len(adapter.creds) == 0 {
		return nil, ErrPasskeyNoneRegistered
	}

	options, session, err := wa.BeginLogin(adapter, webauthn.WithUserVerification(protocol.VerificationPreferred))
	if err != nil {
		return nil, err
	}
	ceremonyID, err := s.storeCeremony(ctx, webAuthnCeremonyRecord{
		Kind:           ceremonyKind2FA,
		UserID:         claims.UserID,
		TenantID:       claims.TenantID,
		ChallengeToken: strings.TrimSpace(challengeToken),
		Session:        *session,
		ExpiresAt:      s.currentTime().Add(webAuthnCeremonyTTL).Unix(),
	})
	if err != nil {
		return nil, err
	}
	return &PasskeyBeginLoginResult{ChallengeID: ceremonyID, Options: options}, nil
}

func (s *WebAuthnService) Finish2FAContext(ctx context.Context, ceremonyID string, rawCredential json.RawMessage) (*LoginResponse, *localmodel.UserWebAuthnCredential, error) {
	rec, err := s.consumeCeremony(ctx, ceremonyID, ceremonyKind2FA)
	if err != nil {
		return nil, nil, err
	}
	// Re-validate the original login 2FA challenge token hasn't expired.
	claims, err := jwt.ParseTOTPChallenge(rec.ChallengeToken)
	if err != nil || claims == nil || claims.UserID == 0 {
		return nil, nil, ErrTOTPChallengeInvalid
	}
	assertRes, err := s.verifyAssertion(ctx, rec, rawCredential)
	if err != nil {
		return nil, nil, err
	}
	if err := consumeTOTPChallengeContext(ctx, claims); err != nil {
		if errors.Is(err, jwt.ErrInvalidToken) || errors.Is(err, jwt.ErrExpiredToken) || errors.Is(err, jwt.ErrRevokedToken) {
			return nil, nil, ErrTOTPChallengeInvalid
		}
		return nil, nil, err
	}
	loginResp, err := s.issuePasskeyLoginTokens(ctx, assertRes.User)
	if err != nil {
		return nil, nil, err
	}
	return loginResp, assertRes.Credential, nil
}

// ---------- Step-Up Passkey Ceremony ----------

func (s *WebAuthnService) BeginStepUpContext(ctx context.Context, userID, tenantID uint, scope string) (*PasskeyBeginLoginResult, error) {
	wa, err := s.buildWebAuthn(ctx)
	if err != nil {
		return nil, err
	}
	adapter, _, err := s.loadUserAdapter(ctx, userID)
	if err != nil {
		return nil, err
	}
	if adapter.user.Status != 1 {
		return nil, ErrUserDisabled
	}
	if len(adapter.creds) == 0 {
		return nil, ErrPasskeyNoneRegistered
	}
	options, session, err := wa.BeginLogin(adapter, webauthn.WithUserVerification(protocol.VerificationPreferred))
	if err != nil {
		return nil, err
	}
	ceremonyID, err := s.storeCeremony(ctx, webAuthnCeremonyRecord{
		Kind:      ceremonyKindStepUp,
		UserID:    userID,
		TenantID:  tenantID,
		Scope:     scope,
		Session:   *session,
		ExpiresAt: s.currentTime().Add(webAuthnCeremonyTTL).Unix(),
	})
	if err != nil {
		return nil, err
	}
	return &PasskeyBeginLoginResult{ChallengeID: ceremonyID, Options: options}, nil
}

func (s *WebAuthnService) FinishStepUpContext(ctx context.Context, userID uint, ceremonyID string, rawCredential json.RawMessage) (*PasskeyAssertionResult, error) {
	rec, err := s.consumeCeremony(ctx, ceremonyID, ceremonyKindStepUp)
	if err != nil {
		return nil, err
	}
	if rec.UserID != userID {
		return nil, ErrPasskeyCeremonyInvalid
	}
	res, err := s.verifyAssertion(ctx, rec, rawCredential)
	if err != nil {
		return nil, err
	}
	res.Scope = rec.Scope
	return res, nil
}

// ---------- Core Assertion Verification + SignCount Clone Detection ----------

func (s *WebAuthnService) verifyAssertion(ctx context.Context, rec *webAuthnCeremonyRecord, rawCredential json.RawMessage) (*PasskeyAssertionResult, error) {
	parsed, err := protocol.ParseCredentialRequestResponseBytes(rawCredential)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPasskeyVerificationError, err)
	}
	wa, err := s.buildWebAuthn(ctx)
	if err != nil {
		return nil, err
	}

	var (
		validatedCred *webauthn.Credential
		storedRow     *localmodel.UserWebAuthnCredential
		actor         *model.User
	)

	if rec.UserID > 0 {
		adapter, byID, loadErr := s.loadUserAdapter(ctx, rec.UserID)
		if loadErr != nil {
			return nil, loadErr
		}
		validatedCred, err = wa.ValidateLogin(adapter, rec.Session, parsed)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrPasskeyVerificationError, err)
		}
		actor = adapter.user
		if row, ok := byID[encodeCredentialID(validatedCred.ID)]; ok {
			copyRow := row
			storedRow = &copyRow
		}
	} else {
		// Discoverable / usernameless passkey login.
		var resolvedAdapter *webAuthnUserAdapter
		var resolvedMap map[string]localmodel.UserWebAuthnCredential
		handler := func(rawID, userHandle []byte) (webauthn.User, error) {
			row, lookupErr := s.dao.GetByCredentialIDContext(ctx, encodeCredentialID(rawID))
			if lookupErr != nil {
				return nil, ErrPasskeyNotFound
			}
			if len(userHandle) > 0 && string(userHandle) != string(webAuthnUserHandle(row.UserID)) {
				return nil, ErrPasskeyVerificationError
			}
			adp, byID, loadErr := s.loadUserAdapter(ctx, row.UserID)
			if loadErr != nil {
				return nil, loadErr
			}
			resolvedAdapter = adp
			resolvedMap = byID
			return adp, nil
		}
		_, validatedCred, err = wa.ValidatePasskeyLogin(handler, rec.Session, parsed)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrPasskeyVerificationError, err)
		}
		if resolvedAdapter == nil {
			return nil, ErrPasskeyNotFound
		}
		actor = resolvedAdapter.user
		if row, ok := resolvedMap[encodeCredentialID(validatedCred.ID)]; ok {
			copyRow := row
			storedRow = &copyRow
		}
	}

	if actor == nil || storedRow == nil {
		return nil, ErrPasskeyNotFound
	}
	if actor.Status != 1 {
		return nil, ErrUserDisabled
	}

	// SignCount clone detection:
	// Synced passkeys may legitimately report signCount=0 on both stored and new values.
	// Any non-zero stored signCount that fails to advance (or triggers go-webauthn's CloneWarning)
	// indicates a cloned authenticator: flag in DB and reject immediately!
	isClone := validatedCred.Authenticator.CloneWarning ||
		(storedRow.SignCount > 0 && validatedCred.Authenticator.SignCount <= storedRow.SignCount)
	if isClone {
		_ = s.dao.MarkCloneWarningContext(ctx, storedRow.ID)
		return nil, &PasskeyCloneError{
			UserID:         actor.ID,
			CredentialID:   storedRow.ID,
			CredentialName: storedRow.Name,
			StoredCount:    storedRow.SignCount,
			ReceivedCount:  validatedCred.Authenticator.SignCount,
		}
	}

	now := s.currentTime()
	if err := s.dao.UpdateUsageContext(ctx, storedRow.ID, validatedCred.Authenticator.SignCount, validatedCred.Flags.BackupState, now); err != nil {
		return nil, err
	}
	storedRow.SignCount = validatedCred.Authenticator.SignCount
	storedRow.BackupState = validatedCred.Flags.BackupState
	storedRow.LastUsedAt = &now

	return &PasskeyAssertionResult{
		User:       actor,
		Credential: storedRow,
	}, nil
}

func (s *WebAuthnService) issuePasskeyLoginTokens(ctx context.Context, user *model.User) (*LoginResponse, error) {
	if user == nil {
		return nil, ErrUserNotFound
	}
	if user.Status != 1 {
		return nil, ErrUserDisabled
	}
	tenantID := user.TenantID
	if tenantID == 0 {
		tenantID = 1
	}
	if s.userDAO != nil {
		if t, tErr := s.userDAO.GetTenantByIDContext(ctx, tenantID); tErr == nil && t != nil && t.Status != 1 {
			return nil, ErrTenantDisabled
		}
	}
	ctx = sharedaudit.WithTenantID(sharedaudit.WithActor(ctx, "user", user.Username), tenantID)
	if withRoles, loadErr := s.userDAO.GetUserWithRolesAndPermissionsContext(ctx, user.ID); loadErr == nil {
		user = withRoles
	}
	accessToken, refreshToken, err := jwt.GenerateTokenWithTenantPlatformAndAccessTTL(
		user.ID, user.Username, tenantID, user.IsPlatformAdmin, 0,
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

// ---------- Ceremony Challenge Store (Redis + In-Memory Fallback) ----------

func (s *WebAuthnService) storeCeremony(ctx context.Context, rec webAuthnCeremonyRecord) (string, error) {
	id, err := randomBase64URL(24)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return "", err
	}
	if isUsableRedis(s.redis) {
		if err := s.redis.Set(ctx, webAuthnCeremonyKeyPrefix+id, string(raw), webAuthnCeremonyTTL).Err(); err == nil {
			return id, nil
		}
	}
	s.memMu.Lock()
	defer s.memMu.Unlock()
	if s.memCeremonies == nil {
		s.memCeremonies = make(map[string]memCeremonyEntry)
	}
	now := s.currentTime()
	for k, v := range s.memCeremonies {
		if now.After(v.expiresAt) {
			delete(s.memCeremonies, k)
		}
	}
	s.memCeremonies[id] = memCeremonyEntry{raw: string(raw), expiresAt: now.Add(webAuthnCeremonyTTL)}
	return id, nil
}

func (s *WebAuthnService) consumeCeremony(ctx context.Context, id, expectedKind string) (*webAuthnCeremonyRecord, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrPasskeyCeremonyInvalid
	}
	var raw string
	if isUsableRedis(s.redis) {
		if val, err := s.redis.GetDel(ctx, webAuthnCeremonyKeyPrefix+id).Result(); err == nil && val != "" {
			raw = val
		}
	}
	if raw == "" {
		s.memMu.Lock()
		entry, ok := s.memCeremonies[id]
		if ok {
			delete(s.memCeremonies, id)
		}
		s.memMu.Unlock()
		if !ok || s.currentTime().After(entry.expiresAt) {
			return nil, ErrPasskeyCeremonyInvalid
		}
		raw = entry.raw
	}
	var rec webAuthnCeremonyRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return nil, ErrPasskeyCeremonyInvalid
	}
	if rec.Kind != expectedKind {
		return nil, ErrPasskeyCeremonyInvalid
	}
	if rec.ExpiresAt > 0 && s.currentTime().Unix() > rec.ExpiresAt {
		return nil, ErrPasskeyCeremonyInvalid
	}
	return &rec, nil
}
