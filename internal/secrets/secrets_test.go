package secrets

import (
	"strings"
	"testing"
)

func TestEncryptDecryptRoundTripAndIdempotency(t *testing.T) {
	Init(t.TempDir())

	raw := "sk-live-super-secret-value-1234567890"
	enc, err := Encrypt(raw)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	if !IsEncrypted(enc) {
		t.Fatalf("expected encrypted envelope prefix, got %q", enc)
	}
	if strings.Contains(enc, raw) {
		t.Fatalf("encrypted value must not contain plaintext")
	}

	// Idempotent re-encryption
	enc2, err := Encrypt(enc)
	if err != nil || enc2 != enc {
		t.Fatalf("expected Encrypt to be idempotent, got %q err=%v", enc2, err)
	}

	dec, err := Decrypt(enc)
	if err != nil || dec != raw {
		t.Fatalf("Decrypt mismatch: got %q err=%v", dec, err)
	}

	// Legacy plaintext passthrough
	legacy, err := Decrypt("sk-legacy-plaintext")
	if err != nil || legacy != "sk-legacy-plaintext" {
		t.Fatalf("expected legacy plaintext passthrough, got %q err=%v", legacy, err)
	}

	// Empty passthrough
	if e, err := Encrypt(""); err != nil || e != "" {
		t.Fatalf("expected empty encrypt passthrough, got %q err=%v", e, err)
	}

	// Explicit AES-GCM round-trip (verifies Linux/macOS path on Windows too)
	aesEnc, err := sealAESGCM(raw)
	if err != nil || !strings.HasPrefix(aesEnc, prefixAESGCM) {
		t.Fatalf("sealAESGCM failed: %q err=%v", aesEnc, err)
	}
	aesDec, err := Decrypt(aesEnc)
	if err != nil || aesDec != raw {
		t.Fatalf("Decrypt(aesgcm) mismatch: got %q err=%v", aesDec, err)
	}
}
