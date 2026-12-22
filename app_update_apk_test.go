package main

import (
	"testing"

	"github.com/oboo/moho/internal/i18n"
)

func TestAPKUpdateArch(t *testing.T) {
	for goarch, want := range map[string]string{"arm64": "arm64", "arm": "armv7", "amd64": "arm64"} {
		if got := apkArch(goarch); got != want {
			t.Errorf("apkArch(%q) = %q, want %q", goarch, got, want)
		}
	}
}

func TestAPKUpdateNewerVersion(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{
		{"0.4.14", "0.4.13", true},
		{"0.10.0", "0.9.9", true},
		{"1.0", "0.99.99", true},
		{"0.4.13", "0.4.13", false},
		{"0.4.13.0", "0.4.13", false},
		{"0.4.13.1", "0.4.13", true},
		{"0.4.12", "0.4.13", false},
		{"0.4.14", "dev", false},
		{"0.4.14-beta.1", "0.4.13", false},
		{"", "0.4.13", false},
	} {
		if got := newerVersion(c.latest, c.current); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v, want %v", c.latest, c.current, got, c.want)
		}
	}
}

func TestAPKPackageText(t *testing.T) {
	i18n.Set("zh")
	t.Cleanup(func() { i18n.Set("zh") })
	for _, c := range []struct {
		arch string
		size int64
		want string
	}{
		{"arm64", 39653945, "安装包 arm64 · 37.8 MB"},
		{"armv7", 0, "安装包 armv7 · 大小未知"},
		{"", 0, "安装包 架构未知 · 大小未知"},
	} {
		if got := apkPackageText(c.arch, c.size); got != c.want {
			t.Errorf("apkPackageText(%q, %d) = %q, want %q", c.arch, c.size, got, c.want)
		}
	}
	i18n.Set("en")
	if got, want := apkPackageText("", 0), "Package: unknown architecture · unknown size"; got != want {
		t.Errorf("en = %q, want %q", got, want)
	}
}

// The found update opens instead of installing: no download, no restart.
func TestAPKUpdateOpens(t *testing.T) {
	a := &App{}
	opened := 0
	a.upd.found, a.upd.status = &foundUpdate{Version: "9.9.9", open: func() { opened++ }}, updateAvailable
	a.startUpdate()
	if opened != 1 {
		t.Fatalf("opened %d times", opened)
	}
	if v := a.updateView(); v == nil || v.Status != updateAvailable {
		t.Fatalf("status after open: %+v", v)
	}
}
