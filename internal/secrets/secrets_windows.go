//go:build windows

package secrets

import (
	"encoding/base64"
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modCrypt32             = windows.NewLazySystemDLL("crypt32.dll")
	modKernel32            = windows.NewLazySystemDLL("kernel32.dll")
	procCryptProtectData   = modCrypt32.NewProc("CryptProtectData")
	procCryptUnprotectData = modCrypt32.NewProc("CryptUnprotectData")
	procLocalFree          = modKernel32.NewProc("LocalFree")
)

const cryptprotectUIForbidden = 0x1

type dataBlob struct {
	cbData uint32
	pbData *byte
}

func sealPlatform(plaintext string) (string, error) {
	inBytes := []byte(plaintext)
	inBlob := dataBlob{
		cbData: uint32(len(inBytes)),
		pbData: &inBytes[0],
	}
	var outBlob dataBlob
	r1, _, callErr := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0,
		0,
		0,
		0,
		cryptprotectUIForbidden,
		uintptr(unsafe.Pointer(&outBlob)),
	)
	runtime.KeepAlive(inBytes)
	if r1 == 0 {
		return "", fmt.Errorf("DPAPI CryptProtectData failed: %w", callErr)
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))

	cipherBytes := make([]byte, outBlob.cbData)
	copy(cipherBytes, unsafe.Slice(outBlob.pbData, outBlob.cbData))
	return prefixDPAPI + base64.StdEncoding.EncodeToString(cipherBytes), nil
}

func openDPAPI(b64 string) (string, error) {
	cipherBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return "", fmt.Errorf("decode DPAPI secret: %w", err)
	}
	if len(cipherBytes) == 0 {
		return "", nil
	}
	inBlob := dataBlob{
		cbData: uint32(len(cipherBytes)),
		pbData: &cipherBytes[0],
	}
	var outBlob dataBlob
	r1, _, callErr := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0,
		0,
		0,
		0,
		cryptprotectUIForbidden,
		uintptr(unsafe.Pointer(&outBlob)),
	)
	runtime.KeepAlive(cipherBytes)
	if r1 == 0 {
		return "", fmt.Errorf("DPAPI CryptUnprotectData failed: %w", callErr)
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))

	plain := make([]byte, outBlob.cbData)
	copy(plain, unsafe.Slice(outBlob.pbData, outBlob.cbData))
	return string(plain), nil
}
