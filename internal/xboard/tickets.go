package xboard

// The Xboard ticket API: the user's tickets, their messages, and opening,
// replying to and closing them. The panel keeps tickets per account; a
// ticket is unread here when the panel says an administrator replied
// (`reply_status` 1) and 大水牛Pro has not shown it yet.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/oboo/moho/internal/i18n"
)

const (
	// TicketStatusOpen and TicketStatusClosed are the panel's ticket status values.
	TicketStatusOpen   = 0
	TicketStatusClosed = 1
	// TicketReplyWaiting and TicketReplyReplied are the panel's reply_status values.
	TicketReplyWaiting = 0
	TicketReplyReplied = 1
)

// Ticket is one support ticket as the panel's user API lists it. Unread is
// local to 大水牛Pro (the panel has no per-device read state).
type Ticket struct {
	ID          int    `json:"id"`
	Level       int    `json:"level"`
	ReplyStatus int    `json:"reply_status"` // 0 waiting, 1 replied by an admin
	Status      int    `json:"status"`       // 0 open, 1 closed
	Subject     string `json:"subject"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
	Unread      bool   `json:"unread,omitempty"`
}

// TicketMessage is one message in a ticket. IsMe is true when the signed-in
// user wrote it; false means the panel's staff did.
type TicketMessage struct {
	ID        int    `json:"id"`
	TicketID  int    `json:"ticket_id"`
	IsMe      bool   `json:"is_me"`
	Message   string `json:"message"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// AuthError is the panel refusing the API token. The client signs in again
// once when it sees one.
type AuthError struct{ Message string }

func (e *AuthError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return i18n.T("登录已失效，请重新登录", "The sign-in has expired; sign in again")
}

// IsAuthError reports whether err says the bearer token was refused.
func IsAuthError(err error) bool {
	var a *AuthError
	return errors.As(err, &a)
}

func ticketResult(env envelope, status int) error {
	if status < http.StatusBadRequest && (env.Status == "" || strings.EqualFold(env.Status, "success")) {
		return nil
	}
	msg := messageFrom(env)
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return &AuthError{Message: msg}
	}
	if msg != "" {
		return errors.New(msg)
	}
	return fmt.Errorf(i18n.T("Xboard 面板返回错误（HTTP %d）", "The Xboard panel answered with an error (HTTP %d)"), status)
}

func ticketBase(panel, token string) (string, error) {
	base, err := NormalizePanel(panel)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(token) == "" {
		return "", &AuthError{}
	}
	return base, nil
}

// FetchTickets lists the account's tickets, newest first, as the panel
// returns them. Messages are not included in the list.
func FetchTickets(ctx context.Context, client *http.Client, panel, token string) ([]Ticket, error) {
	base, err := ticketBase(panel, token)
	if err != nil {
		return nil, err
	}
	env, status, err := call(ctx, client, http.MethodGet, base+"/api/v1/user/ticket/fetch", token, nil, "")
	if err != nil {
		return nil, err
	}
	if err := ticketResult(env, status); err != nil {
		return nil, err
	}
	raw := bytes.TrimSpace(env.Data)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return []Ticket{}, nil
	}
	// Some panels wrap the collection ({data:[...]}); others return the
	// paginator or a plain array. Accept all three.
	var wrapped struct {
		Data []Ticket `json:"data"`
	}
	if raw[0] == '{' {
		if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.Data != nil {
			return wrapped.Data, nil
		}
	}
	var list []Ticket
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, errors.New(i18n.T("Xboard 面板返回了无法识别的工单数据", "The Xboard panel returned ticket data that could not be read"))
	}
	return list, nil
}

// FetchTicket reads one ticket and its messages.
func FetchTicket(ctx context.Context, client *http.Client, panel, token string, id int) (Ticket, []TicketMessage, error) {
	base, err := ticketBase(panel, token)
	if err != nil {
		return Ticket{}, nil, err
	}
	if id <= 0 {
		return Ticket{}, nil, errors.New(i18n.T("工单编号无效", "The ticket number is not valid"))
	}
	env, status, err := call(ctx, client, http.MethodGet, base+"/api/v1/user/ticket/fetch?id="+strconv.Itoa(id), token, nil, "")
	if err != nil {
		return Ticket{}, nil, err
	}
	if err := ticketResult(env, status); err != nil {
		return Ticket{}, nil, err
	}
	raw := bytes.TrimSpace(env.Data)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return Ticket{}, nil, errors.New(i18n.T("工单不存在", "The ticket does not exist"))
	}
	var detail struct {
		Ticket
		Messages []TicketMessage `json:"message"`
	}
	if err := json.Unmarshal(raw, &detail); err != nil {
		return Ticket{}, nil, errors.New(i18n.T("Xboard 面板返回了无法识别的工单数据", "The Xboard panel returned ticket data that could not be read"))
	}
	return detail.Ticket, detail.Messages, nil
}

// postTicket posts a JSON body to a ticket endpoint.
func postTicket(ctx context.Context, client *http.Client, endpoint, token string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	env, status, err := call(ctx, client, http.MethodPost, endpoint, token, bytes.NewReader(b), "application/json")
	if err != nil {
		return err
	}
	return ticketResult(env, status)
}

// CreateTicket opens a ticket. The panel allows one open ticket per account;
// its error when one exists is passed through.
func CreateTicket(ctx context.Context, client *http.Client, panel, token, subject string, level int, message string) error {
	base, err := ticketBase(panel, token)
	if err != nil {
		return err
	}
	subject = strings.TrimSpace(subject)
	message = strings.TrimSpace(message)
	if subject == "" {
		return errors.New(i18n.T("请填写工单主题", "Enter a subject"))
	}
	if level < 0 || level > 2 {
		return errors.New(i18n.T("工单等级无效", "The ticket level is not valid"))
	}
	if message == "" {
		return errors.New(i18n.T("请填写工单内容", "Enter a message"))
	}
	return postTicket(ctx, client, base+"/api/v1/user/ticket/save", token, map[string]any{
		"subject": subject,
		"level":   strconv.Itoa(level),
		"message": message,
	})
}

// ReplyTicket adds a message from the signed-in user to an open ticket.
func ReplyTicket(ctx context.Context, client *http.Client, panel, token string, id int, message string) error {
	base, err := ticketBase(panel, token)
	if err != nil {
		return err
	}
	message = strings.TrimSpace(message)
	if id <= 0 {
		return errors.New(i18n.T("工单编号无效", "The ticket number is not valid"))
	}
	if message == "" {
		return errors.New(i18n.T("请填写回复内容", "Enter a reply"))
	}
	return postTicket(ctx, client, base+"/api/v1/user/ticket/reply", token, map[string]any{
		"id":      id,
		"message": message,
	})
}

// CloseTicket closes a ticket.
func CloseTicket(ctx context.Context, client *http.Client, panel, token string, id int) error {
	base, err := ticketBase(panel, token)
	if err != nil {
		return err
	}
	if id <= 0 {
		return errors.New(i18n.T("工单编号无效", "The ticket number is not valid"))
	}
	return postTicket(ctx, client, base+"/api/v1/user/ticket/close", token, map[string]any{
		"id": id,
	})
}
