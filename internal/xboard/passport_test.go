package xboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPassportEndpoints(t *testing.T) {
	type req struct {
		path string
		body map[string]string
	}
	var got []req
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-App-Secret") != AppSecret {
			t.Errorf("missing app secret header on %s", r.URL.Path)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode %s: %v", r.URL.Path, err)
		}
		got = append(got, req{r.URL.Path, body})
		switch r.URL.Path {
		case "/api/v1/passport/auth/register":
			if body["email"] == "taken@example.com" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"message":"邮箱已被注册"}`))
				return
			}
		}
		_, _ = w.Write([]byte(`{"message":"","data":true}`))
	}))
	defer srv.Close()

	ctx := context.Background()
	if err := SendEmailVerify(ctx, srv.Client(), srv.URL, " me@example.com "); err != nil {
		t.Fatal(err)
	}
	if err := Register(ctx, srv.Client(), srv.URL, "me@example.com", "password1", "123456", ""); err != nil {
		t.Fatal(err)
	}
	if err := Register(ctx, srv.Client(), srv.URL, "inv@example.com", "password1", "654321", "INVITE"); err != nil {
		t.Fatal(err)
	}
	if err := ResetPassword(ctx, srv.Client(), srv.URL, "me@example.com", "password2", "111222"); err != nil {
		t.Fatal(err)
	}
	err := Register(ctx, srv.Client(), srv.URL, "taken@example.com", "password1", "123456", "")
	if err == nil || !strings.Contains(err.Error(), "邮箱已被注册") {
		t.Fatalf("taken email err = %v", err)
	}

	if len(got) != 5 {
		t.Fatalf("requests = %d: %+v", len(got), got)
	}
	if got[0].path != "/api/v1/passport/comm/sendEmailVerify" || got[0].body["email"] != "me@example.com" {
		t.Errorf("sendEmailVerify request = %+v", got[0])
	}
	if got[1].path != "/api/v1/passport/auth/register" || got[1].body["email"] != "me@example.com" ||
		got[1].body["password"] != "password1" || got[1].body["email_code"] != "123456" {
		t.Errorf("register request = %+v", got[1])
	}
	if _, ok := got[1].body["invite_code"]; ok {
		t.Errorf("empty invite code was sent: %+v", got[1].body)
	}
	if got[2].body["invite_code"] != "INVITE" {
		t.Errorf("invite code not sent: %+v", got[2].body)
	}
	if got[3].path != "/api/v1/passport/auth/forget" || got[3].body["password"] != "password2" || got[3].body["email_code"] != "111222" {
		t.Errorf("forget request = %+v", got[3])
	}
}
