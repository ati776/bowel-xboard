package main

// 设置 › Tailscale's controls outside the phone page: the desktop settings
// window uses its own buttons and asks before logging out in place, since
// it has no sliding action sheet to open.

import (
	"github.com/egoist/mygo/ui"
)

// tailnetPhoneUI reports whether the page is drawn in the phone layout:
// every Android build, and the phone page of the desktop app. It is a
// layout choice, as optToggle's, so an untracked read of the window size:
// the view is made again when the window changes size.
func tailnetPhoneUI() bool { return onAndroid || ui.Untrack(onPhone) }

// tailnetBtn is phoneBtn on the phone page and a settings-pane button at
// desktop width.
func tailnetBtn(p *pal, label string, primary bool) ui.Element {
	if tailnetPhoneUI() {
		return phoneBtn(p, label, primary)
	}
	k := ctlPlain
	if primary {
		k = ctlPrimary
	}
	return button(p, label, k, ctlM)
}
