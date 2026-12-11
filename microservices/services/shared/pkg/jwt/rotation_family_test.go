package jwt

import (
	"context"
	"errors"
	"testing"
)

func TestMultiSecretRotationValidatesPreviousAndRejectsUnknown(t *testing.T) {
	setupJWTTestRedis(t)
	restore := SetConfig(JWTConfig{
		Secret:               "old-signing-secret-at-least-32-chars!!",
		Issuer:               "unit-test",
		AccessTokenExpire:    3600,
		RefreshTokenExpire:   7200,
		RefreshTokenRotation: true,
	})
	t.Cleanup(restore)

	oldAccess, oldRefresh, err := GenerateTokenWithTenantPlatformAndAccessTTL(7, "alice", 2, true, 0)
	if err != nil {
		t.Fatalf("GenerateToken with old secret: %v", err)
	}

	// Rotate to a new primary secret while retaining the previous secret for verification.
	SetConfig(JWTConfig{
		Secret:               "new-signing-secret-at-least-32-chars!!",
		PreviousSecrets:      []string{"old-signing-secret-at-least-32-chars!!"},
		Issuer:               "unit-test",
		AccessTokenExpire:    3600,
		RefreshTokenExpire:   7200,
		RefreshTokenRotation: true,
	})

	claims, err := ParseTokenContext(context.Background(), oldAccess)
	if err != nil {
		t.Fatalf("expected old access token to verify via PreviousSecrets, got %v", err)
	}
	if claims.UserID != 7 || claims.TenantID != 2 || !claims.PlatformAdmin {
		t.Fatalf("unexpected claims from previous secret: %+v", claims)
	}

	// Refreshing an old-secret refresh token mints new tokens signed with the new primary secret.
	newAccess, newRefresh, err := RefreshTokenContext(context.Background(), oldRefresh)
	if err != nil {
		t.Fatalf("expected refresh with previous secret to succeed, got %v", err)
	}

	// Dropping the old secret immediately invalidates the old access token while keeping the rotated pair valid.
	SetConfig(JWTConfig{
		Secret:               "new-signing-secret-at-least-32-chars!!",
		Issuer:               "unit-test",
		AccessTokenExpire:    3600,
		RefreshTokenExpire:   7200,
		RefreshTokenRotation: true,
	})
	if _, err := ParseTokenContext(context.Background(), oldAccess); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected old access token to fail once removed from PreviousSecrets, got %v", err)
	}
	if _, err := ParseTokenContext(context.Background(), newAccess); err != nil {
		t.Fatalf("expected rotated access token to remain valid with new secret, got %v", err)
	}
	if _, err := ParseRefreshClaimsContext(context.Background(), newRefresh); err != nil {
		t.Fatalf("expected rotated refresh token to remain valid with new secret, got %v", err)
	}
}

func TestRefreshTokenReplayRevokesEntireFamily(t *testing.T) {
	setupJWTTestRedis(t)
	setJWTTestConfig(t)

	ctx := context.Background()
	access1, refresh1, err := GenerateToken(42, "bob")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	c1, err := ParseTokenContext(ctx, access1)
	if err != nil {
		t.Fatalf("parse access1: %v", err)
	}
	if c1.FamilyID == "" {
		t.Fatal("expected generated access token to carry non-empty FamilyID")
	}

	// Legitimate rotation: refresh1 -> (access2, refresh2) within the same family.
	access2, refresh2, err := RefreshTokenContext(ctx, refresh1)
	if err != nil {
		t.Fatalf("first RefreshToken: %v", err)
	}
	c2, err := ParseTokenContext(ctx, access2)
	if err != nil {
		t.Fatalf("parse access2: %v", err)
	}
	if c2.FamilyID != c1.FamilyID {
		t.Fatalf("rotated access token family = %q, want %q", c2.FamilyID, c1.FamilyID)
	}

	// Replay attack: stolen refresh1 is presented again after rotation.
	if _, _, err := RefreshTokenContext(ctx, refresh1); !errors.Is(err, ErrRevokedToken) {
		t.Fatalf("replay of rotated refresh1 error = %v, want ErrRevokedToken", err)
	}

	// Entire family must now be revoked: both access2 and refresh2 are rejected.
	if _, err := ParseTokenContext(ctx, access2); !errors.Is(err, ErrRevokedToken) {
		t.Fatalf("access2 after family replay error = %v, want ErrRevokedToken", err)
	}
	if _, _, err := RefreshTokenContext(ctx, refresh2); !errors.Is(err, ErrRevokedToken) {
		t.Fatalf("refresh2 after family replay error = %v, want ErrRevokedToken", err)
	}
}

func TestRevokeRefreshFamilyOnReplayContextAndParsePreviousSecrets(t *testing.T) {
	setupJWTTestRedis(t)
	setJWTTestConfig(t)

	if got := ParsePreviousSecrets(" sec1 , , sec2 ,sec3 "); len(got) != 3 || got[0] != "sec1" || got[1] != "sec2" || got[2] != "sec3" {
		t.Fatalf("ParsePreviousSecrets = %#v, want [sec1 sec2 sec3]", got)
	}

	ctx := context.Background()
	_, refresh1, err := GenerateToken(55, "carol")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	access2, refresh2, err := RefreshTokenContext(ctx, refresh1)
	if err != nil {
		t.Fatalf("RefreshTokenContext: %v", err)
	}

	// Simulate HTTP RefreshToken handler path: ParseRefreshClaimsContext fails with ErrRevokedToken,
	// then RevokeRefreshFamilyOnReplayContext detects the replay and kills the entire family.
	if _, err := ParseRefreshClaimsContext(ctx, refresh1); !errors.Is(err, ErrRevokedToken) {
		t.Fatalf("ParseRefreshClaimsContext(refresh1) = %v, want ErrRevokedToken", err)
	}
	replayedClaims, replayed := RevokeRefreshFamilyOnReplayContext(ctx, refresh1)
	if !replayed || replayedClaims == nil || replayedClaims.UserID != 55 {
		t.Fatalf("RevokeRefreshFamilyOnReplayContext = (%+v, %v), want replayed=true userID=55", replayedClaims, replayed)
	}
	if _, err := ParseTokenContext(ctx, access2); !errors.Is(err, ErrRevokedToken) {
		t.Fatalf("access2 must be revoked after replay detection, got %v", err)
	}
	if _, err := ParseRefreshClaimsContext(ctx, refresh2); !errors.Is(err, ErrRevokedToken) {
		t.Fatalf("refresh2 must be revoked after replay detection, got %v", err)
	}
}
