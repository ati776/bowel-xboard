package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/oboo/moho/internal/xboard"
)

func ticketTestApp(t *testing.T, srv *httptest.Server) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := xboard.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Save(xboard.Account{PanelURL: srv.URL, Email: "a@example.com", Token: "Bearer tok", Password: "pw"}); err != nil {
		t.Fatal(err)
	}
	return &App{dataDir: dir, xb: st, http: srv.Client(), emitQueued: true}, dir
}

func TestTicketUnreadAndMarkSeen(t *testing.T) {
	var mu sync.Mutex
	updated := int64(200)
	detailCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/user/ticket/fetch":
			mu.Lock()
			u := updated
			mu.Unlock()
			t := map[string]any{
				"id": 7, "level": 1, "reply_status": 1, "status": 0, "subject": "票", "created_at": 100, "updated_at": u,
			}
			if r.URL.Query().Get("id") == "7" {
				detailCalls++
				t["message"] = []map[string]any{
					{"id": 1, "ticket_id": 7, "is_me": true, "message": "我", "created_at": 100, "updated_at": 100},
					{"id": 2, "ticket_id": 7, "is_me": false, "message": "客服", "created_at": 150, "updated_at": 150},
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": t})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{t}})
		default:
			http.Error(w, "not found", 404)
		}
	}))
	defer srv.Close()

	a, dir := ticketTestApp(t, srv)
	ctx := context.Background()
	if err := a.ticketRefresh(ctx); err != nil {
		t.Fatal(err)
	}
	if got := a.ticketUnreadCount(); got != 1 {
		t.Fatalf("unread after refresh = %d, want 1", got)
	}
	// Opening it marks it read, including on disk.
	if _, msgs, err := a.TicketDetail(ctx, 7); err != nil || len(msgs) != 2 {
		t.Fatalf("detail err=%v msgs=%d", err, len(msgs))
	}
	if got := a.ticketUnreadCount(); got != 0 {
		t.Fatalf("unread after detail = %d, want 0", got)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ticketSeenFile))
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]map[int]int64
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	owner := ticketOwner(xboard.Account{PanelURL: srv.URL, Email: "a@example.com"})
	if stored[owner][7] < 200 {
		t.Fatalf("marker = %v", stored)
	}

	// A fresh App (same data dir) keeps it read...
	a2, _ := ticketTestApp2(t, dir, srv)
	if err := a2.ticketRefresh(ctx); err != nil {
		t.Fatal(err)
	}
	if got := a2.ticketUnreadCount(); got != 0 {
		t.Fatalf("unread after restart = %d, want 0", got)
	}
	// ...until an admin replies again.
	mu.Lock()
	updated = 300
	mu.Unlock()
	if err := a2.ticketRefresh(ctx); err != nil {
		t.Fatal(err)
	}
	if got := a2.ticketUnreadCount(); got != 1 {
		t.Fatalf("unread after new reply = %d, want 1", got)
	}
	// A closed ticket isn't unread even if replied to.
	mu.Lock()
	updated = 400
	mu.Unlock()
	if err := a2.xb.Save(xboard.Account{PanelURL: srv.URL, Email: "a@example.com", Token: "Bearer tok"}); err != nil {
		t.Fatal(err)
	}
	a2.ticketsClear()
	if err := a2.ticketRefresh(ctx); err != nil {
		t.Fatal(err)
	}
	if got := a2.ticketUnreadCount(); got != 1 {
		t.Fatalf("unread after re-login = %d, want 1", got)
	}
	_ = detailCalls
}

func ticketTestApp2(t *testing.T, dir string, srv *httptest.Server) (*App, string) {
	t.Helper()
	st, err := xboard.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Save(xboard.Account{PanelURL: srv.URL, Email: "a@example.com", Token: "Bearer tok", Password: "pw"}); err != nil {
		t.Fatal(err)
	}
	return &App{dataDir: dir, xb: st, http: srv.Client(), emitQueued: true}, dir
}

func TestTicketViewInSnapshotAndClear(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":3,"level":0,"reply_status":1,"status":0,"subject":"A","created_at":1,"updated_at":2}]}`)
	}))
	defer srv.Close()
	a, _ := ticketTestApp(t, srv)
	if err := a.ticketRefresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	vs := a.ticketViews()
	if len(vs) != 1 || !vs[0].Unread || vs[0].Subject != "A" {
		t.Fatalf("views = %+v", vs)
	}
	a.ticketsClear()
	if got := a.ticketViews(); len(got) != 0 {
		t.Fatalf("after clear = %+v", got)
	}
	_ = time.Second
}
