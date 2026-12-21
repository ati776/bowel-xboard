package main

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/oboo/moho/internal/configmerge"
	"github.com/oboo/moho/internal/core"
	"github.com/oboo/moho/internal/i18n"
	"github.com/oboo/moho/internal/nearby"
	"github.com/oboo/moho/internal/settings"
)

// TestNearbyPage: 附近的 大水牛Pro is no longer a settings section: its rows
// are not shown and no group lists it.
func TestNearbyPage(t *testing.T) {
	defer i18n.Set("zh")
	for _, lang := range i18n.Languages {
		i18n.Set(lang)
		if sectionByID("nearby").id != "" {
			t.Errorf("%s: nearby is still a settings section", lang)
		}
		for _, g := range settingsGroups {
			if slices.Contains(g.ids, "nearby") {
				t.Errorf("%s: group %s still lists nearby", lang, g.ids)
			}
		}
		u := snapUI()
		tt := ui.NewTesterWith(u.settingsView, 760, 900, ui.TesterOptions{})
		tt.Advance(time.Second)
		for _, w := range []string{i18n.T("附近的 大水牛Pro", "Nearby 大水牛Pro"), i18n.T("重新搜索", "Search again"), i18n.T("这台电脑的名字", "This computer's name")} {
			if tt.HasText(w) {
				t.Errorf("%s: settings still shows %q", lang, w)
			}
		}
		noUntracked(t, tt)
	}
}

// TestNearbyDialog: an offer asks who sends it, from what address, and
// what it holds; 接收 answers merge or overwrite as chosen, and closing it
// turns it down.
func TestNearbyDialog(t *testing.T) {
	defer i18n.Set("zh")
	for _, lang := range []string{"zh", "en"} {
		i18n.Set(lang)
		for _, c := range []struct {
			pick string
			want nearby.Answer
		}{{"", nearby.Merge}, {i18n.T("覆盖", "Overwrite"), nearby.Overwrite}, {"close", nearby.Reject}} {
			u := snapUI()
			reply := make(chan nearby.Answer, 1)
			u.near.ask.Set(&nearbyAsk{
				via: nearby.ViaQR, mode: configmerge.Compatible, reply: reply,
				from: nearby.Device{Name: "oboo 的 iPhone", Kind: nearby.KindIOS, Addr: "192.168.1.31"},
				sum:  nearby.Summary{Providers: []string{"A", "B", "C"}, New: 2, Rules: 14, RuleSets: 3},
			})
			tt := dialogParts(u.nearbyDialog)
			tt.Advance(time.Second)
			for _, w := range []string{"oboo 的 iPhone", "192.168.1.31", i18n.T("合并", "Merge"), i18n.T("覆盖", "Overwrite"), i18n.T("接收", "Accept"), i18n.T("拒绝", "Decline")} {
				if !tt.HasText(w) {
					t.Errorf("%s: the dialog lacks %q: %q", lang, w, tt.Texts())
				}
			}
			if c.pick == "" {
				shot(t, tt, "nearby-offer-"+lang)
			}
			switch c.pick {
			case "close": // Escape, as a click outside
				tt.Key(0, ui.KeyEscape)
			case "":
			default:
				if err := tt.Click(c.pick); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			if c.pick != "close" {
				if err := tt.Click(i18n.T("接收", "Accept")); err != nil {
					t.Fatal(err)
				}
			}
			tt.Advance(time.Second)
			select {
			case got := <-reply:
				if got != c.want {
					t.Errorf("%s %q: answered %v, want %v", lang, c.pick, got, c.want)
				}
			default:
				t.Errorf("%s %q: no answer", lang, c.pick)
			}
			if u.near.ask.Peek() != nil || hasTextPart(tt, "oboo 的 iPhone") {
				t.Errorf("%s %q: the dialog stays", lang, c.pick)
			}
			noUntracked(t, tt)
		}
	}
}

// TestNearbyLeavesTheCoresPort: an extra port at 7901, the guides' own
// example, is the core's; offers are then taken on another.
func TestNearbyLeavesTheCoresPort(t *testing.T) {
	s := settings.Defaults.Clone()
	if got := nearbyStartPort(s); got != nearby.DefaultPort {
		t.Fatalf("port %d, want %d", got, nearby.DefaultPort)
	}
	s.ExtraPorts = append(s.ExtraPorts, core.ExtraPort{Port: nearby.DefaultPort, Route: "proxy"})
	if got := nearbyStartPort(s); got != 0 {
		t.Fatalf("port %d on the core's own, want any free one", got)
	}
}
