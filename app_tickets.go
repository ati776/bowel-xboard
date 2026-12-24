package main

// Xboard 工单: the signed-in account's tickets, collected in the background
// so the 工单 tab can show an unread count. The panel has no read marker of
// its own, so 大水牛Pro remembers which tickets' admin replies it has shown
// (tickets-read.json, by account). A ticket counts as unread while an admin
// has replied (reply_status 1), the ticket is still open, and its latest
// update is newer than the one we last showed.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/oboo/moho/internal/i18n"
	"github.com/oboo/moho/internal/xboard"
)

const (
	ticketPollEvery = 30 * time.Second
	ticketSeenFile  = "tickets-read.json"
	// ticketSeenLimit keeps tickets-read.json from growing forever: the
	// oldest entries go when an account has more tickets than this.
	ticketSeenLimit = 500
)

func ticketOwner(a xboard.Account) string {
	return strings.TrimRight(strings.TrimSpace(a.PanelURL), "/") + "\n" + strings.ToLower(strings.TrimSpace(a.Email))
}

func (a *App) ticketSeenPath() string {
	dir := a.dataDir
	if dir == "" {
		return ticketSeenFile
	}
	return filepath.Join(dir, ticketSeenFile)
}

// ticketLoadSeenLocked reads the read markers. tkMu must be held.
func (a *App) ticketLoadSeenLocked() {
	if a.tkSeenLoaded {
		return
	}
	a.tkSeenLoaded = true
	a.tkSeen = map[string]map[int]int64{}
	raw, err := os.ReadFile(a.ticketSeenPath())
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("tickets: reading read markers: %v", err)
		}
		return
	}
	var stored map[string]map[int]int64
	if err := json.Unmarshal(raw, &stored); err != nil {
		log.Printf("tickets: reading read markers: %v", err)
		return
	}
	if stored != nil {
		a.tkSeen = stored
	}
}

// ticketSaveSeenLocked writes the read markers atomically. tkMu must be held.
func (a *App) ticketSaveSeenLocked() {
	if a.tkSeen == nil {
		return
	}
	raw, err := json.Marshal(a.tkSeen)
	if err != nil {
		log.Printf("tickets: saving read markers: %v", err)
		return
	}
	path := a.ticketSeenPath()
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			log.Printf("tickets: saving read markers: %v", err)
			return
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		log.Printf("tickets: saving read markers: %v", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		log.Printf("tickets: saving read markers: %v", err)
	}
}

// ticketsClear empties the ticket view, for a sign-out or a different
// account. The caller emits afterwards.
func (a *App) ticketsClear() {
	a.tkMu.Lock()
	a.tkOwner = ""
	a.tkFetching = false
	a.tkTickets = nil
	a.tkLoaded = false
	a.tkErr = ""
	a.tkMu.Unlock()
}

// ticketsAccountSettled switches the ticket view to acct when the signed-in
// account changed, and starts a fetch for it. The caller emits afterwards.
func (a *App) ticketsAccountSettled(acct xboard.Account) {
	owner := ticketOwner(acct)
	a.tkMu.Lock()
	a.ticketLoadSeenLocked()
	changed := a.tkOwner != owner
	if changed {
		a.tkOwner = owner
		a.tkFetching = false
		a.tkTickets = nil
		a.tkLoaded = false
		a.tkErr = ""
	}
	a.tkMu.Unlock()
	a.purchaseAccountSettled(acct)
	if changed {
		session := a.xboardSessionContext()
		go func() {
			ctx, cancel := context.WithTimeout(session, 30*time.Second)
			defer cancel()
			_ = a.ticketRefresh(ctx)
		}()
	}
}

// ticketLoop polls the account's tickets in the background. A ticket is
// small and the request is one GET, so every 30 seconds is light enough;
// changes are emitted only when the list, unread count or error changes.
func (a *App) ticketLoop() {
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-a.stop:
			return
		case <-timer.C:
			session := a.xboardSessionContext()
			ctx, cancel := context.WithTimeout(session, 30*time.Second)
			_ = a.ticketRefresh(ctx)
			cancel()
			timer.Reset(ticketPollEvery)
		}
	}
}

// ticketCall runs fn with the saved account's bearer token. When the panel
// refuses the token, it renews that token in the current session only: it
// never signs in again, switches account, or reinstates a removed provider.
func (a *App) ticketCall(ctx context.Context, fn func(xboard.Account) error) error {
	session := a.xboardSessionContext()
	acct, ok := a.xboardAccount()
	if !ok {
		return errors.New(i18n.T("请先登录 Xboard 账号", "Sign in to your Xboard account first"))
	}
	if ctx.Err() != nil || session.Err() != nil {
		return context.Canceled
	}
	if strings.TrimSpace(acct.Token) != "" {
		err := fn(acct)
		if session.Err() != nil {
			return context.Canceled
		}
		if !xboard.IsAuthError(err) && !errors.Is(err, xboard.ErrAuth) {
			return err
		}
	}
	updated, err := a.renewToken(ctx, session, acct)
	if err != nil {
		return err
	}
	if ctx.Err() != nil || session.Err() != nil {
		return context.Canceled
	}
	err = fn(updated)
	if session.Err() != nil {
		return context.Canceled
	}
	return err
}

// ticketRefresh fetches the ticket list once. It is safe to call often:
// one fetch runs at a time, and an account change mid-fetch discards the
// older account's answer.
func (a *App) ticketRefresh(ctx context.Context) error {
	session := a.xboardSessionContext()
	a.tkMu.Lock()
	if session.Err() != nil || ctx.Err() != nil {
		a.tkMu.Unlock()
		return context.Canceled
	}
	if a.tkFetching {
		a.tkMu.Unlock()
		return nil
	}
	a.tkFetching = true
	acct, ok := a.xboardAccount()
	if !ok {
		a.tkFetching = false
		a.tkOwner = ""
		a.tkTickets = nil
		a.tkLoaded = false
		a.tkErr = ""
		a.tkMu.Unlock()
		a.emit()
		return nil
	}
	owner := ticketOwner(acct)
	a.ticketLoadSeenLocked()
	if a.tkOwner != owner {
		a.tkOwner = owner
		a.tkTickets = nil
		a.tkLoaded = false
		a.tkErr = ""
	}
	a.tkMu.Unlock()

	var list []xboard.Ticket
	err := a.ticketCall(ctx, func(signed xboard.Account) error {
		if session.Err() != nil || ticketOwner(signed) != owner {
			return context.Canceled
		}
		got, ferr := xboard.FetchTickets(ctx, a.http, signed.PanelURL, signed.Token)
		if ferr != nil {
			return ferr
		}
		list = got
		return nil
	})

	a.tkMu.Lock()
	if session.Err() != nil {
		a.tkMu.Unlock()
		return nil
	}
	a.tkFetching = false
	cur, curOK := a.xboardAccount()
	if !curOK || ticketOwner(cur) != owner {
		// The account changed while the request was out.
		a.tkMu.Unlock()
		return nil
	}
	if err != nil {
		a.tkErr = err.Error()
		a.tkMu.Unlock()
		a.emit()
		return err
	}
	seen := a.tkSeen[owner]
	for i := range list {
		t := &list[i]
		t.Unread = t.Status == xboard.TicketStatusOpen &&
			t.ReplyStatus == xboard.TicketReplyReplied &&
			t.UpdatedAt > seen[t.ID]
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].UpdatedAt != list[j].UpdatedAt {
			return list[i].UpdatedAt > list[j].UpdatedAt
		}
		return list[i].ID > list[j].ID
	})
	changed := a.tkErr != "" || !a.tkLoaded || !ticketsEqual(a.tkTickets, list)
	a.tkTickets = list
	a.tkLoaded = true
	a.tkErr = ""
	a.tkMu.Unlock()
	if changed {
		a.emit()
	}
	return nil
}

func ticketsEqual(a, b []xboard.Ticket) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ticketMarkSeen records that the user has seen id at updatedAt, clearing
// its unread state. It also updates the current list so the badge goes
// away at once.
func (a *App) ticketMarkSeen(session context.Context, owner string, id int, updatedAt int64) {
	if id <= 0 {
		return
	}
	a.tkMu.Lock()
	acct, ok := a.xboardAccount()
	if session.Err() != nil || !ok || ticketOwner(acct) != owner {
		a.tkMu.Unlock()
		return
	}
	a.ticketLoadSeenLocked()
	seen := a.tkSeen[owner]
	if seen == nil {
		seen = map[int]int64{}
		a.tkSeen[owner] = seen
	}
	changed := false
	if updatedAt > 0 && updatedAt > seen[id] {
		seen[id] = updatedAt
		changed = true
	}
	if len(seen) > ticketSeenLimit {
		// Keep the newest markers; ticket IDs grow over time.
		ids := make([]int, 0, len(seen))
		for tid := range seen {
			ids = append(ids, tid)
		}
		sort.Ints(ids)
		for _, tid := range ids[:len(ids)-ticketSeenLimit] {
			delete(seen, tid)
		}
		changed = true
	}
	if changed {
		a.ticketSaveSeenLocked()
	}
	cleared := false
	for i := range a.tkTickets {
		if a.tkTickets[i].ID == id && a.tkTickets[i].Unread {
			a.tkTickets[i].Unread = false
			cleared = true
		}
	}
	a.tkMu.Unlock()
	if changed || cleared {
		a.emit()
	}
}

// TicketDetail reads a ticket's messages and marks it read: opening it is
// how the user sees an administrator's reply.
func (a *App) TicketDetail(ctx context.Context, id int) (xboard.Ticket, []xboard.TicketMessage, error) {
	session := a.xboardSessionContext()
	var owner string
	var ticket xboard.Ticket
	var messages []xboard.TicketMessage
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		if session.Err() != nil {
			return context.Canceled
		}
		owner = ticketOwner(acct)
		t, m, ferr := xboard.FetchTicket(ctx, a.http, acct.PanelURL, acct.Token, id)
		if ferr != nil {
			return ferr
		}
		ticket, messages = t, m
		return nil
	})
	if err != nil {
		return xboard.Ticket{}, nil, err
	}
	updated := ticket.UpdatedAt
	for _, m := range messages {
		if m.UpdatedAt > updated {
			updated = m.UpdatedAt
		}
		if m.CreatedAt > updated {
			updated = m.CreatedAt
		}
	}
	ticket.Unread = false
	a.ticketMarkSeen(session, owner, id, updated)
	if session.Err() != nil {
		return xboard.Ticket{}, nil, context.Canceled
	}
	return ticket, messages, nil
}

// RefreshTickets is the 工单 page's manual refresh.
func (a *App) RefreshTickets(ctx context.Context) error {
	return a.ticketRefresh(ctx)
}

// TicketImage is one image chosen from this computer, before it is uploaded
// to the panel.
type TicketImage struct {
	Name string
	Data []byte
}

// PickTicketImages asks for up to five images for a ticket or a reply. The
// panel takes JPG, PNG, GIF and WebP images of at most 2MB each.
func (a *App) PickTicketImages(ctx context.Context) ([]TicketImage, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: mygo.CallerWindow(ctx), Title: i18n.T("添加图片", "Add images"), Multiple: true,
		Filters: []mygo.FileFilter{{
			Name:       i18n.T("图片", "Images"),
			Extensions: []string{"png", "jpg", "jpeg", "gif", "webp"},
			MIMETypes:  []string{"image/*"},
		}},
	})
	if err != nil || len(paths) == 0 {
		return nil, err
	}
	if len(paths) > xboard.TicketImageLimit {
		return nil, fmt.Errorf(i18n.T("每张工单或回复最多添加 %d 张图片", "A ticket or reply can have at most %d images"), xboard.TicketImageLimit)
	}
	out := make([]TicketImage, 0, len(paths))
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if info.Size() > xboard.TicketImageMaxBytes {
			return nil, errors.New(i18n.T("单张图片不能超过 2MB，请压缩后上传", "Each image must be 2MB or smaller"))
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if err := xboard.CheckTicketImage(data); err != nil {
			return nil, err
		}
		out = append(out, TicketImage{Name: filepath.Base(path), Data: data})
	}
	return out, nil
}

// TicketUploadImage uploads one image to the panel and returns the address
// to attach to a ticket or reply.
func (a *App) TicketUploadImage(ctx context.Context, name string, data []byte) (string, error) {
	if err := xboard.CheckTicketImage(data); err != nil {
		return "", err
	}
	var url string
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		got, err := xboard.UploadTicketImage(ctx, a.http, acct.PanelURL, acct.Token, name, data)
		if err != nil {
			return err
		}
		url = got
		return nil
	})
	if err != nil {
		return "", err
	}
	return url, nil
}

// TicketImage downloads an image attached to a ticket.
func (a *App) TicketImage(ctx context.Context, ref string) ([]byte, error) {
	var data []byte
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		got, err := xboard.FetchTicketImage(ctx, a.http, acct.PanelURL, acct.Token, ref)
		if err != nil {
			return err
		}
		data = got
		return nil
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// TicketCreate opens a ticket on the panel. Level is 0 low, 1 medium, 2 high.
func (a *App) TicketCreate(ctx context.Context, subject string, level int, message string, images ...string) error {
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		return xboard.CreateTicket(ctx, a.http, acct.PanelURL, acct.Token, subject, level, message, images...)
	})
	if err != nil {
		return err
	}
	_ = a.ticketRefresh(ctx)
	return nil
}

// TicketReply adds a message from the user to an open ticket.
func (a *App) TicketReply(ctx context.Context, id int, message string, images ...string) error {
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		return xboard.ReplyTicket(ctx, a.http, acct.PanelURL, acct.Token, id, message, images...)
	})
	if err != nil {
		return err
	}
	_ = a.ticketRefresh(ctx)
	return nil
}

// TicketClose closes a ticket.
func (a *App) TicketClose(ctx context.Context, id int) error {
	err := a.ticketCall(ctx, func(acct xboard.Account) error {
		return xboard.CloseTicket(ctx, a.http, acct.PanelURL, acct.Token, id)
	})
	if err != nil {
		return err
	}
	_ = a.ticketRefresh(ctx)
	return nil
}

// ticketViews copies the current tickets for a Snapshot.
func (a *App) ticketViews() []TicketView {
	a.tkMu.Lock()
	defer a.tkMu.Unlock()
	out := make([]TicketView, 0, len(a.tkTickets))
	for _, t := range a.tkTickets {
		out = append(out, TicketView{
			ID:          t.ID,
			Level:       t.Level,
			ReplyStatus: t.ReplyStatus,
			Status:      t.Status,
			Subject:     t.Subject,
			CreatedAt:   t.CreatedAt,
			UpdatedAt:   t.UpdatedAt,
			Unread:      t.Unread,
		})
	}
	return out
}

func (a *App) ticketUnreadCount() int {
	a.tkMu.Lock()
	defer a.tkMu.Unlock()
	n := 0
	for _, t := range a.tkTickets {
		if t.Unread {
			n++
		}
	}
	return n
}

func (a *App) ticketStatus() (loaded bool, errText string) {
	a.tkMu.Lock()
	defer a.tkMu.Unlock()
	return a.tkLoaded, a.tkErr
}

// TicketLevelName is the panel's three ticket levels.
func TicketLevelName(level int) string {
	switch level {
	case 1:
		return i18n.T("中", "Medium")
	case 2:
		return i18n.T("高", "High")
	default:
		return i18n.T("低", "Low")
	}
}

// ticketTime formats a panel timestamp (Unix seconds) as local time.
func ticketTime(sec int64) string {
	if sec <= 0 {
		return ""
	}
	t := time.Unix(sec, 0)
	now := time.Now()
	if t.Year() == now.Year() {
		return t.Format("01-02 15:04")
	}
	return t.Format("2006-01-02 15:04")
}

// ticketMessageTime is ticketTime for a message: today's messages just show
// the clock, older ones the date.
func ticketMessageTime(sec int64) string {
	if sec <= 0 {
		return ""
	}
	t := time.Unix(sec, 0)
	if t.Format("20060102") == time.Now().Format("20060102") {
		return t.Format("15:04")
	}
	return t.Format("2006-01-02 15:04")
}
