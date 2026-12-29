//go:build !builtin_tailscale

package main

// canTailnet is whether the node is the app's to run: Android alone in the
// standard build. A variable for the tests.
var canTailnet = onAndroid

// tailnetHostname names the phone on the tailnet when the user hasn't: Go
// on Android can't read the name the phone was given. The Flutter app's.
const tailnetHostname = "bowel-android"

// builtinCustomCore is false outside the built-in Tailscale edition.
const builtinCustomCore = false

// builtinTailscaleEdition is false outside the built-in Tailscale edition.
const builtinTailscaleEdition = false
