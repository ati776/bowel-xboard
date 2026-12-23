package main

// 首次登录后的新手引导：半透明黑色遮罩盖住主控页，高亮“接管”开关和
// “更新订阅”按钮，三步后结束。只在桌面主界面（Windows、Mac）出现，
// 完成后写入 settings.GuideDone，下次登录不再显示。

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/oboo/moho/internal/i18n"
	"github.com/oboo/moho/internal/settings"
)

const (
	guideSteps  = 3
	guideCardW  = float32(328)
	guidePad    = float32(6)
	guideShade  = .62 // 半透明黑色遮罩
	guideGap    = float32(14)
	guideCardH  = float32(188) // 用于把卡片放在高亮区域上方/下方的估算高度
	guideMargin = float32(12)
)

type guideUI struct {
	step   *ui.Signal[int] // 0 隐藏，1 接管，2 更新订阅，3 打开浏览器
	done   *ui.Signal[bool]
	box    *ui.Signal[ui.Rect] // 当前目标控件的窗口坐标，由 OnFrame 跟踪
	takeEl ui.Element          // 主控页的“接管”开关
	subEl  ui.Element          // 主控页的“更新订阅”按钮
}

func newGuideUI() guideUI {
	return guideUI{
		step: ui.NewSignal(0),
		done: ui.NewSignal(false),
		box:  ui.NewSignal(ui.Rect{}),
	}
}

// armGuide 在登录/注册成功后调用：进入主控页并开始第一步。
// 仅 Windows/macOS 原生桌面版显示；网页、手机和其他平台不显示。
// 已看过（本地或 settings.GuideDone）则什么也不做。
func (u *UI) armGuide() {
	if u.sample || !guideOnPlatform(nativeGuideOS) || u.guide.done.Peek() || u.shownSettings().GuideDone {
		return
	}
	u.setupLeave()
	u.setGuideStep(1)
}

func (u *UI) setGuideStep(step int) {
	if u.guide.step.Peek() != step {
		u.guide.box.Set(ui.Rect{})
	}
	u.guide.step.Set(step)
}

// guideTrack runs each frame while the guide is up and copies the current
// target's laid-out box into guide.box. The scrim and the anchored card
// both subscribe to it, so moving or resizing the window keeps the hole
// and the card on the control instead of their first-frame position.
func (u *UI) guideTrack() {
	step := u.guide.step.Peek()
	var b ui.Rect
	switch step {
	case 1:
		b = u.guide.takeEl.Bounds()
	case 2:
		b = u.guide.subEl.Bounds()
	}
	if b.W < 0 || b.H < 0 {
		b = ui.Rect{}
	}
	if u.guide.box.Peek() != b {
		u.guide.box.Set(b)
	}
}

func (u *UI) guideNext() {
	switch step := u.guide.step.Peek(); {
	case step <= 0:
		return
	case step >= guideSteps:
		u.guideFinish()
	default:
		u.setGuideStep(step + 1)
	}
}

func (u *UI) guideFinish() {
	u.setGuideStep(0)
	u.guide.done.Set(true)
	if u.app == nil || u.sample {
		return
	}
	app := u.app
	go func() {
		_ = app.updateSettings(func(s *settings.Settings) { s.GuideDone = true })
	}()
}

// guideEligible 只在桌面主界面的主控页（home）显示引导。
func (u *UI) guideEligible(size ui.Reader[ui.Size]) bool {
	return !u.sample && u.guide.step.Get() > 0 &&
		!u.setup.on.Get() && u.page.Get() == "home" &&
		!onMobile && !onTV && u.shellIn(size) == "main"
}

func guideClip(r ui.Rect, width, height float32) ui.Rect {
	x0, y0 := max(float32(0), r.X), max(float32(0), r.Y)
	x1, y1 := min(width, r.X+r.W), min(height, r.Y+r.H)
	if x1 < x0 {
		x1 = x0
	}
	if y1 < y0 {
		y1 = y0
	}
	return ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func guideClamp(v, lo, hi float32) float32 {
	if hi < lo {
		return lo
	}
	return max(lo, min(hi, v))
}

// guideOverlay 在 overlay 层里画遮罩和高亮框。高亮框来自 guide.box（由
// OnFrame 跟踪目标布局），box 变化会让 Dynamic 重建遮罩并重算命中区域。
func (u *UI) guideOverlay(p *pal, size ui.Reader[ui.Size]) {
	step := u.guide.step.Get()
	sz := size.Get()
	if step <= 0 || sz.Width <= 0 || sz.Height <= 0 {
		return
	}

	hasHole := step == 1 || step == 2

	scrim := ui.Box().Key("guide-scrim").Style(
		style.Position(style.Absolute), style.Left(0), style.Top(0),
		style.Width(sz.Width), style.Height(sz.Height),
	)
	holeOf := func(r ui.Rect) (ui.Rect, bool) {
		if !hasHole {
			return ui.Rect{}, false
		}
		// Read the tracked box at draw/hit-test time. A box change also
		// repaints the scrim through the Effect below, but its hit testing
		// reads the latest value even between frames.
		b := u.guide.box.Peek()
		if b.W <= 0 || b.H <= 0 {
			return ui.Rect{}, false
		}
		x0 := max(float32(0), b.X-r.X-guidePad)
		y0 := max(float32(0), b.Y-r.Y-guidePad)
		x1 := min(r.W, b.X-r.X+b.W+guidePad)
		y1 := min(r.H, b.Y-r.Y+b.H+guidePad)
		if x1 <= x0 || y1 <= y0 {
			return ui.Rect{}, false
		}
		return ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, true
	}
	scrim.Draw(func(pnt *ui.Painter, r ui.Rect) {
		hole, ok := holeOf(r)
		if !ok {
			pnt.Fill(r, style.RGBA(0, 0, 0, guideShade), 0)
			return
		}
		pnt.Fill(ui.Rect{X: 0, Y: 0, W: r.W, H: hole.Y}, style.RGBA(0, 0, 0, guideShade), 0)
		pnt.Fill(ui.Rect{X: 0, Y: hole.Y + hole.H, W: r.W, H: r.H - hole.Y - hole.H}, style.RGBA(0, 0, 0, guideShade), 0)
		pnt.Fill(ui.Rect{X: 0, Y: hole.Y, W: hole.X, H: hole.H}, style.RGBA(0, 0, 0, guideShade), 0)
		pnt.Fill(ui.Rect{X: hole.X + hole.W, Y: hole.Y, W: r.W - hole.X - hole.W, H: hole.H}, style.RGBA(0, 0, 0, guideShade), 0)
		pnt.Border(hole, p.accent, 2, p.r(radiusPanel))
	})
	if hasHole {
		scrim.HitTest(func(x, y float32, r ui.Rect) bool {
			hole, ok := holeOf(r)
			if !ok {
				return true
			}
			return x < hole.X || x > hole.X+hole.W || y < hole.Y || y > hole.Y+hole.H
		})
	}
	scrim.OnClick(func() {})
	ui.Effect(func() {
		_ = u.guide.box.Get()
		scrim.Repaint()
	})
	if step == 3 {
		cw := min(guideCardW, sz.Width-2*guideMargin)
		scrim.Style(style.Padding(guideMargin), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			u.guideCard(p, step, cw)
		})
		return
	}
	// 第一步/第二步的卡片放在同一个 overlay 层里，位置由 box 信号驱动。
	// 之前用 AttachTo 独立 layer；目标随布局/缩放移动时 layer 不会自动
	// 重排，卡片会停在原地甚至盖住高亮控件。
	cw := min(guideCardW, sz.Width-2*guideMargin)
	card := ui.Box().Key("guide-card").Style(
		style.Position(style.Absolute),
		style.Width(cw),
		style.Left(func() float32 {
			s := size.Get()
			b := u.guide.box.Get()
			w := min(guideCardW, s.Width-2*guideMargin)
			return guideClamp(b.X+b.W/2-w/2, guideMargin, s.Width-guideMargin-w)
		}),
		style.Top(func() float32 {
			s := size.Get()
			b := u.guide.box.Get()
			y := b.Y + b.H + guidePad + guideGap
			if y+guideCardH > s.Height-guideMargin {
				y = b.Y - guidePad - guideGap - guideCardH
			}
			return max(guideMargin, min(y, s.Height-guideMargin-guideCardH))
		}),
	)
	card.Children(func() { u.guideCard(p, step, cw) })
}

// guideCard 是教程的白色卡片：步骤、标题、简短说明和跳过/下一步。
func (u *UI) guideCard(p *pal, step int, width float32) ui.Element {
	type copy struct{ title, body string }
	var text copy
	switch step {
	case 1:
		text = copy{
			i18n.T("第一步：开启接管", "Step 1: Turn on takeover"),
			i18n.T("点击右侧高亮的开关开启接管，即可通过 大水牛Pro 上网。", "Click the highlighted switch to turn on takeover and go online with 大水牛Pro."),
		}
	case 2:
		text = copy{
			i18n.T("第二步：更新订阅", "Step 2: Update subscription"),
			i18n.T("如果无法上网，点击高亮的“更新订阅”刷新订阅。", "If you can't go online, click the highlighted “Update subscription” to refresh your subscription."),
		}
	default:
		text = copy{
			i18n.T("第三步：检查网络", "Step 3: Check your connection"),
			i18n.T("现在打开你的浏览器，看看是否能打开 YouTube。", "Now open your browser and see whether YouTube opens."),
		}
	}

	card := ui.Column().Key(fmt.Sprintf("guide-step-%d", step)).Style(
		style.Width(width), style.Padding(18), style.Gap(10),
		style.Background(p.card), style.BorderWidth(1), style.BorderColor(p.hair),
		style.Radius(p.r(radiusPanel)), style.Shadow(shadowDialog),
	)
	card.Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(fmt.Sprintf("%d / %d", step, guideSteps)).Style(style.FontSize(textMeta), style.FontWeight(600), style.TextColor(p.mute), style.NoWrap(true))
			ui.Spacer()
			skip := button(p, i18n.T("跳过教程", "Skip guide"), ctlQuiet, ctlS).Key("guide-skip")
			skip.OnClick(u.guideFinish)
		})
		ui.Text(text.title).Style(style.FontSize(textRow), style.FontWeight(700), style.TextColor(p.ink))
		ui.Text(text.body).Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.ink2))
		ui.Row().Style(style.Align(style.Center), style.Justify(style.End), style.Gap(8)).Children(func() {
			label := i18n.T("下一步", "Next")
			if step >= guideSteps {
				label = i18n.T("完成", "Done")
			}
			next := button(p, label, ctlPrimary, ctlM).Key("guide-next")
			next.OnClick(u.guideNext)
		})
	})
	return card
}
