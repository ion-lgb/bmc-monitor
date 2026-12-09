package crypto

import (
	"strings"
	"testing"
)

func TestCipherRoundTrip(t *testing.T) {
	c, err := NewCipher("super-secret-master-key-for-testing-32bytes", 1)
	if err != nil {
		t.Fatalf("NewCipher error: %v", err)
	}

	secret := "P@ssw0rd!中文#123"
	enc1, err := c.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt error: %v", err)
	}
	enc2, err := c.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt #2 error: %v", err)
	}
	if !strings.HasPrefix(enc1, "v1:") {
		t.Fatalf("expected v1 prefix, got %q", enc1)
	}
	if enc1 == enc2 {
		t.Fatalf("random nonce should produce distinct ciphertexts")
	}

	dec, err := c.Decrypt(enc1)
	if err != nil {
		t.Fatalf("Decrypt error: %v", err)
	}
	if dec != secret {
		t.Fatalf("got %q, want %q", dec, secret)
	}
}

func TestCipherWrongKeyAndTamper(t *testing.T) {
	c1, _ := NewCipher("key-one", 1)
	c2, _ := NewCipher("key-two", 1)

	enc, err := c1.Encrypt("bmc-admin-pass")
	if err != nil {
		t.Fatalf("Encrypt error: %v", err)
	}
	if _, err := c2.Decrypt(enc); err == nil {
		t.Fatalf("expected decrypt failure with wrong key")
	}
	if _, err := c1.Decrypt(enc + "x"); err == nil {
		t.Fatalf("expected decrypt failure on tampered ciphertext")
	}
	if _, err := NewCipher("   ", 1); err == nil {
		t.Fatalf("expected error on empty master key")
	}
}
