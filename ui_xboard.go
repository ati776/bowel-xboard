package main

// The Xboard screens: the first run's account form (instead of a
// subscription link), and the account dialog on the Providers page for
// signing in, refreshing and signing out once there are providers.

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/oboo/moho/internal/i18n"
	"github.com/oboo/moho/internal/xboard"
)

type xboardUI struct {
	// panel, email and password are the form's fields, kept across the
	// first run and the account dialog.
	panel, email, password *ui.Signal[string]
	// busy: a sign-in, refresh or sign-out runs.
	busy *ui.Signal[bool]
	// err is why the form's last sign-in failed.
	err *ui.Signal[string]
	// manual: the first run shows the add card instead of the account form.
	manual *ui.Signal[bool]
	// dlg is the Providers page's account dialog.
	dlg *ui.Signal[bool]
	// has and acct are the signed-in account, followed by the dialog.
	has     *ui.Signal[bool]
	acct    *ui.Signal[xboard.Account]
	lastErr *ui.Signal[string] // why the last refresh failed
}

func newXboardUI(a *App) xboardUI {
	x := xboardUI{
		panel:    ui.NewSignal(xboardDefaultPanel),
		email:    ui.NewSignal(""),
		password: ui.NewSignal(""),
		busy:     ui.NewSignal(false),
		err:      ui.NewSignal(""),
		manual:   ui.NewSignal(false),
		dlg:      ui.NewSignal(false),
		has:      ui.NewSignal(false),
		acct:     ui.NewSignal(xboard.Account{}),
		lastErr:  ui.NewSignal(""),
	}
	if a != nil {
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
	x.email.Set(acct.Email)
	x.password.Set(acct.Password)
}

// xbApplyAccount shows acct as the signed-in account. Main thread.
func (u *UI) xbApplyAccount(acct xboard.Account) {
	u.xb.has.Set(true)
	u.xb.acct.Set(acct)
	u.xb.fill(acct)
}

// xboardAfterSync is called on the main thread when the start-up refresh
// ends: err, or nil for success.
func (u *UI) xboardAfterSync(err error) {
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
	setupTitle(p, i18n.T("登录 Xboard", "Sign in to Xboard"),
		i18n.T("用面板账号，自动拿到订阅", "Your panel account becomes your subscription"),
		i18n.T("输入账号和密码，大水牛Pro 会获取订阅地址并自动导入，然后开启接管。", "Enter your account and password; 大水牛Pro fetches your subscription link, imports it and turns takeover on."))
	var card ui.Element
	card = ui.Column().Key("xboard-card").Ref(&card).Style(style.Margin(28, 0, 0, 0), style.Padding(18), style.Gap(12),
		style.Radius(p.r(radiusLarge)), style.Background(p.card), style.BorderWidth(1), style.BorderColor(p.hair))
	card.Children(func() {
		u.xbFields(p, true)
		ui.Show(func() bool { return u.xb.err.Get() != "" }, func() {
			ui.Text(u.xb.err.Get).Style(style.FontSize(textMeta), style.LineHeight(leadText), style.TextColor(p.signal))
		})
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			if onPhone() {
				u.xbLoginButton(p, true, true)
			} else {
				u.xbLoginButton(p, true, false)
				ui.Spacer()
			}
		})
	})
	ui.Row().Style(style.Margin(12, 2, 0, 2), style.Gap(14), style.Align(style.Center), style.Wrap(true)).Children(func() {
		u.xbLink(p, "xb-manual", i18n.T("没有面板账号？手动添加订阅链接", "No panel account? Add a subscription link"), func() {
			u.xb.err.Set("")
			u.xb.manual.Set(true)
		})
	})
}

// xbLoginButton is the form's primary button. full makes it fill a phone's
// width; tall is touch height.
func (u *UI) xbLoginButton(p *pal, autoOn, full bool) {
	h := float32(ctlL)
	if onPhone() {
		h = ctlTouch
	}
	ui.DynamicOn(u.xb.busy.Get, func(busy bool) {
		word := i18n.T("登录并获取订阅", "Sign in")
		if busy {
			word = i18n.T("正在登录…", "Signing in…")
		}
		b := ui.ButtonBase().Key("xb-login").Label(i18n.T("登录并获取订阅", "Sign in")).Style(style.MinWidth(148))
		if full {
			b.Style(style.Grow(1))
		}
		fg := ctlFrame(b, p, ctlPrimary, h)
		if busy {
			b.Disabled(true).DimDisabled(false).Busy(true)
		}
		b.OnClick(func() { u.xbLogin(autoOn) }).Children(func() {
			shimmer(ctlWord(p, word, fg, 600), busy, p).Style(style.TextColor(fg))
		})
	})
}

// xbFields is the three fields of an Xboard sign-in: panel address,
// account and password. focus puts the cursor in the first empty one.
func (u *UI) xbFields(p *pal, focus bool) {
	x := &u.xb
	clear := func() {
		if x.err.Peek() != "" {
			x.err.Set("")
		}
	}
	panel := ui.TextInput(x.panel).Placeholder(i18n.T("https://面板地址", "https://panel.example.com")).OnChange(clear).OnSubmit(func() { u.xbLogin(true) }).
		Key("xb-panel").Label(i18n.T("Xboard 面板地址", "Xboard panel address"))
	email := ui.TextInput(x.email).Placeholder(i18n.T("邮箱或用户名", "Email or username")).OnChange(clear).OnSubmit(func() { u.xbLogin(true) }).
		Key("xb-email").Label(i18n.T("账号", "Account"))
	password := ui.TextInput(x.password).Placeholder(i18n.T("密码", "Password")).Password(true).OnChange(clear).OnSubmit(func() { u.xbLogin(true) }).
		Key("xb-password").Label(i18n.T("密码", "Password"))
	if x.panel.Peek() == "" {
		panel = panel.AutoFocus()
	} else if x.email.Peek() == "" {
		email = email.AutoFocus()
	} else if x.password.Peek() == "" {
		password = password.AutoFocus()
	}
	ui.Column().Style(style.Gap(10)).Children(func() {
		u.xbCaption(p, i18n.T("面板地址", "Panel address"))
		ctlField(panel, p, ctlM).Style(style.Width(style.Fill))
		u.xbCaption(p, i18n.T("账号", "Account"))
		ctlField(email, p, ctlM).Style(style.Width(style.Fill))
		u.xbCaption(p, i18n.T("密码", "Password"))
		ctlField(password, p, ctlM).Style(style.Width(style.Fill))
		ui.Row().Style(style.Gap(14), style.Align(style.Center), style.Margin(2, 2, 0, 0)).Children(func() {
			u.xbLink(p, "xb-register", i18n.T("注册账号", "Create an account"), func() {
				u.browse(xbPanelPage(x.panel.Peek(), "/register"))
			})
			u.xbLink(p, "xb-forget", i18n.T("取回密码", "Forgot password?"), func() {
				u.browse(xbPanelPage(x.panel.Peek(), "/forgetpassword"))
			})
		})
	})
}

// xbPanelPage is the panel's page for route, in the frontend's hash router;
// an empty panel falls back to the built-in default.
func xbPanelPage(panel, route string) string {
	panel = strings.TrimSpace(panel)
	if i := strings.Index(panel, "#"); i >= 0 {
		panel = panel[:i]
	}
	panel = strings.TrimRight(panel, "/")
	if panel == "" {
		panel = xboardDefaultPanel
	}
	return panel + "/#" + route
}

func (u *UI) xbCaption(p *pal, s string) {
	ui.Text(s).Style(style.FontSize(textMeta), style.FontWeight(600), style.TextColor(p.ink2), style.Margin(2, 0, 0, 0))
}

// xbLink is a quiet underlined word that does something.
func (u *UI) xbLink(p *pal, key, label string, fn func()) {
	b := ui.ButtonBase().Key(key).Style(style.Padding(2, 0)).OnClick(fn)
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(textBody), style.TextColor(p.mute), style.Underline(true)).Style(style.GroupHover(style.TextColor(p.ink)))
	})
}

// ---- Actions (all off the main thread but the signals they set) ----

// xbLogin signs in with the form's fields. autoOn turns takeover on once
// the provider is in (the first run); the dialog leaves it to the main
// window's switch.
func (u *UI) xbLogin(autoOn bool) {
	if u.app == nil || u.xb.busy.Peek() {
		return
	}
	panel := strings.TrimSpace(u.xb.panel.Peek())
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
	go func() {
		ctx, cancel := context.WithTimeout(bg(), 45*time.Second)
		defer cancel()
		acct, err := u.app.xboardSignIn(ctx, panel, email, password, true)
		var onErr error
		if err == nil && autoOn {
			onErr = u.app.setSystemProxy(true)
		}
		if u.win == nil {
			return
		}
		u.win.Update(func() {
			u.xb.busy.Set(false)
			if err != nil {
				u.xb.err.Set(err.Error())
				return
			}
			u.xbApplyAccount(acct)
			u.xb.lastErr.Set("")
			if autoOn {
				if onErr != nil {
					u.toast(onErr.Error())
				}
				return
			}
			u.xb.dlg.Set(false)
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
	go func() {
		ctx, cancel := context.WithTimeout(bg(), 45*time.Second)
		defer cancel()
		err := u.app.xboardRefresh(ctx)
		if u.win == nil {
			return
		}
		u.win.Update(func() {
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

// xbLogout forgets the account and removes the provider it made.
func (u *UI) xbLogout() {
	if u.app == nil || u.xb.busy.Peek() {
		return
	}
	u.xb.busy.Set(true)
	u.xb.err.Set("")
	go func() {
		err := u.app.xboardLogout()
		if u.win == nil {
			return
		}
		u.win.Update(func() {
			u.xb.busy.Set(false)
			if err != nil {
				u.xb.err.Set(err.Error())
				return
			}
			u.xb.has.Set(false)
			u.xb.acct.Set(xboard.Account{})
			u.xb.password.Set("")
			u.xb.lastErr.Set("")
			u.toast(i18n.T("已退出 Xboard 账号", "Signed out"))
		})
	}()
}

// ---- Account button and dialog (Providers page) ----

// xbAccountButton opens the account dialog. icon only, for a phone's title.
func (u *UI) xbAccountButton(p *pal, h float32, icon bool) ui.Element {
	b := ui.ButtonBase().Key("xboard-account").Label(i18n.T("Xboard 账号", "Xboard account")).OnClick(func() {
		if u.app == nil {
			return
		}
		u.xb.err.Set("")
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
	x := &u.xb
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
	x := &u.xb
	acct := x.acct.Get()
	dialogTitle(p, i18n.T("Xboard 账号", "Xboard account"))
	ui.Column().Style(style.Gap(4)).Children(func() {
		ui.Text(acct.Email).Style(style.FontSize(textRow), style.FontWeight(600), style.TextColor(p.ink), style.SingleLine(true), style.Ellipsis("…"))
		ui.Text(acct.PanelURL).Style(style.FontSize(textMeta), style.TextColor(p.mute), style.SingleLine(true), style.Ellipsis("…")).Tooltip(acct.PanelURL)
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
	x := &u.xb
	dialogTitle(p, i18n.T("登录 Xboard 账号", "Sign in to Xboard"))
	ui.Text(i18n.T("输入面板账号和密码，订阅会自动导入为 Provider。登录后自动刷新订阅地址。", "Enter your panel account and password; the subscription is imported as a provider and its link is refreshed after sign-in.")).
		Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.ink2))
	u.xbFields(p, false)
	ui.Show(func() bool { return x.err.Get() != "" }, func() {
		ui.Text(x.err.Get).Style(style.FontSize(textMeta), style.LineHeight(leadText), style.TextColor(p.signal))
	})
	ui.DynamicOn(x.busy.Get, func(busy bool) {
		dialogFoot(func() {
			button(p, i18n.T("取消", "Cancel"), ctlPlain, ctlM).Key("xb-cancel").OnClick(func() { x.dlg.Set(false) })
			word := i18n.T("登录并导入", "Sign in")
			if busy {
				word = i18n.T("正在登录…", "Signing in…")
			}
			b := button(p, word, ctlPrimary, ctlM).Key("xb-dialog-login")
			if busy {
				b.Disabled(true).DimDisabled(false).Busy(true)
			}
			b.OnClick(func() {
				if !busy {
					u.xbLogin(false)
				}
			})
		})
	})
}
