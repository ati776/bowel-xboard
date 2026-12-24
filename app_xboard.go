package main

// The Xboard login: an account and password become a subscription provider
// (internal/xboard holds the panel API and the account file).
//
// Two ways in: the first-run screen asks for the account instead of a
// subscription link (ui_xboard.go), and the Providers page's account button
// signs in, switches account or signs out once there are providers. On
// start, a saved account fetches a fresh subscription link and updates the
// provider it made, so an expired link or a changed one keeps working.

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/oboo/moho/internal/i18n"
	"github.com/oboo/moho/internal/provider"
	"github.com/oboo/moho/internal/xboard"
)

// xboardAccount is the saved login, if there is one.
func (a *App) xboardAccount() (xboard.Account, bool) {
	if a.xb == nil {
		return xboard.Account{}, false
	}
	a.xbSessionMu.Lock()
	defer a.xbSessionMu.Unlock()
	if a.xbLogoutDone != nil {
		return xboard.Account{}, false
	}
	return a.xb.Load()
}

// xboardSavedLogin is the sign-in form's remembered account, if any.
func (a *App) xboardSavedLogin() (xboard.SavedLogin, bool) {
	if a.xb == nil {
		return xboard.SavedLogin{}, false
	}
	return a.xb.LoadLogin()
}

// xboardRememberLogin persists the sign-in form. When save is false the
// password is not written at all; the answer itself is kept so the check
// box stays off across sign-outs and starts.
func (a *App) xboardRememberLogin(panel, email, password string, save bool) error {
	if a.xb == nil {
		return nil
	}
	return a.xb.SaveLogin(xboard.SavedLogin{PanelURL: panel, Email: email, Password: password, Save: save})
}

// xboardLastErr is why the last login or refresh failed, "" for none.
func (a *App) xboardLastErr() string {
	if v := a.xbErr.Load(); v != nil {
		return *v
	}
	return ""
}

func (a *App) setXboardErr(err error) {
	if err == nil {
		a.xbErr.Store(nil)
		return
	}
	msg := err.Error()
	a.xbErr.Store(&msg)
}

// xboardPanelName is the provider name shown for the panel. The panel's
// host stays out of the interface.
func xboardPanelName(panel string) string {
	return productName
}

// xboardLegacyPanelName is the name older versions gave the provider: the
// panel host. It is kept only to recognise that provider when signing in
// again.
func xboardLegacyPanelName(panel string) string {
	if u, err := url.Parse(panel); err == nil && u.Host != "" {
		return u.Host
	}
	return "Xboard"
}

// xboardProviderDisplay hides the panel host from a subscription provider
// that the Xboard account made, including providers named after the host
// by older versions: the name becomes the product name and the source
// address is not shown.
func xboardProviderDisplay(p provider.Provider) (string, string) {
	name, source := p.Name, maskSource(p)
	if p.Kind != provider.Subscription {
		return name, source
	}
	host := ""
	if u, err := url.Parse(p.Source); err == nil {
		host = u.Host
	}
	xboardName := p.Name == productName || p.Name == "Xboard" || strings.Contains(p.Name, "Xboard") ||
		(host != "" && strings.EqualFold(strings.TrimSpace(p.Name), host))
	if xboardName {
		return productName, ""
	}
	return name, source
}

// xboardProviderName is the display name of a provider, without the panel
// host.
func xboardProviderName(p provider.Provider) string {
	name, _ := xboardProviderDisplay(p)
	return name
}

// Explicit login is the only path that may change the active account.
// A failed switch must leave the previous login and subscription together.
func (a *App) xboardSignIn(ctx context.Context, panel, email, password string, remember bool) (xboard.Account, error) {
	session := a.xboardSessionContext()
	if err := a.waitForLogout(ctx); err != nil {
		return xboard.Account{}, err
	}
	a.xbMu.Lock()
	defer a.xbMu.Unlock()
	if a.xb == nil {
		return xboard.Account{}, errors.New(i18n.T("账号存储不可用", "The account store is not available"))
	}
	if session.Err() != nil || ctx.Err() != nil {
		return xboard.Account{}, context.Canceled
	}
	acct, err := xboard.SignIn(ctx, a.http, panel, email, password)
	if err != nil {
		a.setXboardErr(err)
		return xboard.Account{}, err
	}
	acct.Password = ""
	prev, had := a.xb.Load()
	if had && ticketOwner(prev) == ticketOwner(acct) {
		acct.ProviderID = prev.ProviderID
	}
	if session.Err() != nil || ctx.Err() != nil {
		return xboard.Account{}, context.Canceled
	}
	id, created, applyErr := a.xboardApply(ctx, acct, true)
	if applyErr != nil {
		if created && id != "" {
			applyErr = errors.Join(applyErr, a.deleteProvider(id))
		}
		// A failed switch must leave the previous account and provider
		// untouched. A first sign-in, however, has authenticated already:
		// keep the account without its provider so startup or a manual
		// refresh can retry the first subscription import.
		if had {
			a.setXboardErr(applyErr)
			return xboard.Account{}, applyErr
		}
		acct.ProviderID = ""
	} else {
		acct.ProviderID = id
	}
	acct.UpdatedAt = time.Now()
	a.xbSessionMu.Lock()
	if session.Err() != nil || a.xbLogoutDone != nil {
		err = context.Canceled
	} else {
		err = a.xb.Save(acct)
		if err == nil {
			a.rotateSessionLocked()
		}
	}
	a.xbSessionMu.Unlock()
	if err != nil {
		if created && id != "" {
			err = errors.Join(err, a.deleteProvider(id))
		}
		a.setXboardErr(err)
		return xboard.Account{}, err
	}
	warning := applyErr
	if saveErr := a.xboardRememberLogin(acct.PanelURL, acct.Email, password, remember); saveErr != nil {
		warning = errors.Join(warning, saveErr)
	}
	a.ticketsClear()
	a.purchaseClear()
	a.noticeClear()
	a.ticketsAccountSettled(acct)
	if had && prev.ProviderID != "" && prev.ProviderID != id {
		if _, ok := a.providers.Get(prev.ProviderID); ok {
			if e := a.deleteProvider(prev.ProviderID); e != nil {
				log.Printf("xboard: removing previous provider: %v", e)
			}
		}
	}
	a.setXboardErr(warning)
	a.emit()
	return acct, applyErr
}

// xboardApply makes the account's subscription the provider it made, or
// adds it when addIfMissing.
func (a *App) xboardApply(ctx context.Context, acct xboard.Account, addIfMissing bool) (id string, created bool, err error) {
	if acct.SubscribeURL == "" {
		return "", false, errors.New(i18n.T("面板没有返回订阅地址", "The panel returned no subscription link"))
	}
	headers := xboard.SubscriptionHeaders()
	if acct.ProviderID != "" {
		if cur, ok := a.providers.Get(acct.ProviderID); ok {
			if _, err := a.providers.SetHeaders(acct.ProviderID, headers); err != nil {
				return "", false, err
			}
			if cur.Source != acct.SubscribeURL {
				if err := a.setProviderSource(ctx, acct.ProviderID, acct.SubscribeURL); err != nil {
					return "", false, err
				}
			} else if _, diff, err := a.providers.UpdateChanged(ctx, a.subClient(), acct.ProviderID); err != nil {
				return "", false, err
			} else if diff {
				if err := a.applyConfig(); err != nil {
					return "", false, err
				}
				go a.healthCheck(acct.ProviderID)
			}
			return acct.ProviderID, false, nil
		}
	}
	// Same link already there under another provider (an older version,
	// or one pasted by hand): use it instead of adding a duplicate.
	for _, p := range a.providers.List() {
		if p.Kind == provider.Subscription && p.Source == acct.SubscribeURL {
			if p.Name == xboardPanelName(acct.PanelURL) || p.Name == xboardLegacyPanelName(acct.PanelURL) || p.Name == "Xboard" || strings.Contains(p.Name, "Xboard") {
				if _, err := a.providers.SetHeaders(p.ID, headers); err != nil {
					return "", false, err
				}
				return p.ID, false, nil
			}
		}
	}
	if !addIfMissing {
		return "", false, errors.New(i18n.T("Xboard 订阅来源已被移除；可以在「提供商」里重新登录", "The Xboard provider was removed; sign in again on the Providers page"))
	}
	pv, err := a.addProviderNamedHeaders(ctx, acct.SubscribeURL, xboardPanelName(acct.PanelURL), headers)
	if err != nil {
		return "", false, err
	}
	return pv.ID, true, nil
}

// Manual refresh can restore a removed provider. Startup only retries a
// missing first import (no ProviderID), never a deliberately removed one.
func (a *App) xboardRefresh(ctx context.Context) error {
	_, err := a.syncXboardSubscription(ctx, true)
	return err
}

func (a *App) syncXboardSubscription(ctx context.Context, manual bool) (xboard.Account, error) {
	session := a.xboardSessionContext()
	var acct xboard.Account
	err := a.ticketCall(ctx, func(signed xboard.Account) error {
		sub, info, err := xboard.FetchSubscription(ctx, a.http, signed.PanelURL, signed.Token)
		if err != nil {
			return err
		}
		acct = signed
		acct.SubscribeURL = sub
		if info != nil {
			acct.Info = info
		}
		return nil
	})
	a.xbMu.Lock()
	defer a.xbMu.Unlock()
	if session.Err() != nil {
		return xboard.Account{}, context.Canceled
	}
	if err != nil {
		a.setXboardErr(err)
		return xboard.Account{}, err
	}
	cur, ok := a.xboardAccount()
	if !ok || ticketOwner(cur) != ticketOwner(acct) || cur.Token != acct.Token {
		return xboard.Account{}, context.Canceled
	}
	acct.ProviderID = cur.ProviderID
	id, created, err := a.xboardApply(ctx, acct, manual || cur.ProviderID == "")
	if err == nil {
		acct.ProviderID = id
		acct.UpdatedAt = time.Now()
		if session.Err() != nil {
			err = context.Canceled
		} else {
			err = a.xb.Save(acct)
		}
		if err != nil && created {
			err = errors.Join(err, a.deleteProvider(id))
		}
	}
	a.setXboardErr(err)
	if session.Err() == nil {
		a.ticketsAccountSettled(cur)
		a.emit()
	}
	return acct, err
}

// subscriptionState is what a manual update compares: the link and the
// downloaded content of an enabled subscription.
type subscriptionState struct {
	source  string
	content []byte
}

func (a *App) subscriptionStates() map[string]subscriptionState {
	states := map[string]subscriptionState{}
	for _, p := range a.providers.List() {
		if p.Kind != provider.Subscription || !p.Enabled {
			continue
		}
		content, _ := a.providers.Content(p.ID)
		states[p.ID] = subscriptionState{source: p.Source, content: content}
	}
	return states
}

// refreshSubscriptions uses the active Xboard session, so its
// subscription link is fetched anew, and updates every other enabled
// subscription. It reports whether anything changed: the link or the
// content of a subscription.
func (a *App) refreshSubscriptions(ctx context.Context) (bool, error) {
	session := a.xboardSessionContext()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if session.Err() != nil {
		return false, session.Err()
	}
	stop := context.AfterFunc(session, cancel)
	defer stop()
	before := a.subscriptionStates()
	xboardID := ""
	var firstErr error
	if acct, ok := a.xboardAccount(); ok && acct.PanelURL != "" {
		if err := a.xboardRefresh(ctx); err != nil {
			firstErr = err
		} else if cur, ok := a.xboardAccount(); ok {
			xboardID = cur.ProviderID
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	var otherChanged []string
	for _, p := range a.providers.List() {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if p.Kind != provider.Subscription || !p.Enabled || p.ID == xboardID {
			continue
		}
		_, diff, err := a.providers.UpdateChanged(ctx, a.subClient(), p.ID)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if diff {
			otherChanged = append(otherChanged, p.ID)
		}
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(otherChanged) > 0 {
		if err := a.applyConfig(); err != nil && firstErr == nil {
			firstErr = err
		}
		for _, id := range otherChanged {
			go a.healthCheck(id)
		}
	}
	after := a.subscriptionStates()
	changed := len(before) != len(after)
	for id, was := range before {
		now, ok := after[id]
		if !ok || now.source != was.source || !bytes.Equal(now.content, was.content) {
			changed = true
		}
	}
	a.emit()
	return changed, firstErr
}

// xboardLogout forgets the account and removes the provider it made.
func (a *App) clearXboardAccount() error {
	a.xbMu.Lock()
	defer a.xbMu.Unlock()
	if a.xb == nil {
		return nil
	}
	acct, ok := a.xb.Load()
	// Forget the account first: removing its provider reloads the core,
	// which can take a while, and a failed reload must not keep the login.
	if err := a.xb.Clear(); err != nil {
		return err
	}
	a.ticketsClear()
	a.purchaseClear()
	a.noticeClear()
	a.setXboardErr(nil)
	var removeErr error
	if ok && acct.ProviderID != "" {
		if _, exists := a.providers.Get(acct.ProviderID); exists {
			removeErr = a.deleteProvider(acct.ProviderID)
		}
	}
	a.emit()
	return removeErr
}

// xboardSyncOnStart refreshes the saved account's subscription link and
// every enabled subscription once when the app starts, quietly: a failure
// is logged, and shown on the account dialog or the provider's row, not as
// a toast.
func (a *App) xboardSyncOnStart() {
	// Let the first config application finish before touching providers.
	select {
	case <-a.stop:
		return
	case <-time.After(2 * time.Second):
	}
	session := a.xboardSessionContext()
	ctx, cancel := context.WithTimeout(session, 2*time.Minute)
	defer cancel()
	refreshedID := ""
	if acct, ok := a.xboardAccount(); ok {
		a.ticketsAccountSettled(acct)
		updated, err := a.syncXboardSubscription(ctx, false)
		if session.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("xboard: %v", err)
		} else {
			refreshedID = updated.ProviderID
		}
		if ui := a.uiRef(); ui != nil && ui.win != nil {
			ui.win.Update(func() {
				if session.Err() == nil {
					ui.xboardAfterSync(err)
				}
			})
		}
	}
	// Each start updates every other enabled subscription once, whatever
	// its auto-update interval says.
	done := a.begin("providers")
	defer done()
	changed := false
	updated := 0
	for _, p := range a.providers.List() {
		if ctx.Err() != nil {
			break
		}
		if p.Kind != provider.Subscription || !p.Enabled || p.ID == refreshedID {
			continue
		}
		updated++
		if _, diff, err := a.providers.UpdateChanged(ctx, a.subClient(), p.ID); err != nil {
			log.Printf("subscription %s: %v", p.Name, err)
		} else {
			changed = changed || diff
		}
	}
	if changed {
		if err := a.applyConfig(); err != nil {
			log.Println("core:", err)
		}
	}
	if updated > 0 {
		a.emit()
	}
}

// accountView is the signed-in account as the home card shows it. It is
// nil when no Xboard account is saved; Loaded is false until details from
// getSubscribe have been stored (an older account file starts that way).
func (a *App) accountView() *AccountView {
	acct, ok := a.xboardAccount()
	if !ok {
		return nil
	}
	v := &AccountView{Username: acct.Email, Email: acct.Email}
	if acct.Info != nil {
		v.Loaded = true
		if acct.Info.Username != "" {
			v.Username = acct.Info.Username
		}
		v.Used = acct.Info.Used()
		v.Total = acct.Info.TransferEnable
		v.NextResetAt = acct.Info.NextResetAt
		v.ExpiredAt = acct.Info.ExpiredAt
	}
	return v
}

// accountLoop refreshes the account card's traffic and dates once a minute
// while an Xboard account is signed in. It uses the stored bearer token,
// signing in again only when the panel rejects it.
func (a *App) accountLoop() {
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-a.stop:
			return
		case <-timer.C:
			if _, ok := a.xboardAccount(); ok {
				ctx, cancel := context.WithTimeout(a.xboardSessionContext(), 30*time.Second)
				done := make(chan struct{})
				go func() {
					select {
					case <-a.stop:
						cancel()
					case <-done:
					}
				}()
				a.refreshAccountInfo(ctx)
				close(done)
				cancel()
			}
			select {
			case <-a.stop:
				return
			default:
			}
			timer.Reset(time.Minute)
		}
	}
}

// refreshAccountInfo fetches getSubscribe's account fields and stores them
// on the saved account without changing its subscription link.
func (a *App) refreshAccountInfo(ctx context.Context) {
	session := a.xboardSessionContext()
	var acct xboard.Account
	var info *xboard.AccountInfo
	err := a.ticketCall(ctx, func(signed xboard.Account) error {
		acct = signed
		var e error
		info, e = xboard.FetchAccountInfo(ctx, a.http, acct.PanelURL, acct.Token)
		return e
	})
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			log.Printf("xboard account: %v", err)
		}
		return
	}
	a.xbMu.Lock()
	cur, ok := a.xboardAccount()
	if session.Err() != nil || !ok || ticketOwner(cur) != ticketOwner(acct) || cur.Token != acct.Token {
		a.xbMu.Unlock()
		return
	}
	cur.Info = info
	cur.UpdatedAt = time.Now()
	err = a.xb.Save(cur)
	a.xbMu.Unlock()
	if err != nil {
		log.Printf("xboard account: %v", err)
		return
	}
	a.emit()
}
