package main

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/oboo/moho/internal/i18n"
	"github.com/oboo/moho/internal/mihomo"
)

// tailnetPeersView is what the clients page shows: the node's tailnet as
// the core last said it, and the error when the core could not be asked.
type tailnetPeersView struct {
	Status mihomo.TailscaleStatus
	Err    string
	Loaded bool
	At     time.Time
}

// tailnetPeersWatch asks the core for the tailnet while the clients page
// is up: at once, then every three seconds. OnCleanup stops it when the
// page goes away.
func (u *UI) tailnetPeersWatch() {
	if u.app == nil {
		return
	}
	c := ui.Current()
	ctx, cancel := context.WithCancel(context.Background())
	var busy atomic.Bool
	fetch := func() {
		if !busy.CompareAndSwap(false, true) {
			return
		}
		go func() {
			defer busy.Store(false)
			st, err := u.app.tailnetPeers(ctx)
			if ctx.Err() != nil {
				return
			}
			v := &tailnetPeersView{Status: st, Loaded: true, At: time.Now()}
			if err != nil {
				v.Err = err.Error()
			}
			u.settingsUpdate(func() { u.set.tn.peers.Set(v) })
		}()
	}
	u.set.tn.peers.Set(nil)
	fetch()
	var stop func()
	var tick func()
	tick = func() {
		fetch()
		stop = c.After(3*time.Second, tick)
	}
	stop = c.After(3*time.Second, tick)
	ui.OnCleanup(func() {
		if stop != nil {
			stop()
		}
		cancel()
	})
}

// phoneTailnetPeersPage is the phone's pushed page: the clients list in a
// scroll of its own, under the shell's bar.
func (u *UI) phoneTailnetPeersPage(p *pal) {
	ui.ScrollView().Key("phone-tailnet-peers").Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Padding(0, phoneX, space5, phoneX)).Children(func() {
		u.tailnetPeersBody(p, false)
	})
}

// tailnetPeersBody is the clients list, shared by the phone page and the
// desktop settings window. desktop adds the way back to the Tailscale
// page.
func (u *UI) tailnetPeersBody(p *pal, desktop bool) {
	tn := &u.set.tn
	if desktop {
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(0, 0, space3, 0)).Children(func() {
			tailnetBtn(p, i18n.T("返回 Tailscale", "Back to Tailscale"), false).Key("tn-peers-back").OnClick(func() { tn.peersBack.Set(false) })
		})
	}
	u.tailnetPeersWatch()
	ui.Dynamic(func() {
		v := tn.peers.Get()
		if v == nil || !v.Loaded {
			ui.Text(i18n.T("正在读取 Tailscale 客户端…", "Reading Tailscale devices…")).Style(style.FontSize(textBody), style.TextColor(p.mute), style.Padding(0, 0, space3, 0))
			return
		}
		if v.Err != "" {
			cardFrame(ui.Column().Key("tn-peers-err"), p).Style(style.Gap(4), style.Padding(10, 12), style.Margin(0, 0, space3, 0)).Children(func() {
				ui.Text(fmt.Sprintf(i18n.T("读取 Tailscale 客户端失败：%s", "Could not read Tailscale devices: %s"), v.Err)).Style(style.FontSize(textBody), style.TextColor(p.signal))
			})
			if v.Status.Name == "" && len(v.Status.Peers) == 0 && v.Status.Self == nil {
				return
			}
		}
		st := v.Status
		devices := make([]mihomo.TailscalePeer, 0, len(st.Peers)+1)
		if st.Self != nil {
			devices = append(devices, *st.Self)
		}
		devices = append(devices, st.Peers...)
		online := 0
		for _, d := range devices {
			if d.Online {
				online++
			}
		}
		u.tailnetPeersSummary(p, st, len(devices), online, v.At)
		if len(devices) == 0 {
			ui.Text(tailnetPeersEmpty(st.BackendState)).Style(style.FontSize(textBody), style.TextColor(p.mute), style.LineHeight(leadText), style.Padding(0, 0, space3, 0))
			return
		}
		ui.Column().Key("tn-peers-list").Style(style.Gap(8)).Children(func() {
			for _, d := range devices {
				u.tailnetPeerCard(p, d)
			}
		})
	})
}

// tailnetPeersSummary is the card over the list: the node's backend state,
// how many devices are in the tailnet and how many are online, the
// tailnet's name, and when the list was last read.
func (u *UI) tailnetPeersSummary(p *pal, st mihomo.TailscaleStatus, total, online int, at time.Time) {
	col := p.mute
	switch st.BackendState {
	case "Running":
		col = p.good
	case "Starting":
		col = p.warn
	case "NeedsLogin", "NoState", "Stopped":
		col = p.warn
	}
	card := cardFrame(ui.Column().Key("tn-peers-summary"), p).Style(style.Gap(8), style.Padding(12, 14), style.Margin(0, 0, space3, 0), style.NoShrink(true))
	card.Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			disp(ui.Text(tailnetBackendWord(st.BackendState)), p).Style(style.FontSize(textRow), style.FontWeight(600), style.TextColor(col))
			ui.Text(fmt.Sprintf(i18n.T("共 %d 台 · 在线 %d 台", "%d devices · %d online"), total, online)).Style(style.FontSize(textMeta), style.FontFeatures("tnum"), style.TextColor(p.ink2), style.Grow(1), style.TextAlign(style.End))
		})
		if st.TailnetName != "" || st.MagicDNSSuffix != "" {
			ui.Row().Style(style.Gap(8), style.Wrap(true)).Children(func() {
				ui.Text(i18n.T("Tailnet", "Tailnet")).Style(style.FontSize(textMeta), style.TextColor(p.mute), style.Width(74), style.NoShrink(true))
				name := st.TailnetName
				if name == "" {
					name = st.MagicDNSSuffix
				} else if st.MagicDNSSuffix != "" {
					name += " · " + st.MagicDNSSuffix
				}
				disp(ui.Text(name), p).Style(style.FontSize(textMeta), style.TextColor(p.ink2), style.Grow(1), style.MinWidth(0))
			})
		}
		if st.Version != "" {
			ui.Row().Style(style.Gap(8)).Children(func() {
				ui.Text(i18n.T("版本", "Version")).Style(style.FontSize(textMeta), style.TextColor(p.mute), style.Width(74), style.NoShrink(true))
				ui.Text("Tailscale "+st.Version).Style(style.FontSize(textMeta), style.FontFeatures("tnum"), style.TextColor(p.ink2))
			})
		}
		if len(st.Health) > 0 {
			ui.Text(strings.Join(st.Health, "\n")).Style(style.FontSize(textMeta), style.TextColor(p.warn), style.LineHeight(leadText))
		}
		when := ""
		if !at.IsZero() {
			when = at.Local().Format("15:04:05")
		}
		if when != "" {
			ui.Text(fmt.Sprintf(i18n.T("更新于 %s · 每 3 秒自动刷新", "Updated %s · refreshes every 3 seconds"), when)).Style(style.FontSize(textMeta), style.FontFeatures("tnum"), style.TextColor(p.faint))
		} else {
			ui.Text(i18n.T("每 3 秒自动刷新", "Refreshes every 3 seconds")).Style(style.FontSize(textMeta), style.TextColor(p.faint))
		}
	})
}

func tailnetBackendWord(s string) string {
	switch s {
	case "Running":
		return i18n.T("运行中", "Running")
	case "Starting":
		return i18n.T("启动中", "Starting")
	case "NeedsLogin", "NoState":
		return i18n.T("需要登录", "Needs login")
	case "Stopped":
		return i18n.T("已停止", "Stopped")
	case "":
		return i18n.T("未知", "Unknown")
	}
	return s
}

func tailnetPeersEmpty(backend string) string {
	switch backend {
	case "Stopped":
		return i18n.T("Tailscale 节点还没有启动。开启内置 Tailscale 并连上后，这里会列出所有客户端。", "The Tailscale node is not running yet. Once Built-in Tailscale is on and connected, every device shows up here.")
	case "NeedsLogin", "NoState":
		return i18n.T("Tailscale 需要登录：回到 Tailscale 页面完成登录后，这里会列出所有客户端。", "Tailscale needs a login: sign in on the Tailscale page, and every device shows up here.")
	}
	return i18n.T("这个 tailnet 里还没有客户端。", "No devices in this tailnet yet.")
}

// tailnetPeerCard is one device: name and state tags, then its OS and
// owner, IP addresses, DNS name and when it was last seen or shook hands.
func (u *UI) tailnetPeerCard(p *pal, d mihomo.TailscalePeer) {
	name := strings.TrimSpace(d.Hostname)
	if name == "" {
		name = strings.TrimSuffix(d.DNSName, ".")
	}
	if name == "" {
		name = d.ID
	}
	if name == "" {
		name = i18n.T("未命名设备", "Unnamed device")
	}
	key := "tn-peer:" + d.ID + ":" + name
	card := cardFrame(ui.Column().Key(key), p).Style(style.Gap(6), style.Padding(12, 14)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			disp(ui.Text(name), p).Style(style.FontSize(textRow), style.FontWeight(600), style.TextColor(p.ink), style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
			if d.Self {
				tailnetTag(p, i18n.T("本机", "This device"), p.accentLine)
			}
			if d.Online {
				tailnetTag(p, i18n.T("在线", "Online"), p.good)
			} else {
				tailnetTag(p, i18n.T("不在线", "Offline"), p.mute)
			}
			if d.ExitNode {
				tailnetTag(p, i18n.T("出口节点", "Exit node"), p.warn)
			} else if d.ExitNodeOption {
				tailnetTag(p, i18n.T("可作出口节点", "Exit node option"), p.mute)
			}
		})
		osLine := tailnetOSWord(d.OS)
		if d.User != "" {
			if osLine != "" {
				osLine += " · "
			}
			osLine += d.User
		}
		if osLine != "" {
			ui.Text(osLine).Style(style.FontSize(textMeta), style.TextColor(p.ink2), style.Wrap(true))
		}
		if len(d.IPs) > 0 {
			ui.Row().Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
				for _, ip := range d.IPs {
					tailnetIPButton(p, ip)
				}
			})
		}
		if dns := strings.TrimSuffix(d.DNSName, "."); dns != "" {
			ui.Text(dns).Style(style.Font("SF Mono, Menlo"), style.FontSize(textMeta), style.TextColor(p.mute), style.Wrap(true))
		}
		if d.Online {
			if hs := tailnetTimeText(d.LastHandshake); hs != "" {
				ui.Text(fmt.Sprintf(i18n.T("上次握手：%s", "Last handshake: %s"), hs)).Style(style.FontSize(textMeta), style.FontFeatures("tnum"), style.TextColor(p.mute))
			}
		} else if last := tailnetTimeText(d.LastSeen); last != "" {
			ui.Text(fmt.Sprintf(i18n.T("最后在线：%s", "Last seen: %s"), last)).Style(style.FontSize(textMeta), style.FontFeatures("tnum"), style.TextColor(p.mute))
		}
	})
	_ = card
}

// tailnetIPButton is one of a device's addresses, a chip that copies the
// IP when clicked.
func tailnetIPButton(p *pal, ip string) ui.Element {
	c := ui.Current()
	b := ui.ButtonBase().Key("tn-ip:"+ip).Tooltip(i18n.T("点击复制 IP", "Click to copy IP")).
		Style(style.Direction(style.Horizontal), style.Align(style.Center), style.Gap(6), style.Padding(3, 8), style.Radius(p.r(radiusInner)),
			style.Background(p.hair2), style.Hover(style.Background(p.hover)), style.Pressed(style.Background(p.hair))).
		OnClick(func() {
			c.WriteClipboard(ip)
			c.Toast(fmt.Sprintf(i18n.T("已复制 %s", "Copied %s"), ip))
		})
	b.Children(func() {
		ui.Text(ip).Style(style.Font("SF Mono, Menlo"), style.FontSize(textBody), style.FontFeatures("tnum"), style.TextColor(p.ink))
		ui.Icon(copyIcon).Style(style.Width(13), style.Height(13), style.NoShrink(true), style.TextColor(p.mute), style.GroupHover(style.TextColor(p.ink)))
	})
	return b
}

func tailnetTag(p *pal, text string, col style.Color) ui.Element {
	return ui.Text(text).Style(style.FontSize(phoneTextLabel), style.FontWeight(600), style.TextColor(col), style.Padding(2, 7), style.Radius(p.r(radiusPill)), style.BorderWidth(1), style.BorderColor(col), style.NoShrink(true))
}

func tailnetOSWord(osName string) string {
	switch strings.ToLower(strings.TrimSpace(osName)) {
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	case "android":
		return "Android"
	case "ios":
		return "iOS"
	case "macos":
		return "macOS"
	case "freebsd":
		return "FreeBSD"
	case "synology":
		return "Synology"
	case "":
		return ""
	}
	return osName
}

func tailnetTimeText(raw string) string {
	if raw == "" || strings.HasPrefix(raw, "0001-") {
		return ""
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return raw
	}
	if t.IsZero() || t.Year() <= 1 {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04:05")
}
