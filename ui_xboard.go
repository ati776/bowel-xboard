package main

// The Xboard screens: the first run's account form (instead of a
// subscription link), and the account dialog on the Providers page for
// signing in, refreshing and signing out once there are providers.

import (
	"context"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/oboo/moho/internal/i18n"
	"github.com/oboo/moho/internal/xboard"
)

const (
	xbModeLogin    = "login"
	xbModeRegister = "register"
	xbModeForget   = "forget"
)

type xboardUI struct {
	// panel, email and password are the form's fields, kept across the
	// first run and the account dialog.
	panel, email, password *ui.Signal[string]
	// saveLogin remembers the account and password for the next sign-in.
	saveLogin *ui.Signal[bool]
	// showPassword, showRegPassword and showForgetPassword reveal the
	// password fields while the eye is on.
	showPassword, showRegPassword, showForgetPassword *ui.Signal[bool]
	// quip indexes the short proverb or joke shown while a sign-in waits
	// for a slow subscription fetch; quipGen retires old timers.
	quip    *ui.Signal[int]
	quipGen int
	// mode is the form shown: login, register or forget.
	mode *ui.Signal[string]
	// sending is a verification code request running.
	sending *ui.Signal[bool]
	// regEmail, regCode, regPassword and regInvite are the registration form.
	regEmail, regCode, regPassword, regInvite *ui.Signal[string]
	// forgetEmail, forgetCode and forgetPassword are the password reset form.
	forgetEmail, forgetCode, forgetPassword *ui.Signal[string]
	// busy: a sign-in or refresh runs.
	busy *ui.Signal[bool]
	// gen invalidates callbacks from operations started before a sign-out.
	gen atomic.Int64
	// err is why the form's last action failed.
	err *ui.Signal[string]
	// manual: the first run shows the add card instead of the account form.
	manual *ui.Signal[bool]
	// dlg is the Providers page's account dialog.
	dlg *ui.Signal[bool]
	// has and acct are the signed-in account, followed by the dialog.
	has     *ui.Signal[bool]
	acct    *ui.Signal[xboard.Account]
	lastErr *ui.Signal[string] // why the last refresh failed
	// relogin: the account just signed out, so the setup screen is showing
	// the login form again and must not be left by its takeover watcher.
	relogin *ui.Signal[bool]
}

func newXboardUI(a *App) *xboardUI {
	x := &xboardUI{
		panel:              ui.NewSignal(xboardDefaultPanel),
		email:              ui.NewSignal(""),
		password:           ui.NewSignal(""),
		saveLogin:          ui.NewSignal(true),
		showPassword:       ui.NewSignal(false),
		showRegPassword:    ui.NewSignal(false),
		showForgetPassword: ui.NewSignal(false),
		quip:               ui.NewSignal(0),
		mode:               ui.NewSignal(xbModeLogin),
		sending:            ui.NewSignal(false),
		regEmail:           ui.NewSignal(""),
		regCode:            ui.NewSignal(""),
		regPassword:        ui.NewSignal(""),
		regInvite:          ui.NewSignal(""),
		forgetEmail:        ui.NewSignal(""),
		forgetCode:         ui.NewSignal(""),
		forgetPassword:     ui.NewSignal(""),
		busy:               ui.NewSignal(false),
		err:                ui.NewSignal(""),
		manual:             ui.NewSignal(false),
		dlg:                ui.NewSignal(false),
		has:                ui.NewSignal(false),
		acct:               ui.NewSignal(xboard.Account{}),
		lastErr:            ui.NewSignal(""),
		relogin:            ui.NewSignal(false),
	}
	if a != nil {
		if pref, ok := a.xboardSavedLogin(); ok {
			x.saveLogin.Set(pref.Save)
			if pref.Save {
				if pref.PanelURL != "" {
					x.panel.Set(pref.PanelURL)
				}
				x.email.Set(pref.Email)
				x.password.Set(pref.Password)
			}
		}
		if acct, ok := a.xboardAccount(); ok {
			x.fill(acct)
			x.has.Set(true)
			x.acct.Set(acct)
			x.lastErr.Set(a.xboardLastErr())
		}
	}
	return x
}

// fill puts an account's fields in the form.
func (x *xboardUI) fill(acct xboard.Account) {
	if acct.PanelURL != "" {
		x.panel.Set(acct.PanelURL)
	}
	if acct.Email != "" {
		x.email.Set(acct.Email)
	}
}

// xbApplyAccount shows acct as the signed-in account. Main thread.
func (u *UI) xbApplyAccount(acct xboard.Account) {
	u.xb.has.Set(true)
	u.xb.acct.Set(acct)
	u.xb.fill(acct)
	u.xb.relogin.Set(false)
}

// xboardAfterSync is called on the main thread when the start-up refresh
// ends: err, or nil for success.
func (u *UI) xboardAfterSync(err error) {
	if u.xb.relogin.Peek() {
		return
	}
	if err != nil {
		u.xb.lastErr.Set(err.Error())
		return
	}
	u.xb.lastErr.Set("")
	if u.app != nil {
		if acct, ok := u.app.xboardAccount(); ok {
			u.xb.acct.Set(acct)
			u.xb.has.Set(true)
		}
	}
}

// ---- First run ----

// xbSetupLogin is the first run's step one when signing in to Xboard: the
// account form, and the way to the plain add card for anyone without one.
func (u *UI) xbSetupLogin(p *pal) {
	setupTitle(p, i18n.T("大水牛Pro登录", "Sign in to 大水牛Pro"),
		i18n.T("从这里走向世界。", "From here, the world."), "")
	var card ui.Element
	card = ui.Column().Key("xboard-card").Ref(&card).Style(style.Margin(28, 0, 0, 0), style.Padding(18), style.Gap(12),
		style.Radius(p.r(radiusLarge)), style.Background(p.card), style.BorderWidth(1), style.BorderColor(p.hair))
	card.Children(func() {
		ui.DynamicOn(u.xb.mode.Get, func(mode string) {
			switch mode {
			case xbModeRegister:
				u.xbHeading(p, i18n.T("注册账号", "Create an account"))
				u.xbRegisterFields(p, true)
				u.xbError(p)
				u.xbFormRow(p, "xb-register-submit", i18n.T("注册并登录", "Create account and sign in"),
					i18n.T("正在注册…", "Creating account…"), func() { u.xbRegister() })
				u.xbLoginQuip(p)
			case xbModeForget:
				u.xbHeading(p, i18n.T("取回密码", "Forgot password?"))
				u.xbForgetFields(p, true)
				u.xbError(p)
				u.xbFormRow(p, "xb-forget-submit", i18n.T("重置密码", "Reset password"),
					i18n.T("正在重置…", "Resetting…"), func() { u.xbResetPassword() })
			default:
				u.xbFields(p, true, true)
				u.xbError(p)
				u.xbFormRow(p, "xb-login", i18n.T("登录并获取订阅", "Sign in"),
					i18n.T("正在登录…", "Signing in…"), func() { u.xbLogin(true) })
				u.xbLoginQuip(p)
			}
		})
	})
	ui.Show(func() bool { return u.xb.mode.Get() == xbModeLogin }, func() {
		ui.Row().Style(style.Margin(12, 2, 0, 2), style.Gap(14), style.Align(style.Center), style.Wrap(true)).Children(func() {
			u.xbLink(p, "xb-manual", i18n.T("没有面板账号？手动添加订阅链接", "No panel account? Add a subscription link manually"), func() {
				u.xb.err.Set("")
				u.xb.manual.Set(true)
			})
		})
	})
}

// xbHeading is a form's small title inside the card.
func (u *UI) xbHeading(p *pal, s string) {
	ui.Text(s).Style(style.FontSize(textRow), style.FontWeight(600), style.TextColor(p.ink))
}

// xbError is the form's latest error, if any.
func (u *UI) xbError(p *pal) {
	ui.Show(func() bool { return u.xb.err.Get() != "" }, func() {
		ui.Text(u.xb.err.Get).Style(style.FontSize(textMeta), style.LineHeight(leadText), style.TextColor(p.signal))
	})
}

// xbFormRow lays out a form's primary button.
func (u *UI) xbFormRow(p *pal, key, label, busyLabel string, fn func()) {
	ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		u.xbFormButton(p, key, label, busyLabel, u.xb.busy, onPhone(), fn)
		if !onPhone() {
			ui.Spacer()
		}
	})
}

// xbFormButton is a busy-aware primary button.
func (u *UI) xbFormButton(p *pal, key, label, busyLabel string, busy *ui.Signal[bool], full bool, fn func()) {
	h := float32(ctlL)
	if onPhone() {
		h = 48
	}
	ui.DynamicOn(busy.Get, func(on bool) {
		word := label
		if on {
			word = busyLabel
		}
		b := ui.ButtonBase().Key(key).Label(label).Style(style.MinWidth(148))
		if full {
			b.Style(style.Grow(1))
		}
		fg := ctlFrame(b, p, ctlPrimary, h)
		if on {
			b.Disabled(true).DimDisabled(false).Busy(true)
		}
		b.OnClick(fn).Children(func() {
			shimmer(ctlWord(p, word, fg, 600), on, p).Style(style.TextColor(fg))
		})
	})
}

// xbLoginButton is the form's primary button. full makes it fill a phone's
// width; tall is touch height.
func (u *UI) xbLoginButton(p *pal, autoOn, full bool) {
	u.xbFormButton(p, "xb-login", i18n.T("登录并获取订阅", "Sign in"), i18n.T("正在登录…", "Signing in…"), u.xb.busy, full, func() { u.xbLogin(autoOn) })
}

// xbSetMode switches the card/dialog form, clearing its error.
func (u *UI) xbSetMode(mode string) {
	if u.xb.busy.Peek() || u.xb.sending.Peek() {
		return
	}
	u.xb.err.Set("")
	u.xb.showPassword.Set(false)
	u.xb.showRegPassword.Set(false)
	u.xb.showForgetPassword.Set(false)
	u.xb.mode.Set(mode)
}

// xbField renders one captioned input. Secret fields get the eye button
// that reveals what was typed.
func (u *UI) xbInput(p *pal, sig *ui.Signal[string], key, label, placeholder string, secret bool, show *ui.Signal[bool], focus bool, submit func()) {
	clear := func() {
		if u.xb.err.Peek() != "" {
			u.xb.err.Set("")
		}
	}
	u.xbCaption(p, label)
	if secret {
		u.xbPasswordField(p, sig, key, label, placeholder, show, focus, clear, submit)
		return
	}
	in := ui.TextInput(sig).Placeholder(placeholder).OnChange(clear).OnSubmit(submit).Key(key).Label(label)
	if focus {
		in = in.AutoFocus()
	}
	ctlField(in, p, ctlM).Style(style.Width(style.Fill))
}

// xbPasswordField renders the shared password input with its eye button.
// show toggles the input's masking without changing the stored value.
func (u *UI) xbPasswordField(p *pal, sig *ui.Signal[string], key, label, placeholder string, show *ui.Signal[bool], focus bool, clear, submit func()) {
	pw := newPasswordInput(sig, p, passwordInputOpts{
		key: key, label: label, placeholder: placeholder, show: show, autoFocus: focus,
		onChange: clear, onSubmit: submit,
	})
	pw.root.Style(style.Width(style.Fill))
}

// xbSaveLoginChanged persists the "save account and password" choice as
// soon as it is toggled.
func (u *UI) xbSaveLoginChanged() {
	if u.app == nil {
		return
	}
	save := u.xb.saveLogin.Peek()
	panel := u.xbPanel()
	email := strings.TrimSpace(u.xb.email.Peek())
	password := u.xb.password.Peek()
	if !save {
		password = ""
	}
	if err := u.app.xboardRememberLogin(panel, email, password, save); err != nil {
		// Never leave the box checked when the password could not be
		// protected; fall back to not remembering it.
		u.xb.saveLogin.Set(false)
		_ = u.app.xboardRememberLogin(panel, email, "", false)
		u.xb.err.Set(err.Error())
	}
}

// xbRememberLogin persists the sign-in form after a password reset.
func (u *UI) xbRememberLogin(panel, email, password string, save bool) error {
	if u.app == nil {
		return nil
	}
	if !save {
		password = ""
	}
	return u.app.xboardRememberLogin(panel, email, password, save)
}

// xbQuips are short proverbs and jokes shown while a first sign-in waits
// for a slow subscription fetch. Each entry is Chinese, English.
var xbQuips = [][2]string{
	{"慢一点也没关系，路对了就好。", "Slow is fine, as long as the road is right."},
	{"好事多磨，订阅马上就来。", "Good things take a moment; your subscription is on its way."},
	{"心急吃不了热豆腐。", "Patience makes the best tofu."},
	{"为什么程序员分不清万圣节和圣诞节？因为 Oct 31 == Dec 25。", "Why do programmers confuse Halloween and Christmas? Because Oct 31 == Dec 25."},
	{"别急，服务器正在翻山越岭找你。", "Easy — the server is crossing mountains to reach you."},
	{"生活就像更新订阅，等一等总会好。", "Life is like fetching a subscription: it gets better if you wait."},
	{"慢慢来，比较快。", "Slow is smooth, smooth is fast."},
	{"两个线程走进酒吧……算了，它们还在等锁。", "Two threads walk into a bar... never mind, they're still waiting for the lock."},
}

func (u *UI) xbStartQuips() {
	u.xb.quip.Set(0)
	u.xb.quipGen++
	gen := u.xb.quipGen
	var tick func()
	tick = func() {
		time.AfterFunc(3200*time.Millisecond, func() {
			if u.win == nil {
				return
			}
			u.win.Update(func() {
				if gen != u.xb.quipGen || !u.xb.busy.Peek() {
					return
				}
				u.xb.quip.Update(func(i int) int { return (i + 1) % len(xbQuips) })
				tick()
			})
		})
	}
	tick()
}

func (u *UI) xbLoginQuip(p *pal) {
	ui.Show(u.xb.busy.Get, func() {
		ui.Text(func() string {
			i := u.xb.quip.Get()
			if i < 0 {
				i = -i
			}
			q := xbQuips[i%len(xbQuips)]
			return i18n.T(q[0], q[1])
		}).Key("xb-quip").Style(style.FontSize(textMeta), style.LineHeight(leadText), style.TextColor(p.mute))
	})
}

// xbCodeRow renders a verification-code field with its send button.
func (u *UI) xbCodeRow(p *pal, code, email *ui.Signal[string], key string, focus bool, submit func()) {
	u.xbCaption(p, i18n.T("验证码", "Verification code"))
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		in := ui.TextInput(code).Placeholder(i18n.T("6 位验证码", "6-digit code")).OnChange(func() {
			if u.xb.err.Peek() != "" {
				u.xb.err.Set("")
			}
		}).OnSubmit(submit).Key(key).Label(i18n.T("验证码", "Verification code"))
		if focus {
			in = in.AutoFocus()
		}
		ctlField(in, p, ctlM).Style(style.Grow(1))
		u.xbSendButton(p, email, key+"-send")
	})
}

// xbSendButton requests a verification code for the given email field.
func (u *UI) xbSendButton(p *pal, email *ui.Signal[string], key string) {
	ui.DynamicOn(u.xb.sending.Get, func(busy bool) {
		word := i18n.T("发送验证码", "Send code")
		if busy {
			word = i18n.T("发送中…", "Sending…")
		}
		b := button(p, word, ctlPlain, ctlM).Key(key)
		if onPhone() {
			b.Style(style.MinHeight(48))
		}
		if busy {
			b.Disabled(true).Busy(true)
		}
		b.OnClick(func() {
			if !busy {
				u.xbSendCode(email)
			}
		})
	})
}

// xbFields is the account and password fields of an Xboard sign-in.
// focus puts the cursor in the first empty one.
func (u *UI) xbFields(p *pal, focus, autoOn bool) {
	x := u.xb
	submit := func() { u.xbLogin(autoOn) }
	ui.Column().Style(style.Gap(10)).Children(func() {
		u.xbCaption(p, i18n.T("账号", "Account"))
		email := ui.TextInput(x.email).Placeholder(i18n.T("邮箱或用户名", "Email or username")).OnChange(func() {
			if x.err.Peek() != "" {
				x.err.Set("")
			}
		}).OnSubmit(submit).Key("xb-email").Label(i18n.T("账号", "Account"))
		if focus && strings.TrimSpace(x.email.Peek()) == "" {
			email = email.AutoFocus()
		}
		ctlField(email, p, ctlM).Style(style.Width(style.Fill))
		u.xbCaption(p, i18n.T("密码", "Password"))
		passwordFocus := focus && strings.TrimSpace(x.email.Peek()) != "" && x.password.Peek() == ""
		u.xbPasswordField(p, x.password, "xb-password", i18n.T("密码", "Password"), i18n.T("密码", "Password"), x.showPassword, passwordFocus, func() {
			if x.err.Peek() != "" {
				x.err.Set("")
			}
		}, submit)
		cb := ui.Checkbox(x.saveLogin, i18n.T("保存账号密码", "Save account & password")).Key("xb-save-login").OnChange(u.xbSaveLoginChanged)
		cb.Style(style.Margin(2, 2, 0, 0))
		ui.Row().Style(style.Gap(14), style.Align(style.Center), style.Margin(2, 2, 0, 0)).Children(func() {
			u.xbLink(p, "xb-register", i18n.T("注册账号", "Create an account"), func() { u.xbSetMode(xbModeRegister) })
			u.xbLink(p, "xb-forget", i18n.T("取回密码", "Forgot password?"), func() { u.xbSetMode(xbModeForget) })
		})
	})
}

// xbRegisterFields is the in-app registration form. It submits to the
// panel's register endpoint; a successful registration is signed in by
// xbRegister.
func (u *UI) xbRegisterFields(p *pal, focus bool) {
	x := u.xb
	submit := func() { u.xbRegister() }
	emailEmpty := strings.TrimSpace(x.regEmail.Peek()) == ""
	codeEmpty := strings.TrimSpace(x.regCode.Peek()) == ""
	passwordEmpty := x.regPassword.Peek() == ""
	ui.Column().Style(style.Gap(10)).Children(func() {
		u.xbInput(p, x.regEmail, "xb-reg-email", i18n.T("邮箱", "Email"), i18n.T("name@example.com", "name@example.com"), false, nil, focus && emailEmpty, submit)
		u.xbCodeRow(p, x.regCode, x.regEmail, "xb-reg-code", focus && !emailEmpty && codeEmpty, submit)
		u.xbInput(p, x.regPassword, "xb-reg-password", i18n.T("密码", "Password"), i18n.T("密码", "Password"), true, x.showRegPassword, focus && !emailEmpty && !codeEmpty && passwordEmpty, submit)
		u.xbInput(p, x.regInvite, "xb-reg-invite", i18n.T("邀请码（选填）", "Invite code (optional)"), i18n.T("邀请码", "Invite code"), false, nil, false, submit)
		ui.Row().Style(style.Gap(14), style.Align(style.Center), style.Margin(2, 2, 0, 0)).Children(func() {
			u.xbLink(p, "xb-register-back", i18n.T("返回登录", "Back to sign in"), func() { u.xbSetMode(xbModeLogin) })
		})
	})
}

// xbForgetFields is the in-app password reset form.
func (u *UI) xbForgetFields(p *pal, focus bool) {
	x := u.xb
	submit := func() { u.xbResetPassword() }
	emailEmpty := strings.TrimSpace(x.forgetEmail.Peek()) == ""
	codeEmpty := strings.TrimSpace(x.forgetCode.Peek()) == ""
	passwordEmpty := x.forgetPassword.Peek() == ""
	ui.Column().Style(style.Gap(10)).Children(func() {
		u.xbInput(p, x.forgetEmail, "xb-forget-email", i18n.T("邮箱", "Email"), i18n.T("name@example.com", "name@example.com"), false, nil, focus && emailEmpty, submit)
		u.xbCodeRow(p, x.forgetCode, x.forgetEmail, "xb-forget-code", focus && !emailEmpty && codeEmpty, submit)
		u.xbInput(p, x.forgetPassword, "xb-forget-password", i18n.T("新密码", "New password"), i18n.T("密码", "Password"), true, x.showForgetPassword, focus && !emailEmpty && !codeEmpty && passwordEmpty, submit)
		ui.Row().Style(style.Gap(14), style.Align(style.Center), style.Margin(2, 2, 0, 0)).Children(func() {
			u.xbLink(p, "xb-forget-back", i18n.T("返回登录", "Back to sign in"), func() { u.xbSetMode(xbModeLogin) })
		})
	})
}

func (u *UI) xbCaption(p *pal, s string) {
	ui.Text(s).Style(style.FontSize(textMeta), style.FontWeight(600), style.TextColor(p.ink2), style.Margin(2, 0, 0, 0))
}

// xbLink is a quiet underlined word that does something.
func (u *UI) xbLink(p *pal, key, label string, fn func()) {
	b := ui.ButtonBase().Key(key).Style(style.Padding(2, 0)).OnClick(fn)
	if onPhone() {
		b.Style(style.MinHeight(48), style.Padding(6, 0))
	}
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(textBody), style.TextColor(p.mute), style.Underline(true)).Style(style.GroupHover(style.TextColor(p.ink)))
	})
}

// ---- Actions (all off the main thread but the signals they set) ----

// xbPanel is the panel address to use: the form's field if present, else
// the built-in default.
func (u *UI) xbPanel() string {
	if p := strings.TrimSpace(u.xb.panel.Peek()); p != "" {
		return p
	}
	return strings.TrimSpace(xboardDefaultPanel)
}

// xbSendCode asks the panel to email a verification code to the address in
// the given field.
func (u *UI) xbSendCode(email *ui.Signal[string]) {
	if u.app == nil || u.xb.sending.Peek() {
		return
	}
	panel := u.xbPanel()
	addr := strings.TrimSpace(email.Peek())
	switch {
	case panel == "":
		u.xb.err.Set(i18n.T("请填写 Xboard 面板地址", "Enter the Xboard panel address"))
		return
	case addr == "":
		u.xb.err.Set(i18n.T("请填写邮箱", "Enter your email"))
		return
	}
	u.xb.err.Set("")
	u.xb.sending.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(bg(), 45*time.Second)
		defer cancel()
		err := xboard.SendEmailVerify(ctx, u.app.http, panel, addr)
		if u.win == nil {
			return
		}
		u.win.Update(func() {
			u.xb.sending.Set(false)
			if err != nil {
				u.xb.err.Set(err.Error())
				return
			}
			u.toast(i18n.T("验证码已发送", "Verification code sent"))
		})
	}()
}

// xbRegister creates an account with the registration form, signs it in and
// imports the subscription, then starts the first-login guide.
func (u *UI) xbRegister() {
	if u.app == nil || u.xb.busy.Peek() {
		return
	}
	panel := u.xbPanel()
	email := strings.TrimSpace(u.xb.regEmail.Peek())
	code := strings.TrimSpace(u.xb.regCode.Peek())
	password := u.xb.regPassword.Peek()
	invite := strings.TrimSpace(u.xb.regInvite.Peek())
	switch {
	case panel == "":
		u.xb.err.Set(i18n.T("请填写 Xboard 面板地址", "Enter the Xboard panel address"))
		return
	case email == "":
		u.xb.err.Set(i18n.T("请填写邮箱", "Enter your email"))
		return
	case code == "":
		u.xb.err.Set(i18n.T("请填写验证码", "Enter the verification code"))
		return
	case password == "":
		u.xb.err.Set(i18n.T("请填写密码", "Enter your password"))
		return
	case utf8.RuneCountInString(password) < 8:
		u.xb.err.Set(i18n.T("密码至少 8 位", "Use at least 8 characters for the password"))
		return
	}
	u.xb.err.Set("")
	u.xb.busy.Set(true)
	u.xbStartQuips()
	gen := u.xb.gen.Load()
	autoOn := !u.xb.dlg.Peek()
	remember := u.xb.saveLogin.Peek()
	go func() {
		ctx, cancel := context.WithTimeout(bg(), 60*time.Second)
		defer cancel()
		err := xboard.Register(ctx, u.app.http, panel, email, password, code, invite)
		var acct xboard.Account
		if err == nil {
			acct, err = u.app.xboardSignIn(ctx, panel, email, password, remember)
		}
		if u.win == nil {
			return
		}
		u.win.Update(func() {
			if u.xb.gen.Load() != gen {
				return
			}
			u.xb.busy.Set(false)
			if err != nil && acct.Token == "" {
				u.xb.err.Set(err.Error())
				return
			}
			// A successful sign-in starts a new account session: callbacks
			// left over from the old one must not write into it.
			u.xb.gen.Add(1)
			u.resetTicketSession()
			u.resetPurchaseSession()
			u.subUpd.Set(false)
			u.subMsg.Set("")
			u.xbApplyAccount(acct)
			if pref, ok := u.app.xboardSavedLogin(); ok {
				u.xb.saveLogin.Set(pref.Save)
			}
			u.xb.showPassword.Set(false)
			u.xb.showRegPassword.Set(false)
			u.xb.lastErr.Set(u.app.xboardLastErr())
			u.xb.mode.Set(xbModeLogin)
			u.xb.regPassword.Set("")
			u.xb.regCode.Set("")
			u.xb.regInvite.Set("")
			if autoOn {
				u.setupLeave()
				u.armGuide()
			} else {
				u.xb.dlg.Set(false)
				u.armGuide()
			}
			if err != nil {
				u.toast(err.Error())
				return
			}
			u.toast(i18n.T("已登录并更新订阅", "Signed in and updated the subscription"))
		})
	}()
}

// xbResetPassword sets a new password with the forget form, then returns to
// the sign-in form with the email and new password filled in.
func (u *UI) xbResetPassword() {
	if u.app == nil || u.xb.busy.Peek() {
		return
	}
	panel := u.xbPanel()
	email := strings.TrimSpace(u.xb.forgetEmail.Peek())
	code := strings.TrimSpace(u.xb.forgetCode.Peek())
	password := u.xb.forgetPassword.Peek()
	switch {
	case panel == "":
		u.xb.err.Set(i18n.T("请填写 Xboard 面板地址", "Enter the Xboard panel address"))
		return
	case email == "":
		u.xb.err.Set(i18n.T("请填写邮箱", "Enter your email"))
		return
	case code == "":
		u.xb.err.Set(i18n.T("请填写验证码", "Enter the verification code"))
		return
	case password == "":
		u.xb.err.Set(i18n.T("请填写新密码", "Enter a new password"))
		return
	case utf8.RuneCountInString(password) < 8:
		u.xb.err.Set(i18n.T("密码至少 8 位", "Use at least 8 characters for the password"))
		return
	}
	u.xb.err.Set("")
	u.xb.busy.Set(true)
	gen := u.xb.gen.Load()
	go func() {
		ctx, cancel := context.WithTimeout(bg(), 45*time.Second)
		defer cancel()
		err := xboard.ResetPassword(ctx, u.app.http, panel, email, password, code)
		if u.win == nil {
			return
		}
		u.win.Update(func() {
			if u.xb.gen.Load() != gen {
				return
			}
			u.xb.busy.Set(false)
			if err != nil {
				u.xb.err.Set(err.Error())
				return
			}
			u.xb.email.Set(email)
			u.xb.password.Set(password)
			saveErr := u.xbRememberLogin(panel, email, password, u.xb.saveLogin.Peek())
			u.xb.showForgetPassword.Set(false)
			u.xb.mode.Set(xbModeLogin)
			u.xb.forgetCode.Set("")
			u.xb.forgetPassword.Set("")
			if saveErr != nil {
				u.xb.err.Set(saveErr.Error())
			}
			u.toast(i18n.T("密码已重置，请登录", "Password reset; sign in with your new password"))
		})
	}()
}

// xbLogin signs in with the form's fields. autoOn is the first-run setup:
// on success it enters the main window and starts the guide instead of
// turning takeover on; the dialog leaves it to the main window's switch.
func (u *UI) xbLogin(autoOn bool) {
	if u.app == nil || u.xb.busy.Peek() {
		return
	}
	panel := u.xbPanel()
	email := strings.TrimSpace(u.xb.email.Peek())
	password := u.xb.password.Peek()
	switch {
	case panel == "":
		u.xb.err.Set(i18n.T("请填写 Xboard 面板地址", "Enter the Xboard panel address"))
		return
	case email == "":
		u.xb.err.Set(i18n.T("请填写账号", "Enter your account"))
		return
	case password == "":
		u.xb.err.Set(i18n.T("请填写密码", "Enter your password"))
		return
	}
	u.xb.err.Set("")
	u.xb.busy.Set(true)
	u.xbStartQuips()
	gen := u.xb.gen.Load()
	remember := u.xb.saveLogin.Peek()
	go func() {
		ctx, cancel := context.WithTimeout(bg(), 45*time.Second)
		defer cancel()
		acct, err := u.app.xboardSignIn(ctx, panel, email, password, remember)
		if u.win == nil {
			return
		}
		u.win.Update(func() {
			if u.xb.gen.Load() != gen {
				return
			}
			u.xb.busy.Set(false)
			if err != nil && acct.Token == "" {
				u.xb.err.Set(err.Error())
				return
			}
			// A successful sign-in starts a new account session: callbacks
			// left over from the old one must not write into it.
			u.xb.gen.Add(1)
			u.resetTicketSession()
			u.resetPurchaseSession()
			u.subUpd.Set(false)
			u.subMsg.Set("")
			u.xbApplyAccount(acct)
			if pref, ok := u.app.xboardSavedLogin(); ok {
				u.xb.saveLogin.Set(pref.Save)
			}
			u.xb.showPassword.Set(false)
			u.xb.lastErr.Set(u.app.xboardLastErr())
			u.xb.mode.Set(xbModeLogin)
			if autoOn {
				u.setupLeave()
				u.armGuide()
			} else {
				u.xb.dlg.Set(false)
				u.armGuide()
			}
			if err != nil {
				u.toast(err.Error())
				return
			}
			u.toast(i18n.T("已登录并更新订阅", "Signed in and updated the subscription"))
		})
	}()
}

// xbRefresh fetches a fresh subscription link for the signed-in account.
func (u *UI) xbRefresh() {
	if u.app == nil || u.xb.busy.Peek() {
		return
	}
	u.xb.busy.Set(true)
	u.xb.lastErr.Set("")
	gen := u.xb.gen.Load()
	go func() {
		ctx, cancel := context.WithTimeout(bg(), 45*time.Second)
		defer cancel()
		err := u.app.xboardRefresh(ctx)
		if u.win == nil {
			return
		}
		u.win.Update(func() {
			if u.xb.gen.Load() != gen {
				return
			}
			u.xb.busy.Set(false)
			if err != nil {
				u.xb.lastErr.Set(err.Error())
				return
			}
			if acct, ok := u.app.xboardAccount(); ok {
				u.xbApplyAccount(acct)
			}
			u.toast(i18n.T("订阅已更新", "Subscription updated"))
		})
	}()
}

// xbLogout forgets the account and removes the provider it made. The
// signed-out screen is shown at once; removing the provider and reloading
// the core can take a while, so that cleanup runs in the background.
func (u *UI) xbLogout() {
	if u.app == nil {
		return
	}
	finish := u.app.beginXboardLogout()
	if finish == nil {
		return
	}
	gen := u.xb.gen.Add(1)
	u.xb.err.Set("")
	u.xb.busy.Set(false)
	u.xbSignedOut()
	go func() {
		err := finish()
		if err == nil || u.win == nil {
			return
		}
		u.win.Update(func() {
			if u.xb.gen.Load() != gen {
				return
			}
			u.toast(err.Error())
		})
	}()
}

// xbSignedOut is the main thread's state after the account was forgotten:
// back to the home login screen.
func (u *UI) xbSignedOut() {
	u.resetTicketSession()
	u.xb.has.Set(false)
	u.xb.acct.Set(xboard.Account{})
	u.xb.password.Set("")
	u.xb.showPassword.Set(false)
	u.xb.showRegPassword.Set(false)
	u.xb.showForgetPassword.Set(false)
	if u.app != nil {
		if pref, ok := u.app.xboardSavedLogin(); ok {
			u.xb.saveLogin.Set(pref.Save)
			if pref.Save {
				if pref.PanelURL != "" {
					u.xb.panel.Set(pref.PanelURL)
				}
				if pref.Email != "" {
					u.xb.email.Set(pref.Email)
				}
				u.xb.password.Set(pref.Password)
			}
		}
	}
	u.xb.lastErr.Set("")
	u.xb.mode.Set(xbModeLogin)
	u.xb.manual.Set(false)
	u.xb.dlg.Set(false)
	u.resetPurchaseSession()
	u.subUpd.Set(false)
	u.subMsg.Set("")
	u.xb.relogin.Set(true)
	u.setGuideStep(0)
	u.page.Set("home")
	u.setup.on.Set(true)
	u.toast(i18n.T("已退出 Xboard 账号", "Signed out"))
}

// ---- Account button and dialog (Providers page) ----

// xbAccountButton opens the account dialog. icon only, for a phone's title.
func (u *UI) xbAccountButton(p *pal, h float32, icon bool) ui.Element {
	b := ui.ButtonBase().Key("xboard-account").Label(i18n.T("Xboard 账号", "Xboard account")).OnClick(func() {
		if u.app == nil {
			return
		}
		u.xb.err.Set("")
		if !u.xb.sending.Peek() {
			u.xb.mode.Set(xbModeLogin)
		}
		u.xb.dlg.Set(true)
	})
	col := ctlFrame(b, p, ctlQuiet, ctlS)
	if icon {
		b.Style(style.Width(ctlTouch), style.Height(ctlTouch), style.Margin(0, space2))
	} else {
		b.Style(style.Height(h), style.Padding(0, 10), style.NoShrink(true))
	}
	b.Children(func() {
		label := i18n.T("账号", "Account")
		if icon {
			label = i18n.T("账号", "Account")
		}
		ui.Text(label).Style(style.FontSize(textMeta), style.FontWeight(500), style.TextColor(col), style.NoWrap(true))
	})
	return b
}

func (u *UI) xbAccountDialog(p *pal) {
	x := u.xb
	ui.Dialog(x.dlg, func(panel ui.Element) {
		panel.Key("xboard-account-dialog")
		dialogBox(panel, p, 440, func() {
			ui.DynamicOn(x.has.Get, func(has bool) {
				if has {
					u.xbAccountInfo(p)
					return
				}
				u.xbDialogLogin(p)
			})
		})
	})
}

// xbAccountInfo is the dialog for a signed-in account: who, where, when
// it last synced, and the buttons to refresh or sign out.
func (u *UI) xbAccountInfo(p *pal) {
	x := u.xb
	acct := x.acct.Get()
	dialogTitle(p, i18n.T("Xboard 账号", "Xboard account"))
	ui.Column().Style(style.Gap(4)).Children(func() {
		ui.Text(acct.Email).Style(style.FontSize(textRow), style.FontWeight(600), style.TextColor(p.ink), style.SingleLine(true), style.Ellipsis("…"))
		sync := i18n.T("已登录", "Signed in")
		if !acct.UpdatedAt.IsZero() {
			sync = i18n.T("上次同步 ", "Last synced ") + acct.UpdatedAt.Local().Format("2006-01-02 15:04")
		}
		ui.Text(sync).Style(style.FontSize(textMeta), style.TextColor(p.mute))
		ui.Show(func() bool { return x.lastErr.Get() != "" }, func() {
			ui.Text(x.lastErr.Get).Style(style.FontSize(textMeta), style.LineHeight(leadText), style.TextColor(p.signal))
		})
	})
	ui.Text(i18n.T("订阅地址由面板提供，每次启动自动刷新；退出会移除它导入的订阅来源。", "The panel provides the subscription link, refreshed on each start; signing out removes the provider it imported.")).
		Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.ink2))
	ui.DynamicOn(x.busy.Get, func(busy bool) {
		dialogFoot(func() {
			logout := button(p, i18n.T("退出并移除订阅", "Sign out"), ctlDanger, ctlM).Key("xb-logout")
			if busy {
				logout.Disabled(true)
			}
			logout.OnClick(func() {
				if !busy {
					u.xbLogout()
				}
			})
			word := i18n.T("立即同步", "Sync now")
			if busy {
				word = i18n.T("正在同步…", "Syncing…")
			}
			b := button(p, word, ctlPrimary, ctlM).Key("xb-refresh")
			if busy {
				b.Disabled(true).DimDisabled(false).Busy(true)
			}
			b.OnClick(func() {
				if !busy {
					u.xbRefresh()
				}
			})
		})
	})
}

// xbDialogLogin is the dialog's form when nobody is signed in.
func (u *UI) xbDialogLogin(p *pal) {
	x := u.xb
	ui.DynamicOn(x.mode.Get, func(mode string) {
		switch mode {
		case xbModeRegister:
			dialogTitle(p, i18n.T("注册账号", "Create an account"))
			u.xbRegisterFields(p, false)
			u.xbError(p)
			u.xbDialogFoot(p, "xb-dialog-register", i18n.T("注册并登录", "Create account and sign in"),
				i18n.T("正在注册…", "Creating account…"), func() { u.xbRegister() })
			u.xbLoginQuip(p)
		case xbModeForget:
			dialogTitle(p, i18n.T("取回密码", "Forgot password?"))
			u.xbForgetFields(p, false)
			u.xbError(p)
			u.xbDialogFoot(p, "xb-dialog-forget", i18n.T("重置密码", "Reset password"),
				i18n.T("正在重置…", "Resetting…"), func() { u.xbResetPassword() })
		default:
			dialogTitle(p, i18n.T("登录 Xboard 账号", "Sign in to Xboard"))
			ui.Text(i18n.T("输入面板账号和密码，订阅会自动导入为 Provider。登录后自动刷新订阅地址。", "Enter your panel account and password; the subscription is imported as a provider and its link is refreshed after sign-in.")).
				Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.ink2))
			u.xbFields(p, false, false)
			u.xbError(p)
			u.xbDialogFoot(p, "xb-dialog-login", i18n.T("登录并导入", "Sign in"),
				i18n.T("正在登录…", "Signing in…"), func() { u.xbLogin(false) })
			u.xbLoginQuip(p)
		}
	})
}

// xbDialogFoot renders the dialog's Cancel and primary action.
func (u *UI) xbDialogFoot(p *pal, key, label, busyLabel string, fn func()) {
	x := u.xb
	ui.DynamicOn(x.busy.Get, func(busy bool) {
		dialogFoot(func() {
			cancel := button(p, i18n.T("取消", "Cancel"), ctlPlain, ctlM).Key("xb-cancel").OnClick(func() { x.dlg.Set(false) })
			if busy {
				cancel.Disabled(true)
			}
			word := label
			if busy {
				word = busyLabel
			}
			b := button(p, word, ctlPrimary, ctlM).Key(key)
			if busy {
				b.Disabled(true).DimDisabled(false).Busy(true)
			}
			b.OnClick(func() {
				if !busy {
					fn()
				}
			})
		})
	})
}
