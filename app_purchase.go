package main

// Xboard 购买 and 站点公告: the plans, payment methods and orders the 购买
// tab shows, and the panel notices the home account card shows. Both are
// read with the signed-in account's token and follow the same account
// switches as the tickets.

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/oboo/moho/internal/xboard"
)

func (a *App) purchaseClear() {
	a.buyMu.Lock()
	a.buyOwner = ""
	a.buyPlans = nil
	a.buyMethods = nil
	a.buyOrders = nil
	a.buyLoaded = false
	a.buyErr = ""
	a.buyFetching = false
	a.buyPaid = map[string]bool{}
	a.buyMu.Unlock()
}

func (a *App) noticeClear() {
	a.ntMu.Lock()
	a.ntOwner = ""
	a.ntNotices = nil
	a.ntLoaded = false
	a.ntErr = ""
	a.ntFetching = false
	a.ntMu.Unlock()
}

// purchaseAccountSettled resets the shop and notices when the signed-in
// account changed and starts a fetch for the new one. The caller emits
// afterwards.
func (a *App) purchaseAccountSettled(acct xboard.Account) {
	owner := ticketOwner(acct)
	a.buyMu.Lock()
	changed := a.buyOwner != owner
	if changed {
		a.buyOwner = owner
		a.buyPlans = nil
		a.buyMethods = nil
		a.buyOrders = nil
		a.buyLoaded = false
		a.buyErr = ""
		a.buyPaid = map[string]bool{}
	}
	a.buyMu.Unlock()

	a.ntMu.Lock()
	noticeChanged := a.ntOwner != owner
	if noticeChanged {
		a.ntOwner = owner
		a.ntNotices = nil
		a.ntLoaded = false
		a.ntErr = ""
	}
	a.ntMu.Unlock()

	if changed {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			_ = a.refreshPurchase(ctx)
		}()
	}
	if noticeChanged {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = a.refreshNotices(ctx)
		}()
	}
}

// refreshPurchase fetches plans, payment methods and orders for the
// signed-in account. Plans failing is an error for the tab; a payment
// method or order fetch failing keeps what already arrived.
func (a *App) refreshPurchase(ctx context.Context) error {
	acct, ok := a.xboardAccount()
	if !ok {
		return nil
	}
	owner := ticketOwner(acct)
	a.buyMu.Lock()
	if a.buyFetching {
		a.buyMu.Unlock()
		return nil
	}
	a.buyFetching = true
	a.buyMu.Unlock()
	defer func() {
		a.buyMu.Lock()
		a.buyFetching = false
		a.buyMu.Unlock()
	}()

	var plans []xboard.Plan
	var methods []xboard.PaymentMethod
	var orders []xboard.Order
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		var e error
		plans, e = xboard.FetchPlans(ctx, a.http, acct.PanelURL, acct.Token)
		if e != nil {
			return e
		}
		if v, e := xboard.FetchPaymentMethods(ctx, a.http, acct.PanelURL, acct.Token); e == nil {
			methods = v
		}
		if v, e := xboard.FetchOrders(ctx, a.http, acct.PanelURL, acct.Token); e == nil {
			orders = v
		}
		return nil
	})

	a.buyMu.Lock()
	if a.buyOwner != owner {
		a.buyMu.Unlock()
		return nil
	}
	if err != nil {
		a.buyErr = err.Error()
		a.buyMu.Unlock()
		a.emit()
		return err
	}
	a.buyPlans = plans
	a.buyMethods = methods
	a.buyOrders = orders
	a.buyLoaded = true
	a.buyErr = ""
	a.buyMu.Unlock()
	a.emit()
	return nil
}

// refreshNotices fetches the panel's public site notices for the signed-in
// account. A failure leaves the last good notices in place.
func (a *App) refreshNotices(ctx context.Context) error {
	acct, ok := a.xboardAccount()
	if !ok {
		return nil
	}
	owner := ticketOwner(acct)
	a.ntMu.Lock()
	if a.ntFetching {
		a.ntMu.Unlock()
		return nil
	}
	a.ntFetching = true
	a.ntMu.Unlock()
	defer func() {
		a.ntMu.Lock()
		a.ntFetching = false
		a.ntMu.Unlock()
	}()

	var notices []xboard.Notice
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		var e error
		notices, e = xboard.FetchNotices(ctx, a.http, acct.PanelURL, acct.Token)
		return e
	})

	a.ntMu.Lock()
	if a.ntOwner != owner {
		a.ntMu.Unlock()
		return nil
	}
	if err != nil {
		a.ntErr = err.Error()
		a.ntMu.Unlock()
		a.emit()
		return err
	}
	a.ntNotices = notices
	a.ntLoaded = true
	a.ntErr = ""
	a.ntMu.Unlock()
	a.emit()
	return nil
}

// purchaseCreate creates an order for planID and period, then asks the
// panel for its payment (QR code or payment page). The trade number comes
// back even when checkout fails, so the pending order can be paid or
// cancelled later.
func (a *App) purchaseCreate(ctx context.Context, planID int, period string, methodID int) (string, xboard.PaymentResult, error) {
	var tradeNo string
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		var e error
		tradeNo, e = xboard.CreateOrder(ctx, a.http, acct.PanelURL, acct.Token, planID, period)
		return e
	})
	if err != nil {
		return "", xboard.PaymentResult{}, err
	}
	res, err := a.purchaseCheckout(ctx, tradeNo, methodID)
	if err != nil {
		return tradeNo, xboard.PaymentResult{}, err
	}
	go func() {
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = a.refreshPurchase(c)
		if res.Type == -1 {
			_, _ = a.purchaseCheck(c, tradeNo)
		}
	}()
	return tradeNo, res, nil
}

func (a *App) purchaseCheckout(ctx context.Context, tradeNo string, methodID int) (xboard.PaymentResult, error) {
	var res xboard.PaymentResult
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		var e error
		res, e = xboard.CheckoutOrder(ctx, a.http, acct.PanelURL, acct.Token, tradeNo, methodID)
		return e
	})
	return res, err
}

// purchaseCheck asks the panel for an order's status. A completed order
// refreshes the account card and subscription once.
func (a *App) purchaseCheck(ctx context.Context, tradeNo string) (int, error) {
	var status int
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		var e error
		status, e = xboard.CheckOrder(ctx, a.http, acct.PanelURL, acct.Token, tradeNo)
		return e
	})
	if err != nil {
		return status, err
	}

	paidKey := ""
	notify := false
	a.buyMu.Lock()
	for i := range a.buyOrders {
		if a.buyOrders[i].TradeNo == tradeNo {
			a.buyOrders[i].Status = status
		}
	}
	if status == xboard.OrderCompleted {
		paidKey = a.buyOwner + "\n" + tradeNo
		if a.buyPaid == nil {
			a.buyPaid = map[string]bool{}
		}
		if !a.buyPaid[paidKey] {
			a.buyPaid[paidKey] = true
			notify = true
		}
	}
	a.buyMu.Unlock()
	a.emit()

	if notify {
		go a.purchaseCompleted(tradeNo)
	}
	return status, nil
}

// purchaseCompleted refreshes what a paid order changes: the account card's
// traffic and expiry, the subscription link and the order list.
func (a *App) purchaseCompleted(tradeNo string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	a.refreshAccountInfo(ctx)
	_, _ = a.refreshSubscriptions(ctx)
	_ = a.refreshPurchase(ctx)
}

func (a *App) purchaseCancel(ctx context.Context, tradeNo string) error {
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		return xboard.CancelOrder(ctx, a.http, acct.PanelURL, acct.Token, tradeNo)
	})
	if err != nil {
		return err
	}
	a.buyMu.Lock()
	for i := range a.buyOrders {
		if a.buyOrders[i].TradeNo == tradeNo {
			a.buyOrders[i].Status = xboard.OrderCanceled
		}
	}
	a.buyMu.Unlock()
	a.emit()
	go func() {
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = a.refreshPurchase(c)
	}()
	return nil
}

// planViews convert the fetched plans for the interface, omitting the
// periods a plan does not sell.
func planViews(plans []xboard.Plan) []PlanView {
	out := make([]PlanView, 0, len(plans))
	for _, p := range plans {
		v := PlanView{
			ID: p.ID, Name: p.Name, Tags: append([]string(nil), p.Tags...),
			Content: p.Content, TransferEnable: p.TransferEnable,
		}
		if p.DeviceLimit != nil {
			v.DeviceLimit = *p.DeviceLimit
		}
		if p.SpeedLimit != nil {
			v.SpeedLimit = *p.SpeedLimit
		}
		for _, period := range xboard.Periods {
			price, ok := p.Price(period)
			if !ok {
				continue
			}
			v.Periods = append(v.Periods, PlanPeriodView{
				Period: period, Label: xboard.PeriodLabel(period),
				PriceCents: int(math.Round(float64(price))),
			})
		}
		if len(v.Periods) == 0 {
			continue
		}
		out = append(out, v)
	}
	return out
}

func (a *App) purchaseViews() (plans []PlanView, methods []PaymentMethodView, orders []OrderView, loaded bool, errText string) {
	a.buyMu.Lock()
	rawPlans := append([]xboard.Plan(nil), a.buyPlans...)
	rawMethods := append([]xboard.PaymentMethod(nil), a.buyMethods...)
	rawOrders := append([]xboard.Order(nil), a.buyOrders...)
	loaded, errText = a.buyLoaded, a.buyErr
	a.buyMu.Unlock()

	plans = planViews(rawPlans)
	methods = make([]PaymentMethodView, 0, len(rawMethods))
	for _, m := range rawMethods {
		methods = append(methods, PaymentMethodView{
			ID: m.ID, Name: m.Name, Payment: m.Payment, Icon: m.Icon,
			FeeFixed: m.HandlingFeeFixed.Float64(), FeePercent: m.HandlingFeePercent.Float64(),
		})
	}
	orders = make([]OrderView, 0, len(rawOrders))
	for _, o := range rawOrders {
		v := OrderView{
			TradeNo: o.TradeNo, Period: o.Period, PeriodLabel: xboard.PeriodLabel(o.Period),
			AmountCents: o.TotalAmount, Status: o.Status, CreatedAt: o.CreatedAt,
		}
		if o.Plan != nil {
			v.PlanName = o.Plan.Name
		}
		orders = append(orders, v)
	}
	return plans, methods, orders, loaded, errText
}

func (a *App) noticeViews() (notices []NoticeView, loaded bool, errText string) {
	a.ntMu.Lock()
	raw := append([]xboard.Notice(nil), a.ntNotices...)
	loaded, errText = a.ntLoaded, a.ntErr
	a.ntMu.Unlock()
	notices = make([]NoticeView, 0, len(raw))
	for _, n := range raw {
		notices = append(notices, NoticeView{
			ID: n.ID, Title: strings.TrimSpace(n.Title), Content: n.Content,
			CreatedAt: n.CreatedAt,
		})
	}
	return notices, loaded, errText
}

// shopLoop refreshes the home card's notices every minute and the 购买
// tab's plans and orders every five minutes while signed in.
func (a *App) shopLoop() {
	time.Sleep(6 * time.Second)
	n := 0
	for {
		select {
		case <-a.stop:
			return
		default:
		}
		if acct, ok := a.xboardAccount(); ok && (acct.Token != "" || acct.Password != "") {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			_ = a.refreshNotices(ctx)
			cancel()
			if n%5 == 0 {
				c, stop := context.WithTimeout(context.Background(), 60*time.Second)
				_ = a.refreshPurchase(c)
				stop()
			}
			n++
		}
		select {
		case <-a.stop:
			return
		case <-time.After(time.Minute):
		}
	}
}
