package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func noticeFixtureUI(t *testing.T, goos string) *UI {
	t.Helper()
	old := nativeGuideOS
	nativeGuideOS = goos
	t.Cleanup(func() { nativeGuideOS = old })
	u := fixtureUI()
	u.editSnap(func(s *Snapshot) {
		s.Account = &AccountView{Username: "大水牛用户", Email: "me@example.com", Loaded: true}
		s.Notices = []NoticeView{{ID: 5, Title: "新公告", Content: "**重要** 线路升级", CreatedAt: 1700000000}}
		s.NoticesLoaded = true
		s.NoticesNew = true
	})
	return u
}

func TestNoticePopupPlatforms(t *testing.T) {
	for _, goos := range []string{"android", "windows", "darwin"} {
		if !noticePopupPlatform(goos) {
			t.Errorf("noticePopupPlatform(%q) = false, want true", goos)
		}
	}
	for _, goos := range []string{"linux", "ios", "js", "freebsd"} {
		if noticePopupPlatform(goos) {
			t.Errorf("noticePopupPlatform(%q) = true, want false", goos)
		}
	}
}

func TestNoticeFirstOpenAutoPopup(t *testing.T) {
	for _, goos := range []string{"android", "windows", "darwin"} {
		u := noticeFixtureUI(t, goos)
		tt := boardTester(u, 1060, 760)
		tt.Advance(100 * time.Millisecond)
		if !u.pu.noticeOpen.Peek() {
			t.Fatalf("%s: notice popup did not open on first run", goos)
		}
		for _, want := range []string{"站点公告", "新公告", "重要"} {
			if !hasTextPart(tt, want) {
				t.Errorf("%s: popup lacks %q: %q", goos, want, tt.Texts())
			}
		}
		if u.snap.Get().NoticesNew {
			t.Errorf("%s: New flag not cleared after popup opened", goos)
		}
		if err := tt.Click("关闭"); err != nil {
			t.Fatalf("%s: close popup: %v", goos, err)
		}
		tt.Advance(50 * time.Millisecond)
		if u.pu.noticeOpen.Peek() {
			t.Errorf("%s: popup still open after close", goos)
		}
	}
}

func TestNoticeNoAutoPopupOnWebOrSeen(t *testing.T) {
	for _, goos := range []string{"linux", "ios", "js"} {
		u := noticeFixtureUI(t, goos)
		tt := ui.NewTester(u.view, 1060, 760)
		tt.Frame()
		tt.Advance(100 * time.Millisecond)
		if u.pu.noticeOpen.Peek() {
			t.Errorf("%s: notice popup opened on unsupported platform", goos)
		}
	}
	// Already-seen notices must not pop again.
	old := nativeGuideOS
	nativeGuideOS = "windows"
	t.Cleanup(func() { nativeGuideOS = old })
	u := fixtureUI()
	u.editSnap(func(s *Snapshot) {
		s.Account = &AccountView{Username: "大水牛用户", Loaded: true}
		s.Notices = []NoticeView{{ID: 5, Title: "旧公告", Content: "已读"}}
		s.NoticesLoaded = true
		s.NoticesNew = false
	})
	tt := ui.NewTester(u.view, 1060, 760)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	if u.pu.noticeOpen.Peek() {
		t.Fatal("seen notice popped up again")
	}
	// The manual notice button still opens it and marks new as read.
	if err := tt.Click("旧公告"); err != nil {
		t.Fatalf("manual notice button: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if !u.pu.noticeOpen.Peek() {
		t.Fatal("manual notice dialog did not open")
	}
}

func TestNoticeAutoPopupWaitsForGuide(t *testing.T) {
	u := noticeFixtureUI(t, "windows")
	u.guide.step.Set(1)
	tt := boardTester(u, 1060, 760)
	tt.Advance(100 * time.Millisecond)
	if u.pu.noticeOpen.Peek() {
		t.Fatal("notice popup opened while the guide was still active")
	}
	u.guide.step.Set(0)
	tt.Advance(100 * time.Millisecond)
	if !u.pu.noticeOpen.Peek() {
		t.Fatal("notice popup did not open after the guide finished")
	}
}
