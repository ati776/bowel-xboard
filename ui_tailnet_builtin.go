//go:build builtin_tailscale

package main

// canTailnet is true in the separate built-in Tailscale edition: the
// desktop app offers the node as the Tailscale tab after 路由组. A
// variable for the tests.
var canTailnet = true

// tailnetHostname names the desktop app on the tailnet when the user
// hasn't. It is not the phone's default, so a phone and a computer on one
// tailnet do not fight over the name.
const tailnetHostname = "bowel-desktop"

// builtinCustomCore is true in this edition: the bundled core carries the
// built-in Tailscale fixes and the client status API, so an official core
// downloaded later must not replace it.
const builtinCustomCore = true

// builtinTailscaleEdition is true for the separate built-in Tailscale
// edition, which has its own Windows download in the panel.
const builtinTailscaleEdition = true
