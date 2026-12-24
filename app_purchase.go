package main

// Xboard 购买 and 站点公告: the plans, payment methods and orders the 购买
// tab shows, and the panel notices the home account card shows. Both are
// read with the signed-in account's token and follow the same account
// switches as the tickets.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/oboo/moho/internal/i18n"
	"github.com/oboo/moho/internal/xboard"
)

const (
	noticeSeenFile  = "notices-seen.json"
	noticeSeenLimit = 500
)

// noticeFingerprint identifies one version of a notice, so a later fetch
// marks a notice new only when it is unseen or its content changed.
func noticeFingerprint(n xboard.Notice) string {
	h := sha256.New()
	fmt.Fprintf(h, "%d\n%d\n%s\n%s", n.ID, n.UpdatedAt, n.Title, n.Content)
	return hex.EncodeToString(h.Sum(nil))
}

func (a *App) noticeSeenPath() string {
	dir := a.dataDir
	if dir == "" {
		return noticeSeenFile
	}
	return filepath.Join(dir, noticeSeenFile)
}

// noticeLoadSeenLocked reads the accounts' seen notice versions. ntMu must be held.
func (a *App) noticeLoadSeenLocked() {
	if a.ntSeenLoaded {
		return
	}
	a.ntSeenLoaded = true
	a.ntSeen = map[string]map[string]int64{}
	raw, err := os.ReadFile(a.noticeSeenPath())
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("notices: reading seen markers: %v", err)
		}
		return
	}
	stored := map[string]map[string]int64{}
	if err := json.Unmarshal(raw, &stored); err != nil {
		// Older builds wrote plain true markers. Give them a stable order so
		// an upgrade does not discard the whole file.
		legacy := map[string]map[string]bool{}
		if lerr := json.Unmarshal(raw, &legacy); lerr != nil {
			log.Printf("notices: reading seen markers: %v", err)
			return
		}
		for owner, keys := range legacy {
			seen := map[string]int64{}
			ordered := make([]string, 0, len(keys))
			for key, on := range keys {
				if on {
					ordered = append(ordered, key)
				}
			}
			sort.Strings(ordered)
			for _, key := range ordered {
				a.ntSeenSeq++
				seen[key] = a.ntSeenSeq
			}
			stored[owner] = seen
		}
	}
	for _, seen := range stored {
		for _, at := range seen {
			if at > a.ntSeenSeq {
				a.ntSeenSeq = at
			}
		}
	}
	a.ntSeen = stored
}

// noticeSaveSeenLocked writes the seen notice versions atomically. ntMu must be held.
func (a *App) noticeSaveSeenLocked() {
	if a.ntSeen == nil {
		return
	}
	raw, err := json.Marshal(a.ntSeen)
	if err != nil {
		log.Printf("notices: saving seen markers: %v", err)
		return
	}
	path := a.noticeSeenPath()
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			log.Printf("notices: saving seen markers: %v", err)
			return
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		log.Printf("notices: saving seen markers: %v", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		log.Printf("notices: saving seen markers: %v", err)
	}
}

func (a *App) purchaseClear() {
	a.buyMu.Lock()
	a.buyOwner = ""
	a.buyPlans = nil
	a.buyMethods = nil
	a.buyOrders = nil
	a.buyLoaded = false
	a.buyErr = ""
	a.buyPlansLoaded = false
	a.buyPlansErr = ""
	a.buyMethodsLoaded = false
	a.buyMethodsErr = ""
	a.buyOrdersLoaded = false
	a.buyOrdersErr = ""
	a.buyFetching = false
	a.buySeq++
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
	a.ntSeq++
	a.ntNew = false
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
		a.buyPlansLoaded = false
		a.buyPlansErr = ""
		a.buyMethodsLoaded = false
		a.buyMethodsErr = ""
		a.buyOrdersLoaded = false
		a.buyOrdersErr = ""
		a.buyFetching = false
		a.buySeq++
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
		a.ntFetching = false
		a.ntSeq++
		a.ntNew = false
	}
	a.ntMu.Unlock()

	session := a.xboardSessionContext()
	if changed {
		go func() {
			ctx, cancel := context.WithTimeout(session, 60*time.Second)
			defer cancel()
			_ = a.refreshPurchase(ctx)
		}()
	}
	if noticeChanged {
		go func() {
			ctx, cancel := context.WithTimeout(session, 30*time.Second)
			defer cancel()
			_ = a.refreshNotices(ctx)
		}()
	}
}

// refreshPurchase fetches plans, payment methods and orders for the
// signed-in account. Each section keeps its last good data and records its
// own error, so one failing request cannot wipe the other two.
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
	a.buySeq++
	seq := a.buySeq
	a.buyMu.Unlock()
	defer func() {
		a.buyMu.Lock()
		if a.buySeq == seq {
			a.buyFetching = false
		}
		a.buyMu.Unlock()
	}()

	var (
		plans                        []xboard.Plan
		pmethods                     []xboard.PaymentMethod
		porders                      []xboard.Order
		planErr, methodErr, orderErr error
	)
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		plans, pmethods, porders = nil, nil, nil
		planErr, methodErr, orderErr = nil, nil, nil
		plans, planErr = xboard.FetchPlans(ctx, a.http, acct.PanelURL, acct.Token)
		pmethods, methodErr = xboard.FetchPaymentMethods(ctx, a.http, acct.PanelURL, acct.Token)
		porders, orderErr = xboard.FetchOrders(ctx, a.http, acct.PanelURL, acct.Token)
		// Let ticketCall renew the token and retry all three if the panel
		// rejected it; ordinary per-section failures are kept separate.
		if xboard.IsAuthError(planErr) {
			return planErr
		}
		if xboard.IsAuthError(methodErr) {
			return methodErr
		}
		if xboard.IsAuthError(orderErr) {
			return orderErr
		}
		return nil
	})
	a.buyMu.Lock()
	if a.buyOwner != owner || a.buySeq != seq || ctx.Err() != nil {
		a.buyMu.Unlock()
		return nil
	}
	if err != nil {
		// The call itself failed (signed out, token renewal failed, timed out).
		e := err.Error()
		a.buyPlansErr, a.buyMethodsErr, a.buyOrdersErr = e, e, e
		a.buyErr = e
		a.buyMu.Unlock()
		a.emit()
		return err
	}
	a.buyPlans, a.buyPlansLoaded, a.buyPlansErr = applySection(plans, planErr, a.buyPlans, a.buyPlansLoaded)
	a.buyMethods, a.buyMethodsLoaded, a.buyMethodsErr = applySection(pmethods, methodErr, a.buyMethods, a.buyMethodsLoaded)
	a.buyOrders, a.buyOrdersLoaded, a.buyOrdersErr = applySection(porders, orderErr, a.buyOrders, a.buyOrdersLoaded)
	a.buyLoaded = a.buyPlansLoaded
	a.buyErr = a.buyPlansErr
	firstErr := errors.Join(planErr, methodErr, orderErr)
	a.buyMu.Unlock()
	a.emit()
	return firstErr
}

// applySection replaces one shop section only on success; on failure the
// previous good slice stays and the error is returned for display.
func applySection[T any](fresh []T, err error, old []T, loaded bool) ([]T, bool, string) {
	if err != nil {
		return old, loaded, err.Error()
	}
	return fresh, true, ""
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
	a.ntSeq++
	seq := a.ntSeq
	a.ntMu.Unlock()
	defer func() {
		a.ntMu.Lock()
		if a.ntSeq == seq {
			a.ntFetching = false
		}
		a.ntMu.Unlock()
	}()

	var notices []xboard.Notice
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		var e error
		notices, e = xboard.FetchNotices(ctx, a.http, acct.PanelURL, acct.Token)
		return e
	})

	a.ntMu.Lock()
	if a.ntOwner != owner || a.ntSeq != seq || ctx.Err() != nil {
		a.ntMu.Unlock()
		return nil
	}
	if err != nil {
		a.ntErr = err.Error()
		a.ntMu.Unlock()
		a.emit()
		return err
	}
	a.noticeLoadSeenLocked()
	seen := a.ntSeen[owner]
	isNew := false
	for _, n := range notices {
		if _, ok := seen[noticeFingerprint(n)]; !ok {
			isNew = true
			break
		}
	}
	a.ntNotices = notices
	a.ntLoaded = true
	a.ntErr = ""
	a.ntNew = isNew
	a.ntMu.Unlock()
	a.emit()
	return nil
}

// noticeAck marks the signed-in account's current notices as seen and clears
// the new flag, so the first-open popup is shown once per unseen notice.
func (a *App) noticeAck() error {
	acct, ok := a.xboardAccount()
	if !ok {
		return nil
	}
	owner := ticketOwner(acct)
	a.ntMu.Lock()
	a.noticeLoadSeenLocked()
	seen := a.ntSeen[owner]
	if seen == nil {
		seen = map[string]int64{}
		a.ntSeen[owner] = seen
	}
	for _, n := range a.ntNotices {
		key := noticeFingerprint(n)
		if _, ok := seen[key]; !ok {
			a.ntSeenSeq++
			seen[key] = a.ntSeenSeq
		}
	}
	for len(seen) > noticeSeenLimit {
		oldest, oldestAt := "", int64(0)
		for key, at := range seen {
			if oldest == "" || at < oldestAt || (at == oldestAt && key < oldest) {
				oldest, oldestAt = key, at
			}
		}
		delete(seen, oldest)
	}
	a.noticeSaveSeenLocked()
	a.ntNew = false
	a.ntMu.Unlock()
	a.emit()
	return nil
}

// purchaseCreate creates an order for planID and period, then asks the
// panel for its payment (QR code or payment page). The trade number comes
// back even when checkout fails, so the pending order can be paid or
// cancelled later.
// purchaseMethodAvailable reports whether methodID is in the current
// account's payment-method list. Orders must not be created for a stale or
// unsupported payment method.
func (a *App) purchaseMethodAvailable(methodID int) bool {
	if methodID <= 0 {
		return false
	}
	a.buyMu.Lock()
	defer a.buyMu.Unlock()
	for _, m := range a.buyMethods {
		if m.ID == methodID {
			return true
		}
	}
	return false
}

var errNoPaymentMethod = errors.New(i18n.T("请先选择可用的支付方式", "Choose an available payment method first"))

func (a *App) purchaseCreate(ctx context.Context, planID int, period string, methodID int) (string, xboard.PaymentResult, error) {
	if !a.purchaseMethodAvailable(methodID) {
		return "", xboard.PaymentResult{}, errNoPaymentMethod
	}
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
		c, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if res.Type == -1 {
			_ = a.purchaseVerifyAndRefresh(c, tradeNo)
			return
		}
		_ = a.refreshPurchase(c)
	}()
	return tradeNo, res, nil
}

func (a *App) purchaseCheckout(ctx context.Context, tradeNo string, methodID int) (xboard.PaymentResult, error) {
	if !a.purchaseMethodAvailable(methodID) {
		return xboard.PaymentResult{}, errNoPaymentMethod
	}
	var res xboard.PaymentResult
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		var e error
		res, e = xboard.CheckoutOrder(ctx, a.http, acct.PanelURL, acct.Token, tradeNo, methodID)
		return e
	})
	return res, err
}

// purchaseCheck asks the panel for an order's status. Callers that detect a
// completed order refresh the account and subscription themselves, so the
// result is shown only once the subscription really is up to date.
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
	a.buyMu.Lock()
	for i := range a.buyOrders {
		if a.buyOrders[i].TradeNo == tradeNo {
			a.buyOrders[i].Status = status
		}
	}
	if status == xboard.OrderCompleted {
		paidKey := a.buyOwner + "\n" + tradeNo
		if a.buyPaid == nil {
			a.buyPaid = map[string]bool{}
		}
		a.buyPaid[paidKey] = true
	}
	a.buyMu.Unlock()
	a.emit()
	return status, nil
}

// purchaseAfterPaid refreshes what a paid order changes: the account card's
// traffic and expiry, the subscription link and the order list. It returns
// the subscription refresh error so the caller can tell the user whether the
// subscription really is up to date.
func (a *App) purchaseAfterPaid(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.refreshAccountInfo(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := a.refreshSubscriptions(ctx)
	if ctx.Err() == nil {
		_ = a.refreshPurchase(ctx)
	}
	return err
}

// purchaseVerifyAndRefresh checks an order the panel reported as paid on the
// spot, then refreshes the account and subscription.
func (a *App) purchaseVerifyAndRefresh(ctx context.Context, tradeNo string) error {
	if _, err := a.purchaseCheck(ctx, tradeNo); err != nil {
		return err
	}
	return a.purchaseAfterPaid(ctx)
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

func (a *App) purchaseViews() (plans []PlanView, methods []PaymentMethodView, orders []OrderView, loaded bool, errText string, methodsLoaded bool, methodsErr string, ordersLoaded bool, ordersErr string) {
	a.buyMu.Lock()
	rawPlans := append([]xboard.Plan(nil), a.buyPlans...)
	rawMethods := append([]xboard.PaymentMethod(nil), a.buyMethods...)
	rawOrders := append([]xboard.Order(nil), a.buyOrders...)
	loaded, errText = a.buyLoaded, a.buyPlansErr
	methodsLoaded, methodsErr = a.buyMethodsLoaded, a.buyMethodsErr
	ordersLoaded, ordersErr = a.buyOrdersLoaded, a.buyOrdersErr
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
	return plans, methods, orders, loaded, errText, methodsLoaded, methodsErr, ordersLoaded, ordersErr
}

func (a *App) noticeViews() (notices []NoticeView, loaded bool, errText string, isNew bool) {
	a.ntMu.Lock()
	raw := append([]xboard.Notice(nil), a.ntNotices...)
	loaded, errText, isNew = a.ntLoaded, a.ntErr, a.ntNew
	a.ntMu.Unlock()
	notices = make([]NoticeView, 0, len(raw))
	for _, n := range raw {
		notices = append(notices, NoticeView{
			ID: n.ID, Title: strings.TrimSpace(n.Title), Content: n.Content,
			CreatedAt: n.CreatedAt,
		})
	}
	return notices, loaded, errText, isNew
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
		if acct, ok := a.xboardAccount(); ok && acct.Token != "" {
			session := a.xboardSessionContext()
			ctx, cancel := context.WithTimeout(session, 30*time.Second)
			_ = a.refreshNotices(ctx)
			cancel()
			if n%5 == 0 {
				c, stop := context.WithTimeout(session, 60*time.Second)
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
