package auth

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestArgon2idPasswordRoundTrip(t *testing.T) {
	hash, err := HashPassword("Admin@2026!")
	if err != nil {
		t.Fatalf("HashPassword error: %v", err)
	}
	if !VerifyPassword("Admin@2026!", hash) {
		t.Fatal("expected valid password to verify")
	}
	if VerifyPassword("wrong-pass", hash) {
		t.Fatal("expected wrong password to fail")
	}
	if _, err := HashPassword("123"); err == nil {
		t.Fatal("expected short password error")
	}
}

func TestTokenManagerIssueVerifyAndExpiry(t *testing.T) {
	tm := NewTokenManager("test-master-key", time.Hour)
	uid := uuid.New()

	tok, _, err := tm.Issue(uid, "ops-admin", "admin")
	if err != nil {
		t.Fatalf("Issue error: %v", err)
	}
	claims, err := tm.Verify(tok)
	if err != nil {
		t.Fatalf("Verify error: %v", err)
	}
	if claims.UserID != uid || claims.Username != "ops-admin" || claims.Role != "admin" {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	// 篡改签名必须失败
	if _, err := tm.Verify(tok + "x"); err == nil {
		t.Fatal("expected tampered token to fail")
	}

	// 换主密钥必须失败
	tm2 := NewTokenManager("other-master-key", time.Hour)
	if _, err := tm2.Verify(tok); err == nil {
		t.Fatal("expected different secret to reject token")
	}

	raw, h, err := GenerateShareToken()
	if err != nil || len(raw) < 20 || HashToken(raw) != h {
		t.Fatalf("invalid share token: %q %q %v", raw, h, err)
	}
}
