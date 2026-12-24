package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/oboo/moho/internal/xboard"
)

func xboardLoginUI(t *testing.T, a *App) *UI {
	t.Helper()
	u := fixtureUI()
	u.app = a
	u.editSnap(func(s *Snapshot) { s.Providers = nil })
	u.setup.on.Set(true)
	u.xb.manual.Set(false)
	u.xb.mode.Set(xbModeLogin)
	return u
}

// 登录页密码框有眼睛可切换明文，并有“保存账号密码”复选框。
func TestXboardLoginPasswordEyeAndRemember(t *testing.T) {
	u := xboardLoginUI(t, nil)
	u.xb.email.Set("user@example.com")
	u.xb.password.Set("secret")
	tt := ui.NewTester(u.view, 1000, 760)
	tt.Frame()
	if !tt.HasText("保存账号密码") {
		t.Fatalf("login lacks remember checkbox: %q", tt.Texts())
	}
	if !tt.Checked("保存账号密码") {
		t.Fatal("remember checkbox should default on")
	}
	if err := tt.Click("显示密码"); err != nil {
		t.Fatalf("eye button: %v", err)
	}
	tt.Frame()
	if !u.xb.showPassword.Peek() || !tt.HasText("隐藏密码") {
		t.Fatalf("password eye did not reveal: shown=%v texts=%q", u.xb.showPassword.Peek(), tt.Texts())
	}
	if err := tt.Click("隐藏密码"); err != nil {
		t.Fatalf("eye button second click: %v", err)
	}
	tt.Frame()
	if u.xb.showPassword.Peek() {
		t.Fatal("password eye did not hide again")
	}
	if err := tt.Click("保存账号密码"); err != nil {
		t.Fatalf("remember checkbox click: %v", err)
	}
	tt.Frame()
	if u.xb.saveLogin.Peek() || tt.Checked("保存账号密码") {
		t.Fatalf("remember checkbox did not toggle off: signal=%v", u.xb.saveLogin.Peek())
	}
	// Register form has its own eye after the password field.
	u.xbSetMode(xbModeRegister)
	tt.Frame()
	if err := tt.Click("显示密码"); err != nil {
		t.Fatalf("register password eye: %v", err)
	}
	tt.Frame()
	if !u.xb.showRegPassword.Peek() {
		t.Fatal("register password eye did not reveal")
	}
}

// fill 只更新面板和邮箱，不能把正在输入的密码清空或换成别的账号的密码。
func TestXboardFillKeepsPassword(t *testing.T) {
	st, err := xboard.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SaveLogin(xboard.SavedLogin{PanelURL: "https://old.example", Email: "old@example.com", Save: false})
	a := &App{xb: st}
	u := xboardLoginUI(t, a)
	u.xb.password.Set("typed-secret")
	u.xb.fill(xboard.Account{PanelURL: "https://new.example", Email: "new@example.com"})
	if got := u.xb.password.Peek(); got != "typed-secret" {
		t.Fatalf("fill replaced password with %q", got)
	}
	if got := u.xb.panel.Peek(); got != "https://new.example" {
		t.Fatalf("fill panel = %q", got)
	}
	if got := u.xb.email.Peek(); got != "new@example.com" {
		t.Fatalf("fill email = %q", got)
	}
}

// 保存账号密码：勾选时保存并回填，取消勾选时不落盘密码。
func TestXboardLoginRememberRoundTrip(t *testing.T) {
	st, err := xboard.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &App{xb: st}
	u := xboardLoginUI(t, a)
	u.xb.panel.Set("https://panel.example")
	u.xb.email.Set("user@example.com")
	u.xb.password.Set("secret")
	u.xbSaveLoginChanged()
	pref, ok := st.LoadLogin()
	if !u.xb.saveLogin.Peek() {
		// No protected credential backend on this platform: saving must fail
		// closed instead of writing the password in clear text.
		if u.xb.err.Peek() == "" || !ok || pref.Save || pref.Password != "" || pref.PanelURL != "https://panel.example" || pref.Email != "user@example.com" {
			t.Fatalf("unsupported protection did not fail closed: err=%q pref=%+v ok=%v", u.xb.err.Peek(), pref, ok)
		}
		return
	}
	if !ok || !pref.Save || pref.PanelURL != "https://panel.example" || pref.Email != "user@example.com" || pref.Password != "secret" {
		t.Fatalf("saved login = %+v, %v", pref, ok)
	}
	// Signed out restores the remembered form.
	u.xbSignedOut()
	if got := u.xb.email.Peek(); got != "user@example.com" {
		t.Fatalf("email after sign out = %q", got)
	}
	if got := u.xb.password.Peek(); got != "secret" {
		t.Fatalf("password after sign out = %q", got)
	}
	// Unchecked clears the saved password but remembers the preference.
	u.xb.saveLogin.Set(false)
	u.xbSaveLoginChanged()
	pref, ok = st.LoadLogin()
	if !ok || pref.Save || pref.Password != "" || pref.Email != "user@example.com" {
		t.Fatalf("saved login with saving off = %+v, %v", pref, ok)
	}
	u.xb.password.Set("secret")
	u.xbSignedOut()
	if got := u.xb.saveLogin.Peek(); got {
		t.Fatal("remember preference did not stay off")
	}
	if got := u.xb.password.Peek(); got != "" {
		t.Fatalf("password restored while saving is off: %q", got)
	}
}

// 首次登录等待时显示一条谚语/笑话，并随轮换信号切换。
func TestXboardLoginQuipWhileBusy(t *testing.T) {
	u := xboardLoginUI(t, nil)
	u.xb.busy.Set(true)
	tt := ui.NewTester(u.view, 1000, 760)
	tt.Frame()
	if !tt.HasText(xbQuips[0][0]) {
		t.Fatalf("busy login lacks quip %q: %q", xbQuips[0][0], tt.Texts())
	}
	u.xb.quip.Set(1)
	tt.Frame()
	if !tt.HasText(xbQuips[1][0]) || tt.HasText(xbQuips[0][0]) {
		t.Fatalf("quip did not rotate: %q", tt.Texts())
	}
	u.xb.busy.Set(false)
	tt.Frame()
	if tt.HasText(xbQuips[1][0]) {
		t.Fatal("quip still shown after sign-in finished")
	}
}

// 退出登录在界面上立即生效，不等待后台删除订阅/重载内核。
func TestXboardLogoutReturnsImmediately(t *testing.T) {
	st, err := xboard.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	acct := xboard.Account{PanelURL: "https://panel.example", Email: "user@example.com"}
	if err := st.Save(acct); err != nil {
		t.Fatal(err)
	}
	a := &App{xb: st, emitQueued: true}
	u := xboardLoginUI(t, a)
	u.xbApplyAccount(acct)

	// A ticket thread and draft are open when the user signs out.
	u.tk.open.Set(9)
	u.tk.detailID.Set(9)
	u.tk.reply.Set("draft reply")
	u.tk.compose.Set(true)
	u.tk.closeDlg.Set(true)
	u.tk.viewer.Set(&ticketImageView{Name: "shot.png"})
	u.pu.buy.Set(true)
	u.pu.tradeNo.Set("T9")
	u.pu.noticeOpen.Set(true)
	u.pu.refreshBusy.Set(true)

	// Hold the account lock so the background cleanup cannot finish.
	a.xbMu.Lock()
	u.xbLogout()
	if u.tk.open.Peek() != 0 || u.tk.detailID.Peek() != 0 || u.tk.reply.Peek() != "" ||
		u.tk.compose.Peek() || u.tk.closeDlg.Peek() || u.tk.viewer.Peek() != nil {
		a.xbMu.Unlock()
		t.Fatal("sign-out left the previous account's ticket UI open")
	}
	if u.pu.buy.Peek() || u.pu.tradeNo.Peek() != "" || u.pu.noticeOpen.Peek() || u.pu.refreshBusy.Peek() {
		a.xbMu.Unlock()
		t.Fatal("sign-out left the previous account's purchase UI open")
	}
	if u.xb.has.Peek() || !u.xb.relogin.Peek() || !u.setup.on.Peek() || u.xb.busy.Peek() {
		a.xbMu.Unlock()
		t.Fatalf("sign-out was not immediate: has=%v relogin=%v setup=%v busy=%v",
			u.xb.has.Peek(), u.xb.relogin.Peek(), u.setup.on.Peek(), u.xb.busy.Peek())
	}
	// A start-up refresh finishing now must not put the account back.
	u.xboardAfterSync(nil)
	if u.xb.has.Peek() {
		a.xbMu.Unlock()
		t.Fatal("start-up refresh restored the signed-out account")
	}
	if _, ok := st.Load(); !ok {
		a.xbMu.Unlock()
		t.Fatal("account was cleared before the cleanup lock was released")
	}
	a.xbMu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, ok := st.Load(); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background sign-out did not clear the account")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
