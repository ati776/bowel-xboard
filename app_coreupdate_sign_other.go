//go:build !darwin || ios

package main

// signDownloadedCore has nothing to do outside macOS: the downloads are
// unsigned or linker-signed, and Windows and Linux run them as they are.
func signDownloadedCore(string) error { return nil }
