//go:build !windows

package secrets

import "errors"

func sealPlatform(plaintext string) (string, error) {
	return sealAESGCM(plaintext)
}

func openDPAPI(_ string) (string, error) {
	return "", errors.New("Windows DPAPI secrets cannot be decrypted on this operating system; please re-enter the key")
}
