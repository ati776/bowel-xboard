package main

// PasswordInput is the one password field used across the app: login,
// registration, password reset, settings and import dialogs. The value is
// masked by default; the eye button at the right toggles between bullets
// and plain text without losing the value, the focus or the caret.

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/oboo/moho/internal/i18n"
)

const (
	passwordFieldH    = float32(48)
	passwordFieldR    = float32(10)
	passwordEyeHit    = float32(44)
	passwordEyeGlyph  = float32(20)
	passwordPlacehold = ""
)

type passwordInputOpts struct {
	key         string
	label       string
	placeholder string
	// placeholderFunc follows the placeholder's text, as optText's hint.
	placeholderFunc func() string
	// show is the optional owner of the password's visibility, for forms
	// that reset it when they switch mode. A nil show is made here.
	show         *ui.Signal[bool]
	autoFocus    bool
	onChange     func()
	onSubmit     func()
	onFocusLeave func()
}

type passwordInputView struct {
	root  ui.Element // the field frame, including the eye button
	input ui.Element // the bare text input inside it
	show  *ui.Signal[bool]
}

// passwordInputRadius keeps a skin's rounding within the 8–12 range the
// password field calls for.
func passwordInputRadius(p *pal) float32 {
	r := p.r(passwordFieldR)
	if r < 8 {
		r = 8
	}
	if r > 12 {
		r = 12
	}
	return r
}

// newPasswordInput makes a password field bound to sig. The input is made
// inside the frame's own children, so its text and the eye button share
// the frame; the input's Password binding follows show, so toggling only
// changes how the same text node is drawn.
func newPasswordInput(sig *ui.Signal[string], p *pal, opts passwordInputOpts) passwordInputView {
	show := opts.show
	if show == nil {
		show = ui.NewSignal(false)
	}
	boxKey := opts.key + "-box"
	if opts.key == "" {
		boxKey = "password-box"
	}
	box := ui.Box().Key(boxKey)
	var input ui.Element
	box.Children(func() {
		ti := ui.TextInput(sig)
		if opts.placeholderFunc != nil {
			ti.Placeholder(opts.placeholderFunc)
		} else if opts.placeholder != "" {
			ti.Placeholder(opts.placeholder)
		}
		ti.Password(func() bool { return !show.Get() })
		if opts.onChange != nil {
			ti.OnChange(opts.onChange)
		}
		if opts.onSubmit != nil {
			ti.OnSubmit(opts.onSubmit)
		}
		el := ti.Element
		if opts.onFocusLeave != nil {
			el = el.OnFocusLeave(opts.onFocusLeave)
		}
		if opts.key != "" {
			el = el.Key(opts.key)
		}
		if opts.label != "" {
			el = el.Label(opts.label)
		}
		if opts.autoFocus {
			el = el.AutoFocus()
		}
		input = el
		ctlBareInput(el)

		eyeKey := opts.key + "-eye"
		if opts.key == "" {
			eyeKey = "password-eye"
		}
		ui.DynamicOn(show.Get, func(shown bool) {
			tip := i18n.T("显示密码", "Show password")
			glyph := eyeIcon
			if shown {
				tip = i18n.T("隐藏密码", "Hide password")
				glyph = eyeOffIcon
			}
			b := ui.ButtonBase().Key(eyeKey).Label(tip).Tooltip(tip).OnClick(func() {
				show.Set(!shown)
				// KeepFocus above already leaves the focus in the input
				// when it had it; if the eye was pressed before the field
				// was focused, move the focus there without touching its
				// value or caret.
				if !input.Focused() {
					input.Focus()
				}
			})
			b.KeepFocus()
			b.Style(style.Width(passwordEyeHit), style.Height(passwordEyeHit), style.NoShrink(true), style.Padding(0),
				style.Radius(p.r(radiusPill)), style.Justify(style.Center), style.Align(style.Center),
				style.Cursor(style.CursorPointer), style.Background(style.Transparent),
				style.Hover(style.Background(p.hover)), style.Pressed(style.Background(p.hair2)))
			b.Children(func() {
				ui.Icon(glyph).Style(style.Width(passwordEyeGlyph), style.Height(passwordEyeGlyph), style.NoShrink(true),
					style.TextColor(p.mute)).AccessHidden(true)
			})
		})
	})
	root := ctlFieldBox(box, p, passwordFieldH).Style(
		style.Height(passwordFieldH),
		style.Radius(passwordInputRadius(p)),
	)
	return passwordInputView{root: root, input: input, show: show}
}
