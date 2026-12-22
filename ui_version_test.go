package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/oboo/moho/internal/i18n"
)

func TestVersionBadgeText(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"3.0.0", "v3.0"},
		{"v3.0.0", "v3.0"},
		{"3.1.0", "v3.1"},
		{"3.0.1", "v3.0.1"},
		{"3.0.0-beta.1", "v3.0-beta.1"},
		{"", ""},
	} {
		if got := versionBadgeText(c.in); got != c.want {
			t.Errorf("versionBadgeText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestHomeVersionBadgeTopLeft(t *testing.T) {
	defer i18n.Set("zh")
	u := fixtureUI()
	tt := ui.NewTester(u.view, 960, 660)
	actPhoneSettle(tt)
	b, ok := tt.Find("v3.0")
	if !ok {
		t.Fatalf("no version badge on the board: %q", tt.Texts())
	}
	if b.X > 40 || b.Y > 130 {
		t.Errorf("version badge %v is not at the board's top left", b)
	}
	if label, ok := tt.Find("其他流量的出口"); ok && b.X >= label.X {
		t.Errorf("version badge %v is not left of the title %v", b, label)
	}
}

func TestPhoneVersionBadgeTopLeft(t *testing.T) {
	defer i18n.Set("zh")
	_, tt := phoneFixture(t)
	b, ok := tt.Find("v3.0")
	if !ok {
		t.Fatalf("no version badge on the phone home: %q", tt.Texts())
	}
	if b.X > 60 || b.Y > 80 {
		t.Errorf("phone version badge %v is not at the home's top left", b)
	}
}
