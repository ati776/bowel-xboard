package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/oboo/moho/internal/configmerge"
	"github.com/oboo/moho/internal/nearby"
)

// tvNearOffer has k waiting here, as an offer sent by another 大水牛Pro.
func tvNearOffer(u *UI, k nearbyAsk) {
	u.near.ask.Set(&k)
}

// TestTVNearbyRemoved: the TV's 设置 no longer lists 附近的 大水牛Pro, so its
// search, rows and code to send here are gone there.
func TestTVNearbyRemoved(t *testing.T) {
	asTV(t)
	tvRemote.Store(true)
	t.Cleanup(func() { tvRemote.Store(false) })
	u := fixtureUI()
	u.page.Set("settings")
	tt := ui.NewTester(u.view, 960, 540)
	tt.Advance(time.Second)
	for _, s := range []string{"附近的 大水牛Pro", "重新搜索", "扫码发给这台电视", "这台电视的名字"} {
		if tt.HasText(s) {
			t.Errorf("TV settings still shows %q", s)
		}
	}
	noUntracked(t, tt)
}

// TestTVNearbyAsk: an offer sent here asks on the TV's own dialog, with
// the sender's address by its name and the focus on 拒绝, so a stray OK
// takes nothing; the remote reaches 接收, picks overwrite, accepts or
// declines, and back declines.
func TestTVNearbyAsk(t *testing.T) {
	asTV(t)
	tvRemote.Store(true)
	t.Cleanup(func() { tvRemote.Store(false) })
	for _, c := range []struct {
		name string
		keys []ui.Key
		want nearby.Answer
	}{
		{"stray ok", []ui.Key{ui.KeyEnter}, nearby.Reject},
		{"merge", []ui.Key{ui.KeyRight, ui.KeyEnter}, nearby.Merge},
		{"overwrite", []ui.Key{ui.KeyUp, ui.KeyRight, ui.KeyEnter, ui.KeyDown, ui.KeyEnter}, nearby.Overwrite},
		{"decline", []ui.Key{ui.KeyRight, ui.KeyLeft, ui.KeyEnter}, nearby.Reject},
		{"back", []ui.Key{ui.KeyEscape}, nearby.Reject},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := fixtureUI()
			reply := make(chan nearby.Answer, 1)
			tvNearOffer(u, nearbyAsk{
				via: nearby.ViaQR, mode: configmerge.Compatible, reply: reply,
				from: nearby.Device{Name: "oboo 的 iPhone", Kind: nearby.KindIOS, Addr: "192.168.1.31"},
				sum:  nearby.Summary{Providers: []string{"服务商 A", "服务商 B"}, New: 1, Rules: 79, RuleSets: 12},
			})
			tt := ui.NewTester(u.view, 960, 540)
			tt.Advance(time.Second)
			if got := tvFocused(tt); got != "拒绝" {
				t.Fatalf("asked with the focus on %q, want 拒绝", got)
			}
			if !tt.HasText("192.168.1.31") {
				t.Errorf("no sender's address in %q", tt.Texts())
			}
			if c.name == "stray ok" {
				shot(t, tt, "tvn-nearby-ask")
			}
			tvWalk(tt, c.keys...)
			select {
			case got := <-reply:
				if got != c.want {
					t.Fatalf("answered %q, want %q", got, c.want)
				}
			default:
				t.Fatalf("no answer after %v (focus on %q)", c.keys, tvFocused(tt))
			}
			if u.tvNearAsk() != nil {
				t.Error("the dialog stayed")
			}
			noUntracked(t, tt)
		})
	}
}
