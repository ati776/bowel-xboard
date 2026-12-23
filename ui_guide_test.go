package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 引导：首次登录后从接管开关开始，三步依次高亮，完成/跳过后不再出现。
func TestGuideTutorial(t *testing.T) {
	guideTestOS(t, "windows")
	u := fixtureUI()
	u.editSnap(func(s *Snapshot) {
		s.Takeover.On = false
		s.Settings.GuideDone = false
	})
	u.armGuide()
	tt := ui.NewTester(u.view, 1060, 760)
	tt.Advance(time.Second)
	if got := u.guide.step.Peek(); got != 1 {
		t.Fatalf("step = %d, want 1", got)
	}
	for _, want := range []string{"第一步：开启接管", "1 / 3", "跳过教程", "下一步"} {
		if !tt.HasText(want) {
			t.Errorf("step 1 lacks %q: %q", want, tt.Texts())
		}
	}
	// 第一步高亮接管开关：卡片不遮住开关，且开关可以点到。
	if b := u.guide.takeEl.Bounds(); b.W <= 0 || b.H <= 0 {
		t.Fatalf("takeover switch bounds = %v", b)
	}
	// 高亮洞内可点到真实控件，遮罩外的底层界面不可点击。
	if err := tt.Click("接管"); err != nil {
		t.Fatalf("highlighted takeover switch is blocked: %v", err)
	}
	if err := tt.Click("购买"); err == nil {
		t.Fatalf("mask allowed a click on the titlebar behind it")
	}
	if err := tt.Click("下一步"); err != nil {
		t.Fatalf("step 1 next: %v", err)
	}
	tt.Frame()
	if got := u.guide.step.Peek(); got != 2 {
		t.Fatalf("step = %d, want 2", got)
	}
	for _, want := range []string{"第二步：更新订阅", "2 / 3", "更新订阅"} {
		if !tt.HasText(want) {
			t.Errorf("step 2 lacks %q: %q", want, tt.Texts())
		}
	}
	if b := u.guide.subEl.Bounds(); b.W <= 0 || b.H <= 0 {
		t.Fatalf("update subscription bounds = %v", b)
	}
	if err := tt.Click("下一步"); err != nil {
		t.Fatalf("step 2 next: %v", err)
	}
	tt.Frame()
	if got := u.guide.step.Peek(); got != 3 {
		t.Fatalf("step = %d, want 3", got)
	}
	for _, want := range []string{"第三步：检查网络", "3 / 3", "完成"} {
		if !tt.HasText(want) {
			t.Errorf("step 3 lacks %q: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("step 3 done: %v", err)
	}
	tt.Frame()
	if got := u.guide.step.Peek(); got != 0 {
		t.Fatalf("step after done = %d, want 0", got)
	}
	if !u.guide.done.Peek() {
		t.Fatalf("done signal is off")
	}
	for _, gone := range []string{"第一步：开启接管", "第二步：更新订阅", "第三步：检查网络"} {
		if tt.HasText(gone) {
			t.Errorf("guide still shows %q", gone)
		}
	}
	// 已完成的用户再次登录不会再弹出。
	u.armGuide()
	tt.Frame()
	if got := u.guide.step.Peek(); got != 0 {
		t.Fatalf("guide re-armed after done: step = %d", got)
	}
}

// 跳过教程也记住完成状态。
func TestGuideSkip(t *testing.T) {
	guideTestOS(t, "windows")
	u := fixtureUI()
	u.editSnap(func(s *Snapshot) {
		s.Takeover.On = false
		s.Settings.GuideDone = false
	})
	u.armGuide()
	tt := ui.NewTester(u.view, 1060, 760)
	tt.Advance(time.Second)
	if err := tt.Click("跳过教程"); err != nil {
		t.Fatalf("skip: %v", err)
	}
	tt.Frame()
	if u.guide.step.Peek() != 0 || !u.guide.done.Peek() {
		t.Fatalf("skip left step=%d done=%v", u.guide.step.Peek(), u.guide.done.Peek())
	}
}

// 设置里已看过引导时（GuideDone），登录后不再显示。
func TestGuideRespectsGuideDone(t *testing.T) {
	guideTestOS(t, "windows")
	u := fixtureUI()
	u.editSnap(func(s *Snapshot) {
		s.Takeover.On = false
		s.Settings.GuideDone = true
	})
	u.armGuide()
	if u.guide.step.Peek() != 0 {
		t.Fatalf("guide armed although GuideDone is set")
	}
}

// 窗口缩放后，引导高亮框必须跟到新的目标位置，不能停在首帧坐标。
func TestGuideTracksResize(t *testing.T) {
	guideTestOS(t, "windows")
	u := fixtureUI()
	u.editSnap(func(s *Snapshot) {
		s.Takeover.On = false
		s.Settings.GuideDone = false
	})
	u.armGuide()
	tt := ui.NewTester(u.view, 1060, 760)
	tt.Advance(time.Second)
	tt.Resize(1280, 860)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	b, want := u.guide.box.Peek(), u.guide.takeEl.Bounds()
	if want.W <= 0 || want.H <= 0 {
		t.Fatalf("takeover bounds = %v", want)
	}
	if absF(b.X-want.X) > .5 || absF(b.Y-want.Y) > .5 || absF(b.W-want.W) > .5 || absF(b.H-want.H) > .5 {
		t.Fatalf("guide box after resize = %v, want target %v", b, want)
	}
	// The highlighted switch remains reachable after the resize.
	if err := tt.Click("接管"); err != nil {
		t.Fatalf("highlighted takeover switch after resize: %v", err)
	}
	if err := tt.Click("下一步"); err != nil {
		t.Fatalf("next after resize: %v", err)
	}
	tt.Frame()
	tt.Frame()
	b, want = u.guide.box.Peek(), u.guide.subEl.Bounds()
	if want.W <= 0 || want.H <= 0 {
		t.Fatalf("update subscription bounds = %v", want)
	}
	if absF(b.X-want.X) > .5 || absF(b.Y-want.Y) > .5 || absF(b.W-want.W) > .5 || absF(b.H-want.H) > .5 {
		t.Fatalf("guide step 2 box = %v, want target %v", b, want)
	}
}

func absF(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// guideTestOS runs a test as if on goos, for the guide's platform gate.
func guideTestOS(t *testing.T, goos string) {
	t.Helper()
	old := nativeGuideOS
	nativeGuideOS = goos
	t.Cleanup(func() { nativeGuideOS = old })
}

// 引导只在 Windows 和 macOS 原生桌面版显示，网页、安卓、Linux 等不显示。
func TestGuideOnlyWindowsAndMac(t *testing.T) {
	for _, goos := range []string{"windows", "darwin"} {
		if !guideOnPlatform(goos) {
			t.Errorf("guideOnPlatform(%q) = false, want true", goos)
		}
	}
	for _, goos := range []string{"linux", "android", "ios", "js", "freebsd"} {
		if guideOnPlatform(goos) {
			t.Errorf("guideOnPlatform(%q) = true, want false", goos)
		}
	}
	old := nativeGuideOS
	defer func() { nativeGuideOS = old }()
	for _, goos := range []string{"linux", "js", "android"} {
		nativeGuideOS = goos
		u := fixtureUI()
		u.editSnap(func(s *Snapshot) {
			s.Takeover.On = false
			s.Settings.GuideDone = false
		})
		u.armGuide()
		if got := u.guide.step.Peek(); got != 0 {
			t.Fatalf("guide armed on %s: step = %d", goos, got)
		}
	}
	for _, goos := range []string{"windows", "darwin"} {
		nativeGuideOS = goos
		u := fixtureUI()
		u.editSnap(func(s *Snapshot) {
			s.Takeover.On = false
			s.Settings.GuideDone = false
		})
		u.armGuide()
		if got := u.guide.step.Peek(); got != 1 {
			t.Fatalf("guide not armed on %s: step = %d", goos, got)
		}
	}
}
