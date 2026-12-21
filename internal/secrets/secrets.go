package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	prefixDPAPI  = "enc:dpapi:"
	prefixAESGCM = "enc:aesgcm:"
)

var (
	mu      sync.RWMutex
	homeDir string
)

// Init sets the Tiamat home directory used for non-Windows local master key storage (~/.tiamat/.master.key).
// On Windows, DPAPI uses the OS user credentials directly and does not require a key file.
func Init(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	mu.Lock()
	homeDir = dir
	mu.Unlock()
}

// IsEncrypted reports whether v already carries a Tiamat encrypted secret envelope.
func IsEncrypted(v string) bool {
	return strings.HasPrefix(v, prefixDPAPI) || strings.HasPrefix(v, prefixAESGCM)
}

// Encrypt protects a non-empty plaintext secret at rest.
// Empty strings and already-encrypted envelopes are returned unchanged.
func Encrypt(plaintext string) (string, error) {
	if plaintext == "" || IsEncrypted(plaintext) {
		return plaintext, nil
	}
	return sealPlatform(plaintext)
}

// Decrypt unwraps an encrypted secret envelope back to plaintext.
// Plaintext legacy values without an enc: prefix are returned as-is for seamless migration.
func Decrypt(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	switch {
	case strings.HasPrefix(value, prefixDPAPI):
		return openDPAPI(strings.TrimPrefix(value, prefixDPAPI))
	case strings.HasPrefix(value, prefixAESGCM):
		return openAESGCM(strings.TrimPrefix(value, prefixAESGCM))
	default:
		return value, nil
	}
}

func resolveMasterKey() ([]byte, error) {
	if envKey := strings.TrimSpace(os.Getenv("TIAMAT_MASTER_KEY")); envKey != "" {
		if raw, err := hex.DecodeString(envKey); err == nil && len(raw) == 32 {
			return raw, nil
		}
		if raw, err := base64.StdEncoding.DecodeString(envKey); err == nil && len(raw) == 32 {
			return raw, nil
		}
		return nil, errors.New("TIAMAT_MASTER_KEY must be 32 bytes encoded as hex or base64")
	}

	mu.RLock()
	dir := homeDir
	mu.RUnlock()
	if dir == "" {
		if h, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(h, ".tiamat")
		} else {
			return nil, fmt.Errorf("cannot locate master key directory: %w", err)
		}
	}

	keyPath := filepath.Join(dir, ".master.key")
	if data, err := os.ReadFile(keyPath); err == nil {
		raw, decErr := hex.DecodeString(strings.TrimSpace(string(data)))
		if decErr != nil || len(raw) != 32 {
			return nil, fmt.Errorf("corrupted master key file %s", keyPath)
		}
		return raw, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(keyPath, []byte(hex.EncodeToString(key)+"\n"), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func sealAESGCM(plaintext string) (string, error) {
	key, err := resolveMasterKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return prefixAESGCM + base64.StdEncoding.EncodeToString(sealed), nil
}

func openAESGCM(b64 string) (string, error) {
	key, err := resolveMasterKey()
	if err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return "", fmt.Errorf("decode encrypted secret: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return "", errors.New("encrypted secret payload too short")
	}
	plain, err := gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("decrypt secret: %w", err)
	}
	return string(plain), nil
}
