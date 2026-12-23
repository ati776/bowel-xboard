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

// xboardSignIn signs in with panel, email and password, fetches the
// subscription link and makes sure it is a provider. With addIfMissing
// false (the start-up refresh) a provider that was removed is not added
// back; the account is still saved so that signing in again works.
func (a *App) xboardSignIn(ctx context.Context, panel, email, password string, addIfMissing bool) (xboard.Account, error) {
	a.xbMu.Lock()
	defer a.xbMu.Unlock()
	if a.xb == nil {
		return xboard.Account{}, errors.New(i18n.T("账号存储不可用", "The account store is not available"))
	}
	acct, err := xboard.SignIn(ctx, a.http, panel, email, password)
	if err != nil {
		a.setXboardErr(err)
		return xboard.Account{}, err
	}
	prev, had := a.xb.Load()
	if had && prev.PanelURL == acct.PanelURL && prev.Email == acct.Email {
		acct.ProviderID = prev.ProviderID
	}
	acct.UpdatedAt = time.Now()
	// Save the credentials first: even if the subscription will not
	// download now, the next start can try again with them.
	if err := a.xb.Save(acct); err != nil {
		a.setXboardErr(err)
		return xboard.Account{}, err
	}
	id, err := a.xboardApply(ctx, acct, addIfMissing)
	if err != nil {
		a.setXboardErr(err)
		return xboard.Account{}, err
	}
	if id != "" {
		acct.ProviderID = id
	}
	acct.UpdatedAt = time.Now()
	if err := a.xb.Save(acct); err != nil {
		a.setXboardErr(err)
		return xboard.Account{}, err
	}
	// Another account was signed in before: its provider goes once the
	// new one is in place.
	if had && prev.ProviderID != "" && prev.ProviderID != acct.ProviderID {
		if _, ok := a.providers.Get(prev.ProviderID); ok {
			if err := a.deleteProvider(prev.ProviderID); err != nil {
				log.Printf("xboard: removing the previous provider: %v", err)
			}
		}
	}
	a.ticketsAccountSettled(acct)
	a.setXboardErr(nil)
	a.emit()
	return acct, nil
}

// xboardApply makes the account's subscription the provider it made, or
// adds it when addIfMissing.
func (a *App) xboardApply(ctx context.Context, acct xboard.Account, addIfMissing bool) (string, error) {
	if acct.SubscribeURL == "" {
		return "", errors.New(i18n.T("面板没有返回订阅地址", "The panel returned no subscription link"))
	}
	headers := xboard.SubscriptionHeaders()
	if acct.ProviderID != "" {
		if cur, ok := a.providers.Get(acct.ProviderID); ok {
			if _, err := a.providers.SetHeaders(acct.ProviderID, headers); err != nil {
				return "", err
			}
			if cur.Source != acct.SubscribeURL {
				if err := a.setProviderSource(ctx, acct.ProviderID, acct.SubscribeURL); err != nil {
					return "", err
				}
			} else if _, diff, err := a.providers.UpdateChanged(ctx, a.subClient(), acct.ProviderID); err != nil {
				return "", err
			} else if diff {
				if err := a.applyConfig(); err != nil {
					return "", err
				}
				go a.healthCheck(acct.ProviderID)
			}
			return acct.ProviderID, nil
		}
	}
	// Same link already there under another provider (an older version,
	// or one pasted by hand): use it instead of adding a duplicate.
	for _, p := range a.providers.List() {
		if p.Kind == provider.Subscription && p.Source == acct.SubscribeURL {
			if p.Name == xboardPanelName(acct.PanelURL) || p.Name == xboardLegacyPanelName(acct.PanelURL) || p.Name == "Xboard" || strings.Contains(p.Name, "Xboard") {
				if _, err := a.providers.SetHeaders(p.ID, headers); err != nil {
					return "", err
				}
				return p.ID, nil
			}
		}
	}
	if !addIfMissing {
		return "", errors.New(i18n.T("Xboard 订阅来源已被移除；可以在「提供商」里重新登录", "The Xboard provider was removed; sign in again on the Providers page"))
	}
	pv, err := a.addProviderNamedHeaders(ctx, acct.SubscribeURL, xboardPanelName(acct.PanelURL), headers)
	if err != nil {
		return "", err
	}
	return pv.ID, nil
}

// xboardRefresh fetches a fresh subscription link for the saved account
// and updates its provider, adding it back if it was removed.
func (a *App) xboardRefresh(ctx context.Context) error {
	acct, ok := a.xboardAccount()
	if !ok {
		return errors.New(i18n.T("请先登录 Xboard 账号", "Sign in to your Xboard account first"))
	}
	if acct.Password == "" {
		return errors.New(i18n.T("请重新登录 Xboard 账号", "Sign in to your Xboard account again"))
	}
	_, err := a.xboardSignIn(ctx, acct.PanelURL, acct.Email, acct.Password, true)
	return err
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

// refreshSubscriptions signs in to the saved Xboard account again, so its
// subscription link is fetched anew, and updates every other enabled
// subscription. It reports whether anything changed: the link or the
// content of a subscription.
func (a *App) refreshSubscriptions(ctx context.Context) (bool, error) {
	before := a.subscriptionStates()
	xboardID := ""
	var firstErr error
	if acct, ok := a.xboardAccount(); ok && acct.Password != "" && acct.PanelURL != "" {
		if err := a.xboardRefresh(ctx); err != nil {
			firstErr = err
		} else if cur, ok := a.xboardAccount(); ok {
			xboardID = cur.ProviderID
		}
	}
	var otherChanged []string
	for _, p := range a.providers.List() {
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
func (a *App) xboardLogout() error {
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
	time.Sleep(2 * time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	refreshedID := ""
	if a.xb != nil {
		if acct, ok := a.xboardAccount(); ok && acct.Password != "" {
			updated, err := a.xboardSignIn(ctx, acct.PanelURL, acct.Email, acct.Password, false)
			if err != nil {
				log.Printf("xboard: %v", err)
				if ui := a.uiRef(); ui != nil && ui.win != nil {
					ui.win.Update(func() { ui.xboardAfterSync(err) })
				}
			} else {
				refreshedID = updated.ProviderID
				if ui := a.uiRef(); ui != nil && ui.win != nil {
					ui.win.Update(func() { ui.xboardAfterSync(nil) })
				}
			}
		}
	}
	// Each start updates every other enabled subscription once, whatever
	// its auto-update interval says.
	done := a.begin("providers")
	defer done()
	changed := false
	updated := 0
	for _, p := range a.providers.List() {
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
	time.Sleep(4 * time.Second)
	for {
		if acct, ok := a.xboardAccount(); ok && (acct.Token != "" || acct.Password != "") {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			a.refreshAccountInfo(ctx)
			cancel()
		}
		time.Sleep(time.Minute)
	}
}

// refreshAccountInfo fetches getSubscribe's account fields and stores them
// on the saved account without changing its subscription link.
func (a *App) refreshAccountInfo(ctx context.Context) {
	acct, ok := a.xboardAccount()
	if !ok {
		return
	}
	if acct.Token == "" {
		if acct.Password != "" {
			if _, err := a.xboardSignIn(ctx, acct.PanelURL, acct.Email, acct.Password, false); err != nil {
				log.Printf("xboard account: %v", err)
			}
		}
		return
	}
	info, err := xboard.FetchAccountInfo(ctx, a.http, acct.PanelURL, acct.Token)
	if err != nil {
		if errors.Is(err, xboard.ErrAuth) && acct.Password != "" {
			if _, err := a.xboardSignIn(ctx, acct.PanelURL, acct.Email, acct.Password, false); err != nil {
				log.Printf("xboard account: %v", err)
			}
		} else {
			log.Printf("xboard account: %v", err)
		}
		return
	}
	a.xbMu.Lock()
	if a.xb == nil {
		a.xbMu.Unlock()
		return
	}
	cur, ok := a.xb.Load()
	if !ok || cur.PanelURL != acct.PanelURL || cur.Email != acct.Email || cur.Token != acct.Token {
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
