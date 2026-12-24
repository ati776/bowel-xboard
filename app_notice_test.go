package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/oboo/moho/internal/xboard"
)

func noticeTestServer(t *testing.T, notices *[]map[string]any, mu *sync.Mutex) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/user/notice/fetch" {
			http.Error(w, "not found", 404)
			return
		}
		mu.Lock()
		data := append([]map[string]any(nil), (*notices)...)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
}

func noticeSettleForTest(a *App, email string) {
	a.ntMu.Lock()
	a.ntOwner = ticketOwner(xboard.Account{PanelURL: strings.TrimSpace(a.xboardAccountForTest().PanelURL), Email: email})
	a.ntMu.Unlock()
}

func (a *App) xboardAccountForTest() xboard.Account {
	acct, _ := a.xboardAccount()
	return acct
}

func noticeViewsForTest(t *testing.T, a *App) (notices []NoticeView, new bool) {
	t.Helper()
	notices, loaded, errText, isNew := a.noticeViews()
	if !loaded || errText != "" {
		t.Fatalf("notices loaded=%v err=%q", loaded, errText)
	}
	return notices, isNew
}

func TestNoticeFirstOpenAndSeenPersistence(t *testing.T) {
	var mu sync.Mutex
	notices := []map[string]any{
		{"id": 3, "title": "暂停服务通知", "content": "**明日下午** 暂停服务。", "created_at": 1700000000, "updated_at": 1700000000},
	}
	srv := noticeTestServer(t, &notices, &mu)
	defer srv.Close()

	a, dir := ticketTestApp(t, srv)
	noticeSettleForTest(a, "a@example.com")
	ctx := context.Background()
	if err := a.refreshNotices(ctx); err != nil {
		t.Fatal(err)
	}
	got, isNew := noticeViewsForTest(t, a)
	if len(got) != 1 || !isNew {
		t.Fatalf("first fetch notices=%d new=%v, want 1/true", len(got), isNew)
	}
	// The popup being shown acknowledges the current notices.
	if err := a.noticeAck(); err != nil {
		t.Fatal(err)
	}
	if _, isNew := noticeViewsForTest(t, a); isNew {
		t.Fatal("notices still new after ack")
	}
	path := filepath.Join(dir, noticeSeenFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("seen file: %v", err)
	}
	var stored map[string]map[string]int64
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("seen file JSON: %v", err)
	}
	owner := ticketOwner(xboard.Account{PanelURL: srv.URL, Email: "a@example.com"})
	if len(stored[owner]) != 1 {
		t.Fatalf("seen markers = %v", stored)
	}

	// A new App on the same data dir does not pop the same notice again.
	a2, _ := ticketTestApp2(t, dir, srv)
	noticeSettleForTest(a2, "a@example.com")
	if err := a2.refreshNotices(ctx); err != nil {
		t.Fatal(err)
	}
	if _, isNew := noticeViewsForTest(t, a2); isNew {
		t.Fatal("same notice is new again after restart")
	}

	// Editing a notice (updated_at + content) makes it new again.
	mu.Lock()
	notices[0]["content"] = "## 改成晚上维护\n请提前保存工作。"
	notices[0]["updated_at"] = 1700003600
	mu.Unlock()
	if err := a2.refreshNotices(ctx); err != nil {
		t.Fatal(err)
	}
	if _, isNew := noticeViewsForTest(t, a2); !isNew {
		t.Fatal("edited notice did not become new")
	}
	if err := a2.noticeAck(); err != nil {
		t.Fatal(err)
	}

	// A new notice ID is new; the already seen notice is not re-shown alone.
	mu.Lock()
	notices = append(notices, map[string]any{
		"id": 4, "title": "新公告", "content": "新线路已上线。", "created_at": 1700007200, "updated_at": 1700007200,
	})
	mu.Unlock()
	if err := a2.refreshNotices(ctx); err != nil {
		t.Fatal(err)
	}
	if _, isNew := noticeViewsForTest(t, a2); !isNew {
		t.Fatal("new notice ID did not become new")
	}
	if err := a2.noticeAck(); err != nil {
		t.Fatal(err)
	}

	// Another account starts unseen.
	if err := a2.xb.Save(xboard.Account{PanelURL: srv.URL, Email: "b@example.com", Token: "Bearer tok2"}); err != nil {
		t.Fatal(err)
	}
	a2.noticeClear()
	noticeSettleForTest(a2, "b@example.com")
	if err := a2.refreshNotices(ctx); err != nil {
		t.Fatal(err)
	}
	if _, isNew := noticeViewsForTest(t, a2); !isNew {
		t.Fatal("new account's notices were already marked seen")
	}
}

func TestNoticeSeenEvictsOldest(t *testing.T) {
	srv := noticeTestServer(t, &[]map[string]any{}, &sync.Mutex{})
	defer srv.Close()
	a, _ := ticketTestApp(t, srv)
	acct, ok := a.xboardAccount()
	if !ok {
		t.Fatal("test account missing")
	}
	owner := ticketOwner(acct)
	a.ntMu.Lock()
	a.noticeLoadSeenLocked()
	seen := map[string]int64{}
	for i := 0; i < noticeSeenLimit+5; i++ {
		key := fmt.Sprintf("old-%03d", i)
		seen[key] = int64(i + 1)
		a.ntSeenSeq = int64(i + 1)
	}
	a.ntSeen[owner] = seen
	a.ntNotices = []xboard.Notice{{ID: 99, Title: "最新公告", Content: "内容", CreatedAt: 1700000000, UpdatedAt: 1700000000}}
	a.ntMu.Unlock()
	if err := a.noticeAck(); err != nil {
		t.Fatal(err)
	}
	a.ntMu.Lock()
	defer a.ntMu.Unlock()
	got := a.ntSeen[owner]
	if len(got) != noticeSeenLimit {
		t.Fatalf("seen markers = %d, want %d", len(got), noticeSeenLimit)
	}
	for i := 0; i < 6; i++ {
		if _, ok := got[fmt.Sprintf("old-%03d", i)]; ok {
			t.Fatalf("old marker %d was not evicted", i)
		}
	}
	if _, ok := got["old-006"]; !ok {
		t.Fatal("newer old marker was evicted before older ones")
	}
	if _, ok := got[noticeFingerprint(a.ntNotices[0])]; !ok {
		t.Fatal("new notice marker missing")
	}
}
