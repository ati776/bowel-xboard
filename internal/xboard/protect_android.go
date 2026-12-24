package xboard

import (
	"sync"

	"github.com/oboo/moho/internal/droidvpn"
)

var passwordVault = sync.OnceValues(droidvpn.NewPasswordVault)

func sealPassword(data []byte) ([]byte, error) {
	vault, err := passwordVault()
	if err != nil {
		return nil, err
	}
	return vault.Seal(data)
}

func openPassword(blob []byte) ([]byte, error) {
	vault, err := passwordVault()
	if err != nil {
		return nil, err
	}
	return vault.Open(blob)
}
