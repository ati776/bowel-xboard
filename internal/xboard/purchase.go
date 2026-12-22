package xboard

// The Xboard shop API: subscription plans, notices, payment methods and
// orders. Prices and order amounts are in cents (the panel multiplies its
// stored yuan prices by 100 in PlanResource); a plan's transfer_enable is
// in GB here, unlike getSubscribe's transfer_enable in bytes.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/oboo/moho/internal/i18n"
)

// The legacy period names the user order API takes.
const (
	PeriodMonth     = "month_price"
	PeriodQuarter   = "quarter_price"
	PeriodHalfYear  = "half_year_price"
	PeriodYear      = "year_price"
	PeriodTwoYear   = "two_year_price"
	PeriodThreeYear = "three_year_price"
	PeriodOnetime   = "onetime_price"
	PeriodReset     = "reset_price"
)

// Periods lists every period in the order a plan card shows them.
var Periods = []string{
	PeriodMonth, PeriodQuarter, PeriodHalfYear, PeriodYear,
	PeriodTwoYear, PeriodThreeYear, PeriodOnetime, PeriodReset,
}

// Order status values from the panel.
const (
	OrderPending      = 0
	OrderProvisioning = 1
	OrderCanceled     = 2
	OrderCompleted    = 3
)

// FlexFloat is a JSON number that Xboard sometimes sends as a numeric
// string (handling_fee_percent comes as "0.00").
type FlexFloat float64

func (f *FlexFloat) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	if strings.HasPrefix(s, `"`) {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		str = strings.TrimSpace(str)
		if str == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseFloat(str, 64)
		if err != nil {
			return fmt.Errorf("xboard: invalid number %q: %w", str, err)
		}
		*f = FlexFloat(v)
		return nil
	}
	var v float64
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*f = FlexFloat(v)
	return nil
}

func (f FlexFloat) Float64() float64 { return float64(f) }

// Plan is one subscription plan as /user/plan/fetch returns it.
type Plan struct {
	ID                 int             `json:"id"`
	GroupID            *int            `json:"group_id,omitempty"`
	Name               string          `json:"name"`
	Tags               []string        `json:"tags,omitempty"`
	Content            string          `json:"content,omitempty"`
	MonthPrice         *FlexFloat      `json:"month_price,omitempty"`
	QuarterPrice       *FlexFloat      `json:"quarter_price,omitempty"`
	HalfYearPrice      *FlexFloat      `json:"half_year_price,omitempty"`
	YearPrice          *FlexFloat      `json:"year_price,omitempty"`
	TwoYearPrice       *FlexFloat      `json:"two_year_price,omitempty"`
	ThreeYearPrice     *FlexFloat      `json:"three_year_price,omitempty"`
	OnetimePrice       *FlexFloat      `json:"onetime_price,omitempty"`
	ResetPrice         *FlexFloat      `json:"reset_price,omitempty"`
	CapacityLimit      json.RawMessage `json:"capacity_limit,omitempty"`
	TransferEnable     int64           `json:"transfer_enable"` // GB
	SpeedLimit         *int            `json:"speed_limit,omitempty"`
	DeviceLimit        *int            `json:"device_limit,omitempty"`
	Show               bool            `json:"show"`
	Sell               bool            `json:"sell"`
	Renew              bool            `json:"renew"`
	ResetTrafficMethod *int            `json:"reset_traffic_method,omitempty"`
	Sort               *int            `json:"sort,omitempty"`
	CreatedAt          int64           `json:"created_at,omitempty"`
	UpdatedAt          int64           `json:"updated_at,omitempty"`
}

// Price returns the price of period in cents. A missing or non-positive
// price means the plan does not offer the period.
func (p Plan) Price(period string) (FlexFloat, bool) {
	var v *FlexFloat
	switch period {
	case PeriodMonth:
		v = p.MonthPrice
	case PeriodQuarter:
		v = p.QuarterPrice
	case PeriodHalfYear:
		v = p.HalfYearPrice
	case PeriodYear:
		v = p.YearPrice
	case PeriodTwoYear:
		v = p.TwoYearPrice
	case PeriodThreeYear:
		v = p.ThreeYearPrice
	case PeriodOnetime:
		v = p.OnetimePrice
	case PeriodReset:
		v = p.ResetPrice
	default:
		return 0, false
	}
	if v == nil || *v <= 0 {
		return 0, false
	}
	return *v, true
}

// Notice is one site announcement from /user/notice/fetch.
type Notice struct {
	ID        int      `json:"id"`
	Sort      *int     `json:"sort,omitempty"`
	Title     string   `json:"title"`
	Content   string   `json:"content"`
	ImgURL    string   `json:"img_url,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	CreatedAt int64    `json:"created_at,omitempty"`
	UpdatedAt int64    `json:"updated_at,omitempty"`
}

// PaymentMethod is one enabled payment method from /order/getPaymentMethod.
type PaymentMethod struct {
	ID                 int       `json:"id"`
	Name               string    `json:"name"`
	Payment            string    `json:"payment"`
	Icon               string    `json:"icon,omitempty"`
	HandlingFeeFixed   FlexFloat `json:"handling_fee_fixed"`
	HandlingFeePercent FlexFloat `json:"handling_fee_percent"`
}

// Order is one subscription order as /order/fetch returns it.
type Order struct {
	ID             int            `json:"id"`
	UserID         int            `json:"user_id"`
	PlanID         int            `json:"plan_id"`
	PaymentID      *int           `json:"payment_id,omitempty"`
	Period         string         `json:"period"`
	TradeNo        string         `json:"trade_no"`
	TotalAmount    int            `json:"total_amount"` // cents
	HandlingAmount *int           `json:"handling_amount,omitempty"`
	BalanceAmount  *int           `json:"balance_amount,omitempty"`
	Status         int            `json:"status"`
	Type           *int           `json:"type,omitempty"`
	CreatedAt      int64          `json:"created_at,omitempty"`
	UpdatedAt      int64          `json:"updated_at,omitempty"`
	PaidAt         *int64         `json:"paid_at,omitempty"`
	Plan           *Plan          `json:"plan,omitempty"`
	Payment        *PaymentMethod `json:"payment,omitempty"`
}

// PeriodLabel is the Chinese/English word for a period.
func PeriodLabel(period string) string {
	switch period {
	case PeriodMonth:
		return i18n.T("月付", "Monthly")
	case PeriodQuarter:
		return i18n.T("季付", "Quarterly")
	case PeriodHalfYear:
		return i18n.T("半年付", "Half-yearly")
	case PeriodYear:
		return i18n.T("年付", "Yearly")
	case PeriodTwoYear:
		return i18n.T("两年付", "Two-yearly")
	case PeriodThreeYear:
		return i18n.T("三年付", "Three-yearly")
	case PeriodOnetime:
		return i18n.T("一次性", "One-time")
	case PeriodReset:
		return i18n.T("重置流量", "Reset traffic")
	default:
		return period
	}
}

func fetchList[T any](ctx context.Context, client *http.Client, base, token, path string) ([]T, error) {
	env, status, err := call(ctx, client, http.MethodGet, base+path, token, nil, "")
	if err != nil {
		return nil, err
	}
	if err := ticketResult(env, status); err != nil {
		return nil, err
	}
	raw := bytes.TrimSpace(env.Data)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return []T{}, nil
	}
	// Accept a plain array or a paginator ({data:[...]}).
	if raw[0] == '{' {
		var wrapped struct {
			Data []T `json:"data"`
		}
		if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.Data != nil {
			return wrapped.Data, nil
		}
	}
	var list []T
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, errors.New(i18n.T("Xboard 面板返回了无法识别的数据", "The Xboard panel returned data that could not be read"))
	}
	return list, nil
}

// FetchPlans lists the plans available to the signed-in account.
func FetchPlans(ctx context.Context, client *http.Client, panel, token string) ([]Plan, error) {
	base, err := ticketBase(panel, token)
	if err != nil {
		return nil, err
	}
	return fetchList[Plan](ctx, client, base, token, "/api/v1/user/plan/fetch")
}

// FetchNotices lists the visible site announcements, newest first as the
// panel orders them.
func FetchNotices(ctx context.Context, client *http.Client, panel, token string) ([]Notice, error) {
	base, err := ticketBase(panel, token)
	if err != nil {
		return nil, err
	}
	return fetchList[Notice](ctx, client, base, token, "/api/v1/user/notice/fetch?current=1")
}

// FetchPaymentMethods lists the enabled payment methods.
func FetchPaymentMethods(ctx context.Context, client *http.Client, panel, token string) ([]PaymentMethod, error) {
	base, err := ticketBase(panel, token)
	if err != nil {
		return nil, err
	}
	return fetchList[PaymentMethod](ctx, client, base, token, "/api/v1/user/order/getPaymentMethod")
}

// FetchOrders lists the account's orders, newest first.
func FetchOrders(ctx context.Context, client *http.Client, panel, token string) ([]Order, error) {
	base, err := ticketBase(panel, token)
	if err != nil {
		return nil, err
	}
	return fetchList[Order](ctx, client, base, token, "/api/v1/user/order/fetch")
}

// CreateOrder saves an unpaid order for a plan period and returns its
// trade number. The panel refuses when another incomplete order exists.
func CreateOrder(ctx context.Context, client *http.Client, panel, token string, planID int, period string) (string, error) {
	base, err := ticketBase(panel, token)
	if err != nil {
		return "", err
	}
	if planID <= 0 {
		return "", errors.New(i18n.T("套餐无效", "The plan is not valid"))
	}
	valid := false
	for _, p := range Periods {
		if p == period {
			valid = true
			break
		}
	}
	if !valid {
		return "", errors.New(i18n.T("订阅周期无效", "The billing period is not valid"))
	}
	body, err := json.Marshal(map[string]any{"plan_id": planID, "period": period})
	if err != nil {
		return "", err
	}
	env, status, err := call(ctx, client, http.MethodPost, base+"/api/v1/user/order/save", token, bytes.NewReader(body), "application/json")
	if err != nil {
		return "", err
	}
	if err := ticketResult(env, status); err != nil {
		return "", err
	}
	raw := bytes.TrimSpace(env.Data)
	var tradeNo string
	if json.Unmarshal(raw, &tradeNo) == nil {
		tradeNo = strings.TrimSpace(tradeNo)
	} else {
		var obj struct {
			TradeNo string `json:"trade_no"`
		}
		if json.Unmarshal(raw, &obj) == nil {
			tradeNo = strings.TrimSpace(obj.TradeNo)
		}
	}
	if tradeNo == "" {
		return "", errors.New(i18n.T("面板没有返回订单号", "The panel returned no order number"))
	}
	return tradeNo, nil
}

// PaymentResult is what checkout says to do next: Type -1 means nothing
// more is needed (the order is paid), 0 usually a payment URL and 1 a code
// to show as a QR code. Data is the URL or code as text.
type PaymentResult struct {
	Type int    `json:"type"`
	Data string `json:"data"`
}

func scalarText(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	switch x := v.(type) {
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case string:
		return x
	default:
		return string(raw)
	}
}

// CheckoutOrder asks the chosen payment method to pay the order. It
// returns the payment instruction to open a URL or show a QR code.
func CheckoutOrder(ctx context.Context, client *http.Client, panel, token, tradeNo string, methodID int) (PaymentResult, error) {
	base, err := ticketBase(panel, token)
	if err != nil {
		return PaymentResult{}, err
	}
	tradeNo = strings.TrimSpace(tradeNo)
	if tradeNo == "" {
		return PaymentResult{}, errors.New(i18n.T("订单号无效", "The order number is not valid"))
	}
	if methodID <= 0 {
		return PaymentResult{}, errors.New(i18n.T("请选择支付方式", "Choose a payment method"))
	}
	body, err := json.Marshal(map[string]any{"trade_no": tradeNo, "method": methodID})
	if err != nil {
		return PaymentResult{}, err
	}
	env, status, err := call(ctx, client, http.MethodPost, base+"/api/v1/user/order/checkout", token, bytes.NewReader(body), "application/json")
	if err != nil {
		return PaymentResult{}, err
	}
	if err := ticketResult(env, status); err != nil {
		return PaymentResult{}, err
	}
	// Xboard's controller answers {type, data} at the top level. A few
	// panel builds wrap that object in the usual data envelope.
	res := PaymentResult{}
	if env.Type != nil {
		res.Type = *env.Type
		res.Data = scalarText(env.Data)
	} else {
		var inner struct {
			Type *int            `json:"type"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(env.Data, &inner); err == nil && inner.Type != nil {
			res.Type = *inner.Type
			res.Data = scalarText(inner.Data)
		} else {
			res.Data = scalarText(env.Data)
		}
	}
	return res, nil
}

// CheckOrder returns the panel's order status: 0 pending, 1 provisioning,
// 2 canceled, 3 completed.
func CheckOrder(ctx context.Context, client *http.Client, panel, token, tradeNo string) (int, error) {
	base, err := ticketBase(panel, token)
	if err != nil {
		return 0, err
	}
	tradeNo = strings.TrimSpace(tradeNo)
	if tradeNo == "" {
		return 0, errors.New(i18n.T("订单号无效", "The order number is not valid"))
	}
	env, status, err := call(ctx, client, http.MethodGet, base+"/api/v1/user/order/check?trade_no="+urlQuery(tradeNo), token, nil, "")
	if err != nil {
		return 0, err
	}
	if err := ticketResult(env, status); err != nil {
		return 0, err
	}
	raw := bytes.TrimSpace(env.Data)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return 0, errors.New(i18n.T("面板没有返回订单状态", "The panel returned no order status"))
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return n, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			return n, nil
		}
	}
	return 0, errors.New(i18n.T("Xboard 面板返回了无法识别的订单状态", "The Xboard panel returned an order status that could not be read"))
}

// CancelOrder cancels a pending order.
func CancelOrder(ctx context.Context, client *http.Client, panel, token, tradeNo string) error {
	base, err := ticketBase(panel, token)
	if err != nil {
		return err
	}
	tradeNo = strings.TrimSpace(tradeNo)
	if tradeNo == "" {
		return errors.New(i18n.T("订单号无效", "The order number is not valid"))
	}
	body, err := json.Marshal(map[string]string{"trade_no": tradeNo})
	if err != nil {
		return err
	}
	env, status, err := call(ctx, client, http.MethodPost, base+"/api/v1/user/order/cancel", token, bytes.NewReader(body), "application/json")
	if err != nil {
		return err
	}
	return ticketResult(env, status)
}

func urlQuery(s string) string {
	// Trade numbers are [A-Za-z0-9_-] on Xboard, but escape anything else.
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}
