//go:build !builtin_tailscale

package core

// DisplayName is the core the app is running.
func DisplayName() string { return "mihomo" }
