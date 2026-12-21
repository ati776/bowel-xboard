package main

import (
	"testing"

	"github.com/oboo/moho/internal/i18n"
)

// TestSubscriptionControls: 更新订阅 stands beside 节点策略, and the mode
// card's foot shows the subscription's date once it has one.
func TestSubscriptionControls(t *testing.T) {
	defer i18n.Set("zh")
	u := fixtureUI()
	u.editSnap(func(s *Snapshot) { s.SubscriptionDate = "2026年12月21日" })
	tt := boardTester(u, 1280, 1400)
	for _, w := range []string{"更新订阅", "节点策略 自动最快", "订阅日期：2026年12月21日"} {
		if !tt.HasText(w) {
			t.Errorf("home lacks %q: %q", w, tt.Texts())
		}
	}
	if _, ok := tt.Find("更新订阅"); !ok {
		t.Error("no update button to press")
	}
	// Pressing it with no app behind the view does nothing, and does not
	// leave its busy word showing.
	if err := tt.Click("更新订阅"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("更新中…") {
		t.Error("button stuck updating")
	}
	noUntracked(t, tt)
	tt.Close()

	u2 := fixtureUI()
	tt2 := boardTester(u2, 1280, 1400)
	if !tt2.HasText("更新订阅") {
		t.Error("update button hidden")
	}
	if tt2.HasText("订阅日期：") {
		t.Error("subscription date shown with none")
	}
	noUntracked(t, tt2)
	tt2.Close()
}
