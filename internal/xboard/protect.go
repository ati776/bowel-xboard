package xboard

import (
	"encoding/base64"
	"errors"
	"strings"
)

const passwordPrefix = "xboard:v1:"

func protectPassword(plain string) (string, error) {
	if plain == "" {
		return "", errors.New("empty password")
	}
	data := []byte(plain)
	defer clear(data)
	blob, err := sealPassword(data)
	if err != nil {
		return "", err
	}
	if len(blob) == 0 {
		return "", errors.New("empty protected password")
	}
	return passwordPrefix + base64.RawStdEncoding.EncodeToString(blob), nil
}

func unprotectPassword(sealed string) (string, error) {
	s, ok := strings.CutPrefix(sealed, passwordPrefix)
	if !ok || s == "" || strings.ContainsAny(s, "\r\n") {
		return "", errors.New("invalid protected password")
	}
	blob, err := base64.RawStdEncoding.Strict().DecodeString(s)
	if err != nil {
		return "", err
	}
	data, err := openPassword(blob)
	defer clear(data)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
