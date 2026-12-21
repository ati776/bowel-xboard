package xboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/oboo/moho/internal/i18n"
)

// postJSON sends a small JSON form to the panel and returns the error the
// panel reported, if any.
func postJSON(ctx context.Context, client *http.Client, base, path string, payload map[string]string) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	env, status, err := call(ctx, client, http.MethodPost, base+path, "", bytes.NewReader(body), "application/json")
	if err != nil {
		return err
	}
	if status >= 400 {
		return apiError(env, status)
	}
	return nil
}

// SendEmailVerify asks the panel to mail a six-digit verification code to
// email. The panel rate-limits the request itself.
func SendEmailVerify(ctx context.Context, client *http.Client, panel, email string) error {
	base, err := NormalizePanel(panel)
	if err != nil {
		return err
	}
	email = strings.TrimSpace(email)
	if email == "" {
		return errors.New(i18n.T("请填写邮箱", "Enter your email"))
	}
	return postJSON(ctx, client, base, "/api/v1/passport/comm/sendEmailVerify", map[string]string{"email": email})
}

// Register creates an account with the emailed verification code and the
// optional invitation code. The panel signs the new account in with its
// login endpoint; the caller fetches the subscription after this.
func Register(ctx context.Context, client *http.Client, panel, email, password, emailCode, inviteCode string) error {
	base, err := NormalizePanel(panel)
	if err != nil {
		return err
	}
	email = strings.TrimSpace(email)
	if email == "" {
		return errors.New(i18n.T("请填写邮箱", "Enter your email"))
	}
	emailCode = strings.TrimSpace(emailCode)
	if emailCode == "" {
		return errors.New(i18n.T("请填写验证码", "Enter the verification code"))
	}
	if password == "" {
		return errors.New(i18n.T("请填写密码", "Enter your password"))
	}
	if utf8.RuneCountInString(password) < 8 {
		return errors.New(i18n.T("密码至少 8 位", "Use at least 8 characters for the password"))
	}
	payload := map[string]string{"email": email, "password": password, "email_code": emailCode}
	if invite := strings.TrimSpace(inviteCode); invite != "" {
		payload["invite_code"] = invite
	}
	return postJSON(ctx, client, base, "/api/v1/passport/auth/register", payload)
}

// ResetPassword sets a new password using the emailed verification code.
func ResetPassword(ctx context.Context, client *http.Client, panel, email, password, emailCode string) error {
	base, err := NormalizePanel(panel)
	if err != nil {
		return err
	}
	email = strings.TrimSpace(email)
	if email == "" {
		return errors.New(i18n.T("请填写邮箱", "Enter your email"))
	}
	emailCode = strings.TrimSpace(emailCode)
	if emailCode == "" {
		return errors.New(i18n.T("请填写验证码", "Enter the verification code"))
	}
	if password == "" {
		return errors.New(i18n.T("请填写新密码", "Enter a new password"))
	}
	if utf8.RuneCountInString(password) < 8 {
		return errors.New(i18n.T("密码至少 8 位", "Use at least 8 characters for the password"))
	}
	return postJSON(ctx, client, base, "/api/v1/passport/auth/forget", map[string]string{"email": email, "password": password, "email_code": emailCode})
}
