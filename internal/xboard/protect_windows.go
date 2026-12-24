package xboard

import (
	"errors"
	"math"
	"unsafe"

	"golang.org/x/sys/windows"
)

func sealPassword(data []byte) ([]byte, error) { return dpapiPassword(data, false) }
func openPassword(blob []byte) ([]byte, error) { return dpapiPassword(blob, true) }

func dpapiPassword(data []byte, decrypt bool) ([]byte, error) {
	if len(data) == 0 || uint64(len(data)) > math.MaxUint32 {
		return nil, errors.New("invalid DPAPI input size")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	// Bind this format to XBoard, not other DPAPI blobs in the same profile.
	context := []byte(passwordPrefix)
	entropy := windows.DataBlob{Size: uint32(len(context)), Data: &context[0]}
	var out windows.DataBlob
	var err error
	if decrypt {
		err = windows.CryptUnprotectData(&in, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptProtectData(&in, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	buf := unsafe.Slice(out.Data, out.Size)
	defer clear(buf)
	return append([]byte(nil), buf...), nil
}
