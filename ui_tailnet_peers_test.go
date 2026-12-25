package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/oboo/moho/internal/mihomo"
)

func tailnetSampleStatus() mihomo.TailscaleStatus {
	return mihomo.TailscaleStatus{
		Name:           "Tailscale-net",
		BackendState:   "Running",
		Version:        "1.106.7",
		MagicDNSSuffix: "tail.example.com",
		TailnetName:    "example.com",
		Self: &mihomo.TailscalePeer{
			ID: "self", Hostname: "my-laptop", DNSName: "my-laptop.tail.example.com.", OS: "windows",
			IPs: []string{"100.64.0.1"}, Online: true, Self: true, User: "me@example.com",
		},
		Peers: []mihomo.TailscalePeer{
			{
				ID: "on", Hostname: "phone", DNSName: "phone.tail.example.com.", OS: "android",
				IPs: []string{"100.64.0.3", "fd7a:115c:a1e0::3"}, Online: true, ExitNode: true,
				LastHandshake: "2026-12-25T08:00:00Z", User: "other@example.com",
			},
			{
				ID: "off", Hostname: "nas", DNSName: "nas.tail.example.com.", OS: "linux",
				IPs: []string{"100.64.0.2"}, Online: false, ExitNodeOption: true,
				LastSeen: "2026-12-24T08:00:00Z", User: "other@example.com",
			},
		},
	}
}

func TestDesktopTailnetPeers(t *testing.T) {
	onTailnet(t)
	u := snapUI()
	u.editSnap(func(s *Snapshot) { s.Core.State = "running" })
	u.set.tn.peers.Set(&tailnetPeersView{Status: tailnetSampleStatus(), Loaded: true, At: time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)})
	tt := ui.NewTester(u.view, 1060, 760)
	tt.Advance(time.Second)
	tt.Frame()
	if err := tt.Click("Tailscale"); err != nil {
		t.Fatalf("no Tailscale tab: %v: %q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("内置 Tailscale"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Tailscale 客户端") || !tt.HasText("查看客户端") {
		t.Fatalf("the clients entry is missing: %q", tt.Texts())
	}
	if err := tt.Click("查看客户端"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(time.Second)
	for _, s := range []string{"运行中", "共 3 台 · 在线 2 台", "Tailnet", "example.com · tail.example.com", "Tailscale 1.106.7",
		"my-laptop", "本机", "100.64.0.1", "phone", "在线", "出口节点", "100.64.0.3", "fd7a:115c:a1e0::3",
		"Android · other@example.com", "phone.tail.example.com", "上次握手：", "nas", "不在线", "可作出口节点",
		"100.64.0.2", "Linux · other@example.com", "nas.tail.example.com", "最后在线：", "更新于 16:00:00"} {
		if !hasTextPart(tt, s) {
			t.Errorf("clients page lacks %q: %q", s, tt.Texts())
		}
	}
	// Every IP is a button that copies it.
	for _, ip := range []string{"100.64.0.1", "100.64.0.3", "fd7a:115c:a1e0::3", "100.64.0.2"} {
		if err := tt.Click(ip); err != nil {
			t.Fatalf("click IP %q: %v", ip, err)
		}
		tt.Frame()
		if got := tt.Clipboard(); got != ip {
			t.Errorf("clipboard after clicking %s = %q", ip, got)
		}
	}
	if err := tt.Click("返回 Tailscale"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("内置 Tailscale") || tt.HasText("共 3 台 · 在线 2 台") {
		t.Errorf("back did not return to the Tailscale page: %q", tt.Texts())
	}
	if err := tt.Click("查看客户端"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// A fresh reading with no devices: the backend state says why.
	u.set.tn.peers.Set(&tailnetPeersView{Status: mihomo.TailscaleStatus{BackendState: "NeedsLogin"}, Loaded: true})
	tt.Frame()
	if !tt.HasText("Tailscale 需要登录") || !tt.HasText("共 0 台 · 在线 0 台") {
		t.Errorf("needs-login state missing: %q", tt.Texts())
	}
	// An error with no data yet is shown, not hidden.
	u.set.tn.peers.Set(&tailnetPeersView{Err: "core is not running", Loaded: true})
	tt.Frame()
	if !hasTextPart(tt, "core is not running") {
		t.Errorf("read error missing: %q", tt.Texts())
	}
	noUntracked(t, tt)
}

func TestPhoneTailnetPeersPage(t *testing.T) {
	onTailnetPage(t)
	u := fixtureUI()
	u.page.Set("settings")
	u.editSnap(func(s *Snapshot) { s.Core.State = "running" })
	u.set.tn.peers.Set(&tailnetPeersView{Status: tailnetSampleStatus(), Loaded: true})
	tt := ui.NewTester(u.view, phoneW, phoneH)
	tt.Advance(time.Second)
	if err := tt.Click("Tailscale"); err != nil {
		t.Fatalf("no Tailscale in the list: %v: %q", err, tt.Texts())
	}
	tt.Advance(time.Second)
	if err := tt.Click("内置 Tailscale"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if err := tt.Click("查看客户端"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	shot(t, tt, "phone-tailnet-peers")
	for _, s := range []string{"Tailscale 客户端", "共 3 台 · 在线 2 台", "my-laptop", "100.64.0.1", "phone", "100.64.0.3", "fd7a:115c:a1e0::3", "nas", "100.64.0.2", "不在线", "在线"} {
		if !hasTextPart(tt, s) {
			t.Errorf("phone clients page lacks %q: %q", s, tt.Texts())
		}
	}
	onScreen(t, tt, "phone")
	if err := tt.Click("fd7a:115c:a1e0::3"); err != nil {
		t.Fatalf("click phone IP: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "fd7a:115c:a1e0::3" {
		t.Errorf("phone clipboard = %q", got)
	}
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText("内置 Tailscale") {
		t.Errorf("phone back did not return to Tailscale: %q", tt.Texts())
	}
	noUntracked(t, tt)
}
