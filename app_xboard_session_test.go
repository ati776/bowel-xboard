package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oboo/moho/internal/provider"
	"github.com/oboo/moho/internal/settings"
	"github.com/oboo/moho/internal/xboard"
)

// A 401 on an in-flight request after sign-out must not renew credentials or
// put the old account back.
func TestTicketCallSignOutDoesNotRevive(t *testing.T) {
	dir := t.TempDir()
	st, err := xboard.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Save(xboard.Account{PanelURL: "https://panel.example", Email: "a@example.com", Token: "old"}); err != nil {
		t.Fatal(err)
	}
	_ = st.SaveLogin(xboard.SavedLogin{PanelURL: "https://panel.example", Email: "a@example.com", Password: "pw", Save: true})
	var logins atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/login") {
			logins.Add(1)
		}
		http.Error(w, "unexpected", http.StatusInternalServerError)
	}))
	defer srv.Close()
	a := &App{dataDir: dir, xb: st, http: srv.Client(), emitQueued: true}

	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- a.ticketCall(context.Background(), func(acct xboard.Account) error {
			close(started)
			<-release
			return xboard.ErrAuth
		})
	}()
	<-started
	finish := a.beginXboardLogout()
	close(release)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("ticketCall after sign-out = %v, want context.Canceled", err)
	}
	if logins.Load() != 0 {
		t.Fatalf("sign-out caused %d login attempts", logins.Load())
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.Load(); ok {
		t.Fatal("account survived sign-out")
	}
}

// A login started while sign-out cleanup is still running waits for it.
func TestSignInWaitsForPendingLogout(t *testing.T) {
	st, err := xboard.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := xboard.Account{PanelURL: "https://panel.example", Email: "old@example.com", Token: "old"}
	if err := st.Save(old); err != nil {
		t.Fatal(err)
	}
	var logins atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logins.Add(1)
		http.Error(w, "should not be called", http.StatusInternalServerError)
	}))
	defer srv.Close()
	a := &App{xb: st, http: srv.Client(), emitQueued: true}
	finish := a.beginXboardLogout()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := a.xboardSignIn(ctx, srv.URL, "new@example.com", "pw", false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("sign-in during sign-out = %v, want deadline", err)
	}
	if logins.Load() != 0 {
		t.Fatalf("login ran before sign-out cleanup finished: %d calls", logins.Load())
	}
	if got, ok := st.Load(); !ok || got.Email != old.Email {
		t.Fatalf("account changed before cleanup finished: %+v, %v", got, ok)
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.Load(); ok {
		t.Fatal("sign-out cleanup did not clear the old account")
	}
}

// A failed account switch leaves the previous login and provider intact.
func TestFailedSignInKeepsPreviousAccount(t *testing.T) {
	st, err := xboard.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := xboard.Account{PanelURL: "https://old.example", Email: "old@example.com", Token: "old", ProviderID: "old-provider"}
	if err := st.Save(old); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/passport/auth/login":
			_, _ = w.Write([]byte(`{"data":{"auth_data":"new-token"}}`))
		default:
			http.Error(w, `{"message":"nope"}`, http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	a := &App{xb: st, http: srv.Client(), emitQueued: true}
	if _, err := a.xboardSignIn(context.Background(), srv.URL, "new@example.com", "pw", false); err == nil {
		t.Fatal("failed sign-in returned no error")
	}
	got, ok := st.Load()
	if !ok || got != old {
		t.Fatalf("failed sign-in replaced account: %+v, %v; want %+v", got, ok, old)
	}
}

// A first sign-in that authenticates but cannot import the subscription yet
// keeps the account; a later startup sync retries the import.
func TestFirstSignInKeepsAccountWhenImportFails(t *testing.T) {
	dir := t.TempDir()
	st, err := xboard.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := provider.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var subCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/passport/auth/login":
			_, _ = w.Write([]byte(`{"data":{"auth_data":"tok"}}`))
		case "/api/v1/user/getSubscribe":
			_, _ = w.Write([]byte(`{"data":{"subscribe_url":"/sub/first"}}`))
		case "/sub/first":
			subCalls.Add(1)
			http.Error(w, "later", http.StatusBadGateway)
		case "/api/v1/user/ticket/fetch", "/api/v1/user/notice/fetch", "/api/v1/user/plan/fetch", "/api/v1/user/order/fetch":
			_, _ = w.Write([]byte(`{"data":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ss, err := settings.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{dataDir: dir, xb: st, providers: ps, http: srv.Client(), emitQueued: true, pending: map[string]bool{}, settings: ss}
	acct, err := a.xboardSignIn(context.Background(), srv.URL, "first@example.com", "pw", false)
	if err == nil || acct.Token != "tok" {
		t.Fatalf("first sign-in = %+v, %v; want saved account with import error", acct, err)
	}
	got, ok := st.Load()
	if !ok || got.Email != "first@example.com" || got.ProviderID != "" {
		t.Fatalf("first account after failed import = %+v, %v", got, ok)
	}
	if n := len(ps.List()); n != 0 {
		t.Fatalf("providers after failed first import = %d, want 0", n)
	}
	// A retry (startup sync or manual refresh) fetches the subscription
	// again; when it still fails the saved account stays in place.
	if _, err := a.syncXboardSubscription(context.Background(), false); err == nil {
		t.Fatal("retry with failing subscription succeeded")
	}
	if got, ok := st.Load(); !ok || got.Email != "first@example.com" || got.ProviderID != "" {
		t.Fatalf("first account after failed retry = %+v, %v", got, ok)
	}
	if subCalls.Load() != 2 {
		t.Fatalf("subCalls = %d, want 2 (initial import + startup retry)", subCalls.Load())
	}
}

// Startup may retry a missing first import, but never re-adds the provider of
// an account whose subscription the user deliberately removed.
func TestStartupDoesNotRestoreRemovedProvider(t *testing.T) {
	dir := t.TempDir()
	st, err := xboard.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := provider.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var subCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/user/getSubscribe":
			_, _ = w.Write([]byte(`{"data":{"subscribe_url":"/sub/removed-provider"}}`))
		case "/sub/removed-provider":
			subCalls.Add(1)
			_, _ = w.Write([]byte("proxies:\n  - {name: A, type: direct}\n"))
		case "/api/v1/user/ticket/fetch", "/api/v1/user/notice/fetch":
			_, _ = w.Write([]byte(`{"data":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := xboard.Account{
		PanelURL: srv.URL, Email: "a@example.com", Token: "tok",
		SubscribeURL: srv.URL + "/sub/removed-provider", ProviderID: "removed-provider",
	}
	if err := st.Save(old); err != nil {
		t.Fatal(err)
	}
	a := &App{dataDir: dir, xb: st, providers: ps, http: srv.Client(), emitQueued: true, pending: map[string]bool{}}
	// Pretend the ticket/shop/notice views already belong to this account, so
	// the refused refresh does not start unrelated background fetches.
	owner := ticketOwner(old)
	a.tkOwner, a.buyOwner, a.ntOwner = owner, owner, owner
	if _, err := a.syncXboardSubscription(context.Background(), false); err == nil || !strings.Contains(err.Error(), "已被移除") {
		t.Fatalf("startup sync error = %v, want removed-provider error", err)
	}
	if got := ps.List(); len(got) != 0 {
		t.Fatalf("startup restored a removed provider: %+v", got)
	}
	if subCalls.Load() != 0 {
		t.Fatalf("startup downloaded the removed provider's subscription %d times", subCalls.Load())
	}
	got, ok := st.Load()
	if !ok || got.ProviderID != "removed-provider" {
		t.Fatalf("account after refused restore = %+v, %v", got, ok)
	}
}
