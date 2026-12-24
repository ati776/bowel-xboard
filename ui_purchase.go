package main

// 购买: the 购买 tab, where a signed-in Xboard account buys a subscription
// plan through the panel's order and payment APIs, and the site notices
// shown on the home account card and in their dialog.

import (
	"context"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/oboo/moho/internal/i18n"
	"github.com/oboo/moho/internal/qr"
	"github.com/oboo/moho/internal/xboard"
)

type paymentLook struct {
	ok   bool
	typ  int
	data string
}

type purchaseUI struct {
	refreshBusy *ui.Signal[bool]
	refreshErr  *ui.Signal[string]

	// The buy dialog: the chosen plan period, the order and its payment.
	buy        *ui.Signal[bool]
	planID     *ui.Signal[int]
	planName   *ui.Signal[string]
	period     *ui.Signal[string]
	priceCents *ui.Signal[int]
	tradeNo    *ui.Signal[string]
	method     *ui.Signal[int]
	busy       *ui.Signal[bool]
	checking   *ui.Signal[bool]
	cancelBusy *ui.Signal[bool]
	actionErr  *ui.Signal[string]
	hint       *ui.Signal[string]
	payment    *ui.Signal[paymentLook]
	paid       *ui.Signal[bool]
	subReady   *ui.Signal[bool] // set after the post-payment subscription refresh succeeds
	poll       atomic.Int64
	watch      *purchaseWatchHandle

	// The site notice dialog on the home card.
	noticeOpen *ui.Signal[bool]
}

// purchaseWatchHandle lets the UI thread cancel the polling goroutine of the
// currently open order without a data race on a stop flag.
type purchaseWatchHandle struct {
	mu     sync.Mutex
	cancel context.CancelFunc
}

func (h *purchaseWatchHandle) stop() {
	if h == nil {
		return
	}
	h.mu.Lock()
	cancel := h.cancel
	h.cancel = nil
	h.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func newPurchaseUI() purchaseUI {
	return purchaseUI{
		refreshBusy: ui.NewSignal(false),
		refreshErr:  ui.NewSignal(""),
		buy:         ui.NewSignal(false),
		planID:      ui.NewSignal(0),
		planName:    ui.NewSignal(""),
		period:      ui.NewSignal(""),
		priceCents:  ui.NewSignal(0),
		tradeNo:     ui.NewSignal(""),
		method:      ui.NewSignal(0),
		busy:        ui.NewSignal(false),
		checking:    ui.NewSignal(false),
		cancelBusy:  ui.NewSignal(false),
		actionErr:   ui.NewSignal(""),
		hint:        ui.NewSignal(""),
		payment:     ui.NewSignal(paymentLook{}),
		paid:        ui.NewSignal(false),
		subReady:    ui.NewSignal(false),
		watch:       &purchaseWatchHandle{},
		noticeOpen:  ui.NewSignal(false),
	}
}

// yuan renders an Xboard amount: cents to yuan, dropping .00.
func yuan(cents int) string {
	if cents%100 == 0 {
		return fmt.Sprintf("¥%d", cents/100)
	}
	return fmt.Sprintf("¥%.2f", float64(cents)/100)
}

var (
	planTagRE   = regexp.MustCompile(`<[^>]*>`)
	planBreakRE = regexp.MustCompile(`(?i)<\s*(?:br\s*/?|/\s*p|/\s*div|/\s*li)\s*>`)
)

// planText turns a panel plan's HTML or Markdown content into plain text.
func planText(s string) string {
	s = planBreakRE.ReplaceAllString(s, "\n")
	s = planTagRE.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return strings.TrimSpace(s)
}

func periodLabel(period string) string {
	switch period {
	case "month_price":
		return i18n.T("月付", "Monthly")
	case "quarter_price":
		return i18n.T("季付", "Quarterly")
	case "half_year_price":
		return i18n.T("半年付", "Half-yearly")
	case "year_price":
		return i18n.T("年付", "Yearly")
	case "two_year_price":
		return i18n.T("两年付", "Two years")
	case "three_year_price":
		return i18n.T("三年付", "Three years")
	case "onetime_price":
		return i18n.T("一次性", "One-time")
	case "reset_price":
		return i18n.T("重置流量", "Reset traffic")
	}
	return period
}

func orderStatusWord(status int) (string, func(p *pal) style.Color) {
	switch status {
	case xboard.OrderPending:
		return i18n.T("待支付", "Unpaid"), func(p *pal) style.Color { return p.warn }
	case xboard.OrderProvisioning:
		return i18n.T("处理中", "Processing"), func(p *pal) style.Color { return p.accent }
	case xboard.OrderCompleted:
		return i18n.T("已完成", "Completed"), func(p *pal) style.Color { return p.good }
	case xboard.OrderCanceled:
		return i18n.T("已取消", "Canceled"), func(p *pal) style.Color { return p.mute }
	}
	return i18n.T("未知", "Unknown"), func(p *pal) style.Color { return p.mute }
}

func orderTime(unix int64) string {
	if unix <= 0 {
		return ""
	}
	return time.Unix(unix, 0).Format("2006-01-02 15:04")
}

func paymentMethodLabel(m PaymentMethodView) string {
	label := strings.TrimSpace(m.Name)
	if label == "" {
		label = m.Payment
	}
	if label == "" {
		label = i18n.T("支付方式", "Payment method")
	}
	switch {
	case m.FeePercent > 0:
		label += fmt.Sprintf(i18n.T("（手续费 %.2f%%）", " (fee %.2f%%)"), m.FeePercent)
	case m.FeeFixed > 0:
		label += fmt.Sprintf(i18n.T("（手续费 %s）", " (fee %s)"), yuan(int(m.FeeFixed*100+.5)))
	}
	return label
}

func paymentIsLink(data string) bool {
	l := strings.ToLower(strings.TrimSpace(data))
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

// resetPurchaseSession forgets everything the signed-out or previous
// account had open in the shop, including in-flight callbacks.
func (u *UI) resetPurchaseSession() {
	u.stopPurchaseWatch()
	u.pu.buy.Set(false)
	u.pu.refreshBusy.Set(false)
	u.pu.refreshErr.Set("")
	u.pu.planID.Set(0)
	u.pu.planName.Set("")
	u.pu.period.Set("")
	u.pu.priceCents.Set(0)
	u.pu.tradeNo.Set("")
	u.pu.method.Set(0)
	u.pu.busy.Set(false)
	u.pu.checking.Set(false)
	u.pu.cancelBusy.Set(false)
	u.pu.actionErr.Set("")
	u.pu.hint.Set("")
	u.pu.payment.Set(paymentLook{})
	u.pu.paid.Set(false)
	u.pu.subReady.Set(false)
	u.pu.noticeOpen.Set(false)
}

// purchaseTimeout bounds a shop request by both the caller's time limit and
// the active Xboard session, so signing out cancels the old account's work.
func (u *UI) purchaseTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	return u.purchaseTimeoutFrom(bg(), d)
}

// purchaseTimeoutFrom bounds a request by d, the caller's context and the
// active Xboard session, so closing the dialog or signing out cancels it.
func (u *UI) purchaseTimeoutFrom(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(parent, d)
	var stops []func() bool
	if parent.Done() != nil {
		stops = append(stops, context.AfterFunc(parent, cancel))
	}
	if u.app != nil {
		if s := u.app.xboardSessionContext(); s != nil {
			stops = append(stops, context.AfterFunc(s, cancel))
		}
	}
	return ctx, func() {
		for _, stop := range stops {
			stop()
		}
		cancel()
	}
}

// stopPurchaseWatch invalidates pending UI callbacks (through poll) and
// cancels the current order's polling request.
func (u *UI) stopPurchaseWatch() {
	u.pu.poll.Add(1)
	if u.pu.watch != nil {
		u.pu.watch.stop()
	}
}

// purchaseRefresh reloads plans, payment methods and orders from the panel.
func (u *UI) purchaseRefresh() {
	if u.app == nil || u.pu.refreshBusy.Peek() {
		return
	}
	gen := u.xb.gen.Load()
	u.pu.refreshBusy.Set(true)
	u.pu.refreshErr.Set("")
	go func() {
		ctx, cancel := u.purchaseTimeout(30 * time.Second)
		defer cancel()
		err := u.app.refreshPurchase(ctx)
		if u.win == nil {
			return
		}
		u.win.Update(func() {
			if u.xb.gen.Load() != gen {
				return
			}
			u.pu.refreshBusy.Set(false)
			if err != nil && !errors.Is(err, context.Canceled) {
				u.pu.refreshErr.Set(err.Error())
			}
		})
	}()
}

func (u *UI) purchaseRefreshButton(p *pal, phone bool) {
	ui.DynamicOn(func() string {
		return strconv.FormatBool(u.pu.refreshBusy.Get()) + "|" + u.pu.refreshErr.Get()
	}, func(string) {
		busy := u.pu.refreshBusy.Peek()
		word := i18n.T("刷新", "Refresh")
		if busy {
			word = i18n.T("刷新中…", "Refreshing…")
		}
		var b ui.Element
		if phone {
			b = phoneBtnSmall(p, word).Key("purchase-refresh")
		} else {
			b = button(p, word, ctlPlain, barCtl(p)).Key("purchase-refresh")
		}
		if busy {
			b.Disabled(true).Busy(true)
		}
		b.OnClick(func() {
			if !busy {
				u.purchaseRefresh()
			}
		})
	})
}

func (u *UI) purchaseErrorText(p *pal, phone bool) {
	ui.DynamicOn(u.pu.refreshErr.Get, func(msg string) {
		if msg == "" {
			return
		}
		size := textMeta
		if phone {
			size = phoneTextMeta
		}
		ui.Text(msg).Style(style.FontSize(size), style.TextColor(p.signal), style.MaxLines(2), style.Ellipsis("…"))
	})
}

// purchasePage is the 购买 tab, and its dialogs.
func (u *UI) purchasePage(p *pal) {
	ui.Show(onPhone, func() { u.purchasePhonePage(p) }, func() { u.purchaseDeskPage(p) })
	ui.Show(func() bool { return u.xb.dlg.Get() && u.onPage("purchase") }, func() { u.xbAccountDialog(p) })
	// Entering the tab refreshes once; the app's poller keeps it fresh after.
	ui.Watch(func() bool { return u.onPage("purchase") && u.xb.has.Get() }, func(on, _ bool) {
		if on {
			u.purchaseRefresh()
		}
	})
	ui.Show(u.pu.buy.Get, func() { u.purchaseBuyDialog(p) })
}

func (u *UI) purchaseDeskPage(p *pal) {
	pageFrame(ui.Column().Key("purchase-page"), p).Children(func() {
		u.purchaseBar(p, false)
		ui.Box().Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
			ui.Show(func() bool { return !u.xb.has.Get() }, func() {
				u.purchaseSignedOut(p, false)
			}, func() {
				u.purchaseBody(p, false)
			})
		})
	})
}

func (u *UI) purchaseBar(p *pal, phone bool) {
	if phone {
		ui.Row().Style(style.NoShrink(true), style.Align(style.Center), style.Padding(0, phoneX, 0, 0)).Children(func() {
			phoneTitle(p, i18n.T("购买", "Shop")).Style(style.Grow(1))
			ui.Show(func() bool { return u.xb.has.Get() }, func() { u.purchaseRefreshButton(p, true) })
		})
		return
	}
	pageBar(p, "purchase-bar", func() {
		ui.Text(i18n.T("购买", "Shop")).Style(style.FontSize(textPage), style.FontWeight(700), style.TextColor(p.ink)).Role(ui.RoleHeading)
		ui.Text(i18n.T("订阅套餐", "Subscription plans")).Style(style.FontSize(textMeta), style.TextColor(p.mute))
		ui.Spacer()
		u.purchaseErrorText(p, false)
		ui.Show(func() bool { return u.xb.has.Get() }, func() { u.purchaseRefreshButton(p, false) })
	})
}

func (u *UI) purchaseSignedOut(p *pal, phone bool) {
	if phone {
		ui.Column().Style(style.Grow(1), style.Basis(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(space3), style.Padding(space4, phoneX)).Children(func() {
			ui.Text(i18n.T("登录后购买订阅", "Sign in to buy a plan")).Style(style.FontSize(phoneTextTitle), style.FontWeight(600), style.TextColor(p.ink))
			ui.Text(i18n.T("使用面板账号登录，在线下单并完成支付。", "Sign in with your panel account to order and pay online.")).Style(style.FontSize(phoneTextBody), style.LineHeight(leadText), style.TextColor(p.mute))
			b := phoneBtn(p, i18n.T("登录面板账号", "Sign in"), true).Key("purchase-login")
			b.OnClick(func() { u.xb.dlg.Set(true) })
		})
		return
	}
	ui.Column().Style(style.Grow(1), style.Basis(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(space3), style.Padding(space4, paneX)).Children(func() {
		ui.Text(i18n.T("登录后购买订阅", "Sign in to buy a plan")).Style(style.FontSize(textSection), style.FontWeight(600), style.TextColor(p.ink))
		ui.Text(i18n.T("使用大水牛Pro账号登录，在这里选择套餐并完成支付。", "Sign in with your 大水牛Pro account to choose a plan and pay here.")).Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.mute))
		b := button(p, i18n.T("登录面板账号", "Sign in"), ctlPrimary, ctlM).Key("purchase-login")
		b.OnClick(func() { u.xb.dlg.Set(true) })
	})
}

func (u *UI) purchasePhonePage(p *pal) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		u.purchaseBar(p, true)
		ui.Show(func() bool { return !u.xb.has.Get() }, func() {
			u.purchaseSignedOut(p, true)
		}, func() {
			u.purchaseBody(p, true)
		})
	})
}

func purchaseViewKey(s Snapshot, refreshing bool, refreshErr string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%t|%t|%s|%s|%t|%s|%t|%s|", refreshing, s.PurchaseLoaded, s.PurchaseErr, refreshErr,
		s.PurchaseMethodsLoaded, s.PurchaseMethodsErr, s.PurchaseOrdersLoaded, s.PurchaseOrdersErr)
	for _, pv := range s.Plans {
		fmt.Fprintf(&b, "P%d|%s|%d|%d|%d|%s|", pv.ID, pv.Name, pv.TransferEnable, pv.DeviceLimit, pv.SpeedLimit, strings.Join(pv.Tags, ","))
		for _, per := range pv.Periods {
			fmt.Fprintf(&b, "%s:%d:%s,", per.Period, per.PriceCents, per.Label)
		}
	}
	for _, m := range s.PaymentMethods {
		fmt.Fprintf(&b, "M%d|%s|%s|%g|%g;", m.ID, m.Name, m.Payment, m.FeeFixed, m.FeePercent)
	}
	for _, o := range s.Orders {
		fmt.Fprintf(&b, "O%s|%s|%s|%s|%d|%d|%d;", o.TradeNo, o.PlanName, o.Period, o.PeriodLabel, o.AmountCents, o.Status, o.CreatedAt)
	}
	return b.String()
}

func (u *UI) purchaseBody(p *pal, phone bool) {
	ui.DynamicOn(func() string {
		return purchaseViewKey(u.snap.Get(), u.pu.refreshBusy.Get(), u.pu.refreshErr.Get())
	}, func(string) {
		u.purchaseScroll(p, phone)
	})
}

func (u *UI) purchaseScroll(p *pal, phone bool) {
	s := u.snap.Peek()
	refreshing := u.pu.refreshBusy.Peek()
	allErr := purchaseSectionsError(s)
	loading := len(s.Plans) == 0 && len(s.Orders) == 0 && !s.PurchaseLoaded && !s.PurchaseOrdersLoaded && allErr == "" && !refreshing
	failed := len(s.Plans) == 0 && len(s.Orders) == 0 && allErr != "" && !refreshing

	wrap := func(body func()) {
		if phone {
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
				body()
			})
		} else {
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
				body()
			})
		}
	}
	wrap(func() {
		switch {
		case loading:
			ui.Column().Style(style.Grow(1), style.Basis(0), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Text(i18n.T("正在读取套餐…", "Loading plans…")).Style(style.FontSize(textBody), style.TextColor(p.mute))
			})
		case failed:
			ui.Column().Style(style.Grow(1), style.Basis(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(space3), style.Padding(space4, paneX)).Children(func() {
				ui.Text(i18n.T("读取购买信息失败", "Couldn't load the shop")).Style(style.FontSize(textSection), style.FontWeight(600), style.TextColor(p.ink))
				ui.Text(allErr).Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.signal), style.Align(style.Center))
				var b ui.Element
				if phone {
					b = phoneBtn(p, i18n.T("重试", "Try again"), false).Key("purchase-retry")
				} else {
					b = button(p, i18n.T("重试", "Try again"), ctlPlain, ctlM).Key("purchase-retry")
				}
				b.OnClick(u.purchaseRefresh)
			})
		default:
			var padX float32 = paneX
			var padTop float32 = space3
			gap := space3
			if phone {
				padX = phoneX
				padTop = space1
				gap = space3
			}
			ui.ScrollView().Key("purchase-scroll").Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
				ui.Column().Style(style.Padding(padTop, padX, space4, padX), style.Gap(gap)).Children(func() {
					if allErr != "" && (len(s.Plans) > 0 || len(s.Orders) > 0) {
						purchaseSectionErrorBanner(p, phone, allErr, u.purchaseRefresh)
					}
					u.purchasePlans(p, phone, s)
					u.purchaseOrders(p, phone, s)
				})
			})
		}
	})
}

// purchaseSectionsError joins the per-section load errors, so one failed
// request never hides data that another section loaded successfully.
func purchaseSectionsError(s Snapshot) string {
	parts := make([]string, 0, 3)
	if s.PurchaseErr != "" {
		parts = append(parts, i18n.T("套餐加载失败：", "Plans failed to load: ")+s.PurchaseErr)
	}
	if s.PurchaseMethodsErr != "" {
		parts = append(parts, i18n.T("支付方式加载失败：", "Payment methods failed to load: ")+s.PurchaseMethodsErr)
	}
	if s.PurchaseOrdersErr != "" {
		parts = append(parts, i18n.T("订单加载失败：", "Orders failed to load: ")+s.PurchaseOrdersErr)
	}
	return strings.Join(parts, "\n")
}

func purchaseSectionErrorBanner(p *pal, phone bool, msg string, retry func()) {
	ui.Column().Style(style.Gap(space2), style.Padding(space2, space3), style.Background(p.card), style.Radius(p.r(radiusCard)), style.BorderWidth(1), style.BorderColor(p.signal.Mix(p.card, .6))).Children(func() {
		ui.Text(msg).Style(style.FontSize(textMeta), style.LineHeight(leadText), style.TextColor(p.signal))
		var b ui.Element
		if phone {
			b = phoneBtnSmall(p, i18n.T("重试", "Try again")).Key("purchase-section-retry")
		} else {
			b = button(p, i18n.T("重试", "Try again"), ctlPlain, ctlS).Key("purchase-section-retry")
		}
		b.OnClick(retry)
	})
}

func purchaseSectionTitle(p *pal, s string, phone bool) ui.Element {
	size := textSection
	if phone {
		size = phoneTextMeta
	}
	return ui.Text(s).Style(style.FontSize(size), style.FontWeight(600), style.TextColor(p.mute))
}

func (u *UI) purchasePlans(p *pal, phone bool, s Snapshot) {
	ui.Row().Style(style.Align(style.Center), style.Gap(space2)).Children(func() {
		purchaseSectionTitle(p, i18n.T("订阅套餐", "Plans"), phone).Style(style.Grow(1))
		ui.Show(func() bool { return s.PurchaseErr != "" && s.PurchaseLoaded && len(s.Plans) > 0 }, func() {
			ui.Text(s.PurchaseErr).Style(style.FontSize(textMeta), style.TextColor(p.signal), style.MaxLines(1), style.Ellipsis("…"))
		})
	})
	if len(s.Plans) == 0 {
		msg := i18n.T("暂无可用套餐", "No plans available")
		if s.PurchaseErr != "" {
			msg = i18n.T("套餐读取失败", "Couldn't load plans")
		} else if !s.PurchaseLoaded {
			msg = i18n.T("正在读取套餐…", "Loading plans…")
		}
		ui.Column().Style(style.Padding(space4, 0), style.Align(style.Center)).Children(func() {
			ui.Text(msg).Style(style.FontSize(textBody), style.TextColor(p.mute))
		})
		return
	}
	if phone {
		ui.Column().Style(style.Gap(space2)).Children(func() {
			for _, pv := range s.Plans {
				u.planCard(p, pv, true)
			}
		})
		return
	}
	ui.Row().Style(style.Wrap(true), style.Gap(space3), style.Align(style.Start)).Children(func() {
		for _, pv := range s.Plans {
			u.planCard(p, pv, false)
		}
	})
}

func (u *UI) planCard(p *pal, pv PlanView, phone bool) {
	attrs := []style.Attr{style.Gap(space2), style.Padding(space3), style.Background(p.card), style.Radius(p.r(radiusCard)), style.BorderWidth(1), style.BorderColor(p.hair)}
	if phone {
		attrs = append(attrs, style.Width(style.Fill))
	} else {
		attrs = append(attrs, style.Width(310), style.NoShrink(true))
	}
	titleSize := textSection
	bodySize := textBody
	metaSize := textMeta
	priceSize := textRow
	if phone {
		titleSize = phoneTextRow
		bodySize = phoneTextNote
		metaSize = phoneTextMeta
		priceSize = phoneTextRow
	}
	ui.Column().Key("purchase-plan-" + strconv.Itoa(pv.ID)).Style(attrs...).Children(func() {
		ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
			ui.Text(pv.Name).Style(style.FontSize(titleSize), style.FontWeight(600), style.TextColor(p.ink), style.Grow(1), style.MinWidth(0), style.MaxLines(2), style.Ellipsis("…"))
			if pv.TransferEnable > 0 {
				ui.Box().Style(style.Padding(2, 8), style.Radius(p.r(radiusPill)), style.Background(p.accent.Mix(p.card, .82)), style.NoShrink(true)).Children(func() {
					ui.Text(fmt.Sprintf(i18n.T("%d GB", "%d GB"), pv.TransferEnable)).Style(style.FontSize(metaSize), style.FontWeight(700), style.TextColor(p.accent), style.NoWrap(true))
				})
			}
		})
		parts := make([]string, 0, 3)
		if pv.TransferEnable > 0 {
			parts = append(parts, fmt.Sprintf(i18n.T("流量 %d GB", "%d GB traffic"), pv.TransferEnable))
		}
		if pv.DeviceLimit > 0 {
			parts = append(parts, fmt.Sprintf(i18n.T("%d 台设备", "%d devices"), pv.DeviceLimit))
		}
		if pv.SpeedLimit > 0 {
			parts = append(parts, fmt.Sprintf(i18n.T("限速 %d Mbps", "%d Mbps speed"), pv.SpeedLimit))
		}
		if len(parts) > 0 {
			ui.Text(strings.Join(parts, " · ")).Style(style.FontSize(metaSize), style.TextColor(p.mute), style.NoWrap(true), style.Ellipsis("…"))
		}
		if len(pv.Tags) > 0 {
			ui.Text(strings.Join(pv.Tags, " · ")).Style(style.FontSize(metaSize), style.TextColor(p.accent), style.SingleLine(true), style.Ellipsis("…"))
		}
		if txt := planText(pv.Content); txt != "" {
			maxLines := 3
			if phone {
				maxLines = 4
			}
			ui.Text(txt).Style(style.FontSize(bodySize), style.LineHeight(leadText), style.TextColor(p.ink2), style.MaxLines(maxLines), style.Ellipsis("…"))
		}
		if len(pv.Periods) == 0 {
			ui.Text(i18n.T("该套餐暂不可购买", "This plan can't be bought now")).Style(style.FontSize(metaSize), style.TextColor(p.mute))
			return
		}
		for _, per := range pv.Periods {
			per := per
			ui.Row().Style(style.Gap(space2), style.Align(style.Center), style.Padding(space1, 0, 0, 0)).Children(func() {
				ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(1)).Children(func() {
					ui.Text(per.Label).Style(style.FontSize(metaSize), style.TextColor(p.mute), style.SingleLine(true))
					ui.Text(yuan(per.PriceCents)).Style(style.FontSize(priceSize), style.FontWeight(700), style.TextColor(p.ink), style.FontFeatures("tnum"), style.NoWrap(true))
				})
				b := button(p, i18n.T("购买", "Buy"), ctlPrimary, ctlS).Key("plan-buy-" + strconv.Itoa(pv.ID) + "-" + per.Period)
				b.OnClick(func() {
					u.purchaseOpen(pv.ID, per.Period, pv.Name, per.PriceCents)
				})
			})
		}
	})
}

func (u *UI) purchaseOrders(p *pal, phone bool, s Snapshot) {
	pending := make([]OrderView, 0)
	history := make([]OrderView, 0)
	for _, o := range s.Orders {
		if o.Status == xboard.OrderPending {
			pending = append(pending, o)
		} else {
			history = append(history, o)
		}
	}
	if len(pending) > 0 {
		purchaseSectionTitle(p, i18n.T("待支付订单", "Unpaid orders"), phone).Style(style.Padding(space2, 0, 0))
		ui.Column().Style(style.Gap(space2)).Children(func() {
			for _, o := range pending {
				o := o
				cardSty := []style.Attr{style.Gap(space2), style.Padding(space3), style.Background(p.card), style.Radius(p.r(radiusCard)), style.BorderWidth(1), style.BorderColor(p.hair), style.Width(style.Fill)}
				ui.Column().Key("purchase-order-" + o.TradeNo).Style(cardSty...).Children(func() {
					ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
						name := o.PlanName
						if name == "" {
							name = i18n.T("订阅订单", "Subscription order")
						}
						ui.Text(name).Style(style.FontSize(textRow), style.FontWeight(600), style.TextColor(p.ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						ui.Text(yuan(o.AmountCents)).Style(style.FontSize(textRow), style.FontWeight(600), style.TextColor(p.ink), style.FontFeatures("tnum"), style.NoShrink(true))
					})
					ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
						ui.Text(o.PeriodLabel).Style(style.FontSize(textMeta), style.TextColor(p.mute))
						ui.Text(i18n.T("待支付", "Unpaid")).Style(style.FontSize(textMeta), style.TextColor(p.warn))
						if o.CreatedAt > 0 {
							ui.Text(orderTime(o.CreatedAt)).Style(style.FontSize(textMeta), style.TextColor(p.faint))
						}
						ui.Spacer()
						var b ui.Element
						if phone {
							b = phoneBtnSmall(p, i18n.T("继续支付", "Pay now")).Key("order-pay-" + o.TradeNo)
						} else {
							b = button(p, i18n.T("继续支付", "Pay now"), ctlPrimary, ctlS).Key("order-pay-" + o.TradeNo)
						}
						b.OnClick(func() { u.purchaseOpenOrder(o) })
					})
				})
			}
		})
	}
	if len(history) > 0 {
		purchaseSectionTitle(p, i18n.T("订单记录", "Order history"), phone).Style(style.Padding(space2, 0, 0))
		ui.Column().Style(style.Background(p.card), style.Radius(p.r(radiusCard)), style.BorderWidth(1), style.BorderColor(p.hair)).Children(func() {
			limit := len(history)
			if limit > 20 {
				limit = 20
			}
			for i, o := range history[:limit] {
				o := o
				if i > 0 {
					ui.Box().Style(style.Height(1), style.Background(p.hair), style.NoShrink(true))
				}
				ui.Row().Key("order-history-"+o.TradeNo).Style(style.Padding(space2, space3), style.Gap(space2), style.Align(style.Center)).Children(func() {
					ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2)).Children(func() {
						name := o.PlanName
						if name == "" {
							name = i18n.T("订阅订单", "Subscription order")
						}
						ui.Text(name+" · "+o.PeriodLabel).Style(style.FontSize(textBody), style.FontWeight(600), style.TextColor(p.ink), style.SingleLine(true), style.Ellipsis("…"))
						ui.Text(orderTime(o.CreatedAt)+" · "+o.TradeNo).Style(style.FontSize(textMeta), style.TextColor(p.faint), style.SingleLine(true), style.Ellipsis("…"))
					})
					word, col := orderStatusWord(o.Status)
					ui.Column().Style(style.Align(style.End), style.Gap(2), style.NoShrink(true)).Children(func() {
						ui.Text(yuan(o.AmountCents)).Style(style.FontSize(textBody), style.FontWeight(600), style.TextColor(p.ink), style.FontFeatures("tnum"))
						ui.Text(word).Style(style.FontSize(textMeta), style.TextColor(col(p)))
					})
				})
			}
		})
	}
}

func (u *UI) purchaseOpen(planID int, period, name string, priceCents int) {
	methods := u.snap.Get().PaymentMethods
	method := 0
	if len(methods) > 0 {
		method = methods[0].ID
	}
	u.stopPurchaseWatch()
	u.pu.planID.Set(planID)
	u.pu.planName.Set(name)
	u.pu.period.Set(period)
	u.pu.priceCents.Set(priceCents)
	u.pu.tradeNo.Set("")
	u.pu.method.Set(method)
	u.pu.busy.Set(false)
	u.pu.checking.Set(false)
	u.pu.cancelBusy.Set(false)
	u.pu.actionErr.Set("")
	u.pu.hint.Set("")
	u.pu.payment.Set(paymentLook{})
	u.pu.paid.Set(false)
	u.pu.subReady.Set(false)
	u.pu.buy.Set(true)
}

func (u *UI) purchaseOpenOrder(o OrderView) {
	methods := u.snap.Get().PaymentMethods
	method := 0
	if len(methods) > 0 {
		method = methods[0].ID
	}
	u.stopPurchaseWatch()
	u.pu.planID.Set(0)
	u.pu.planName.Set(o.PlanName)
	u.pu.period.Set(o.Period)
	u.pu.priceCents.Set(o.AmountCents)
	u.pu.method.Set(method)
	u.pu.tradeNo.Set(o.TradeNo)
	u.pu.busy.Set(false)
	u.pu.checking.Set(false)
	u.pu.cancelBusy.Set(false)
	u.pu.actionErr.Set("")
	u.pu.hint.Set("")
	u.pu.payment.Set(paymentLook{})
	u.pu.paid.Set(false)
	u.pu.subReady.Set(false)
	u.pu.buy.Set(true)
	gen := u.xb.gen.Load()
	go func() {
		ctx, cancel := u.purchaseTimeout(30 * time.Second)
		defer cancel()
		status, err := u.app.purchaseCheck(ctx, o.TradeNo)
		if u.win == nil {
			return
		}
		u.win.Update(func() {
			if u.xb.gen.Load() != gen || !u.pu.buy.Peek() || u.pu.tradeNo.Peek() != o.TradeNo {
				return
			}
			if err == nil && status == xboard.OrderCompleted {
				u.finishPayment(o.TradeNo, gen, false)
			}
		})
	}()
}

func (u *UI) purchaseClose() {
	u.stopPurchaseWatch()
	u.pu.buy.Set(false)
	u.pu.busy.Set(false)
	u.pu.checking.Set(false)
	u.pu.cancelBusy.Set(false)
}

// purchaseBuyKey captures all state of the buy dialog that changes its look.
func (u *UI) purchaseBuyKey() string {
	pay := u.pu.payment.Get()
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%s|%s|%d|%s|%d|%t|%t|%t|%t|%t|%s|%s|%t|%d|%s|", u.pu.planID.Get(), u.pu.planName.Get(), u.pu.period.Get(), u.pu.priceCents.Get(),
		u.pu.tradeNo.Get(), u.pu.method.Get(), u.pu.busy.Get(), u.pu.checking.Get(), u.pu.cancelBusy.Get(), u.pu.paid.Get(), u.pu.subReady.Get(), u.pu.actionErr.Get(), u.pu.hint.Get(), pay.ok, pay.typ, pay.data)
	sn := u.snap.Get()
	fmt.Fprintf(&b, "ME|%s|", sn.PurchaseMethodsErr)
	for _, m := range sn.PaymentMethods {
		fmt.Fprintf(&b, "M%d|%s|%s|%g|%g;", m.ID, m.Name, m.Payment, m.FeeFixed, m.FeePercent)
	}
	return b.String()
}

func (u *UI) purchaseBuyDialog(p *pal) {
	ui.Dialog(u.pu.buy, func(panel ui.Element) {
		panel.Key("purchase-buy-dialog")
		dialogBox(panel, p, 460, func() {
			ui.DynamicOn(func() string { return u.purchaseBuyKey() }, func(string) {
				u.purchaseBuyBody(p)
			})
		})
	})
}

func (u *UI) purchaseMethods(p *pal) {
	sn := u.snap.Peek()
	methods := sn.PaymentMethods
	u.xbCaption(p, i18n.T("支付方式", "Payment method"))
	if sn.PurchaseMethodsErr != "" {
		ui.Column().Style(style.Gap(space2)).Children(func() {
			ui.Text(i18n.T("支付方式加载失败：", "Payment methods failed to load: ")+sn.PurchaseMethodsErr).Style(style.FontSize(textMeta), style.LineHeight(leadText), style.TextColor(p.signal))
			b := button(p, i18n.T("重试", "Try again"), ctlPlain, ctlS).Key("purchase-methods-retry")
			b.OnClick(u.purchaseRefresh)
		})
	}
	if len(methods) == 0 {
		if sn.PurchaseMethodsErr == "" {
			ui.Text(i18n.T("当前没有可用的支付方式。", "No payment method is available right now.")).Style(style.FontSize(textMeta), style.TextColor(p.signal))
		}
		return
	}
	ui.Column().Style(style.Gap(space2)).Children(func() {
		for _, m := range methods {
			m := m
			on := func() bool { return u.pu.method.Get() == m.ID }
			b := ui.ButtonBase().Key("pay-method-" + strconv.Itoa(m.ID)).Label(paymentMethodLabel(m)).OnClick(func() {
				u.pu.method.Set(m.ID)
				if u.pu.actionErr.Peek() != "" {
					u.pu.actionErr.Set("")
				}
			})
			b.Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.Padding(8, 12), style.Radius(p.r(ctlR)), style.Gap(space2), style.Align(style.Center),
				style.BorderWidth(1), style.BorderColor(func() style.Color {
					if on() {
						return p.accent
					}
					return p.hair
				}), style.Background(func() style.Color {
					if on() {
						return p.accent.Mix(p.card, .82)
					}
					return p.card
				}), style.Pressed(style.Background(p.hair2)))
			b.Children(func() {
				ui.Box().Style(style.Width(8), style.Height(8), style.Radius(p.r(radiusPill)), style.NoShrink(true), style.Background(func() style.Color {
					if on() {
						return p.accent
					}
					return p.hair
				}))
				ui.Text(paymentMethodLabel(m)).Style(style.FontSize(textBody), style.TextColor(p.ink), style.Grow(1), style.MinWidth(0), style.MaxLines(2), style.Ellipsis("…"))
			})
		}
	})
}

func (u *UI) purchaseBuyBody(p *pal) {
	name := strings.TrimSpace(u.pu.planName.Peek())
	if name == "" {
		name = i18n.T("订阅订单", "Subscription order")
	}
	tradeNo := u.pu.tradeNo.Peek()
	paid := u.pu.paid.Peek()
	pay := u.pu.payment.Peek()

	dialogTitle(p, i18n.T("购买订阅", "Buy subscription"))
	ui.Column().Style(style.Gap(space2)).Children(func() {
		ui.Text(name).Style(style.FontSize(textRow), style.FontWeight(600), style.TextColor(p.ink), style.MaxLines(2), style.Ellipsis("…"))
		ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
			ui.Text(periodLabel(u.pu.period.Peek())).Style(style.FontSize(textMeta), style.TextColor(p.mute))
			ui.Text(yuan(u.pu.priceCents.Peek())).Style(style.FontSize(textSection), style.FontWeight(700), style.TextColor(p.ink), style.FontFeatures("tnum"))
		})
	})

	if tradeNo == "" {
		u.purchaseMethods(p)
		u.purchaseErrors(p)
		busy := u.pu.busy.Peek()
		dialogFoot(func() {
			u.purchaseDialogCancelButton(p, i18n.T("取消", "Cancel"), busy || u.pu.cancelBusy.Peek(), func() { u.purchaseClose() })
			u.purchaseCreateButton(p, busy)
		})
		return
	}

	if paid {
		subReady := u.pu.subReady.Peek()
		errText := u.pu.actionErr.Peek()
		ui.Column().Style(style.Gap(space2), style.Padding(space2, 0)).Children(func() {
			ui.Text(i18n.T("支付成功", "Payment successful")).Style(style.FontSize(textSection), style.FontWeight(600), style.TextColor(p.good))
			switch {
			case subReady:
				ui.Text(i18n.T("订阅更新完成，账户流量与到期时间已刷新。", "Subscription updated; traffic and expiry are now up to date.")).Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.ink2))
			case errText != "":
				ui.Text(i18n.T("订阅刷新失败，请重试。", "Couldn't refresh your subscription. Please try again.")).Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.signal))
				ui.Text(errText).Style(style.FontSize(textMeta), style.LineHeight(leadText), style.TextColor(p.signal))
			default:
				ui.Text(i18n.T("正在更新订阅…", "Updating your subscription…")).Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.ink2))
			}
		})
		dialogFoot(func() {
			if !subReady && errText != "" {
				retry := button(p, i18n.T("重试更新订阅", "Retry subscription update"), ctlPlain, ctlM).Key("purchase-retry-refresh")
				retry.OnClick(func() {
					u.startPaidRefresh(tradeNo, u.xb.gen.Load(), false)
				})
			}
			b := button(p, i18n.T("完成", "Done"), ctlPrimary, ctlM).Key("purchase-done")
			b.OnClick(func() {
				u.purchaseClose()
				u.purchaseRefresh()
			})
		})
		return
	}

	ui.Text(fmt.Sprintf(i18n.T("订单号：%s", "Order %s"), tradeNo)).Style(style.FontSize(textMeta), style.TextColor(p.mute), style.SingleLine(true), style.Ellipsis("…")).Selectable()

	if !pay.ok {
		u.purchaseMethods(p)
		u.purchaseErrors(p)
		busy := u.pu.busy.Peek()
		cancelBusy := u.pu.cancelBusy.Peek()
		dialogFoot(func() {
			u.purchaseCancelOrderButton(p, cancelBusy || busy, u.purchaseClose)
			u.purchaseCheckoutButton(p, busy || cancelBusy)
		})
		return
	}

	switch pay.typ {
	case 0:
		ui.Column().Style(style.Gap(space2), style.Padding(space2, 0)).Children(func() {
			ui.Text(i18n.T("订单已创建，请打开支付页面完成支付。", "Order created. Open the payment page to finish paying.")).Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.ink2))
			if pay.data != "" {
				ui.Text(pay.data).Style(style.FontSize(textMeta), style.TextColor(p.mute), style.MaxLines(2), style.Ellipsis("…")).Selectable()
			}
		})
		if paymentIsLink(pay.data) {
			b := button(p, i18n.T("打开支付页面", "Open payment page"), ctlPrimary, ctlM).Key("purchase-open-pay")
			b.OnClick(func() { u.browse(pay.data) })
		}
	case 1:
		if pay.data != "" {
			if code, err := qr.Encode(pay.data); err == nil {
				ui.Row().Style(style.Padding(space2), style.Radius(p.r(radiusCard)), style.Background(style.Hex("#ffffff")), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Image(ui.NewBitmap(code).Pixelated()).Style(style.Width(196), style.Height(196)).Label(i18n.T("支付二维码", "Payment QR code"))
				})
			}
		}
		ui.Column().Style(style.Gap(space2)).Children(func() {
			ui.Text(i18n.T("请使用对应 App 扫码完成支付。", "Scan the code with the matching app to pay.")).Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.ink2))
			if pay.data != "" && paymentIsLink(pay.data) {
				b := button(p, i18n.T("打开支付页面", "Open payment page"), ctlPlain, ctlM).Key("purchase-open-pay")
				b.OnClick(func() { u.browse(pay.data) })
			} else if pay.data != "" {
				ui.Text(pay.data).Style(style.FontSize(textMeta), style.TextColor(p.mute), style.MaxLines(3), style.Ellipsis("…")).Selectable()
			}
		})
	default:
		ui.Column().Style(style.Gap(space2), style.Padding(space2, 0)).Children(func() {
			ui.Text(i18n.T("请按支付方式给出的步骤完成支付。", "Follow the payment method's steps to finish paying.")).Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.ink2))
			if pay.data != "" {
				ui.Text(pay.data).Style(style.FontSize(textMeta), style.TextColor(p.mute), style.MaxLines(3), style.Ellipsis("…")).Selectable()
			}
		})
		if paymentIsLink(pay.data) {
			b := button(p, i18n.T("打开支付页面", "Open payment page"), ctlPrimary, ctlM).Key("purchase-open-pay")
			b.OnClick(func() { u.browse(pay.data) })
		}
	}

	u.purchaseErrors(p)
	cancelBusy := u.pu.cancelBusy.Peek()
	checking := u.pu.checking.Peek()
	dialogFoot(func() {
		u.purchaseCancelOrderButton(p, cancelBusy || checking, u.purchaseClose)
		word := i18n.T("我已完成，刷新状态", "I've paid — check status")
		if checking {
			word = i18n.T("正在检查…", "Checking…")
		}
		b := button(p, word, ctlPrimary, ctlM).Key("purchase-check")
		if checking || cancelBusy {
			b.Disabled(true).Busy(true)
		}
		b.OnClick(func() {
			if !checking && !cancelBusy {
				u.purchaseCheckNow()
			}
		})
	})
}

func (u *UI) purchaseErrors(p *pal) {
	ui.Show(func() bool { return u.pu.actionErr.Get() != "" }, func() {
		ui.Text(u.pu.actionErr.Get).Style(style.FontSize(textMeta), style.LineHeight(leadText), style.TextColor(p.signal))
	})
	ui.Show(func() bool { return u.pu.hint.Get() != "" }, func() {
		ui.Text(u.pu.hint.Get).Style(style.FontSize(textMeta), style.LineHeight(leadText), style.TextColor(p.mute))
	})
}

func (u *UI) purchaseDialogCancelButton(p *pal, label string, disabled bool, fn func()) {
	b := button(p, label, ctlPlain, ctlM).Key("purchase-cancel-dialog")
	if disabled {
		b.Disabled(true)
	}
	b.OnClick(func() {
		if !disabled {
			fn()
		}
	})
}

func (u *UI) purchaseCreateButton(p *pal, busy bool) {
	word := i18n.T("创建订单并支付", "Create order & pay")
	if busy {
		word = i18n.T("正在创建订单…", "Creating order…")
	}
	b := button(p, word, ctlPrimary, ctlM).Key("purchase-submit")
	if busy {
		b.Disabled(true).Busy(true)
	}
	b.OnClick(func() {
		if !busy {
			u.purchaseSubmit()
		}
	})
}

func (u *UI) purchaseCheckoutButton(p *pal, busy bool) {
	word := i18n.T("继续支付", "Continue to pay")
	if busy {
		word = i18n.T("正在创建支付…", "Starting payment…")
	}
	b := button(p, word, ctlPrimary, ctlM).Key("purchase-checkout")
	if busy {
		b.Disabled(true).Busy(true)
	}
	b.OnClick(func() {
		if !busy {
			u.purchaseSubmit()
		}
	})
}

func (u *UI) purchaseCancelOrderButton(p *pal, disabled bool, after func()) {
	word := i18n.T("取消订单", "Cancel order")
	if u.pu.cancelBusy.Peek() {
		word = i18n.T("正在取消…", "Canceling…")
	}
	b := button(p, word, ctlPlain, ctlM).Key("purchase-cancel-order")
	if disabled {
		b.Disabled(true)
	}
	b.OnClick(func() {
		if !disabled {
			u.purchaseCancelOrder(after)
		}
	})
}

func (u *UI) purchaseSubmit() {
	if u.app == nil || u.pu.busy.Peek() {
		return
	}
	tradeNo := u.pu.tradeNo.Peek()
	planID, period, method := u.pu.planID.Peek(), u.pu.period.Peek(), u.pu.method.Peek()
	if !u.paymentMethodKnown(method) {
		u.pu.actionErr.Set(i18n.T("请先选择可用的支付方式", "Choose an available payment method first"))
		return
	}
	u.pu.busy.Set(true)
	u.pu.actionErr.Set("")
	u.pu.hint.Set("")
	u.stopPurchaseWatch()
	gen := u.xb.gen.Load()
	go func() {
		ctx, cancel := u.purchaseTimeout(45 * time.Second)
		defer cancel()
		var (
			no  string
			res xboard.PaymentResult
			err error
		)
		if tradeNo == "" {
			no, res, err = u.app.purchaseCreate(ctx, planID, period, method)
		} else {
			no = tradeNo
			res, err = u.app.purchaseCheckout(ctx, no, method)
		}
		if u.win == nil {
			return
		}
		u.win.Update(func() {
			if u.xb.gen.Load() != gen {
				return
			}
			u.pu.busy.Set(false)
			if no != "" {
				u.pu.tradeNo.Set(no)
			}
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					u.pu.actionErr.Set(err.Error())
				}
				return
			}
			u.pu.payment.Set(paymentLook{ok: true, typ: res.Type, data: res.Data})
			if res.Type == -1 {
				if no != "" {
					u.finishPayment(no, gen, true)
				} else {
					u.pu.paid.Set(true)
					u.pu.subReady.Set(false)
					u.pu.actionErr.Set(i18n.T("无法确认订单信息，请稍后在订单记录中查看。", "Couldn't confirm the order; check your order history in a moment."))
				}
				return
			}
			u.pu.hint.Set(i18n.T("正在等待支付完成，支付成功后会自动刷新订阅。", "Waiting for payment; your subscription refreshes automatically once it completes."))
			if no != "" {
				u.purchaseWatch(no)
			}
		})
	}()
}

// paymentMethodKnown checks the selected method against the payment methods
// currently shown to the user, so the dialog can fail before creating an
// order the panel would reject.
func (u *UI) paymentMethodKnown(methodID int) bool {
	if methodID <= 0 {
		return false
	}
	for _, m := range u.snap.Get().PaymentMethods {
		if m.ID == methodID {
			return true
		}
	}
	return false
}

// purchaseWatch asks the panel for the order's status every 3 seconds while
// the pay dialog stays open. The watch's context is cancelled by closing the
// dialog, starting another order, signing out or finishing payment; all UI
// updates check the current generation and trade number.
func (u *UI) purchaseWatch(tradeNo string) {
	u.stopPurchaseWatch()
	seq := u.pu.poll.Load()
	gen := u.xb.gen.Load()
	watchCtx, cancelWatch := context.WithCancel(bg())
	if u.pu.watch == nil {
		u.pu.watch = &purchaseWatchHandle{}
	}
	u.pu.watch.mu.Lock()
	u.pu.watch.cancel = cancelWatch
	u.pu.watch.mu.Unlock()
	go func() {
		defer cancelWatch()
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		deadline := time.NewTimer(5 * time.Minute)
		defer deadline.Stop()
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-ticker.C:
			case <-deadline.C:
				return
			}
			ctx, cancel := u.purchaseTimeoutFrom(watchCtx, 20*time.Second)
			status, err := u.app.purchaseCheck(ctx, tradeNo)
			cancel()
			if watchCtx.Err() != nil || u.win == nil {
				return
			}
			u.win.Update(func() {
				if watchCtx.Err() != nil || u.xb.gen.Load() != gen || u.pu.poll.Load() != seq || !u.pu.buy.Peek() || u.pu.tradeNo.Peek() != tradeNo {
					return
				}
				if err != nil {
					return
				}
				switch status {
				case xboard.OrderCompleted:
					u.finishPayment(tradeNo, gen, false)
				case xboard.OrderCanceled:
					u.pu.actionErr.Set(i18n.T("订单已取消。", "The order was canceled."))
					u.pu.hint.Set("")
					u.stopPurchaseWatch()
				}
			})
		}
	}()
}

// finishPayment runs on the UI thread when an order is confirmed paid. It
// stops polling, shows the confirming/updating state and starts refreshing the
// account and subscription; subReady becomes true only after that succeeds.
func (u *UI) finishPayment(tradeNo string, gen int64, verify bool) {
	if u.xb.gen.Load() != gen || u.pu.tradeNo.Peek() != tradeNo || !u.pu.buy.Peek() {
		return
	}
	u.stopPurchaseWatch()
	u.pu.busy.Set(false)
	u.pu.checking.Set(false)
	u.pu.cancelBusy.Set(false)
	u.pu.hint.Set("")
	u.pu.actionErr.Set("")
	u.pu.paid.Set(true)
	u.pu.subReady.Set(false)
	u.startPaidRefresh(tradeNo, gen, verify)
}

// startPaidRefresh refreshes the account, subscription and orders after
// payment. It is started by finishPayment and by the retry button.
func (u *UI) startPaidRefresh(tradeNo string, gen int64, verify bool) {
	if u.app == nil || u.win == nil || tradeNo == "" {
		return
	}
	u.pu.subReady.Set(false)
	u.pu.actionErr.Set("")
	go func() {
		ctx, cancel := u.purchaseTimeout(60 * time.Second)
		defer cancel()
		var err error
		if verify {
			err = u.app.purchaseVerifyAndRefresh(ctx, tradeNo)
		} else {
			err = u.app.purchaseAfterPaid(ctx)
		}
		if u.win == nil {
			return
		}
		u.win.Update(func() {
			if u.xb.gen.Load() != gen || !u.pu.buy.Peek() || !u.pu.paid.Peek() || u.pu.tradeNo.Peek() != tradeNo {
				return
			}
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					u.pu.actionErr.Set(err.Error())
				}
				return
			}
			u.pu.actionErr.Set("")
			u.pu.subReady.Set(true)
		})
	}()
}

func (u *UI) purchaseCheckNow() {
	tradeNo := u.pu.tradeNo.Peek()
	if u.app == nil || tradeNo == "" || u.pu.checking.Peek() {
		return
	}
	u.pu.checking.Set(true)
	u.pu.actionErr.Set("")
	u.pu.hint.Set(i18n.T("正在确认支付状态…", "Checking payment status…"))
	gen := u.xb.gen.Load()
	go func() {
		ctx, cancel := u.purchaseTimeout(30 * time.Second)
		defer cancel()
		status, err := u.app.purchaseCheck(ctx, tradeNo)
		if u.win == nil {
			return
		}
		u.win.Update(func() {
			if u.xb.gen.Load() != gen || !u.pu.buy.Peek() {
				return
			}
			if u.pu.tradeNo.Peek() != tradeNo {
				u.pu.checking.Set(false)
				return
			}
			if err != nil {
				u.pu.checking.Set(false)
				u.pu.hint.Set("")
				if !errors.Is(err, context.Canceled) {
					u.pu.actionErr.Set(err.Error())
				}
				return
			}
			switch status {
			case xboard.OrderCompleted:
				u.finishPayment(tradeNo, gen, false)
			case xboard.OrderCanceled:
				u.pu.checking.Set(false)
				u.pu.hint.Set("")
				u.pu.actionErr.Set(i18n.T("订单已取消。", "The order was canceled."))
			case xboard.OrderPending:
				u.pu.checking.Set(false)
				u.pu.hint.Set(i18n.T("尚未检测到支付完成，请稍候再试。", "Payment hasn't arrived yet; try again in a moment."))
			default:
				u.pu.checking.Set(false)
				u.pu.hint.Set(i18n.T("订单处理中，请稍候。", "The order is being processed; please wait."))
			}
		})
	}()
}

func (u *UI) purchaseCancelOrder(after func()) {
	tradeNo := u.pu.tradeNo.Peek()
	if u.app == nil || tradeNo == "" || u.pu.cancelBusy.Peek() {
		return
	}
	u.pu.cancelBusy.Set(true)
	u.pu.actionErr.Set("")
	u.pu.hint.Set("")
	gen := u.xb.gen.Load()
	go func() {
		ctx, cancel := u.purchaseTimeout(30 * time.Second)
		defer cancel()
		err := u.app.purchaseCancel(ctx, tradeNo)
		if u.win == nil {
			return
		}
		u.win.Update(func() {
			if u.xb.gen.Load() != gen {
				return
			}
			u.pu.cancelBusy.Set(false)
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					u.pu.actionErr.Set(err.Error())
				}
				return
			}
			u.purchaseClose()
			if after != nil {
				after()
			}
			u.purchaseRefresh()
		})
	}()
}

// ---- Site notices ----

// noticeWidgetKey captures what the home card's announcement area shows.
func noticeWidgetKey(s Snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%t|%t|%s;", s.NoticesLoaded, s.NoticesLoaded, s.NoticesErr)
	for _, n := range s.Notices {
		fmt.Fprintf(&b, "N%d|%s|%s|%d;", n.ID, n.Title, n.Content, n.CreatedAt)
	}
	return b.String()
}

func noticePreview(s string) string {
	return strings.Join(strings.Fields(planText(s)), " ")
}

func (u *UI) noticeSection(p *pal, phone bool) {
	labelSize := textLabel
	titleSize := textRow
	bodySize := textMeta
	if phone {
		labelSize = phoneTextLabel
		titleSize = phoneTextRow
		bodySize = phoneTextMeta
	}
	ui.DynamicOn(func() string { return noticeWidgetKey(u.snap.Get()) }, func(string) {
		s := u.snap.Peek()
		ui.Column().Style(style.Gap(2), style.MinWidth(0)).Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(space2)).Children(func() {
				ui.Text(i18n.T("站点公告", "Site notices")).Style(style.FontSize(labelSize), style.TextColor(p.mute), style.LetterSpacing(trackLabel), style.NoWrap(true))
				if len(s.Notices) > 1 {
					ui.Text(fmt.Sprintf(i18n.T("%d 条", "%d notices"), len(s.Notices))).Style(style.FontSize(bodySize), style.TextColor(p.faint), style.NoWrap(true))
				}
				ui.Spacer()
				if len(s.Notices) > 0 {
					ui.Text("›").Style(style.FontSize(bodySize), style.TextColor(p.faint))
				}
			})
			switch {
			case len(s.Notices) > 0:
				first := s.Notices[0]
				b := ui.ButtonBase().Key("account-notice-open").Label(first.Title)
				b.Style(style.Direction(style.Vertical), style.Width(style.Fill), style.Gap(2), style.Radius(p.r(radiusCard)), style.Align(style.Start), style.Padding(0),
					style.Pressed(style.Background(p.hair2)))
				b.OnClick(u.noticeOpenDialog)
				b.Children(func() {
					title := strings.TrimSpace(first.Title)
					if title == "" {
						title = i18n.T("站点公告", "Site notice")
					}
					ui.Text(title).Style(style.FontSize(titleSize), style.FontWeight(600), style.TextColor(p.ink), style.SingleLine(true), style.Ellipsis("…"))
					if preview := noticePreview(first.Content); preview != "" {
						ui.Text(preview).Style(style.FontSize(bodySize), style.LineHeight(leadText), style.TextColor(p.mute), style.MaxLines(2), style.Ellipsis("…"))
					}
					if len(s.Notices) > 1 {
						ui.Text(fmt.Sprintf(i18n.T("查看全部 %d 条 ›", "See all %d ›"), len(s.Notices))).Style(style.FontSize(bodySize), style.TextColor(p.accent))
					}
				})
			case s.NoticesErr != "":
				ui.Text(s.NoticesErr).Style(style.FontSize(bodySize), style.LineHeight(leadText), style.TextColor(p.signal), style.MaxLines(2), style.Ellipsis("…"))
			case !s.NoticesLoaded:
				ui.Text(i18n.T("正在读取公告…", "Loading notices…")).Style(style.FontSize(bodySize), style.TextColor(p.mute))
			default:
				ui.Text(i18n.T("暂无公告", "No notices")).Style(style.FontSize(bodySize), style.TextColor(p.mute))
			}
		})
	})
}

// noticePopupPlatform is where a new announcement opens by itself on the
// first start: the Android and the Windows/macOS desktop apps.
func noticePopupPlatform(goos string) bool {
	return goos == "android" || goos == "windows" || goos == "darwin"
}

func (u *UI) noticeAutoOn() bool {
	if !noticePopupPlatform(nativeGuideOS) || u.setup.on.Get() || u.guide.step.Get() != 0 {
		return false
	}
	s := u.snap.Get()
	return s.NoticesLoaded && s.NoticesNew && u.accountLook().ok
}

// noticeAutoWatch opens the notice dialog once when the signed-in account
// has announcements the user has not seen yet.
func (u *UI) noticeAutoWatch() {
	ui.Watch(u.noticeAutoOn, func(on, _ bool) {
		if !on {
			return
		}
		if !u.pu.noticeOpen.Peek() {
			u.pu.noticeOpen.Set(true)
		}
		u.noticeAck()
	})
}

// noticeAck marks the current notices as seen, so the popup does not come
// back on the next start.
func (u *UI) noticeAck() {
	if u.app == nil {
		u.editSnap(func(s *Snapshot) { s.NoticesNew = false })
		return
	}
	u.do(u.app.noticeAck)
}

func (u *UI) noticeOpenDialog() {
	u.pu.noticeOpen.Set(true)
	u.noticeAck()
}

func noticeDialogKey(s Snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%t|%s;", s.NoticesLoaded, s.NoticesErr)
	for _, n := range s.Notices {
		fmt.Fprintf(&b, "N%d|%s|%s|%d;", n.ID, n.Title, n.Content, n.CreatedAt)
	}
	return b.String()
}

func (u *UI) noticeDialog(p *pal) {
	ui.Dialog(u.pu.noticeOpen, func(panel ui.Element) {
		panel.Key("site-notice-dialog")
		dialogBox(panel, p, 520, func() {
			ui.DynamicOn(func() string { return noticeDialogKey(u.snap.Get()) }, func(string) {
				s := u.snap.Peek()
				dialogTitle(p, i18n.T("站点公告", "Site notices"))
				switch {
				case len(s.Notices) > 0:
					var body ui.Element
					body = ui.ScrollView().Key("site-notice-scroll").Style(style.MaxHeight(360)).Children(func() {
						ui.Column().Style(style.Gap(space3)).Children(func() {
							for i, n := range s.Notices {
								if i > 0 {
									ui.Box().Style(style.Height(1), style.Background(p.hair), style.NoShrink(true))
								}
								ui.Column().Style(style.Gap(space1)).Children(func() {
									title := strings.TrimSpace(n.Title)
									if title == "" {
										title = i18n.T("站点公告", "Site notice")
									}
									ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
										ui.Text(title).Style(style.FontSize(textRow), style.FontWeight(600), style.TextColor(p.ink), style.Grow(1), style.MinWidth(0), style.MaxLines(2), style.Ellipsis("…"))
										if n.CreatedAt > 0 {
											ui.Text(orderTime(n.CreatedAt)).Style(style.FontSize(textMeta), style.TextColor(p.faint), style.NoShrink(true))
										}
									})
									if content := strings.TrimSpace(n.Content); content != "" {
										markdown.View(content, u.notesMarkdown(p))
									}
								})
							}
						})
					})
					body.Style(style.Width(style.Fill))
				case s.NoticesErr != "":
					dialogText(p, s.NoticesErr).Style(style.TextColor(p.signal))
				case !s.NoticesLoaded:
					dialogText(p, i18n.T("正在读取公告…", "Loading notices…"))
				default:
					dialogText(p, i18n.T("暂无公告", "No notices"))
				}
				dialogFoot(func() {
					b := button(p, i18n.T("关闭", "Close"), ctlPrimary, ctlM).Key("site-notice-close")
					b.OnClick(func() { u.pu.noticeOpen.Set(false) })
				})
			})
		})
	})
}
