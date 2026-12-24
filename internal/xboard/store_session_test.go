package xboard

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func checkNoPlainPassword(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("legacy-secret")) || bytes.Contains(data, []byte(`"password"`)) {
		t.Fatalf("plaintext password retained in %s", path)
	}
}

func TestSessionPasswordScope(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := Account{PanelURL: "https://p.example", Email: "a@example.org", Password: "legacy-secret", Token: "token"}
	if err := s.Save(a); err != nil {
		t.Fatal(err)
	}
	checkNoPlainPassword(t, s.Path())
	l := SavedLogin{PanelURL: "p.example/", Email: a.Email, Password: a.Password, Save: true}
	if l.PasswordFor(a) != a.Password {
		t.Fatal("normalized panel did not match")
	}
	other := a
	other.Email = "other@example.org"
	if l.PasswordFor(other) != "" {
		t.Fatal("password crossed accounts")
	}
	other = a
	other.PanelURL += "/other"
	if l.PasswordFor(other) != "" {
		t.Fatal("password crossed panels")
	}
	saveErr := s.SaveLogin(l)
	checkNoPlainPassword(t, s.loginPath)
	got, ok := s.LoadLogin()
	if !ok || (saveErr == nil && got != l) || (saveErr != nil && got.Password != "") {
		t.Fatal("unexpected remembered login after protection attempt")
	}
	if session, ok := s.Load(); !ok || session.Password != "" || session.Token != a.Token {
		t.Fatal("session load must restore only session data")
	}
	l.Save = false
	if err := s.SaveLogin(l); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.LoadLogin(); !ok || got.Password != "" || got.Save || l.PasswordFor(a) != "" {
		t.Fatal("saving disabled but password available")
	}
	checkNoPlainPassword(t, s.loginPath)
}

func TestSessionLegacyMigration(t *testing.T) {
	for _, pref := range []string{"absent", "disabled", "remembered", "invalid-sealed"} {
		t.Run(pref, func(t *testing.T) {
			dir := t.TempDir()
			account := `{"panel_url":"https://p.example","email":"a@example.org","password":"legacy-secret","token":"token"}`
			if err := os.WriteFile(filepath.Join(dir, "xboard.json"), []byte(account), 0o600); err != nil {
				t.Fatal(err)
			}
			if pref != "absent" {
				fields := `"save":true`
				if pref == "disabled" {
					fields = `"save":false`
				} else if pref == "invalid-sealed" {
					fields += `,"protected_password":"invalid"`
				}
				form := `{"panel_url":"https://p.example","email":"a@example.org","password":"legacy-secret",` + fields + `}`
				if err := os.WriteFile(filepath.Join(dir, "xboard-login.json"), []byte(form), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			checkNoPlainPassword(t, s.Path())
			a, ok := s.Load()
			if !ok || a.Password != "" || a.Token != "token" {
				t.Fatal("unexpected migrated session")
			}
			l, ok := s.LoadLogin()
			if ok != (pref != "absent") {
				t.Fatal("unexpected login preference")
			}
			if ok {
				checkNoPlainPassword(t, s.loginPath)
			}
			if pref == "remembered" {
				if _, err := protectPassword("probe"); err == nil && l.PasswordFor(a) != "legacy-secret" {
					t.Fatal("remembered password not migrated")
				}
			} else if l.Password != "" {
				t.Fatal("unexpected plaintext fallback")
			}
		})
	}
}
