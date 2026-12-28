package xboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func panelServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/passport/auth/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in["email"] != "me@example.com" || in["password"] != "secret" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"邮箱或密码错误"}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"token":"sub-token-not-auth","auth_data":"Bearer tok123","is_admin":false},"message":""}`))
	})
	mux.HandleFunc("/api/v1/user/getSubscribe", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok123" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"status":"fail","message":"未登录或登陆已过期"}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"subscribe_url":"https:\/\/ss1.example\/sss\/sub456"},"message":""}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestNormalizePanel(t *testing.T) {
	for in, want := range map[string]string{
		"panel.example.com":             "https://panel.example.com",
		"https://panel.example.com/":    "https://panel.example.com",
		"http://panel.example.com/x/?a": "http://panel.example.com/x",
	} {
		got, err := NormalizePanel(in)
		if err != nil || got != want {
			t.Errorf("NormalizePanel(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := NormalizePanel(""); err == nil {
		t.Error("empty panel accepted")
	}
}

func TestSignIn(t *testing.T) {
	srv := panelServer(t)
	acct, err := SignIn(context.Background(), srv.Client(), srv.URL+"/", " me@example.com ", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if acct.Token != "Bearer tok123" || acct.Email != "me@example.com" || acct.PanelURL != srv.URL {
		t.Fatalf("account = %+v", acct)
	}
	if acct.SubscribeURL != srv.URL+"/sss/sub456" {
		t.Fatalf("subscribe url = %q", acct.SubscribeURL)
	}
}

func TestResolveForcesPanelHost(t *testing.T) {
	cases := []struct{ base, sub, want string }{
		{"https://app.117741.xyz", "https://ss1.185777.xyz/sss/tok?token=1", "https://app.117741.xyz/sss/tok?token=1"},
		{"https://app.117741.xyz", "//ss1.185777.xyz/sss/tok", "https://app.117741.xyz/sss/tok"},
		{"https://app.117741.xyz/ui", "/api/v1/client/subscribe?token=1", "https://app.117741.xyz/api/v1/client/subscribe?token=1"},
		{"http://panel.example:8080/prefix", "sub?token=1", "http://panel.example:8080/prefix/sub?token=1"},
		{"https://app.117741.xyz", "/sss/tok#frag", "https://app.117741.xyz/sss/tok#frag"},
	}
	for _, c := range cases {
		got, err := resolve(c.base, c.sub)
		if err != nil || got != c.want {
			t.Errorf("resolve(%q, %q) = %q, %v; want %q", c.base, c.sub, got, err, c.want)
		}
	}
}

func TestSignInWrongPassword(t *testing.T) {
	srv := panelServer(t)
	_, err := SignIn(context.Background(), srv.Client(), srv.URL, "me@example.com", "nope")
	if err == nil || !strings.Contains(err.Error(), "邮箱或密码错误") {
		t.Fatalf("err = %v", err)
	}
}

func TestSignInBearerPrefixedToken(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/passport/auth/login", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"token":"Bearer pre123","is_admin":false}}`))
	})
	mux.HandleFunc("/api/v1/user/getSubscribe", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer pre123" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"data":{"subscribe_url":"/api/v1/client/subscribe?token=sub789"}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	acct, err := SignIn(context.Background(), srv.Client(), srv.URL, "a@b.c", "pw")
	if err != nil {
		t.Fatal(err)
	}
	if acct.SubscribeURL != srv.URL+"/api/v1/client/subscribe?token=sub789" {
		t.Fatalf("subscribe url = %q", acct.SubscribeURL)
	}
}

func TestLegacyAuthDataAndV2Subscribe(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/passport/auth/login", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"auth_data":"legacy"},"msg":"ok"}`))
	})
	mux.HandleFunc("/api/v1/user/getSubscribe", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"not found"}`))
	})
	mux.HandleFunc("/api/v2/user/getSubscribe", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer legacy" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"data":{"subscribe_url":"https://other.example/sub?token=1"}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	acct, err := SignIn(context.Background(), srv.Client(), srv.URL, "a@b.c", "pw")
	if err != nil {
		t.Fatal(err)
	}
	if acct.Token != "legacy" || acct.SubscribeURL != srv.URL+"/sub?token=1" {
		t.Fatalf("account = %+v", acct)
	}
}

func TestSubscribeFallsBackWhenV1IsHTML(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/user/getSubscribe", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>blocked</title>"))
	})
	mux.HandleFunc("/api/v2/user/getSubscribe", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"username":"v2user","u":1,"d":2,"transfer_enable":10,"subscribe_url":"/sub/v2"}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	sub, info, err := FetchSubscription(context.Background(), srv.Client(), srv.URL, "Bearer tok")
	if err != nil {
		t.Fatal(err)
	}
	if sub != srv.URL+"/sub/v2" || info == nil || info.Username != "v2user" || info.TransferEnable != 10 {
		t.Fatalf("v2 fallback = %q, %+v", sub, info)
	}
	got, err := FetchAccountInfo(context.Background(), srv.Client(), srv.URL, "Bearer tok")
	if err != nil || got == nil || got.Username != "v2user" {
		t.Fatalf("account info fallback = %+v, %v", got, err)
	}
}

func TestSubscribeKeepsUnrecognisedErrorWhenFallbackFails(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/user/getSubscribe", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>proxy error</html>"))
	})
	mux.HandleFunc("/api/v2/user/getSubscribe", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	if _, _, err := FetchSubscription(context.Background(), srv.Client(), srv.URL, "Bearer tok"); err == nil || !strings.Contains(err.Error(), "无法识别") {
		t.Fatalf("FetchSubscription error = %v", err)
	}
	if _, err := FetchAccountInfo(context.Background(), srv.Client(), srv.URL, "Bearer tok"); err == nil || !strings.Contains(err.Error(), "无法识别") {
		t.Fatalf("FetchAccountInfo error = %v", err)
	}
}

func TestStore(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Load(); ok {
		t.Fatal("empty store has an account")
	}
	want := Account{PanelURL: "https://p.example", Email: "a@b.c", Password: "pw", Token: "t", SubscribeURL: "https://p.example/s?token=1"}
	if err := s.Save(want); err != nil {
		t.Fatal(err)
	}
	want.Password = "" // Only the remembered form may persist a password.
	got, ok := s.Load()
	if !ok || got != want {
		t.Fatalf("Load = %+v, %v; want %+v", got, ok, want)
	}
	info, err := os.Stat(filepath.Join(dir, "xboard.json"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			t.Errorf("account file mode = %v; want no group/other bits", perm)
		}
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Load(); ok {
		t.Fatal("account still there after Clear")
	}
	// Remembered form is separate from the active account and never stores
	// a password while saving is switched off.
	if _, ok := s.LoadLogin(); ok {
		t.Fatal("empty store has a saved login")
	}
	remembered := SavedLogin{PanelURL: "https://p.example", Email: "a@b.c", Password: "pw", Save: true}
	if err := s.SaveLogin(remembered); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.LoadLogin(); !ok || got != remembered {
		t.Fatalf("LoadLogin = %+v, %v; want %+v", got, ok, remembered)
	}
	if err := s.SaveLogin(SavedLogin{PanelURL: "https://p.example", Email: "a@b.c", Password: "pw", Save: false}); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.LoadLogin(); !ok || got.Save || got.Password != "" {
		t.Fatalf("LoadLogin with saving off = %+v, %v", got, ok)
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.LoadLogin(); !ok || got.Email != "a@b.c" {
		t.Fatalf("clearing the active account also lost the remembered form: %+v, %v", got, ok)
	}
	if err := s.ClearLogin(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.LoadLogin(); ok {
		t.Fatal("saved login still there after ClearLogin")
	}
}

func TestGetSubscribeAccountInfo(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/passport/auth/login", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"auth_data":"Bearer wtok"}}`))
	})
	mux.HandleFunc("/api/v1/user/getSubscribe", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer wtok" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"未登录"}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{
			"email":"mengkun520@gmail.com",
			"u":536870912,"d":536870912,"transfer_enable":536870912000,
			"expired_at":1803888000,"next_reset_at":1798416000,
			"subscribe_url":"https://app.example/sss/tok"
		}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	acct, err := SignIn(context.Background(), srv.Client(), srv.URL, "mengkun520@gmail.com", "pw")
	if err != nil {
		t.Fatal(err)
	}
	if acct.Info == nil {
		t.Fatal("SignIn dropped account info")
	}
	if acct.Info.Username != "mengkun520@gmail.com" || acct.Info.Upload+acct.Info.Download != 1073741824 || acct.Info.TransferEnable != 536870912000 || acct.Info.ExpiredAt != 1803888000 || acct.Info.NextResetAt != 1798416000 {
		t.Fatalf("info = %+v", acct.Info)
	}
	if acct.Info.UpdatedAt.IsZero() {
		t.Fatal("account info has no UpdatedAt")
	}
	// FetchAccountInfo refreshes the same details, including a username
	// from a panel that has one, without touching the subscription path.
	info, err := FetchAccountInfo(context.Background(), srv.Client(), srv.URL, "Bearer wtok")
	if err != nil {
		t.Fatal(err)
	}
	if info == nil || info.Used() != 1073741824 || info.TransferEnable != 536870912000 {
		t.Fatalf("fetched info = %+v", info)
	}
}

func TestFetchAccountInfoRejectsExpiredLogin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"未登录或登陆已过期"}`))
	}))
	defer srv.Close()
	_, err := FetchAccountInfo(context.Background(), srv.Client(), srv.URL, "Bearer old")
	if !errors.Is(err, ErrAuth) {
		t.Fatalf("err = %v; want ErrAuth", err)
	}
}

func TestAccountInfoUsernamePrecedence(t *testing.T) {
	info := accountInfoFrom(json.RawMessage(`{"username":"大水牛","name":"Fallback","email":"a@b.c","u":"100","d":20,"transfer_enable":"500"}`))
	if info == nil || info.Username != "大水牛" || info.Upload != 100 || info.Download != 20 || info.TransferEnable != 500 {
		t.Fatalf("info = %+v", info)
	}
}

// A mobile carrier can close the first connection (or Go can reuse a dead
// keep-alive) while the login POST is in flight. SignIn should retry once
// on a fresh connection instead of failing with EOF.
func TestSignInRetriesOnceAfterEOF(t *testing.T) {
	var logins atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/passport/auth/login", func(w http.ResponseWriter, r *http.Request) {
		if logins.Add(1) == 1 {
			h, ok := w.(http.Hijacker)
			if !ok {
				t.Error("server does not support hijacking")
				return
			}
			conn, _, err := h.Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return
			}
			_ = conn.Close()
			return
		}
		_, _ = w.Write([]byte(`{"data":{"auth_data":"Bearer retry-token"},"message":""}`))
	})
	mux.HandleFunc("/api/v1/user/getSubscribe", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer retry-token" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"data":{"subscribe_url":"https://sub.example/sub"}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	acct, err := SignIn(context.Background(), srv.Client(), srv.URL, "a@b.c", "pw")
	if err != nil {
		t.Fatal(err)
	}
	if logins.Load() != 2 || acct.Token != "Bearer retry-token" {
		t.Fatalf("logins = %d, account = %+v", logins.Load(), acct)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// timeoutError surfaces as a net.Error with Timeout() true, like Go's
// http TLS handshake timeout on a flaky mobile link.
type timeoutError struct{}

func (timeoutError) Error() string   { return "net/http: TLS handshake timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

// A TLS handshake can stall on cellular networks while a fresh connection
// succeeds. Login should retry once, as it does for EOF.
func TestLoginRetriesOnceAfterTLSHandshakeTimeout(t *testing.T) {
	var calls atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return nil, timeoutError{}
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"data":{"auth_data":"Bearer timeout-token"}}`)),
			Request:    r,
		}, nil
	})}
	tok, err := Login(context.Background(), client, "https://panel.example", "a@b.c", "pw")
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || tok != "Bearer timeout-token" {
		t.Fatalf("calls = %d, token = %q", calls.Load(), tok)
	}
}

// GETs are safe to repeat, so a stalled ticket poll should retry inside the
// same call instead of waiting for the next 30-second tick.
func TestFetchTicketsRetriesOnceAfterTLSHandshakeTimeout(t *testing.T) {
	var calls atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return nil, timeoutError{}
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"data":[{"id":1,"subject":"hi","status":0,"reply_status":0}]}`)),
			Request:    r,
		}, nil
	})}
	list, err := FetchTickets(context.Background(), client, "https://panel.example", "tok")
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || len(list) != 1 || list[0].Subject != "hi" {
		t.Fatalf("calls = %d, tickets = %+v", calls.Load(), list)
	}
}

var _ net.Error = timeoutError{}
