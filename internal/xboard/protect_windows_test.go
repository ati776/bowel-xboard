package xboard

import (
	"encoding/base64"
	"testing"
)

func TestPasswordDPAPI(t *testing.T) {
	const sample = " synthetic\x00测试 "
	sealed, err := protectPassword(sample)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := unprotectPassword(sealed); err != nil || got != sample {
		t.Fatal("DPAPI round trip failed", err)
	}
	blob, err := base64.RawStdEncoding.DecodeString(sealed[len(passwordPrefix):])
	if err != nil {
		t.Fatal(err)
	}
	blob[len(blob)-1] ^= 1
	for _, invalid := range []string{sample, "", passwordPrefix + base64.RawStdEncoding.EncodeToString(blob)} {
		if got, err := unprotectPassword(invalid); err == nil || got != "" {
			t.Fatal("accepted invalid password data")
		}
	}
}
