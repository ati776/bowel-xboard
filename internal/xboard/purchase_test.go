package xboard

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchPlansAndNotices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/user/plan/fetch":
			io.WriteString(w, `{"status":"success","data":[
				{"id":3,"name":"VIP 500G","tags":["VIP"],"content":"## hi","half_year_price":8000,"year_price":12000,"month_price":null,"capacity_limit":null,"transfer_enable":500,"speed_limit":null,"device_limit":5,"show":true,"sell":true,"renew":true},
				{"id":4,"name":"One time","transfer_enable":100,"onetime_price":5000,"reset_price":5000,"capacity_limit":"Sold out","device_limit":99}
			]}`)
		case "/api/v1/user/notice/fetch":
			if r.URL.Query().Get("current") != "1" {
				t.Errorf("notice query: %s", r.URL.RawQuery)
			}
			io.WriteString(w, `{"data":[{"id":3,"title":"暂停服务通知","content":"明日下午维护","show":true,"created_at":10}],"total":1}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	plans, err := FetchPlans(ctx, srv.Client(), srv.URL, "tok")
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 2 || plans[0].Name != "VIP 500G" || plans[0].TransferEnable != 500 || len(plans[0].Tags) != 1 {
		t.Fatalf("plans: %+v", plans)
	}
	if p, ok := plans[0].Price(PeriodYear); !ok || float64(p) != 12000 {
		t.Fatalf("year price = %v %v", p, ok)
	}
	if _, ok := plans[0].Price(PeriodMonth); ok {
		t.Fatal("null month price should be absent")
	}
	if p, ok := plans[1].Price(PeriodReset); !ok || float64(p) != 5000 {
		t.Fatalf("reset price = %v %v", p, ok)
	}
	var capLimit any
	if err := json.Unmarshal(plans[1].CapacityLimit, &capLimit); err != nil || capLimit != "Sold out" {
		t.Fatalf("capacity_limit = %s (%v)", plans[1].CapacityLimit, capLimit)
	}
	notices, err := FetchNotices(ctx, srv.Client(), srv.URL, "tok")
	if err != nil || len(notices) != 1 || notices[0].Title != "暂停服务通知" {
		t.Fatalf("notices = %+v err=%v", notices, err)
	}
}

func TestPurchaseFlow(t *testing.T) {
	var reqs []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs = append(reqs, r.Method+" "+r.URL.Path)
		var m map[string]any
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&m)
		}
		bodies = append(bodies, m)
		switch r.URL.Path {
		case "/api/v1/user/order/getPaymentMethod":
			io.WriteString(w, `{"status":"success","data":[{"id":1,"name":"微信支付","payment":"AlipayF2F","icon":"https://example/icon.png","handling_fee_fixed":0,"handling_fee_percent":"0.00"}]}`)
		case "/api/v1/user/order/fetch":
			io.WriteString(w, `{"status":"success","data":[{"id":9,"plan_id":3,"payment_id":1,"period":"year_price","trade_no":"T9","total_amount":12000,"status":0,"created_at":100,"plan":{"id":3,"name":"VIP","transfer_enable":500},"payment":{"id":1,"name":"微信支付","payment":"AlipayF2F"}}]}`)
		case "/api/v1/user/order/save":
			io.WriteString(w, `{"status":"success","data":"T9"}`)
		case "/api/v1/user/order/checkout":
			io.WriteString(w, `{"type":1,"data":"https://qr.example/T9"}`)
		case "/api/v1/user/order/check":
			if r.URL.Query().Get("trade_no") != "T9" {
				t.Errorf("check trade_no: %s", r.URL.RawQuery)
			}
			io.WriteString(w, `{"status":"success","data":3}`)
		case "/api/v1/user/order/cancel":
			io.WriteString(w, `{"status":"success","data":true}`)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c := srv.Client()
	methods, err := FetchPaymentMethods(ctx, c, srv.URL, "tok")
	if err != nil || len(methods) != 1 || methods[0].HandlingFeePercent != 0 {
		t.Fatalf("methods = %+v err=%v", methods, err)
	}
	orders, err := FetchOrders(ctx, c, srv.URL, "tok")
	if err != nil || len(orders) != 1 || orders[0].TradeNo != "T9" || orders[0].Plan == nil || orders[0].Plan.Name != "VIP" {
		t.Fatalf("orders = %+v err=%v", orders, err)
	}
	tradeNo, err := CreateOrder(ctx, c, srv.URL, "tok", 3, PeriodYear)
	if err != nil || tradeNo != "T9" {
		t.Fatalf("tradeNo=%q err=%v", tradeNo, err)
	}
	res, err := CheckoutOrder(ctx, c, srv.URL, "tok", tradeNo, 1)
	if err != nil || res.Type != 1 || res.Data != "https://qr.example/T9" {
		t.Fatalf("result=%+v err=%v", res, err)
	}
	st, err := CheckOrder(ctx, c, srv.URL, "tok", tradeNo)
	if err != nil || st != OrderCompleted {
		t.Fatalf("status=%d err=%v", st, err)
	}
	if err := CancelOrder(ctx, c, srv.URL, "tok", tradeNo); err != nil {
		t.Fatal(err)
	}
	var saveBody, checkoutBody map[string]any
	for i, r := range reqs {
		switch r {
		case "POST /api/v1/user/order/save":
			saveBody = bodies[i]
		case "POST /api/v1/user/order/checkout":
			checkoutBody = bodies[i]
		}
	}
	if saveBody["plan_id"] != float64(3) || saveBody["period"] != PeriodYear {
		t.Fatalf("save body: %v", saveBody)
	}
	if checkoutBody["trade_no"] != "T9" || checkoutBody["method"] != float64(1) {
		t.Fatalf("checkout body: %v", checkoutBody)
	}
}

func TestCheckoutFreeAndEnvelope(t *testing.T) {
	for _, body := range []string{
		`{"type":-1,"data":true}`,
		`{"status":"success","data":{"type":0,"data":"https://pay.example/x"}}`,
		`{"status":"success","data":"plain"}`,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) }))
		res, err := CheckoutOrder(context.Background(), srv.Client(), srv.URL, "tok", "T", 1)
		srv.Close()
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		switch {
		case strings.Contains(body, `-1`):
			if res.Type != -1 {
				t.Fatalf("free result = %+v", res)
			}
		case strings.Contains(body, `pay.example`):
			if res.Type != 0 || res.Data != "https://pay.example/x" {
				t.Fatalf("envelope result = %+v", res)
			}
		default:
			if res.Type != 0 || res.Data != "plain" {
				t.Fatalf("plain result = %+v", res)
			}
		}
	}
}

func TestPurchaseAuthError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"message":"Unauthenticated."}`)
	}))
	defer srv.Close()
	_, err := FetchPlans(context.Background(), srv.Client(), srv.URL, "tok")
	if !IsAuthError(err) {
		t.Fatalf("err = %v, want AuthError", err)
	}
}
