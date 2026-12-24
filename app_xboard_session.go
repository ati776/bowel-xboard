package main

import (
	"context"
	"errors"
	"time"

	"github.com/oboo/moho/internal/i18n"
	"github.com/oboo/moho/internal/xboard"
)

// A session outlives a token refresh, but not a sign-out or a new login
// (even a second login with the same email). Never wait for network I/O
// under xbSessionMu: the window must be able to retire a session immediately.
func (a *App) xboardSessionContext() context.Context {
	a.xbSessionMu.Lock()
	defer a.xbSessionMu.Unlock()
	if a.xbSession == nil {
		a.xbSession, a.xbCancel = context.WithCancel(context.Background())
	}
	return a.xbSession
}

func (a *App) rotateSessionLocked() {
	if a.xbCancel != nil {
		a.xbCancel()
	}
	a.xbSession, a.xbCancel = context.WithCancel(context.Background())
}

// Retire work synchronously; queue the next login behind disk/core cleanup,
// even if its goroutine is scheduled before the logout goroutine.
func (a *App) beginXboardLogout() func() error {
	a.xbSessionMu.Lock()
	if a.xbLogoutDone != nil {
		a.xbSessionMu.Unlock()
		return nil
	}
	a.rotateSessionLocked()
	a.xbLogoutDone = make(chan struct{})
	a.xbSessionMu.Unlock()
	return func() error {
		err := a.clearXboardAccount()
		a.xbSessionMu.Lock()
		close(a.xbLogoutDone)
		a.xbLogoutDone = nil
		a.xbSessionMu.Unlock()
		a.emit()
		return err
	}
}

func (a *App) xboardLogout() error {
	if finish := a.beginXboardLogout(); finish != nil {
		return finish()
	}
	return nil
}

func (a *App) waitForLogout(ctx context.Context) error {
	a.xbSessionMu.Lock()
	done := a.xbLogoutDone
	a.xbSessionMu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}

// renewToken is for an existing session only. A rejected API call must not
// reinstall a subscription, switch accounts or revive a cleared login.
func (a *App) renewToken(ctx, session context.Context, old xboard.Account) (xboard.Account, error) {
	a.xbMu.Lock()
	defer a.xbMu.Unlock()
	cur, ok := a.xboardAccount()
	if !ok || ctx.Err() != nil || session.Err() != nil || ticketOwner(cur) != ticketOwner(old) {
		return xboard.Account{}, context.Canceled
	}
	if cur.Token != "" && cur.Token != old.Token {
		return cur, nil // a concurrent request already renewed it
	}
	pref, _ := a.xboardSavedLogin()
	password := pref.PasswordFor(cur)
	if password == "" {
		return xboard.Account{}, errors.New(i18n.T("登录已失效，请重新登录", "The sign-in has expired; sign in again"))
	}
	token, err := xboard.Login(ctx, a.http, cur.PanelURL, cur.Email, password)
	if err != nil {
		return xboard.Account{}, err
	}
	if session.Err() != nil || ctx.Err() != nil {
		return xboard.Account{}, context.Canceled
	}
	cur.Token, cur.UpdatedAt = token, time.Now()
	return cur, a.xb.Save(cur)
}
