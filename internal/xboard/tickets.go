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
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/oboo/moho/internal/i18n"
)

const (
	// TicketStatusOpen and TicketStatusClosed are the panel's ticket status values.
	TicketStatusOpen   = 0
	TicketStatusClosed = 1
	// TicketReplyWaiting and TicketReplyReplied are the panel's reply_status values.
	TicketReplyWaiting = 0
	TicketReplyReplied = 1

	// TicketImageLimit and TicketImageMaxBytes are the panel's limits for
	// images attached to a ticket or a reply.
	TicketImageLimit    = 5
	TicketImageMaxBytes = 2 << 20
	ticketImageReadMax  = 8 << 20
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
	ID        int      `json:"id"`
	TicketID  int      `json:"ticket_id"`
	IsMe      bool     `json:"is_me"`
	Message   string   `json:"message"`
	Images    []string `json:"images,omitempty"`
	CreatedAt int64    `json:"created_at"`
	UpdatedAt int64    `json:"updated_at"`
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
func CreateTicket(ctx context.Context, client *http.Client, panel, token, subject string, level int, message string, images ...string) error {
	base, err := ticketBase(panel, token)
	if err != nil {
		return err
	}
	subject = strings.TrimSpace(subject)
	message = strings.TrimSpace(message)
	images, err = ticketImages(images)
	if err != nil {
		return err
	}
	if subject == "" {
		return errors.New(i18n.T("请填写工单主题", "Enter a subject"))
	}
	if level < 0 || level > 2 {
		return errors.New(i18n.T("工单等级无效", "The ticket level is not valid"))
	}
	if message == "" && len(images) == 0 {
		return errors.New(i18n.T("请填写工单内容或添加图片", "Enter a message or add an image"))
	}
	payload := map[string]any{
		"subject": subject,
		"level":   strconv.Itoa(level),
		"message": message,
	}
	if len(images) > 0 {
		payload["images"] = images
	}
	return postTicket(ctx, client, base+"/api/v1/user/ticket/save", token, payload)
}

// ReplyTicket adds a message from the signed-in user to an open ticket.
func ReplyTicket(ctx context.Context, client *http.Client, panel, token string, id int, message string, images ...string) error {
	base, err := ticketBase(panel, token)
	if err != nil {
		return err
	}
	message = strings.TrimSpace(message)
	images, err = ticketImages(images)
	if err != nil {
		return err
	}
	if id <= 0 {
		return errors.New(i18n.T("工单编号无效", "The ticket number is not valid"))
	}
	if message == "" && len(images) == 0 {
		return errors.New(i18n.T("请填写回复内容或添加图片", "Enter a reply or add an image"))
	}
	payload := map[string]any{
		"id":      id,
		"message": message,
	}
	if len(images) > 0 {
		payload["images"] = images
	}
	return postTicket(ctx, client, base+"/api/v1/user/ticket/reply", token, payload)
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

// ticketImages trims the uploaded image addresses and enforces the panel's
// limit of five images per ticket or reply.
func ticketImages(images []string) ([]string, error) {
	out := make([]string, 0, len(images))
	for _, raw := range images {
		if s := strings.TrimSpace(raw); s != "" {
			out = append(out, s)
		}
	}
	if len(out) > TicketImageLimit {
		return nil, fmt.Errorf(i18n.T("每张工单或回复最多添加 %d 张图片", "A ticket or reply can have at most %d images"), TicketImageLimit)
	}
	return out, nil
}

// TicketImageMIME reports the media type of an image the panel accepts:
// JPEG, PNG, GIF or WebP. It returns "" for anything else.
func TicketImageMIME(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	switch ct := http.DetectContentType(data); ct {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return ct
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	return ""
}

// CheckTicketImage reports whether data is an image the panel accepts and
// whether it fits within the 2MB limit.
func CheckTicketImage(data []byte) error {
	_, err := validateTicketImage(data)
	return err
}

func validateTicketImage(data []byte) (string, error) {
	if len(data) == 0 {
		return "", errors.New(i18n.T("图片内容为空", "The image is empty"))
	}
	if len(data) > TicketImageMaxBytes {
		return "", errors.New(i18n.T("单张图片不能超过 2MB，请压缩后上传", "Each image must be 2MB or smaller"))
	}
	mime := TicketImageMIME(data)
	if mime == "" {
		return "", errors.New(i18n.T("仅支持 JPG、PNG、GIF、WebP 图片", "Only JPG, PNG, GIF and WebP images are supported"))
	}
	return mime, nil
}

func ticketImageFilename(name, mime string) string {
	name = strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	name = filepath.Base(name)
	name = strings.NewReplacer("\r", "", "\n", "", "\"", "", "\\", "").Replace(name)
	if name == "" || name == "." || name == "/" {
		ext := ".png"
		switch mime {
		case "image/jpeg":
			ext = ".jpg"
		case "image/gif":
			ext = ".gif"
		case "image/webp":
			ext = ".webp"
		}
		name = "ticket-image" + ext
	}
	return name
}

// UploadTicketImage uploads one image to the panel and returns the address
// its ticket or reply should carry in images.
func UploadTicketImage(ctx context.Context, client *http.Client, panel, token, name string, data []byte) (string, error) {
	base, err := ticketBase(panel, token)
	if err != nil {
		return "", err
	}
	mime, err := validateTicketImage(data)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, ticketImageFilename(name, mime)))
	h.Set("Content-Type", mime)
	part, err := mw.CreatePart(h)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	env, status, err := call(ctx, client, http.MethodPost, base+"/api/v1/user/ticket/upload", token, &buf, mw.FormDataContentType())
	if err != nil {
		return "", err
	}
	if err := ticketResult(env, status); err != nil {
		return "", err
	}
	raw := bytes.TrimSpace(env.Data)
	var out struct {
		URL string `json:"url"`
	}
	if len(raw) > 0 && raw[0] == '{' {
		if err := json.Unmarshal(raw, &out); err != nil {
			return "", errors.New(i18n.T("Xboard 面板返回了无法识别的图片数据", "The Xboard panel returned an image response that could not be read"))
		}
	} else if len(raw) > 0 {
		var direct string
		if json.Unmarshal(raw, &direct) == nil {
			out.URL = direct
		}
	}
	url := strings.TrimSpace(out.URL)
	if url == "" {
		return "", errors.New(i18n.T("Xboard 面板没有返回图片地址", "The Xboard panel did not return an image address"))
	}
	return url, nil
}

// ticketImageURL resolves an image address from the panel. Only addresses
// on the panel's own origin are allowed, so the bearer token is never sent
// to another host.
func ticketImageURL(panel, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", errors.New(i18n.T("图片地址为空", "The image address is empty"))
	}
	base, err := NormalizePanel(panel)
	if err != nil {
		return "", err
	}
	bu, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	ru, err := url.Parse(ref)
	if err != nil {
		return "", errors.New(i18n.T("图片地址无效", "The image address is not valid"))
	}
	ru = bu.ResolveReference(ru)
	scheme := strings.ToLower(ru.Scheme)
	if (scheme != "http" && scheme != "https") || !strings.EqualFold(ru.Hostname(), bu.Hostname()) || effectivePort(ru) != effectivePort(bu) {
		return "", errors.New(i18n.T("图片地址不属于当前面板", "The image address is not on the current panel"))
	}
	return ru.String(), nil
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

// FetchTicketImage downloads an image attached to a ticket. The panel
// requires the account's bearer token for its uploaded files too.
func FetchTicketImage(ctx context.Context, client *http.Client, panel, token, ref string) ([]byte, error) {
	endpoint, err := ticketImageURL(panel, ref)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(token) == "" {
		return nil, &AuthError{}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "image/jpeg, image/png, image/gif, image/webp, image/*;q=0.8")
	req.Header.Set("User-Agent", "大水牛Pro")
	if AppSecret != "" {
		req.Header.Set(AppSecretHeader, AppSecret)
	}
	bearer := strings.TrimSpace(token)
	if !strings.HasPrefix(strings.ToLower(bearer), "bearer ") {
		bearer = "Bearer " + bearer
	}
	req.Header.Set("Authorization", bearer)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf(i18n.T("无法读取工单图片：%w", "Cannot load the ticket image: %w"), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		var env envelope
		_ = json.Unmarshal(raw, &env)
		msg := messageFrom(env)
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, &AuthError{Message: msg}
		}
		if msg != "" {
			return nil, errors.New(msg)
		}
		if resp.StatusCode == http.StatusNotFound {
			return nil, errors.New(i18n.T("图片不存在或已失效", "The image does not exist or has expired"))
		}
		return nil, fmt.Errorf(i18n.T("Xboard 面板返回错误（HTTP %d）", "The Xboard panel answered with an error (HTTP %d)"), resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, ticketImageReadMax+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New(i18n.T("图片内容为空", "The image is empty"))
	}
	if len(data) > ticketImageReadMax {
		return nil, errors.New(i18n.T("图片文件过大", "The image file is too large"))
	}
	return data, nil
}
