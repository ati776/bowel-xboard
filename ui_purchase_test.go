package main

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func purchaseFixtureUI() *UI {
	u := fixtureUI()
	u.xb.has.Set(true)
	u.page.Set("purchase")
	u.editSnap(func(s *Snapshot) {
		s.Plans = []PlanView{{
			ID: 3, Name: "VIP 500G", Tags: []string{"VIP", "高速"}, Content: "<p>适合多设备使用</p>",
			TransferEnable: 500, DeviceLimit: 5, SpeedLimit: 1000,
			Periods: []PlanPeriodView{
				{Period: "month_price", Label: "月付", PriceCents: 2500},
				{Period: "year_price", Label: "年付", PriceCents: 12000},
			},
		}}
		s.PaymentMethods = []PaymentMethodView{{ID: 1, Name: "微信找龙哥支付", Payment: "AlipayF2F"}}
		s.Orders = []OrderView{
			{TradeNo: "T9", PlanName: "VIP 500G", Period: "year_price", PeriodLabel: "年付", AmountCents: 12000, Status: 0, CreatedAt: 1700000000},
			{TradeNo: "T8", PlanName: "入门套餐", Period: "month_price", PeriodLabel: "月付", AmountCents: 1000, Status: 3, CreatedAt: 1699000000},
		}
		s.PurchaseLoaded = true
		s.Account = &AccountView{Username: "大水牛用户", Email: "me@example.com", Loaded: true, Used: 10 << 30, Total: 100 << 30}
		s.Notices = []NoticeView{{ID: 3, Title: "暂停服务通知", Content: "因面板更新，明日13:00-16:00暂停服务。", CreatedAt: 1700000000}}
		s.NoticesLoaded = true
	})
	return u
}

// TestPurchasePageDesktop: the 购买 tab lists plans, the unpaid order and
// order history, without untracked reads.
func TestPurchasePageDesktop(t *testing.T) {
	u := purchaseFixtureUI()
	tt := boardTester(u, 1060, 760)
	shot(t, tt, "purchase-desktop")
	for _, want := range []string{"购买", "订阅套餐", "VIP 500G", "VIP · 高速", "500 GB", "5 台设备", "1000 Mbps", "月付", "¥25", "年付", "¥120", "待支付订单", "继续支付", "订单记录", "已完成"} {
		if !hasTextPart(tt, want) {
			t.Errorf("purchase page lacks %q: %q", want, tt.Texts())
		}
	}
	noUntracked(t, tt)
	u.page.Set("home")
	tt.Advance(50e6)
	if !hasTextPart(tt, "站点公告") || !hasTextPart(tt, "暂停服务通知") {
		t.Fatalf("home notice section not shown: %q", tt.Texts())
	}
	if err := tt.Click("暂停服务通知"); err != nil {
		t.Fatalf("open notice dialog: %v", err)
	}
	tt.Advance(50e6)
	for _, want := range []string{"站点公告", "因面板更新，明日13:00-16:00暂停服务。"} {
		if !hasTextPart(tt, want) {
			t.Errorf("notice dialog lacks %q: %q", want, tt.Texts())
		}
	}
	if !u.pu.noticeOpen.Peek() {
		t.Error("notice dialog state is closed")
	}
	if err := tt.Click("关闭"); err != nil {
		t.Errorf("close notice dialog: %v", err)
	}
	noUntracked(t, tt)
}

// TestPurchasePagePhone: the phone 购买 page renders the same plan and order.
func TestPurchasePagePhone(t *testing.T) {
	u := purchaseFixtureUI()
	tt := ui.NewTester(u.view, 390, 844)
	phoneSettle(tt)
	shot(t, tt, "purchase-phone")
	for _, want := range []string{"购买", "订阅套餐", "VIP 500G", "¥25", "¥120", "继续支付", "订单记录"} {
		if !hasTextPart(tt, want) {
			t.Errorf("phone purchase page lacks %q: %q", want, tt.Texts())
		}
	}
	noUntracked(t, tt)
	u.page.Set("home")
	tt.Advance(50e6)
	if !hasTextPart(tt, "站点公告") || !hasTextPart(tt, "暂停服务通知") {
		t.Errorf("phone account card lacks notice section: %q", tt.Texts())
	}
	noUntracked(t, tt)
}

// TestPurchaseDialogFlow: choosing a period opens the pay dialog, creating
// the order asks for a payment method, then checkout produces a QR.
func TestPurchaseDialogFlow(t *testing.T) {
	u := purchaseFixtureUI()
	tt := boardTester(u, 1060, 760)
	u.purchaseOpen(3, "year_price", "VIP 500G", 12000)
	tt.Advance(50e6)
	for _, want := range []string{"购买订阅", "VIP 500G", "年付", "¥120", "微信找龙哥支付", "创建订单并支付"} {
		if !hasTextPart(tt, want) {
			t.Errorf("buy dialog lacks %q: %q", want, tt.Texts())
		}
	}
	u.pu.tradeNo.Set("T9")
	u.pu.payment.Set(paymentLook{ok: true, typ: 1, data: "https://pay.example/T9"})
	tt.Advance(50e6)
	for _, want := range []string{"订单号：T9", "我已完成，刷新状态", "取消订单", "打开支付页面"} {
		if !hasTextPart(tt, want) {
			t.Errorf("paying dialog lacks %q: %q", want, tt.Texts())
		}
	}
	noUntracked(t, tt)
}

func TestResetPurchaseSessionKeepsSignals(t *testing.T) {
	u := &UI{pu: newPurchaseUI()}
	p := &u.pu
	p.poll.Store(9)
	p.buy.Set(true)
	p.planID.Set(3)
	p.planName.Set("VIP")
	p.period.Set("month_price")
	p.priceCents.Set(2500)
	p.tradeNo.Set("T9")
	p.method.Set(1)
	p.busy.Set(true)
	p.checking.Set(true)
	p.cancelBusy.Set(true)
	p.actionErr.Set("old")
	p.hint.Set("old")
	p.payment.Set(paymentLook{ok: true, typ: 1, data: "qr"})
	p.paid.Set(true)
	p.noticeOpen.Set(true)
	p.refreshBusy.Set(true)
	p.refreshErr.Set("old")

	u.resetPurchaseSession()
	if p.buy.Peek() || p.planID.Peek() != 0 || p.planName.Peek() != "" ||
		p.period.Peek() != "" || p.priceCents.Peek() != 0 || p.tradeNo.Peek() != "" ||
		p.method.Peek() != 0 || p.busy.Peek() || p.checking.Peek() || p.cancelBusy.Peek() ||
		p.actionErr.Peek() != "" || p.hint.Peek() != "" || p.payment.Peek().ok ||
		p.paid.Peek() || p.noticeOpen.Peek() || p.refreshBusy.Peek() ||
		p.refreshErr.Peek() != "" || p.poll.Load() <= 9 {
		t.Fatal("purchase state survived reset or mounted signals were replaced")
	}
}

func TestPurchaseWatchStopsAndPaidStates(t *testing.T) {
	u := purchaseFixtureUI()
	ctx, cancel := context.WithCancel(context.Background())
	inner, stop := u.purchaseTimeoutFrom(ctx, time.Hour)
	cancel()
	select {
	case <-inner.Done():
	case <-time.After(time.Second):
		t.Fatal("purchase request context was not canceled with its parent")
	}
	stop()

	watchCtx, watchCancel := context.WithCancel(context.Background())
	u.pu.watch.mu.Lock()
	u.pu.watch.cancel = watchCancel
	u.pu.watch.mu.Unlock()
	seq := u.pu.poll.Load()
	u.stopPurchaseWatch()
	if u.pu.poll.Load() <= seq {
		t.Fatal("stopPurchaseWatch did not invalidate pending poll callbacks")
	}
	select {
	case <-watchCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("stopPurchaseWatch did not cancel the active poll")
	}

	u.pu.buy.Set(true)
	u.pu.planName.Set("VIP 500G")
	u.pu.period.Set("year_price")
	u.pu.priceCents.Set(12000)
	u.pu.tradeNo.Set("T9")
	u.pu.payment.Set(paymentLook{ok: true, typ: 1, data: "https://pay.example/T9"})
	u.finishPayment("T9", u.xb.gen.Load(), false)
	tt := boardTester(u, 1060, 760)
	tt.Advance(50 * time.Millisecond)
	if !hasTextPart(tt, "正在更新订阅…") {
		t.Fatalf("paid state lacks updating text: %q", tt.Texts())
	}
	if _, ok := tt.Find("purchase-retry-refresh"); ok {
		t.Fatal("retry button shown before a refresh failure")
	}
	u.pu.actionErr.Set("网络错误")
	tt.Advance(50 * time.Millisecond)
	for _, want := range []string{"订阅刷新失败", "网络错误"} {
		if !hasTextPart(tt, want) {
			t.Errorf("paid failure lacks %q: %q", want, tt.Texts())
		}
	}
	if !hasTextPart(tt, "重试更新订阅") {
		t.Fatal("retry subscription update button missing")
	}
	u.pu.actionErr.Set("")
	tt.Advance(50 * time.Millisecond)
	if !hasTextPart(tt, "正在更新订阅…") {
		t.Fatalf("retry did not return to updating state: %q", tt.Texts())
	}
	u.pu.subReady.Set(true)
	tt.Advance(50 * time.Millisecond)
	if !hasTextPart(tt, "订阅更新完成") {
		t.Fatalf("paid success text missing: %q", tt.Texts())
	}
}
