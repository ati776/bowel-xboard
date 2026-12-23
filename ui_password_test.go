package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestXboardPasswordInputKeepsValueFocusAndCaret(t *testing.T) {
	u := xboardLoginUI(t, nil)
	u.xb.email.Set("user@example.com")
	u.xb.password.Set("secret")
	tt := ui.NewTester(u.view, 1000, 760)
	tt.Frame()

	if err := tt.Click("密码"); err != nil {
		t.Fatalf("focus password: %v", err)
	}
	tt.Key(0, ui.KeyEnd)
	tt.Type("123")
	if got := u.xb.password.Peek(); got != "secret123" {
		t.Fatalf("password = %q", got)
	}
	st := tt.TextInputState()
	if !st.Traits.Secure || st.Text != "" {
		t.Fatalf("password starts visible: %+v", st)
	}
	if r, ok := tt.Find("显示密码"); !ok || r.W < 44 || r.H < 44 {
		t.Fatalf("eye touch target = %v (found=%v), want at least 44x44", r, ok)
	}
	// Put the caret in the middle, then toggle twice. The value, the focus
	// and the caret must all survive.
	tt.Key(0, ui.KeyHome)
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyRight)
	if err := tt.Click("显示密码"); err != nil {
		t.Fatalf("eye click: %v", err)
	}
	tt.Frame()
	if !u.xb.showPassword.Peek() {
		t.Fatal("eye did not reveal the password")
	}
	st = tt.TextInputState()
	if st.Traits.Secure || st.Text != "secret123" {
		t.Fatalf("shown state = %+v", st)
	}
	if st.Start != 3 || st.End != 3 {
		t.Fatalf("caret moved on reveal: %d..%d, want 3..3", st.Start, st.End)
	}
	if !tt.Focused("密码") {
		t.Fatal("focus left the password field after clicking the eye")
	}
	if got := u.xb.password.Peek(); got != "secret123" {
		t.Fatalf("password changed on reveal: %q", got)
	}
	if err := tt.Click("隐藏密码"); err != nil {
		t.Fatalf("eye second click: %v", err)
	}
	tt.Frame()
	if u.xb.showPassword.Peek() {
		t.Fatal("eye did not hide the password again")
	}
	if !tt.Focused("密码") {
		t.Fatal("focus left the password field after hiding")
	}
	if err := tt.Click("显示密码"); err != nil {
		t.Fatalf("eye third click: %v", err)
	}
	tt.Frame()
	st = tt.TextInputState()
	if st.Traits.Secure || st.Text != "secret123" || st.Start != 3 || st.End != 3 {
		t.Fatalf("caret/value lost after hide/show: %+v", st)
	}
	if got := u.xb.password.Peek(); got != "secret123" {
		t.Fatalf("password changed after hide/show: %q", got)
	}
	// A single mode switch resets visibility to hidden.
	u.xbSetMode(xbModeRegister)
	tt.Frame()
	if u.xb.showPassword.Peek() {
		t.Fatal("login password visibility not reset after switching mode")
	}
}

func TestXboardPasswordInputAllModesAndLayout(t *testing.T) {
	u := xboardLoginUI(t, nil)
	u.xb.password.Set("login-secret")
	tt := ui.NewTester(u.view, 1000, 760)
	tt.Frame()
	inInfo, inOK := tt.AccessByRole(ui.RoleTextField, "密码")
	eye, eyeOK := tt.Find("显示密码")
	if !inOK || !eyeOK {
		t.Fatalf("login fields missing: input=%v eye=%v", inOK, eyeOK)
	}
	in := inInfo.Bounds
	if passwordFieldH < 48 || passwordFieldH > 52 {
		t.Errorf("password field height constant = %.1f, want 48–52", passwordFieldH)
	}
	if r := passwordInputRadius(&lightPal); r < 8 || r > 12 {
		t.Errorf("password field radius = %.1f, want 8–12", r)
	}
	// The input and the eye button must share the same field row, not have
	// the input float above an empty frame.
	if d := absF((in.Y + in.H/2) - (eye.Y + eye.H/2)); d > 3 {
		t.Errorf("password input and eye are misaligned by %.1f DIPs: input=%v eye=%v", d, in, eye)
	}
	if eye.W < 44 || eye.H < 44 {
		t.Errorf("eye touch target = %v, want at least 44x44", eye)
	}
	if eye.X < in.X || eye.X+eye.W < in.X+in.W {
		t.Errorf("desktop eye %v is not to the right of input %v", eye, in)
	}

	// Phone layout: the same 48-DIP field and 44-DIP eye stay on one row,
	// with the eye inside the field's right edge.
	phone := xboardLoginUI(t, nil)
	phone.xb.password.Set("phone-secret")
	pt := ui.NewTester(phone.view, 390, 844)
	pt.Frame()
	pinInfo, pok := pt.AccessByRole(ui.RoleTextField, "密码")
	peye, peok := pt.Find("显示密码")
	if !pok || !peok {
		t.Fatalf("phone login fields missing: input=%v eye=%v", pok, peok)
	}
	pin := pinInfo.Bounds
	if d := absF((pin.Y + pin.H/2) - (peye.Y + peye.H/2)); d > 3 {
		t.Errorf("phone input and eye misaligned by %.1f: input=%v eye=%v", d, pin, peye)
	}
	if peye.W < 44 || peye.H < 44 || peye.X < pin.X+pin.W-2 {
		t.Errorf("phone eye %v is not a 44+ touch target beside input %v", peye, pin)
	}

	// Register form: eye reveals the typed value without clearing it.
	u.xbSetMode(xbModeRegister)
	u.xb.regPassword.Set("reg-secret")
	tt.Frame()
	if err := tt.Click("密码"); err != nil {
		t.Fatalf("register password focus: %v", err)
	}
	if err := tt.Click("显示密码"); err != nil {
		t.Fatalf("register eye: %v", err)
	}
	tt.Frame()
	st := tt.TextInputState()
	if !u.xb.showRegPassword.Peek() || st.Traits.Secure || st.Text != "reg-secret" {
		t.Fatalf("register reveal state shown=%v state=%+v", u.xb.showRegPassword.Peek(), st)
	}
	if !tt.Focused("密码") {
		t.Fatal("register password lost focus on reveal")
	}

	// Forget-password form has the same standard password input.
	u.xbSetMode(xbModeForget)
	u.xb.forgetPassword.Set("forget-secret")
	tt.Frame()
	if err := tt.Click("新密码"); err != nil {
		t.Fatalf("forget password focus: %v", err)
	}
	if err := tt.Click("显示密码"); err != nil {
		t.Fatalf("forget eye: %v", err)
	}
	tt.Frame()
	st = tt.TextInputState()
	if !u.xb.showForgetPassword.Peek() || st.Traits.Secure || st.Text != "forget-secret" {
		t.Fatalf("forget reveal state shown=%v state=%+v", u.xb.showForgetPassword.Peek(), st)
	}
	if !tt.Focused("新密码") {
		t.Fatal("forget password lost focus on reveal")
	}
}
