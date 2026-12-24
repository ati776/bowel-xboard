//go:build !windows && !android && (!darwin || ios)

package xboard

import "errors"

func sealPassword([]byte) ([]byte, error) { return nil, errors.ErrUnsupported }
func openPassword([]byte) ([]byte, error) { return nil, errors.ErrUnsupported }
