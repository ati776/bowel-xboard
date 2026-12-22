package xboard

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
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

func TestFetchTicketImages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"data":{"id":7,"subject":"图","message":[{"id":1,"is_me":false,"message":"看","images":["/storage/tickets/a.png","/storage/tickets/b.png"],"created_at":1}]}}`)
	}))
	defer srv.Close()
	_, msgs, err := FetchTicket(context.Background(), srv.Client(), srv.URL, "tok", 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || len(msgs[0].Images) != 2 || msgs[0].Images[0] != "/storage/tickets/a.png" {
		t.Fatalf("images: %+v", msgs)
	}
}

func ticketTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.SetRGBA(x, y, color.RGBA{200, 40, 20, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUploadAndFetchTicketImage(t *testing.T) {
	pngData := ticketTestPNG(t)
	var gotAuth, gotSecret, gotName, gotType string
	var uploaded []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/user/ticket/upload":
			gotAuth = r.Header.Get("Authorization")
			gotSecret = r.Header.Get(AppSecretHeader)
			f, h, err := r.FormFile("file")
			if err != nil {
				t.Errorf("multipart file: %v", err)
				http.Error(w, "bad form", 400)
				return
			}
			defer f.Close()
			gotName, gotType = h.Filename, h.Header.Get("Content-Type")
			uploaded, _ = io.ReadAll(f)
			io.WriteString(w, `{"status":"success","data":{"url":"/storage/tickets/a.png"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/storage/tickets/a.png":
			if r.Header.Get("Authorization") != "Bearer tok" {
				t.Errorf("image auth = %q", r.Header.Get("Authorization"))
			}
			w.Header().Set("Content-Type", "image/png")
			w.Write(pngData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	ref, err := UploadTicketImage(ctx, srv.Client(), srv.URL, "tok", "a.png", pngData)
	if err != nil {
		t.Fatal(err)
	}
	if ref != "/storage/tickets/a.png" {
		t.Fatalf("ref = %q", ref)
	}
	if gotAuth != "Bearer tok" || gotSecret != AppSecret || gotName != "a.png" || gotType != "image/png" || !bytes.Equal(uploaded, pngData) {
		t.Errorf("upload: auth=%q secret=%q name=%q type=%q bytes=%d", gotAuth, gotSecret, gotName, gotType, len(uploaded))
	}
	got, err := FetchTicketImage(ctx, srv.Client(), srv.URL, "tok", ref)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, pngData) {
		t.Fatalf("downloaded %d bytes, want %d", len(got), len(pngData))
	}
	if _, err := FetchTicketImage(ctx, srv.Client(), srv.URL, "tok", "https://elsewhere.example/a.png"); err == nil {
		t.Fatal("another host's image address was accepted")
	}
	if _, err := UploadTicketImage(ctx, srv.Client(), srv.URL, "tok", "a.txt", []byte("not an image")); err == nil {
		t.Fatal("non-image was accepted")
	}
}

func TestTicketWritesWithImages(t *testing.T) {
	var reqs []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		reqs = append(reqs, m)
		io.WriteString(w, `{"status":"success","data":true}`)
	}))
	defer srv.Close()
	ctx := context.Background()
	c := srv.Client()
	refs := []string{"/storage/tickets/a.png", "/storage/tickets/b.png"}
	if err := CreateTicket(ctx, c, srv.URL, "tok", "只有图", 0, "", refs...); err != nil {
		t.Fatal(err)
	}
	if err := ReplyTicket(ctx, c, srv.URL, "tok", 7, "", refs...); err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 2 {
		t.Fatalf("requests = %+v", reqs)
	}
	for i := range reqs {
		images, ok := reqs[i]["images"].([]any)
		if !ok || len(images) != 2 || images[0] != refs[0] || images[1] != refs[1] {
			t.Errorf("request %d images = %#v", i, reqs[i]["images"])
		}
	}
	tooMany := make([]string, TicketImageLimit+1)
	for i := range tooMany {
		tooMany[i] = "/storage/tickets/x.png"
	}
	if err := CreateTicket(ctx, c, srv.URL, "tok", "太多", 0, "", tooMany...); err == nil {
		t.Fatal("more than five images were accepted")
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
