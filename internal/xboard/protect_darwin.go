//go:build darwin && !ios

package xboard

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Use Security.framework directly so CGO-disabled builds need no helper process.
type passwordKeychain struct {
	find func(uintptr, uint32, string, uint32, string, *uint32, **byte, uintptr) int32
	add  func(uintptr, uint32, string, uint32, string, uint32, *byte, uintptr) int32
	free func(uintptr, *byte) int32
}

var loadPasswordKeychain = sync.OnceValues(func() (*passwordKeychain, error) {
	h, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	var kc passwordKeychain
	for name, fn := range map[string]any{
		"SecKeychainFindGenericPassword": &kc.find,
		"SecKeychainAddGenericPassword":  &kc.add,
		"SecKeychainItemFreeContent":     &kc.free,
	} {
		addr, err := purego.Dlsym(h, name)
		if err != nil {
			return nil, err
		}
		purego.RegisterFunc(fn, addr)
	}
	return &kc, nil
})

func passwordCipher(create bool) (cipher.AEAD, error) {
	const (
		service   = "com.dashuiniu.Pro.xboard"
		account   = "password-key-v1"
		notFound  = -25300
		duplicate = -25299
	)
	kc, err := loadPasswordKeychain()
	if err != nil {
		return nil, err
	}
	var key [32]byte
	defer clear(key[:])
	var n uint32
	var p *byte
	status := kc.find(0, uint32(len(service)), service, uint32(len(account)), account, &n, &p, 0)
	if status == notFound && create {
		if _, err := rand.Read(key[:]); err != nil {
			return nil, err
		}
		status = kc.add(0, uint32(len(service)), service, uint32(len(account)), account, uint32(len(key)), &key[0], 0)
		if status == duplicate {
			// Another writer won first use. Never replace its key.
			return passwordCipher(false)
		}
	} else if status == 0 {
		defer kc.free(0, p)
		if n != uint32(len(key)) || p == nil {
			return nil, errors.New("invalid Keychain password key")
		}
		copy(key[:], unsafe.Slice(p, n))
	}
	if status != 0 {
		return nil, fmt.Errorf("password Keychain status %d", status)
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func sealPassword(data []byte) ([]byte, error) {
	aead, err := passwordCipher(true)
	if err != nil {
		return nil, err
	}
	return aead.Seal(nil, nil, data, nil), nil
}

func openPassword(blob []byte) ([]byte, error) {
	aead, err := passwordCipher(false)
	if err != nil {
		return nil, err
	}
	return aead.Open(nil, nil, blob, nil)
}
