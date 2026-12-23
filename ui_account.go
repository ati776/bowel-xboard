package main

// 首页账户卡：登录 Xboard 后展示用户名、已用/总流量、流量重置倒计时和
// 订阅到期时间。数据来自 getSubscribe（app_xboard.go 的 accountLoop）。

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/oboo/moho/internal/i18n"
)

// accountLook is whether an Xboard account is signed in and what its card
// shows. It is comparable so DynamicOn can tell when the card must be made
// anew; the countdown words stay reactive text within it.
type accountLook struct {
	ok bool
	v  AccountView
}

func (u *UI) accountLook() accountLook {
	a := u.snap.Get().Account
	if a == nil || (strings.TrimSpace(a.Email) == "" && strings.TrimSpace(a.Username) == "") {
		return accountLook{}
	}
	return accountLook{ok: true, v: *a}
}

// accountCard shows the signed-in account's card in the home page, and
// the site notice dialog opened from it. phone lays it out in the phone
// home's scrolling room, desktop across the top of the board.
func (u *UI) accountCard(p *pal, phone bool) {
	ui.Show(func() bool { return u.accountLook().ok }, func() {
		if phone {
			u.accountCardPhone(p)
		} else {
			u.accountCardDesktop(p)
		}
	})
	ui.Show(func() bool { return u.accountLook().ok && u.pu.noticeOpen.Get() }, func() {
		u.noticeDialog(p)
	})
}

func accountNameText(v AccountView) string {
	if s := strings.TrimSpace(v.Username); s != "" {
		return s
	}
	return strings.TrimSpace(v.Email)
}

func accountEmailText(v AccountView) string {
	email := strings.TrimSpace(v.Email)
	if email == "" || email == accountNameText(v) {
		return ""
	}
	return email
}

// accountTrafficText is "used / total" in binary units; a plan with no
// total is unlimited.
func accountTrafficText(v AccountView) string {
	if !v.Loaded {
		return "—"
	}
	if v.Total <= 0 {
		if v.Used <= 0 {
			return i18n.T("不限流量", "Unlimited")
		}
		return fmt.Sprintf(i18n.T("%s / 不限", "%s / unlimited"), fmtBytes(v.Used))
	}
	return fmt.Sprintf("%s / %s", fmtBytes(v.Used), fmtBytes(v.Total))
}

// accountTrafficFrac is the used share of the total, 0 when there is no
// total or the details have not arrived.
func accountTrafficFrac(v AccountView) float32 {
	if !v.Loaded || v.Total <= 0 || v.Used <= 0 {
		return 0
	}
	return float32(v.Used) / float32(v.Total)
}

func accountTrafficColor(p *pal, v AccountView) style.Color {
	f := accountTrafficFrac(v)
	switch {
	case f >= 1:
		return p.signal
	case f >= .9:
		return p.warn
	}
	return p.accent
}

// accountResetText says how long until the traffic resets.
func accountResetText(v AccountView, now time.Time) string {
	if !v.Loaded || v.NextResetAt <= 0 {
		return "—"
	}
	d := time.Unix(v.NextResetAt, 0).Sub(now)
	switch {
	case d <= 0:
		return i18n.T("即将重置", "Resetting soon")
	case d < 24*time.Hour:
		return i18n.T("今天重置", "Resets today")
	}
	n := int(d.Hours() / 24)
	return fmt.Sprintf(i18n.T("还有 %d 天", "in %d days"), n)
}

// accountDateText is a unix date as it reads on the card.
func accountDateText(unix int64) string {
	if unix <= 0 {
		return i18n.T("长期有效", "Never expires")
	}
	t := time.Unix(unix, 0)
	return fmt.Sprintf(i18n.T("%d年%d月%d日", "%d-%02d-%02d"), t.Year(), int(t.Month()), t.Day())
}

// accountExpiryText is the subscription's expiry date, or that details are
// not known yet.
func accountExpiryText(v AccountView) string {
	if !v.Loaded {
		return "—"
	}
	return accountDateText(v.ExpiredAt)
}

func accountExpiryColor(p *pal, v AccountView, now time.Time) style.Color {
	if !v.Loaded || v.ExpiredAt <= 0 {
		return p.ink
	}
	d := time.Unix(v.ExpiredAt, 0).Sub(now)
	switch {
	case d <= 0:
		return p.signal
	case d < 7*24*time.Hour:
		return p.warn
	}
	return p.ink
}

func accountDivider(p *pal, phone bool) ui.Element {
	if phone {
		return ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(p.hair), style.NoShrink(true))
	}
	return ui.Box().Style(style.Width(1), style.Height(30), style.Background(p.hair), style.NoShrink(true))
}

// accountCardDesktop is the card across the top of the home board: the
// account and its actions, compact traffic, reset and expiry columns, and
// the site notice at the far right.
func (u *UI) accountCardDesktop(p *pal) {
	ui.Box().Key("account-strip").Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(space2, paneX), style.Background(p.paper)).Children(func() {
		ui.Row().Key("account-card").Style(style.Width(style.Fill), style.Padding(space2, space3), style.Gap(space3), style.Align(style.Center),
			style.Background(p.card), style.Radius(p.r(radiusCard)), style.BorderWidth(1), style.BorderColor(p.hair)).Children(func() {
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(func() string { return accountNameText(u.accountLook().v) }).Style(style.FontSize(textRow), style.FontWeight(600), style.TextColor(p.ink), style.SingleLine(true), style.Ellipsis("…"))
				ui.Text(func() string { return accountEmailText(u.accountLook().v) }).Style(style.FontSize(textMeta), style.TextColor(p.mute), style.SingleLine(true), style.Ellipsis("…"))
				u.accountActions(p, false)
			})
			accountDivider(p, false)
			ui.Column().Style(style.Width(148), style.NoShrink(true), style.Gap(2)).Children(func() {
				ui.Text(i18n.T("已用 / 总流量", "Used / total")).Style(style.FontSize(textLabel), style.TextColor(p.mute), style.LetterSpacing(trackLabel), style.NoWrap(true))
				ui.Text(func() string { return accountTrafficText(u.accountLook().v) }).Style(style.FontSize(textBody), style.FontWeight(600), style.TextColor(p.ink), style.FontFeatures("tnum"), style.SingleLine(true))
				ui.Show(func() bool {
					v := u.accountLook().v
					return v.Loaded && v.Total > 0
				}, func() {
					ui.DynamicOn(func() accountLook { return u.accountLook() }, func(l accountLook) {
						frac := accountTrafficFrac(l.v)
						meter(p, frac, accountTrafficColor(p, l.v), 3).Style(style.Width(style.Fill))
					})
				})
			})
			accountDivider(p, false)
			ui.Column().Style(style.Width(86), style.NoShrink(true), style.Gap(2)).Children(func() {
				ui.Text(i18n.T("流量重置", "Traffic reset")).Style(style.FontSize(textLabel), style.TextColor(p.mute), style.LetterSpacing(trackLabel), style.NoWrap(true))
				ui.Text(func() string { return accountResetText(u.accountLook().v, time.Now()) }).Style(style.FontSize(textBody), style.FontWeight(600), style.TextColor(p.ink), style.SingleLine(true))
			})
			accountDivider(p, false)
			ui.Column().Style(style.Width(104), style.NoShrink(true), style.Gap(2)).Children(func() {
				ui.Text(i18n.T("订阅到期", "Subscription ends")).Style(style.FontSize(textLabel), style.TextColor(p.mute), style.LetterSpacing(trackLabel), style.NoWrap(true))
				ui.Text(func() string { return accountExpiryText(u.accountLook().v) }).Style(style.FontSize(textBody), style.FontWeight(600), style.SingleLine(true), style.TextColor(func() style.Color {
					return accountExpiryColor(p, u.accountLook().v, time.Now())
				}))
			})
			accountDivider(p, false)
			ui.Column().Style(style.Width(208), style.NoShrink(true), style.MinWidth(0), style.Gap(2)).Children(func() {
				u.noticeSection(p, false)
			})
		})
	})
}

// accountCardPhone is the card in the phone home's scroll: identity and
// expiry on the first line, traffic and reset below, then actions and the
// site notice.
func (u *UI) accountCardPhone(p *pal) {
	ui.Box().Key("account-strip-phone").Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(space2, space3), style.Background(p.paper)).Children(func() {
		ui.Column().Key("account-card").Style(style.Width(style.Fill), style.Padding(space3), style.Gap(space3),
			style.Background(p.card), style.Radius(p.r(radiusCard)), style.BorderWidth(1), style.BorderColor(p.hair)).Children(func() {
			ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
				ui.Text(func() string { return accountNameText(u.accountLook().v) }).Style(style.FontSize(phoneTextRow), style.FontWeight(600), style.TextColor(p.ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
				ui.Text(func() string {
					return fmt.Sprintf(i18n.T("到期 %s", "Expires %s"), accountExpiryText(u.accountLook().v))
				}).Style(style.FontSize(phoneTextMeta), style.FontWeight(600), style.NoShrink(true), style.TextColor(func() style.Color {
					return accountExpiryColor(p, u.accountLook().v, time.Now())
				}))
			})
			accountDivider(p, true)
			ui.Row().Style(style.Gap(space3), style.Align(style.Start)).Children(func() {
				ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(i18n.T("已用 / 总流量", "Used / total")).Style(style.FontSize(phoneTextLabel), style.TextColor(p.mute), style.LetterSpacing(trackLabel), style.NoWrap(true))
					ui.Text(func() string { return accountTrafficText(u.accountLook().v) }).Style(style.FontSize(phoneTextNote), style.FontWeight(600), style.TextColor(p.ink), style.FontFeatures("tnum"), style.SingleLine(true))
					ui.Show(func() bool {
						v := u.accountLook().v
						return v.Loaded && v.Total > 0
					}, func() {
						ui.DynamicOn(func() accountLook { return u.accountLook() }, func(l accountLook) {
							frac := accountTrafficFrac(l.v)
							meter(p, frac, accountTrafficColor(p, l.v), 3).Style(style.Width(style.Fill))
						})
					})
				})
				ui.Column().Style(style.Width(86), style.NoShrink(true), style.Gap(2)).Children(func() {
					ui.Text(i18n.T("流量重置", "Traffic reset")).Style(style.FontSize(phoneTextLabel), style.TextColor(p.mute), style.LetterSpacing(trackLabel), style.NoWrap(true))
					ui.Text(func() string { return accountResetText(u.accountLook().v, time.Now()) }).Style(style.FontSize(phoneTextNote), style.FontWeight(600), style.TextColor(p.ink), style.SingleLine(true))
				})
			})
			u.accountActions(p, true)
			accountDivider(p, true)
			u.noticeSection(p, true)
		})
	})
}

// accountSubscriptionVersionText is the subscription's own update date as
// the account card shows it; no date yet reads as a dash.
func accountSubscriptionVersionText(date string) string {
	if strings.TrimSpace(date) == "" {
		date = "—"
	}
	return fmt.Sprintf(i18n.T("订阅版本：%s", "Subscription version: %s"), date)
}

// accountActions are the account's ways out: sign out back to the login
// screen, and on desktop hide the main window into the tray. On a phone,
// the row also shows the subscription's update date and its update button.
func (u *UI) accountActions(p *pal, phone bool) {
	if phone && !desktopServices() {
		ui.Row().Key("account-actions").Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(func() string {
				return accountSubscriptionVersionText(u.snap.Get().SubscriptionDate)
			}).Key("account-sub-version").Style(style.FontSize(phoneTextLabel), style.TextColor(p.mute), style.Grow(1), style.Basis(0), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
			updLabel := func() string {
				if u.subUpd.Get() {
					return i18n.T("更新中…", "Updating…")
				}
				return i18n.T("更新订阅", "Update subscription")
			}
			upd := phoneBtnSmallOf(p, updLabel, u.subUpd.Get, 10)
			upd.Key("account-sub-update").OnClick(u.updateSubscription)
			logout := phoneBtnSmallOf(p, func() string { return i18n.T("退出登录", "Sign out") }, nil, 10)
			logout.Key("account-logout").OnClick(func() {
				u.xbLogout()
			})
		})
		return
	}
	rowStyle := []style.Attr{style.Gap(space2), style.Align(style.Center)}
	if phone {
		rowStyle = append(rowStyle, style.Justify(style.End))
	} else {
		rowStyle = append(rowStyle, style.Margin(2, 0, 0, 0))
	}
	ui.Row().Key("account-actions").Style(rowStyle...).Children(func() {
		label := i18n.T("退出登录", "Sign out")
		var logout ui.Element
		if phone {
			logout = phoneBtnSmall(p, label)
		} else {
			logout = button(p, label, ctlDanger, ctlS)
		}
		logout.Key("account-logout").OnClick(func() {
			u.xbLogout()
		})
		ui.Show(func() bool { return desktopServices() }, func() {
			label := i18n.T("放进托盘", "Minimize to tray")
			var put ui.Element
			if phone {
				put = phoneBtnSmall(p, label)
			} else {
				put = button(p, label, ctlPlain, ctlS)
			}
			put.Key("account-tray").OnClick(func() {
				u.hideWindow()
			})
		})
	})
}
