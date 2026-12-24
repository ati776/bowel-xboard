package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/oboo/moho/internal/provider"
	"github.com/oboo/moho/internal/xboard"
)

func TestRefreshAccountInfoKeepsSubscription(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/user/getSubscribe" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer wtok" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"未登录或登陆已过期"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
			"email":           "me@example.com",
			"u":               100,
			"d":               20,
			"transfer_enable": 500,
			"expired_at":      1803888000,
			"next_reset_at":   1798416000,
			// A different path would replace the provider's subscription if
			// this refresh accidentally followed subscribe_url.
			"subscribe_url": srvURL(r) + "/sss/other",
		}})
	}))
	defer srv.Close()

	dir := t.TempDir()
	st, err := xboard.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	saved := xboard.Account{
		PanelURL: srv.URL, Email: "me@example.com", Password: "pw", Token: "Bearer wtok",
		SubscribeURL: srv.URL + "/sss/keep", ProviderID: "prov-1",
	}
	if err := st.Save(saved); err != nil {
		t.Fatal(err)
	}
	a := &App{dataDir: dir, xb: st, http: srv.Client(), emitQueued: true}
	a.refreshAccountInfo(context.Background())

	got, ok := st.Load()
	if !ok || got.Info == nil {
		t.Fatalf("account after refresh = %+v, ok=%v", got, ok)
	}
	if got.Info.Upload != 100 || got.Info.Download != 20 || got.Info.TransferEnable != 500 ||
		got.Info.ExpiredAt != 1803888000 || got.Info.NextResetAt != 1798416000 {
		t.Fatalf("info = %+v", got.Info)
	}
	if got.SubscribeURL != saved.SubscribeURL || got.ProviderID != saved.ProviderID || got.Token != saved.Token {
		t.Fatalf("refresh changed the subscription: %+v", got)
	}
	if got.Info.UpdatedAt.IsZero() {
		t.Fatal("info.UpdatedAt is zero")
	}

	v := a.accountView()
	if v == nil || !v.Loaded || v.Username != "me@example.com" || v.Email != "me@example.com" ||
		v.Used != 120 || v.Total != 500 || v.ExpiredAt != 1803888000 || v.NextResetAt != 1798416000 {
		t.Fatalf("accountView = %+v", v)
	}
}

func srvURL(r *http.Request) string { return "http://" + r.Host }

func TestAccountViewWithoutDetails(t *testing.T) {
	st, err := xboard.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &App{xb: st}
	if v := a.accountView(); v != nil {
		t.Fatalf("no account: %+v", v)
	}
	if err := st.Save(xboard.Account{PanelURL: "https://p.example", Email: "a@b.c", Token: "t"}); err != nil {
		t.Fatal(err)
	}
	v := a.accountView()
	if v == nil || v.Loaded || v.Username != "a@b.c" || v.Email != "a@b.c" {
		t.Fatalf("account without details = %+v", v)
	}
}

func TestXboardProviderHidesPanelHost(t *testing.T) {
	p := provider.Provider{Kind: provider.Subscription, Name: "app.117741.xyz", Source: "https://app.117741.xyz/sss/abc"}
	if name, source := xboardProviderDisplay(p); name != productName || source != "" {
		t.Errorf("legacy xboard provider = %q, %q", name, source)
	}
	p = provider.Provider{Kind: provider.Subscription, Name: productName, Source: "https://app.117741.xyz/sss/abc"}
	if name, source := xboardProviderDisplay(p); name != productName || source != "" {
		t.Errorf("xboard provider = %q, %q", name, source)
	}
	p = provider.Provider{Kind: provider.Subscription, Name: "我的订阅", Source: "https://app.117741.xyz/sss/abc"}
	if name, source := xboardProviderDisplay(p); name != "我的订阅" || source == "" {
		t.Errorf("ordinary provider = %q, %q", name, source)
	}
	p = provider.Provider{Kind: provider.Link, Name: "app.117741.xyz"}
	if name, _ := xboardProviderDisplay(p); name != "app.117741.xyz" {
		t.Errorf("link provider renamed = %q", name)
	}
	if got := xboardPanelName("https://app.117741.xyz"); got != productName {
		t.Errorf("new provider name = %q", got)
	}
}

func TestAccountLoopStopsWithApp(t *testing.T) {
	a := &App{stop: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		a.accountLoop()
		close(done)
	}()
	close(a.stop)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("accountLoop did not stop when the app stopped")
	}
}
