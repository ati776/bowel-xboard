//go:build builtin_tailscale

package core

// DisplayName is the core the app is running: the built-in Tailscale
// edition ships Smart Core in place of mihomo.
func DisplayName() string { return "Smart Core" }
