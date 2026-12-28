// Package xboard signs in to an Xboard panel's user API and turns the
// account into a subscription link 大水牛Pro can use as a provider.
package xboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oboo/moho/internal/i18n"
)

// Xboard panels can require an app-specific header on every API and
// subscription request. The default is the key of the panel this build
// ships with.
const AppSecretHeader = "X-App-Secret"

// AppSecret is sent as AppSecretHeader, empty to send none. Override at
// build time with -X github.com/oboo/moho/internal/xboard.AppSecret=...
var AppSecret = "885717token"

// SubscriptionHeaders are the headers a subscription download needs for
// panels that ask for the app secret.
func SubscriptionHeaders() map[string]string {
	if AppSecret == "" {
		return nil
	}
	return map[string]string{AppSecretHeader: AppSecret}
}

// ErrAuth marks that the panel rejected the stored bearer token, so the
// account loop should sign in again when a password is kept.
var ErrAuth = errors.New("xboard authentication rejected")

// AccountInfo is the part of an Xboard account the home card shows: the
// account name, traffic used and allowed, and when its traffic resets and
// its subscription ends. All sizes are bytes; both times are unix seconds.
type AccountInfo struct {
	Username       string    `json:"username,omitempty"`
	Upload         int64     `json:"upload,omitempty"`
	Download       int64     `json:"download,omitempty"`
	TransferEnable int64     `json:"transfer_enable,omitempty"`
	ExpiredAt      int64     `json:"expired_at,omitempty"`
	NextResetAt    int64     `json:"next_reset_at,omitempty"`
	UpdatedAt      time.Time `json:"updated_at,omitempty"`
}

// Used is the traffic counted against the plan, upload and download together.
func (i AccountInfo) Used() int64 { return i.Upload + i.Download }

// Account is the active session. Password is only used in memory.
type Account struct {
	PanelURL     string       `json:"panel_url"`
	Email        string       `json:"email"`
	Password     string       `json:"-"`
	Token        string       `json:"token,omitempty"`
	SubscribeURL string       `json:"subscribe_url,omitempty"`
	ProviderID   string       `json:"provider_id,omitempty"`
	UpdatedAt    time.Time    `json:"updated_at,omitempty"`
	Info         *AccountInfo `json:"info,omitempty"`
}

// NormalizePanel turns what was typed as a panel address into its base URL:
// https:// when no scheme is given, no trailing slash, no query or fragment.
func NormalizePanel(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New(i18n.T("请填写 Xboard 面板地址", "Enter the Xboard panel address"))
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", errors.New(i18n.T("Xboard 面板地址无效", "The Xboard panel address is not valid"))
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New(i18n.T("Xboard 面板地址必须以 http:// 或 https:// 开头", "The Xboard panel address must start with http:// or https://"))
	}
	u.RawQuery, u.Fragment = "", ""
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return strings.TrimRight(u.String(), "/"), nil
}

// retryableNetworkError reports whether err is a network failure that can go
// away on a fresh connection: a carrier closing the first TLS connection, a
// dead keep-alive, a handshake or dial that timed out on a flaky mobile link.
func retryableNetworkError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection reset by peer") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "use of closed network connection") ||
		strings.Contains(msg, "tls handshake timeout") ||
		strings.Contains(msg, "i/o timeout")
}

// Login signs in and returns the API token (Sanctum bearer token).
func Login(ctx context.Context, client *http.Client, panel, email, password string) (string, error) {
	base, err := NormalizePanel(panel)
	if err != nil {
		return "", err
	}
	email = strings.TrimSpace(email)
	if email == "" {
		return "", errors.New(i18n.T("请填写账号", "Enter your account"))
	}
	if password == "" {
		return "", errors.New(i18n.T("请填写密码", "Enter your password"))
	}
	body, err := json.Marshal(map[string]string{"email": email, "password": password})
	if err != nil {
		return "", err
	}
	var env envelope
	var status int
	for attempt := 0; ; attempt++ {
		env, status, err = call(ctx, client, http.MethodPost, base+"/api/v1/passport/auth/login", "", bytes.NewReader(body), "application/json")
		if err == nil || attempt > 0 || !retryableNetworkError(err) || ctx.Err() != nil {
			break
		}
		// A dropped keep-alive, a carrier closing the first TLS connection
		// (EOF) or a TLS handshake that stalls on a cellular link (timeout)
		// can succeed on a fresh connection. One fresh attempt is safe for
		// login and recovers without asking the user to tap again.
	}
	if err != nil {
		return "", err
	}
	if status >= 400 {
		return "", apiError(env, status)
	}
	token := tokenFrom(env.Data)
	if token == "" {
		token = strings.TrimSpace(env.Token)
	}
	if token == "" {
		if msg := messageFrom(env); msg != "" {
			return "", errors.New(msg)
		}
		return "", errors.New(i18n.T("登录失败：面板没有返回登录凭据", "Sign-in failed: the panel returned no token"))
	}
	return token, nil
}

// SubscribeURL asks the panel for the account's subscription link. Some
// panels expose it on v1, newer ones on v2; both are tried.
func SubscribeURL(ctx context.Context, client *http.Client, panel, token string) (string, error) {
	sub, _, err := FetchSubscription(ctx, client, panel, token)
	return sub, err
}

// FetchSubscription fetches the subscription link and the account details that the
// same getSubscribe answer carries. When a panel sends no account fields
// the details stay nil, so older panels and fixtures keep working.
func FetchSubscription(ctx context.Context, client *http.Client, panel, token string) (string, *AccountInfo, error) {
	base, err := NormalizePanel(panel)
	if err != nil {
		return "", nil, err
	}
	if token == "" {
		return "", nil, errors.New(i18n.T("登录已失效，请重新登录", "The sign-in has expired; sign in again"))
	}
	var lastErr error
	for _, endpoint := range []string{base + "/api/v1/user/getSubscribe", base + "/api/v2/user/getSubscribe"} {
		env, status, err := call(ctx, client, http.MethodGet, endpoint, token, nil, "")
		if err != nil {
			var bad unrecognisedResponseError
			if errors.As(err, &bad) {
				if lastErr == nil {
					lastErr = err
				}
				continue
			}
			return "", nil, err
		}
		if status >= 400 {
			err := apiError(env, status)
			if status == http.StatusUnauthorized || status == http.StatusForbidden {
				return "", nil, fmt.Errorf("%w: %v", ErrAuth, err)
			}
			// A missing route is what triggers the next endpoint; a more
			// useful error from an earlier endpoint is kept instead.
			if lastErr == nil || status != http.StatusNotFound {
				lastErr = err
			}
			continue
		}
		info := accountInfoFrom(env.Data)
		if sub := subscribeFrom(env.Data); sub != "" {
			resolved, err := resolve(base, sub)
			if err != nil {
				return "", nil, err
			}
			if info != nil {
				info.UpdatedAt = time.Now()
			}
			return resolved, info, nil
		}
		if msg := messageFrom(env); msg != "" {
			lastErr = errors.New(msg)
		}
	}
	if lastErr == nil {
		lastErr = errors.New(i18n.T("面板没有返回订阅地址", "The panel returned no subscription link"))
	}
	return "", nil, lastErr
}

// FetchAccountInfo reads the account details from getSubscribe without
// changing the subscription link.
func FetchAccountInfo(ctx context.Context, client *http.Client, panel, token string) (*AccountInfo, error) {
	base, err := NormalizePanel(panel)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, errors.New(i18n.T("登录已失效，请重新登录", "The sign-in has expired; sign in again"))
	}
	var lastErr error
	for _, endpoint := range []string{base + "/api/v1/user/getSubscribe", base + "/api/v2/user/getSubscribe"} {
		env, status, err := call(ctx, client, http.MethodGet, endpoint, token, nil, "")
		if err != nil {
			var bad unrecognisedResponseError
			if errors.As(err, &bad) {
				if lastErr == nil {
					lastErr = err
				}
				continue
			}
			return nil, err
		}
		if status >= 400 {
			err := apiError(env, status)
			if status == http.StatusUnauthorized || status == http.StatusForbidden {
				return nil, fmt.Errorf("%w: %v", ErrAuth, err)
			}
			if lastErr == nil || status != http.StatusNotFound {
				lastErr = err
			}
			continue
		}
		if info := accountInfoFrom(env.Data); info != nil {
			info.UpdatedAt = time.Now()
			return info, nil
		}
		if msg := messageFrom(env); msg != "" {
			lastErr = errors.New(msg)
		}
	}
	if lastErr == nil {
		lastErr = errors.New(i18n.T("面板没有返回账号信息", "The panel returned no account details"))
	}
	return nil, lastErr
}

// SignIn logs in and then fetches the subscription link, returning the
// account fields filled in (without the provider id or timestamps).
func SignIn(ctx context.Context, client *http.Client, panel, email, password string) (Account, error) {
	base, err := NormalizePanel(panel)
	if err != nil {
		return Account{}, err
	}
	token, err := Login(ctx, client, base, email, password)
	if err != nil {
		return Account{}, err
	}
	sub, info, err := FetchSubscription(ctx, client, base, token)
	if err != nil {
		return Account{}, err
	}
	email = strings.TrimSpace(email)
	if info != nil && info.Username == "" {
		info.Username = email
	}
	return Account{PanelURL: base, Email: email, Password: password, Token: token, SubscribeURL: sub, Info: info}, nil
}

// unrecognisedResponseError marks a 2xx answer that was not JSON (for
// example an HTML error page from a proxy). Route-aware callers may try the
// next API version; other callers still see the user-facing message.
type unrecognisedResponseError struct{}

func (unrecognisedResponseError) Error() string {
	return i18n.T("Xboard 面板返回了无法识别的内容，请检查面板地址", "The Xboard panel returned something unrecognised; check the panel address")
}

type envelope struct {
	Status string          `json:"status,omitempty"`
	Data   json.RawMessage `json:"data"`
	// Type is checkout's top-level payment instruction type (-1, 0 or 1).
	Type    *int            `json:"type,omitempty"`
	Token   string          `json:"token"`
	Message string          `json:"message"`
	Msg     string          `json:"msg"`
	Errors  json.RawMessage `json:"errors"`
}

func call(ctx context.Context, client *http.Client, method, endpoint, bearer string, body io.Reader, contentType string) (envelope, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return envelope{}, 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "大水牛Pro")
	if AppSecret != "" {
		req.Header.Set(AppSecretHeader, AppSecret)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if bearer = strings.TrimSpace(bearer); bearer != "" {
		if !strings.HasPrefix(strings.ToLower(bearer), "bearer ") {
			bearer = "Bearer " + bearer
		}
		req.Header.Set("Authorization", bearer)
	}
	resp, err := client.Do(req)
	if err != nil && method == http.MethodGet && ctx.Err() == nil && retryableNetworkError(err) {
		// A GET is safe to repeat. Mobile networks drop the first TLS
		// connection or stall a handshake; one fresh request recovers the
		// current call instead of waiting for the next poll.
		if again, rerr := http.NewRequestWithContext(ctx, method, endpoint, body); rerr == nil {
			again.Header = req.Header.Clone()
			resp, err = client.Do(again)
		}
	}
	if err != nil {
		return envelope{}, 0, fmt.Errorf(i18n.T("无法连接 Xboard 面板：%w", "Cannot reach the Xboard panel: %w"), err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return envelope{}, resp.StatusCode, err
	}
	var env envelope
	if len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &env); err != nil {
			if resp.StatusCode >= 400 {
				// Let callers handle route and auth status even for HTML errors.
				return envelope{}, resp.StatusCode, nil
			}
			return envelope{}, resp.StatusCode, unrecognisedResponseError{}
		}
	}
	return env, resp.StatusCode, nil
}

// tokenFrom reads data.token or, on older panels, data.auth_data, and
// accepts data itself being the token string.
func tokenFrom(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	// Xboard returns both: token is the subscription token (not an API
	// credential), auth_data is the Sanctum bearer token. Prefer auth_data
	// whenever the panel sends it, and only fall back to token on older
	// panels that put the API credential there.
	for _, k := range []string{"auth_data", "access_token", "token"} {
		if v := rawString(m, k); v != "" {
			return v
		}
	}
	return ""
}

func subscribeFrom(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"subscribe_url", "subscribeUrl", "subscribe_link", "link", "url"} {
		// Unmarshal, don't trim quotes: PHP's json_encode escapes "/" as
		// "\/", and a URL kept that way has no host to download from.
		if v := rawString(m, k); v != "" {
			return v
		}
	}
	return ""
}

// accountInfoFrom reads the account fields of a getSubscribe data object.
// It returns nil when the answer has none, such as the minimal answers old
// panels and tests send.
func accountInfoFrom(raw json.RawMessage) *AccountInfo {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil
	}
	email := rawFirstString(m, "username", "name", "email")
	u, hasU := rawInt64(m, "u")
	d, hasD := rawInt64(m, "d")
	total, hasTotal := rawInt64(m, "transfer_enable")
	expired, hasExpired := rawInt64(m, "expired_at")
	reset, hasReset := rawInt64(m, "next_reset_at")
	if !hasU && !hasD && !hasTotal && !hasExpired && !hasReset && email == "" {
		return nil
	}
	return &AccountInfo{
		Username:       email,
		Upload:         u,
		Download:       d,
		TransferEnable: total,
		ExpiredAt:      expired,
		NextResetAt:    reset,
	}
}

func rawFirstString(m map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		if s := rawString(m, k); s != "" {
			return s
		}
	}
	return ""
}

// rawInt64 accepts a JSON number, a numeric string, or null (absent).
func rawInt64(m map[string]json.RawMessage, key string) (int64, bool) {
	raw, ok := m[key]
	if !ok {
		return 0, false
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return 0, false
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n, true
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		return int64(f), true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			return 0, false
		}
		if v, err := strconv.ParseInt(s, 10, 64); err == nil {
			return v, true
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return int64(f), true
		}
	}
	return 0, false
}

// rawString reads one JSON string field without the quotes and escapes
// json.Unmarshal leaves alone.
func rawString(m map[string]json.RawMessage, key string) string {
	var s string
	if json.Unmarshal(m[key], &s) != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

func messageFrom(env envelope) string {
	if m := strings.TrimSpace(env.Message); m != "" {
		return m
	}
	if m := strings.TrimSpace(env.Msg); m != "" {
		return m
	}
	if len(env.Errors) > 0 {
		var obj map[string][]string
		if json.Unmarshal(env.Errors, &obj) == nil {
			for _, v := range obj {
				if len(v) > 0 && strings.TrimSpace(v[0]) != "" {
					return strings.TrimSpace(v[0])
				}
			}
		}
		var s string
		if json.Unmarshal(env.Errors, &s) == nil && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	if len(env.Data) > 0 {
		var m map[string]json.RawMessage
		if json.Unmarshal(env.Data, &m) == nil {
			for _, k := range []string{"message", "msg", "error"} {
				var s string
				if json.Unmarshal(m[k], &s) == nil && strings.TrimSpace(s) != "" {
					return strings.TrimSpace(s)
				}
			}
		}
	}
	return ""
}

func apiError(env envelope, status int) error {
	if m := messageFrom(env); m != "" {
		return errors.New(m)
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return errors.New(i18n.T("账号或密码错误，或账号已被停用", "Wrong account or password, or the account is disabled"))
	case http.StatusUnprocessableEntity, http.StatusBadRequest:
		return errors.New(i18n.T("登录信息有误，请检查账号和密码", "The sign-in details are wrong; check the account and password"))
	}
	return fmt.Errorf(i18n.T("Xboard 面板返回错误（HTTP %d）", "The Xboard panel answered with an error (HTTP %d)"), status)
}

// resolve makes a subscription link absolute and forces its host to the
// panel's own host: panels may hand out a separate subscription domain, but
// 大水牛Pro always downloads through the panel address the user signed in to.
func resolve(base, sub string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(sub))
	if err != nil {
		return "", errors.New(i18n.T("面板返回的订阅地址无效", "The subscription link from the panel is not valid"))
	}
	b, err := url.Parse(base)
	if err != nil || b.Host == "" {
		return "", errors.New(i18n.T("面板返回的订阅地址无效", "The subscription link from the panel is not valid"))
	}
	if u.IsAbs() {
		if u.Scheme != "http" && u.Scheme != "https" {
			return "", errors.New(i18n.T("面板返回的订阅地址无效", "The subscription link from the panel is not valid"))
		}
	} else {
		baseDir, err := url.Parse(base + "/")
		if err != nil {
			return "", err
		}
		u = baseDir.ResolveReference(u)
	}
	u.Scheme = b.Scheme
	u.Host = b.Host
	u.User = nil
	return u.String(), nil
}

// SavedLogin is the sign-in form's remembered account. It is kept apart
// from Account so signing out removes the active login and its provider
// without forgetting what the user asked the sign-in page to remember.
type SavedLogin struct {
	PanelURL string `json:"panel_url,omitempty"`
	Email    string `json:"email,omitempty"`
	Password string `json:"-"`
	Save     bool   `json:"save"`
}

// PasswordFor returns the remembered password only for the same account.
func (l SavedLogin) PasswordFor(a Account) string {
	if !l.Save || strings.TrimSpace(a.Email) == "" || !strings.EqualFold(strings.TrimSpace(l.Email), strings.TrimSpace(a.Email)) {
		return ""
	}
	panel, err := NormalizePanel(l.PanelURL)
	active, activeErr := NormalizePanel(a.PanelURL)
	if err != nil || activeErr != nil || panel != active {
		return ""
	}
	return l.Password
}

type loginRecord struct {
	SavedLogin
	Sealed string `json:"protected_password,omitempty"`
	Legacy string `json:"password,omitempty"`
}

// Store keeps the account in <data dir>/xboard.json, readable by its owner
// only. It is outside settings.json, so exports and backups do not carry it.
type Store struct {
	path      string
	loginPath string
	mu        sync.Mutex
}

// Open returns the account store in dir. A missing file is an empty store.
func Open(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("xboard: empty data directory")
	}
	s := &Store{path: filepath.Join(dir, "xboard.json"), loginPath: filepath.Join(dir, "xboard-login.json")}
	if err := s.migratePasswords(); err != nil {
		return nil, err
	}
	return s, nil
}

// Scrub legacy files before either the session or the form is used. An
// account password alone is not consent to remember it.
func (s *Store) migratePasswords() error {
	var old struct {
		Account
		Legacy string `json:"password"`
	}
	b, err := os.ReadFile(s.path)
	if err != nil || json.Unmarshal(b, &old) != nil {
		old.Legacy = ""
	}
	if old.Legacy != "" {
		if err := writeStoreFile(s.path, old.Account); err != nil {
			return err
		}
	}
	var r loginRecord
	b, err = os.ReadFile(s.loginPath)
	if err != nil || json.Unmarshal(b, &r) != nil {
		return nil
	}
	if !r.Save || r.Sealed != "" {
		if r.Legacy == "" && (r.Save || r.Sealed == "") {
			return nil
		}
		r.Legacy = ""
		if !r.Save {
			r.Sealed = ""
		}
		return writeStoreFile(s.loginPath, r)
	}
	l := r.SavedLogin
	l.Password = r.Legacy
	if l.Password == "" {
		l.Password = old.Legacy
		l.Password = l.PasswordFor(old.Account)
	}
	if l.Password == "" {
		return nil
	}
	// An unavailable credential backend must not prevent session recovery.
	record, _ := protectedLogin(l)
	return writeStoreFile(s.loginPath, record)
}

// Path is where the account is kept.
func (s *Store) Path() string { return s.path }

// Load never decrypts credentials. For reauthentication, call LoadLogin
// and use SavedLogin.PasswordFor with the active account.
func (s *Store) Load() (Account, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var a Account
	b, err := os.ReadFile(s.path)
	if err != nil {
		return Account{}, false
	}
	if json.Unmarshal(b, &a) != nil || a.PanelURL == "" || a.Email == "" {
		return Account{}, false
	}
	return a, true
}

// Save writes the account whole or not at all.
func (s *Store) Save(a Account) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeStoreFile(s.path, a)
}

func writeStoreFile(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	_ = os.Chmod(path, 0o600)
	return nil
}

// Clear forgets the account.
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// LoadLogin returns the remembered sign-in form, if there is one.
func (s *Store) LoadLogin() (SavedLogin, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var r loginRecord
	b, err := os.ReadFile(s.loginPath)
	if err != nil || json.Unmarshal(b, &r) != nil {
		return SavedLogin{}, false
	}
	if r.Save && r.Sealed != "" {
		if plain, err := unprotectPassword(r.Sealed); err == nil {
			r.Password = plain
		}
	}
	return r.SavedLogin, true
}

// SaveLogin remembers the sign-in form (or just that saving is off). The
// password is never written when Save is false, and the file stays private
// to its owner.
func (s *Store) SaveLogin(l SavedLogin) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, protectErr := protectedLogin(l)
	// Replace stale credentials even when protection is unavailable.
	if err := writeStoreFile(s.loginPath, r); err != nil {
		return err
	}
	return protectErr
}

func protectedLogin(l SavedLogin) (loginRecord, error) {
	r := loginRecord{SavedLogin: l}
	var protectErr error
	if l.Save && l.Password != "" {
		r.Sealed, protectErr = protectPassword(l.Password)
		if protectErr != nil {
			// Keep the form, but do not claim the password was remembered.
			r.Sealed = ""
			r.Save = false
		}
	}
	return r, protectErr
}

// ClearLogin forgets the remembered sign-in form.
func (s *Store) ClearLogin() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(s.loginPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
