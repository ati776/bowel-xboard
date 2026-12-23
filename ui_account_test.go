package main

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/oboo/moho/internal/xboard"
)

func accountCardSnap(t *testing.T) *UI {
	t.Helper()
	u := fixtureUI()
	now := time.Now()
	u.editSnap(func(s *Snapshot) {
		s.Account = &AccountView{
			Username:    "大水牛用户",
			Email:       "mengkun520@gmail.com",
			Loaded:      true,
			Used:        120 * 1024 * 1024 * 1024, // 120 GB (binary)
			Total:       500 * 1024 * 1024 * 1024,
			NextResetAt: now.Add(10*24*time.Hour + 2*time.Hour).Unix(),
			ExpiredAt:   time.Date(2027, 2, 28, 12, 0, 0, 0, time.Local).Unix(),
		}
	})
	return u
}

func TestAccountCardDesktop(t *testing.T) {
	u := accountCardSnap(t)
	tt := boardTester(u, 1060, 760)
	shot(t, tt, "account-card-desktop")
	for _, want := range []string{"大水牛用户", "mengkun520@gmail.com", "已用 / 总流量", "还有 10 天", "流量重置", "订阅到期", "2027年2月28日", "退出登录", "放进托盘"} {
		if !hasTextPart(tt, want) {
			t.Errorf("desktop account card lacks %q: %q", want, tt.Texts())
		}
	}
	if !strings.Contains(strings.Join(tt.Texts(), " "), "120 GB / 500 GB") {
		t.Errorf("desktop account card traffic missing: %q", tt.Texts())
	}
	noUntracked(t, tt)
	closes := u.closes
	if err := tt.Click("放进托盘"); err != nil {
		t.Fatalf("click minimize to tray: %v", err)
	}
	if u.closes != closes+1 {
		t.Fatalf("closes = %d, want %d", u.closes, closes+1)
	}
}

func TestAccountCardPhone(t *testing.T) {
	u := accountCardSnap(t)
	tt := ui.NewTester(u.view, 390, 844)
	phoneSettle(tt)
	shot(t, tt, "account-card-phone")
	for _, want := range []string{"大水牛用户", "已用 / 总流量", "还有 10 天", "2027年2月28日", "到期", "退出登录", "放进托盘"} {
		if !hasTextPart(tt, want) {
			t.Errorf("phone account card lacks %q: %q", want, tt.Texts())
		}
	}
	noUntracked(t, tt)
}

// TestAccountCardPhoneSubscription: on a phone the action row carries the
// subscription version on the left and 更新订阅 before 退出登录, all on one
// line and without showing the raw 更新日期 entry.
func TestAccountCardPhoneSubscription(t *testing.T) {
	was := onMobile
	onMobile = true
	defer func() { onMobile = was }()
	u := accountCardSnap(t)
	u.editSnap(func(s *Snapshot) { s.SubscriptionDate = "2026年12月21日" })
	tt := ui.NewTester(u.view, 360, 844)
	defer tt.Close()
	phoneSettle(tt)
	shot(t, tt, "account-card-phone-subscription")
	for _, want := range []string{"订阅版本：2026年12月21日", "更新订阅", "退出登录"} {
		if !hasTextPart(tt, want) {
			t.Errorf("phone account card lacks %q: %q", want, tt.Texts())
		}
	}
	if hasTextPart(tt, "更新日期") {
		t.Errorf("phone account card shows the raw update-date entry: %q", tt.Texts())
	}
	ver, okv := tt.Find("订阅版本：2026年12月21日")
	upd, oku := tt.Find("更新订阅")
	out, oko := tt.Find("退出登录")
	if !okv || !oku || !oko {
		t.Fatalf("phone action row parts: version=%v update=%v logout=%v", okv, oku, oko)
	}
	if ver.X+ver.W > upd.X+0.5 || upd.X+upd.W > out.X+0.5 {
		t.Errorf("phone action row overlaps: version %v update %v logout %v", ver, upd, out)
	}
	if out.X+out.W > 360 {
		t.Errorf("phone logout runs past the screen: %v", out)
	}
	if err := tt.Click("更新订阅"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("更新中…") {
		t.Error("phone update button stuck updating")
	}
	noUntracked(t, tt)
}

func TestAccountSubscriptionVersionText(t *testing.T) {
	if got := accountSubscriptionVersionText(""); got != "订阅版本：—" {
		t.Errorf("empty version = %q", got)
	}
	if got := accountSubscriptionVersionText("2026年12月21日"); got != "订阅版本：2026年12月21日" {
		t.Errorf("version = %q", got)
	}
}

func TestAccountCardHiddenWhenSignedOut(t *testing.T) {
	u := fixtureUI()
	tt := boardTester(u, 1060, 760)
	if hasTextPart(tt, "已用 / 总流量") || hasTextPart(tt, "流量重置") {
		t.Fatalf("signed-out home shows the account card: %q", tt.Texts())
	}
	u.editSnap(func(s *Snapshot) { s.Account = &AccountView{Email: "a@b.c"} })
	tt.Advance(200 * time.Millisecond)
	if !hasTextPart(tt, "a@b.c") || !hasTextPart(tt, "—") {
		t.Fatalf("details not loaded yet: %q", tt.Texts())
	}
}

func TestAccountResetAndExpiryText(t *testing.T) {
	now := time.Date(2027, 2, 25, 12, 0, 0, 0, time.Local)
	mk := func(d time.Duration) AccountView {
		return AccountView{Loaded: true, NextResetAt: now.Add(d).Unix()}
	}
	if got := accountResetText(mk(-time.Hour), now); !strings.Contains(got, "即将重置") {
		t.Errorf("past reset = %q", got)
	}
	if got := accountResetText(mk(3*time.Hour), now); !strings.Contains(got, "今天重置") {
		t.Errorf("under a day = %q", got)
	}
	if got := accountResetText(mk(26*time.Hour), now); !strings.Contains(got, "还有 1 天") {
		t.Errorf("26 hours = %q", got)
	}
	if got := accountResetText(mk(10*24*time.Hour+time.Hour), now); !strings.Contains(got, "还有 10 天") {
		t.Errorf("10 days = %q", got)
	}
	if got := accountResetText(AccountView{Loaded: false}, now); got != "—" {
		t.Errorf("unloaded reset = %q", got)
	}
	v := AccountView{Loaded: true, ExpiredAt: now.Add(2 * 24 * time.Hour).Unix()}
	if got := accountExpiryText(v); !strings.Contains(got, "2027") {
		t.Errorf("expiry = %q", got)
	}
	if got := accountExpiryText(AccountView{Loaded: true}); !strings.Contains(got, "长期有效") {
		t.Errorf("never expires = %q", got)
	}
}

func TestAccountTrafficText(t *testing.T) {
	if got := accountTrafficText(AccountView{}); got != "—" {
		t.Errorf("unloaded traffic = %q", got)
	}
	if got := accountTrafficText(AccountView{Loaded: true, Used: 1024 * 1024, Total: 10 * 1024 * 1024}); got != "1.00 MB / 10.0 MB" {
		t.Errorf("traffic = %q", got)
	}
}

func TestXbSignedOutShowsLogin(t *testing.T) {
	u := fixtureUI()
	u.xb.has.Set(true)
	u.xb.acct.Set(xboard.Account{Email: "me@example.com"})
	u.xb.dlg.Set(true)
	u.xb.manual.Set(true)
	u.xb.mode.Set(xbModeRegister)
	u.setup.on.Set(false)
	u.page.Set("activity")
	u.xbSignedOut()
	if u.setup.on.Peek() != true || u.page.Peek() != "home" {
		t.Fatalf("signed out state: setup=%v page=%q", u.setup.on.Peek(), u.page.Peek())
	}
	if u.xb.has.Peek() || u.xb.dlg.Peek() || u.xb.manual.Peek() || u.xb.mode.Peek() != xbModeLogin {
		t.Fatalf("signed out dialog state: has=%v dlg=%v manual=%v mode=%q",
			u.xb.has.Peek(), u.xb.dlg.Peek(), u.xb.manual.Peek(), u.xb.mode.Peek())
	}
	if !u.xb.relogin.Peek() {
		t.Fatal("relogin guard is off")
	}
	tt := boardTester(u, 1060, 760)
	if !hasTextPart(tt, "大水牛Pro登录") || !hasTextPart(tt, "登录并获取订阅") {
		t.Fatalf("signed out does not show the login page: %q", tt.Texts())
	}
	if !u.setup.on.Peek() {
		t.Fatal("takeover watcher left the login page early")
	}
}
