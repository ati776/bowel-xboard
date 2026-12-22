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

func TestFetchTicketsAndLevel(t *testing.T) {
	var gotAuth, gotSecret string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotSecret = r.Header.Get("Authorization"), r.Header.Get(AppSecretHeader)
		if r.URL.Path != "/api/v1/user/ticket/fetch" || r.Method != http.MethodGet {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		io.WriteString(w, `{"data":[{"id":7,"level":2,"reply_status":1,"status":0,"subject":"连不上","created_at":1766300000,"updated_at":1766300900}]}`)
	}))
	defer srv.Close()

	got, err := FetchTickets(context.Background(), srv.Client(), srv.URL, "Bearer abc")
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer abc" || gotSecret != AppSecret {
		t.Errorf("headers: auth=%q secret=%q", gotAuth, gotSecret)
	}
	if len(got) != 1 || got[0].ID != 7 || got[0].Level != 2 || got[0].ReplyStatus != 1 || got[0].Subject != "连不上" || got[0].UpdatedAt != 1766300900 {
		t.Fatalf("tickets: %+v", got)
	}
}

func TestFetchTicketMessages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("id") != "7" {
			t.Errorf("query: %s", r.URL.RawQuery)
		}
		io.WriteString(w, `{"data":{"id":7,"level":1,"reply_status":1,"status":0,"subject":"慢","created_at":10,"updated_at":20,"message":[
			{"id":11,"ticket_id":7,"is_me":true,"message":"很慢","created_at":11,"updated_at":12},
			{"id":12,"ticket_id":7,"is_me":false,"message":"已处理","created_at":21,"updated_at":22}
		]}}`)
	}))
	defer srv.Close()
	tk, msgs, err := FetchTicket(context.Background(), srv.Client(), srv.URL, "tok", 7)
	if err != nil {
		t.Fatal(err)
	}
	if tk.ID != 7 || tk.Subject != "慢" || len(msgs) != 2 {
		t.Fatalf("ticket=%+v msgs=%+v", tk, msgs)
	}
	if !msgs[0].IsMe || msgs[1].IsMe || msgs[1].Message != "已处理" {
		t.Fatalf("messages: %+v", msgs)
	}
}

func TestTicketWrites(t *testing.T) {
	type req struct {
		path string
		body map[string]any
	}
	var reqs []req
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		reqs = append(reqs, req{r.URL.Path, m})
		io.WriteString(w, `{"status":"success","data":true}`)
	}))
	defer srv.Close()
	ctx := context.Background()
	c := srv.Client()
	if err := CreateTicket(ctx, c, srv.URL, "tok", "主题", 1, "内容"); err != nil {
		t.Fatal(err)
	}
	if err := ReplyTicket(ctx, c, srv.URL, "tok", 7, "回复"); err != nil {
		t.Fatal(err)
	}
	if err := CloseTicket(ctx, c, srv.URL, "tok", 7); err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 3 {
		t.Fatalf("requests: %+v", reqs)
	}
	if reqs[0].path != "/api/v1/user/ticket/save" || reqs[0].body["subject"] != "主题" || reqs[0].body["level"] != "1" || reqs[0].body["message"] != "内容" {
		t.Errorf("save: %+v", reqs[0])
	}
	if reqs[1].path != "/api/v1/user/ticket/reply" || reqs[1].body["id"] != float64(7) || reqs[1].body["message"] != "回复" {
		t.Errorf("reply: %+v", reqs[1])
	}
	if reqs[2].path != "/api/v1/user/ticket/close" || reqs[2].body["id"] != float64(7) {
		t.Errorf("close: %+v", reqs[2])
	}
}

func TestTicketErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"status":"fail","message":"Unauthenticated."}`)
	}))
	defer srv.Close()
	_, err := FetchTickets(context.Background(), srv.Client(), srv.URL, "tok")
	if err == nil || !IsAuthError(err) || !strings.Contains(err.Error(), "Unauthenticated") {
		t.Fatalf("err = %v", err)
	}
	if _, err := ticketBase(srv.URL, " "); err == nil || !IsAuthError(err) {
		t.Fatalf("empty token err = %v", err)
	}
}
