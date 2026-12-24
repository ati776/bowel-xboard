package main

// 工单: the signed-in Xboard account's tickets, as the panel keeps them.
// The desktop tab shows the list beside the chosen thread and a dialog to
// open one; a phone's tab shows the list, with the thread and the new-ticket
// form pushed over it. Reading a ticket marks its admin replies as seen, so
// the tab's red count only keeps what has not been opened.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp" // WebP is one of the formats the panel accepts for ticket images

	"github.com/oboo/moho/internal/i18n"
	"github.com/oboo/moho/internal/xboard"
)

// ticketThread is the one ticket open in the thread pane.
type ticketThread struct {
	id       int
	ticket   xboard.Ticket
	messages []xboard.TicketMessage
	loaded   bool
}

func sameTicketThread(a, b ticketThread) bool {
	return a.id == b.id && a.ticket == b.ticket && a.loaded == b.loaded &&
		slices.EqualFunc(a.messages, b.messages, func(x, y xboard.TicketMessage) bool {
			return x.ID == y.ID && x.TicketID == y.TicketID && x.IsMe == y.IsMe &&
				x.Message == y.Message && x.CreatedAt == y.CreatedAt && x.UpdatedAt == y.UpdatedAt &&
				slices.Equal(x.Images, y.Images)
		})
}

// ticketDraftImage is an image picked for a new ticket or a reply. It keeps
// the uploaded bytes and the decoded preview.
type ticketDraftImage struct {
	Name string
	Data []byte
	Src  ui.ImageSource
}

// ticketImageView is the image open in the viewer dialog.
type ticketImageView struct {
	Name string
	Src  ui.ImageSource
}

// ticketImageState is one ticket image's download. Only the UI goroutine
// changes it; downloads deliver their result through win.Update.
type ticketImageState struct {
	src     ui.ImageSource
	err     string
	loading bool
}

type ticketsUI struct {
	sessionRev, threadRev, loadRev, composeRev uint64

	// open is the desktop list's chosen ticket; detailID is the ticket the
	// current detail belongs to (including a phone's pushed page).
	open      *ui.Signal[int]
	detailID  *ui.Signal[int]
	detail    *ui.Signal[ticketThread]
	loading   *ui.Signal[bool]
	detailErr *ui.Signal[string]

	// The list's refresh, a new ticket, a reply and a close.
	refreshing *ui.Signal[bool]
	sending    *ui.Signal[bool]
	replying   *ui.Signal[bool]
	closing    *ui.Signal[bool]
	actionErr  *ui.Signal[string]

	// The new-ticket form, shared by the desktop dialog and the phone page.
	compose *ui.Signal[bool]
	subject *ui.Signal[string]
	body    *ui.Signal[string]
	level   *ui.Signal[int]
	reply   *ui.Signal[string]

	// closeDlg is the confirmation dialog; closeID is the ticket it asks about.
	closeDlg *ui.Signal[bool]
	closeID  *ui.Signal[int]
	// closingOne is a close request running for the end of the dialog.
	closingOne *ui.Signal[int]

	// Images picked for the new-ticket form and the reply composer, and
	// the image open in the viewer.
	newImages   *ui.Signal[[]*ticketDraftImage]
	replyImages *ui.Signal[[]*ticketDraftImage]
	viewer      *ui.Signal[*ticketImageView]
	// Ticket images downloaded for the conversation, keyed by their panel
	// address. imageRev wakes the conversation when one finishes. imageOrder
	// keeps those keys in least-recently-used order so a long thread cannot
	// grow the decoded-image cache without bound.
	images     map[string]*ticketImageState
	imageOrder []string
	imageRev   *ui.Signal[int]
}

const ticketImageCacheLimit = 24

func newTicketsUI() ticketsUI {
	return ticketsUI{
		open:        ui.NewSignal(0),
		detailID:    ui.NewSignal(0),
		detail:      ui.NewSignalFunc(ticketThread{}, sameTicketThread),
		loading:     ui.NewSignal(false),
		detailErr:   ui.NewSignal(""),
		refreshing:  ui.NewSignal(false),
		sending:     ui.NewSignal(false),
		replying:    ui.NewSignal(false),
		closing:     ui.NewSignal(false),
		actionErr:   ui.NewSignal(""),
		compose:     ui.NewSignal(false),
		subject:     ui.NewSignal(""),
		body:        ui.NewSignal(""),
		level:       ui.NewSignal(0),
		reply:       ui.NewSignal(""),
		closeDlg:    ui.NewSignal(false),
		closeID:     ui.NewSignal(0),
		closingOne:  ui.NewSignal(0),
		newImages:   ui.NewSignalFunc([]*ticketDraftImage(nil), slices.Equal),
		replyImages: ui.NewSignalFunc([]*ticketDraftImage(nil), slices.Equal),
		viewer:      ui.NewSignal[*ticketImageView](nil),
		images:      map[string]*ticketImageState{},
		imageRev:    ui.NewSignal(0),
	}
}

// resetTicketSession runs on the UI thread. Keep mounted controls subscribed
// to their original signals, but invalidate even updates already queued.
func (u *UI) resetTicketSession() {
	t := &u.tk
	t.sessionRev++
	if t.open == nil {
		return
	}
	t.open.Set(0)
	t.detailID.Set(0)
	t.detail.Set(ticketThread{})
	t.loading.Set(false)
	t.detailErr.Set("")
	t.refreshing.Set(false)
	t.sending.Set(false)
	t.replying.Set(false)
	t.closing.Set(false)
	t.compose.Set(false)
	u.ticketResetCompose()
	t.reply.Set("")
	t.replyImages.Set(nil)
	t.closeDlg.Set(false)
	t.closeID.Set(0)
	t.closingOne.Set(0)
	t.viewer.Set(nil)
	clear(t.images)
	t.imageOrder = nil
	t.imageRev.Set(0)
}

func (u *UI) ticketSession() context.Context {
	if u.app == nil {
		return nil
	}
	ctx := u.app.xboardSessionContext()
	if ctx == nil || ctx.Err() != nil {
		return nil
	}
	return ctx
}

// Only the request has a timeout. The queued UI callback must check the
// parent session instead, since the request may already have returned.
func (u *UI) ticketAsync(session context.Context, timeout time.Duration, work func(context.Context) func()) {
	rev := u.tk.sessionRev
	go func() {
		ctx, cancel := context.WithTimeout(session, timeout)
		defer cancel()
		apply := work(ctx)
		if u.win != nil && session.Err() == nil {
			u.win.Update(func() { u.ticketApply(session, rev, apply) })
		}
	}()
}

func (u *UI) ticketApply(session context.Context, rev uint64, apply func()) {
	if session.Err() == nil && rev == u.tk.sessionRev {
		apply()
	}
}

// ticketBadge adds the red unread count to the current row or icon box.
func ticketBadge(p *pal, count func() int) {
	ui.Show(func() bool { return count() > 0 }, func() {
		ui.Box().Style(style.MinWidth(16), style.Height(16), style.Padding(0, 4), style.Radius(p.r(radiusPill)), style.Background(p.signal),
			style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
			ui.Text(func() string {
				n := count()
				if n > 99 {
					return "99+"
				}
				return strconv.Itoa(n)
			}).Style(style.FontSize(10), style.FontWeight(700), style.TextColor(style.Hex("#ffffff")), style.NoWrap(true))
		})
	})
}

// ticketsPage is the 工单 tab in the shell it is drawn in.
func (u *UI) ticketsPage(p *pal) {
	ui.Show(onPhone, func() { u.ticketsPhonePage(p) }, func() { u.ticketsDeskPage(p) })
	// Dialogs sit over the page rather than inside its frame.
	ui.Show(func() bool { return u.xb.dlg.Get() && u.onPage("tickets") }, func() { u.xbAccountDialog(p) })
	ui.Show(func() bool { return u.tk.compose.Get() && !onPhone() }, func() { u.ticketsComposeDialog(p) })
	ui.Show(func() bool { return u.tk.closeDlg.Get() }, func() { u.ticketsCloseDialog(p) })
	u.ticketImageViewer(p)
	// Entering the tab refreshes once; the app's poller keeps it fresh after.
	ui.Watch(func() bool { return u.onPage("tickets") && u.xb.has.Get() }, func(on, _ bool) {
		if on {
			u.ticketRefresh()
		}
	})
}

func (u *UI) ticketRefresh() {
	session := u.ticketSession()
	if session == nil || u.tk.refreshing.Peek() {
		return
	}
	u.tk.actionErr.Set("")
	u.tk.refreshing.Set(true)
	u.ticketAsync(session, 30*time.Second, func(ctx context.Context) func() {
		err := u.app.RefreshTickets(ctx)
		return func() {
			u.tk.refreshing.Set(false)
			if err != nil {
				u.tk.actionErr.Set(err.Error())
			}
		}
	})
}

// ticketLoad reads a ticket's thread and marks it seen.
func (u *UI) ticketLoad(id int) {
	if id <= 0 {
		return
	}
	if cur := u.tk.detail.Peek(); cur.id != id {
		u.tk.threadRev++
		// An unsent reply belongs to the thread it was written in.
		u.tk.reply.Set("")
		u.tk.replyImages.Set(nil)
	}
	u.tk.detailID.Set(id)
	u.tk.loading.Set(true)
	u.tk.detailErr.Set("")
	if cur := u.tk.detail.Peek(); cur.id != id || !cur.loaded {
		u.tk.detail.Set(ticketThread{id: id})
	}
	u.tk.loadRev++
	rev := u.tk.loadRev
	session := u.ticketSession()
	if session == nil {
		u.tk.loading.Set(false)
		u.tk.detailErr.Set(i18n.T("未登录大水牛Pro账号", "Not signed in to 大水牛Pro"))
		return
	}
	u.ticketAsync(session, 30*time.Second, func(ctx context.Context) func() {
		ticket, messages, err := u.app.TicketDetail(ctx, id)
		return func() {
			if rev != u.tk.loadRev || u.tk.detailID.Peek() != id {
				return
			}
			u.tk.loading.Set(false)
			if err != nil {
				u.tk.detailErr.Set(err.Error())
				return
			}
			u.tk.detailErr.Set("")
			u.tk.detail.Set(ticketThread{id: id, ticket: ticket, messages: messages, loaded: true})
		}
	})
}

func (u *UI) ticketOpen(id int) {
	u.tk.open.Set(id)
	u.tk.actionErr.Set("")
	u.ticketLoad(id)
}

func (u *UI) ticketOpenCompose() {
	u.tk.actionErr.Set("")
	u.tk.compose.Set(true)
}

func (u *UI) ticketResetCompose() {
	u.tk.composeRev++
	u.tk.subject.Set("")
	u.tk.body.Set("")
	u.tk.level.Set(0)
	u.tk.newImages.Set(nil)
	u.tk.actionErr.Set("")
}

func ticketDraftCopy(in []*ticketDraftImage) []*ticketDraftImage {
	if len(in) == 0 {
		return nil
	}
	return append([]*ticketDraftImage(nil), in...)
}

// ticketUploadDrafts uploads the picked images one at a time, keeping the
// panel addresses returned by upload. It stops at the first failure so
// the caller can show the reason and keep the drafts for a retry.
func (u *UI) ticketUploadDrafts(ctx context.Context, images []*ticketDraftImage) ([]string, error) {
	if len(images) == 0 {
		return nil, nil
	}
	refs := make([]string, 0, len(images))
	for _, img := range images {
		if img == nil {
			continue
		}
		ref, err := u.app.TicketUploadImage(ctx, img.Name, img.Data)
		if err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

func (u *UI) ticketSubmit(done func()) {
	session := u.ticketSession()
	if session == nil || u.tk.sending.Peek() {
		return
	}
	rev := u.tk.composeRev
	rawSubject, rawBody := u.tk.subject.Peek(), u.tk.body.Peek()
	subject := strings.TrimSpace(rawSubject)
	body := strings.TrimSpace(rawBody)
	images := ticketDraftCopy(u.tk.newImages.Peek())
	switch {
	case subject == "":
		u.tk.actionErr.Set(i18n.T("请填写工单主题", "Enter a subject"))
		return
	case body == "" && len(images) == 0:
		u.tk.actionErr.Set(i18n.T("请填写工单内容或添加图片", "Enter a message or add an image"))
		return
	}
	level := u.tk.level.Peek()
	u.tk.actionErr.Set("")
	u.tk.sending.Set(true)
	u.ticketAsync(session, 3*time.Minute, func(ctx context.Context) func() {
		refs, err := u.ticketUploadDrafts(ctx, images)
		if err == nil {
			err = u.app.TicketCreate(ctx, subject, level, body, refs...)
		}
		return func() {
			u.ticketSubmitDone(rev, rawSubject, rawBody, level, images, err, done)
		}
	})
}

// ticketSubmitDone applies a finished create only when the draft it was
// sent from is still the one on screen. A reset, session switch or edited
// draft leaves the newer text and images untouched.
func (u *UI) ticketSubmitDone(rev uint64, rawSubject, rawBody string, level int, images []*ticketDraftImage, err error, done func()) {
	u.tk.sending.Set(false)
	if rev != u.tk.composeRev || rawSubject != u.tk.subject.Peek() || rawBody != u.tk.body.Peek() ||
		level != u.tk.level.Peek() || !slices.Equal(images, u.tk.newImages.Peek()) {
		return
	}
	if err != nil {
		u.tk.actionErr.Set(err.Error())
		return
	}
	u.ticketResetCompose()
	if done != nil {
		done()
	}
}

func (u *UI) ticketReply(id int) {
	session := u.ticketSession()
	if session == nil || id <= 0 || id != u.tk.detailID.Peek() || u.tk.replying.Peek() {
		return
	}
	rev, draft := u.tk.threadRev, u.tk.reply.Peek()
	message := strings.TrimSpace(draft)
	images := ticketDraftCopy(u.tk.replyImages.Peek())
	if message == "" && len(images) == 0 {
		u.tk.actionErr.Set(i18n.T("请填写回复内容或添加图片", "Enter a reply or add an image"))
		return
	}
	u.tk.actionErr.Set("")
	u.tk.replying.Set(true)
	u.ticketAsync(session, 3*time.Minute, func(ctx context.Context) func() {
		refs, err := u.ticketUploadDrafts(ctx, images)
		if err == nil {
			err = u.app.TicketReply(ctx, id, message, refs...)
		}
		return func() { u.ticketReplyDone(id, rev, draft, images, err) }
	})
}

func (u *UI) ticketReplyDone(id int, rev uint64, draft string, images []*ticketDraftImage, err error) {
	u.tk.replying.Set(false)
	if rev != u.tk.threadRev || id != u.tk.detailID.Peek() {
		return
	}
	if err != nil {
		u.tk.actionErr.Set(err.Error())
		return
	}
	if draft == u.tk.reply.Peek() && slices.Equal(images, u.tk.replyImages.Peek()) {
		u.tk.reply.Set("")
		u.tk.replyImages.Set(nil)
	}
	u.ticketLoad(id)
}

func (u *UI) ticketClose(id int) {
	session := u.ticketSession()
	if session == nil || id <= 0 || u.tk.closing.Peek() {
		return
	}
	u.tk.actionErr.Set("")
	u.tk.closing.Set(true)
	u.tk.closingOne.Set(id)
	rev := u.tk.threadRev
	u.ticketAsync(session, 45*time.Second, func(ctx context.Context) func() {
		err := u.app.TicketClose(ctx, id)
		return func() {
			u.tk.closing.Set(false)
			u.tk.closingOne.Set(0)
			if rev != u.tk.threadRev || id != u.tk.detailID.Peek() || id != u.tk.closeID.Peek() {
				return
			}
			if err != nil {
				u.tk.actionErr.Set(err.Error())
				return
			}
			u.tk.closeDlg.Set(false)
			u.ticketLoad(id)
		}
	})
}

func ticketState(t TicketView) (word string, col func(*pal) style.Color) {
	switch {
	case t.Status == xboard.TicketStatusClosed:
		return i18n.T("已关闭", "Closed"), func(p *pal) style.Color { return p.faint }
	case t.Unread:
		return i18n.T("未读", "Unread"), func(p *pal) style.Color { return p.signal }
	case t.ReplyStatus == xboard.TicketReplyReplied:
		return i18n.T("已回复", "Replied"), func(p *pal) style.Color { return p.good }
	default:
		return i18n.T("待回复", "Waiting"), func(p *pal) style.Color { return p.mute }
	}
}

func ticketLevelCol(p *pal, level int) style.Color {
	switch level {
	case 2:
		return p.signal
	case 1:
		return p.warn
	default:
		return p.mute
	}
}

func (u *UI) ticketsErrorLine(p *pal) {
	ui.Show(func() bool { return u.tk.actionErr.Get() != "" }, func() {
		ui.Text(u.tk.actionErr.Get).Style(style.FontSize(textMeta), style.LineHeight(leadText), style.TextColor(p.signal))
	})
}

// ---- Desktop ----

func (u *UI) ticketsDeskPage(p *pal) {
	pageFrame(ui.Column().Key("tickets-page"), p).Children(func() {
		u.ticketsBar(p)
		ui.Box().Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
			ui.Show(func() bool { return !u.xb.has.Get() }, func() {
				u.ticketsSignedOut(p, false)
			}, func() {
				u.ticketsDeskBody(p)
			})
		})
	})
}

func (u *UI) ticketsBar(p *pal) {
	pageBar(p, "tickets-bar", func() {
		ui.Text(i18n.T("工单", "Tickets")).Style(style.FontSize(textPage), style.FontWeight(700), style.TextColor(p.ink)).Role(ui.RoleHeading)
		ui.Show(func() bool { return u.snap.Get().TicketUnread > 0 }, func() {
			ui.Text(func() string {
				return fmt.Sprintf(i18n.T("%d 条未读", "%d unread"), u.snap.Get().TicketUnread)
			}).Style(style.FontSize(textMeta), style.TextColor(p.signal))
		})
		ui.Spacer()
		u.ticketsErrorLine(p)
		ui.Show(func() bool { return u.xb.has.Get() }, func() {
			u.ticketsRefreshButton(p)
			b := button(p, i18n.T("新建工单", "New ticket"), ctlPrimary, barCtl(p)).Key("ticket-new")
			b.OnClick(u.ticketOpenCompose)
		})
	})
}

func (u *UI) ticketsRefreshButton(p *pal) {
	ui.DynamicOn(u.tk.refreshing.Get, func(busy bool) {
		word := i18n.T("刷新", "Refresh")
		b := button(p, word, ctlPlain, barCtl(p)).Key("tickets-refresh")
		if busy {
			b.Disabled(true).Busy(true)
		}
		b.OnClick(func() {
			if !busy {
				u.ticketRefresh()
			}
		})
	})
}

func (u *UI) ticketsSignedOut(p *pal, phone bool) {
	if phone {
		ui.Column().Style(style.Grow(1), style.Basis(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(space3), style.Padding(space4, phoneX)).Children(func() {
			ui.Text(i18n.T("登录后查看工单", "Sign in to see your tickets")).Style(style.FontSize(phoneTextTitle), style.FontWeight(600), style.TextColor(p.ink))
			ui.Text(i18n.T("使用面板账号即可接收客服回复。", "Use your panel account to receive replies from support.")).Style(style.FontSize(phoneTextBody), style.LineHeight(leadText), style.TextColor(p.mute))
			b := phoneBtn(p, i18n.T("登录面板账号", "Sign in"), true).Key("tickets-login")
			b.OnClick(func() { u.xb.dlg.Set(true) })
		})
		return
	}
	ui.Column().Style(style.Grow(1), style.Basis(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(space3), style.Padding(space4, paneX)).Children(func() {
		ui.Text(i18n.T("登录后查看工单", "Sign in to see your tickets")).Style(style.FontSize(textSection), style.FontWeight(600), style.TextColor(p.ink))
		ui.Text(i18n.T("工单与面板账号同步；客服回复后这里会显示未读数量。", "Tickets follow your panel account; replies from support show up here as unread.")).Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.mute))
		b := button(p, i18n.T("登录面板账号", "Sign in"), ctlPrimary, ctlM).Key("tickets-login")
		b.OnClick(func() { u.xb.dlg.Set(true) })
	})
}

func (u *UI) ticketsDeskBody(p *pal) {
	ui.Show(func() bool {
		return len(u.snap.Get().Tickets) == 0 && !u.snap.Get().TicketLoaded && u.tk.refreshing.Get()
	}, func() {
		ui.Column().Style(style.Grow(1), style.Basis(0), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Text(i18n.T("正在读取工单…", "Loading tickets…")).Style(style.FontSize(textBody), style.TextColor(p.mute))
		})
	}, func() {
		ui.Show(func() bool { return len(u.snap.Get().Tickets) == 0 && u.snap.Get().TicketErr != "" }, func() {
			ui.Column().Style(style.Grow(1), style.Basis(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(space3), style.Padding(space4, paneX)).Children(func() {
				ui.Text(i18n.T("读取工单失败", "Couldn't load tickets")).Style(style.FontSize(textSection), style.FontWeight(600), style.TextColor(p.ink))
				ui.Text(u.snap.Get().TicketErr).Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.signal))
				b := button(p, i18n.T("重试", "Try again"), ctlPlain, ctlM).Key("tickets-retry")
				b.OnClick(u.ticketRefresh)
			})
		}, func() {
			u.ticketsDeskSplit(p)
		})
	})
}

func (u *UI) ticketsDeskSplit(p *pal) {
	ui.Row().Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
		// The list.
		ui.Column().Style(style.Width(330), style.NoShrink(true), style.MinHeight(0), style.BorderColor(p.hair), style.BorderWidth(0, 1, 0, 0)).Children(func() {
			ui.ScrollView().Key("ticket-list").Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
				ui.Column().Style(style.Padding(space2, 0)).Children(func() {
					tickets := ui.NewMemoFunc(func() []TicketView { return u.snap.Get().Tickets }, slices.Equal)
					ui.Show(func() bool { return len(tickets.Get()) == 0 }, func() {
						ui.Column().Style(style.Padding(space4, paneX), style.Gap(space2)).Children(func() {
							ui.Text(i18n.T("暂无工单", "No tickets yet")).Style(style.FontSize(textBody), style.FontWeight(600), style.TextColor(p.ink))
							ui.Text(i18n.T("遇到问题？点击「新建工单」联系客服。", "Need help? Choose 新建工单 to contact support.")).Style(style.FontSize(textMeta), style.LineHeight(leadText), style.TextColor(p.mute))
						})
					}, func() {
						ui.For(tickets, func(t TicketView) int { return t.ID }, func(t TicketView) {
							u.ticketDeskRow(p, t)
						})
					})
				})
			})
		})
		// The open thread, or what the list is for.
		ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(0)).Children(func() {
			ui.DynamicOn(func() int { return u.tk.open.Get() }, func(id int) {
				if id <= 0 {
					ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(space2), style.Padding(space4, paneX)).Children(func() {
						ui.Text(i18n.T("选择一张工单", "Choose a ticket")).Style(style.FontSize(textSection), style.FontWeight(600), style.TextColor(p.ink))
						ui.Text(i18n.T("查看客服回复，或新建工单。", "Read the conversation, or open a new ticket.")).Style(style.FontSize(textBody), style.TextColor(p.mute))
					})
					return
				}
				u.ticketDeskThread(p, id)
			})
		})
	})
}

func (u *UI) ticketDeskRow(p *pal, t TicketView) {
	word, col := ticketState(t)
	b := ui.ButtonBase().Key("ticket-row-" + strconv.Itoa(t.ID)).Label(t.Subject)
	b.Style(style.Direction(style.Vertical), style.Width(style.Fill), style.Padding(space2, space2), style.Gap(4), style.Radius(p.r(radiusCard)), style.Align(style.Start),
		style.Pressed(style.Background(p.hair2)),
		style.When(func() bool { return u.tk.open.Get() == t.ID }, style.Background(p.hair2)))
	b.OnClick(func() { u.ticketOpen(t.ID) })
	b.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Show(func() bool { return t.Unread }, func() {
				ui.Box().Style(style.Width(7), style.Height(7), style.Radius(p.r(radiusPill)), style.Background(p.signal), style.NoShrink(true))
			})
			ui.Text(t.Subject).Style(style.FontSize(textBody), style.FontWeight(600), style.TextColor(p.ink), style.MaxLines(1), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
			ui.Text(fmt.Sprintf("L%d", t.Level)).Style(style.FontSize(10), style.FontWeight(600), style.TextColor(ticketLevelCol(p, t.Level)), style.NoShrink(true))
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(word).Style(style.FontSize(textMeta), style.TextColor(col(p)), style.NoShrink(true))
			ui.Spacer()
			ui.Text(ticketTime(t.UpdatedAt)).Style(style.FontSize(textMeta), style.TextColor(p.faint), style.NoShrink(true))
		})
	})
}

func (u *UI) ticketDeskThread(p *pal, id int) {
	// Capture the current detail only while it belongs to this ticket; the
	// list gives the subject before the first response arrives.
	ui.Dynamic(func() {
		th := u.tk.detail.Get()
		if th.id != id {
			th = ticketThread{id: id}
		}
		ui.Column().Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
			u.ticketThreadHead(p, id, th.ticket, false)
			ui.ScrollView().Key("ticket-thread").Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
				ui.Column().Style(style.Padding(space3, paneX, space3, paneX), style.Gap(space3)).Children(func() {
					ui.Show(func() bool { return u.tk.loading.Get() }, func() {
						ui.Text(i18n.T("正在读取…", "Loading…")).Style(style.FontSize(textMeta), style.TextColor(p.mute))
					})
					ui.Show(func() bool { return u.tk.detailErr.Get() != "" }, func() {
						ui.Column().Style(style.Gap(space2)).Children(func() {
							ui.Text(u.tk.detailErr.Get).Style(style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(p.signal))
							b := button(p, i18n.T("重试", "Try again"), ctlPlain, ctlS).Key("ticket-thread-retry")
							b.OnClick(func() { u.ticketLoad(id) })
						})
					})
					ui.Show(func() bool { return th.loaded && len(th.messages) == 0 }, func() {
						ui.Text(i18n.T("这张工单还没有消息。", "This ticket has no messages yet.")).Style(style.FontSize(textBody), style.TextColor(p.mute))
					})
					for mi, m := range th.messages {
						u.ticketMessageBubble(p, m, false, mi)
					}
				})
			})
			ui.Show(func() bool { return th.ticket.Status != xboard.TicketStatusClosed }, func() {
				u.ticketReplyComposer(p, id, false)
			})
		})
	})
}

func (u *UI) ticketThreadHead(p *pal, id int, t xboard.Ticket, phone bool) {
	// Before the detail response, use the list's subject.
	subject := t.Subject
	if subject == "" {
		for _, tv := range u.snap.Get().Tickets {
			if tv.ID == id {
				subject = tv.Subject
				break
			}
		}
	}
	if subject == "" {
		subject = i18n.T("工单 #%d", "Ticket #%d")
		if strings.Contains(subject, "%d") {
			subject = fmt.Sprintf(subject, id)
		}
	}
	if phone {
		return
	}
	ui.Column().Style(style.Gap(6), style.Padding(space3, paneX, space3, paneX), style.BorderColor(p.hair), style.BorderWidth(0, 0, 1, 0), style.NoShrink(true)).Children(func() {
		ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
			ui.Text(subject).Style(style.FontSize(textSection), style.FontWeight(600), style.TextColor(p.ink), style.Grow(1), style.MinWidth(0), style.MaxLines(2), style.Ellipsis("…")).Role(ui.RoleHeading)
			if t.ID != 0 {
				ui.Text(TicketLevelName(t.Level)).Style(style.FontSize(textMeta), style.TextColor(ticketLevelCol(p, t.Level)))
			}
		})
		ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
			if t.ID != 0 {
				if t.Status == xboard.TicketStatusClosed {
					ui.Text(i18n.T("已关闭", "Closed")).Style(style.FontSize(textMeta), style.TextColor(p.faint))
				} else if t.ReplyStatus == xboard.TicketReplyReplied {
					ui.Text(i18n.T("客服已回复", "Replied by support")).Style(style.FontSize(textMeta), style.TextColor(p.good))
				} else {
					ui.Text(i18n.T("等待客服回复", "Waiting for support")).Style(style.FontSize(textMeta), style.TextColor(p.mute))
				}
				ui.Text("#"+strconv.Itoa(t.ID)).Style(style.FontSize(textMeta), style.TextColor(p.faint))
				if t.CreatedAt > 0 {
					ui.Text(ticketTime(t.CreatedAt)).Style(style.FontSize(textMeta), style.TextColor(p.faint))
				}
			}
		})
	})
}

func (u *UI) ticketMessageBubble(p *pal, m xboard.TicketMessage, phone bool, mi int) {
	align := style.Start
	if m.IsMe {
		align = style.End
	}
	ui.Column().Style(style.Width(style.Fill), style.Align(align), style.Gap(3)).Children(func() {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			who := i18n.T("客服", "Support")
			if m.IsMe {
				who = i18n.T("我", "Me")
			}
			ui.Text(who).Style(style.FontSize(textMeta), style.TextColor(p.mute))
			ui.Text(ticketMessageTime(m.CreatedAt)).Style(style.FontSize(textMeta), style.TextColor(p.faint))
		})
		if m.Message != "" {
			bg := p.card
			col := p.ink
			edge := p.hair
			if m.IsMe {
				bg = p.accent.Mix(p.card, .78)
				edge = p.accent.Mix(p.card, .55)
			}
			maxW := style.Percent(82)
			if phone {
				maxW = style.Percent(88)
			}
			ui.Text(m.Message).Style(style.MaxWidth(maxW), style.Padding(9, 12), style.Radius(p.r(radiusCard)), style.Background(bg), style.BorderWidth(1), style.BorderColor(edge),
				style.FontSize(textBody), style.LineHeight(leadText), style.TextColor(col))
		}
		if len(m.Images) > 0 {
			u.ticketMessageImages(p, m.Images, phone, mi)
		}
	})
}

// ticketImagePicker shows the picked images for the new-ticket form or the
// reply composer, with buttons to add and remove them.
func (u *UI) ticketImagePicker(p *pal, dest *ui.Signal[[]*ticketDraftImage], key string, phone bool) {
	ui.Dynamic(func() {
		list := dest.Get()
		busy := u.tk.sending.Get() || u.tk.replying.Get()
		ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
				var b ui.Element
				if phone {
					b = phoneBtnSmall(p, i18n.T("添加图片", "Add images"))
				} else {
					b = button(p, i18n.T("添加图片", "Add images"), ctlPlain, ctlS)
				}
				b.Key(key + "-add")
				if busy || len(list) >= xboard.TicketImageLimit {
					b.Disabled(true)
				}
				b.OnClick(func() {
					if !busy && len(list) < xboard.TicketImageLimit {
						u.ticketPickImages(dest)
					}
				})
				ui.Text(func() string {
					if len(list) == 0 {
						return fmt.Sprintf(i18n.T("最多 %d 张，每张不超过 2MB", "Up to %d images, 2MB each"), xboard.TicketImageLimit)
					}
					return fmt.Sprintf(i18n.T("已选 %d/%d 张，每张不超过 2MB", "%d/%d selected, 2MB each"), len(list), xboard.TicketImageLimit)
				}).Style(style.FontSize(textMeta), style.TextColor(p.mute))
			})
			if len(list) > 0 {
				ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Start)).Children(func() {
					for i, img := range list {
						i, img := i, img
						if img == nil {
							continue
						}
						u.ticketDraftThumb(p, img, key+"-"+strconv.Itoa(i), phone, busy, func() { u.ticketRemoveImage(dest, i) })
					}
				})
			}
		})
	})
}

func (u *UI) ticketDraftThumb(p *pal, img *ticketDraftImage, key string, phone, busy bool, remove func()) {
	size := float32(60)
	if phone {
		size = 56
	}
	ui.Box().Key(key).Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Radius(p.r(radiusCard)), style.Overflow(style.Clip),
		style.BorderWidth(1), style.BorderColor(p.hair), style.Background(p.hair2)).Children(func() {
		view := ui.ButtonBase().Key(key + "-view").Label(i18n.T("查看图片", "View image")).OnClick(func() {
			u.tk.viewer.Set(&ticketImageView{Name: img.Name, Src: img.Src})
		})
		view.Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Width(style.Fill), style.Height(style.Fill), style.Padding(0), style.Radius(0), style.Pressed(style.Opacity(.82)))
		view.Children(func() {
			ui.Image(func() ui.ImageSource { return img.Src }).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
		})
		x := ui.ButtonBase().Key(key + "-remove").Label(i18n.T("移除图片", "Remove image")).OnClick(func() {
			if !busy {
				remove()
			}
		})
		x.Style(style.Position(style.Absolute), style.Right(2), style.Top(2), style.Width(20), style.Height(20), style.Padding(0), style.Radius(p.r(radiusPill)),
			style.Background(p.ink.Alpha(.74)), style.Align(style.Center), style.Justify(style.Center), style.ZIndex(1))
		if busy {
			x.Disabled(true)
		}
		x.Children(func() {
			ui.Text("×").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(p.card), style.NoWrap(true))
		})
	})
}

func (u *UI) ticketPickImages(dest *ui.Signal[[]*ticketDraftImage]) {
	session := u.ticketSession()
	if session == nil || dest == nil || u.tk.sending.Peek() || u.tk.replying.Peek() {
		return
	}
	u.tk.actionErr.Set("")
	thread, compose := u.tk.threadRev, u.tk.composeRev
	u.ticketAsync(session, 2*time.Minute, func(ctx context.Context) func() {
		picked, err := u.app.PickTicketImages(ctx)
		var drafts []*ticketDraftImage
		if err == nil {
			for _, im := range picked {
				src, derr := ui.DecodeImage(im.Data)
				if derr != nil {
					err = fmt.Errorf(i18n.T("无法读取图片「%s」", "Couldn't read image %q"), im.Name)
					break
				}
				drafts = append(drafts, &ticketDraftImage{Name: im.Name, Data: im.Data, Src: src})
			}
		}
		return func() {
			if (dest == u.tk.replyImages && thread != u.tk.threadRev) || (dest == u.tk.newImages && compose != u.tk.composeRev) {
				return
			}
			if err != nil {
				u.tk.actionErr.Set(err.Error())
				return
			}
			if len(drafts) == 0 {
				return
			}
			cur := dest.Peek()
			if len(cur)+len(drafts) > xboard.TicketImageLimit {
				u.tk.actionErr.Set(fmt.Sprintf(i18n.T("每张工单或回复最多添加 %d 张图片", "A ticket or reply can have at most %d images"), xboard.TicketImageLimit))
				return
			}
			dest.Set(append(append([]*ticketDraftImage(nil), cur...), drafts...))
		}
	})
}

func (u *UI) ticketRemoveImage(dest *ui.Signal[[]*ticketDraftImage], idx int) {
	if u.tk.sending.Peek() || u.tk.replying.Peek() {
		return
	}
	cur := dest.Peek()
	if idx < 0 || idx >= len(cur) {
		return
	}
	next := make([]*ticketDraftImage, 0, len(cur)-1)
	next = append(next, cur[:idx]...)
	next = append(next, cur[idx+1:]...)
	dest.Set(next)
	u.tk.actionErr.Set("")
}

// ticketImage returns the cached download state for a panel image address,
// starting a download the first time it is asked for. The cache keeps at
// most ticketImageCacheLimit decoded images and evicts the least recently
// used one first.
func (u *UI) ticketImage(ref string) *ticketImageState {
	if ref == "" {
		return &ticketImageState{err: i18n.T("图片不可用", "Image unavailable")}
	}
	if u.tk.images == nil {
		u.tk.images = map[string]*ticketImageState{}
	}
	if st := u.tk.images[ref]; st != nil {
		u.touchTicketImage(ref)
		return st
	}
	if len(u.tk.imageOrder) == 0 && len(u.tk.images) > 0 {
		// Test fixtures and older state may populate the map directly.
		keys := make([]string, 0, len(u.tk.images))
		for key := range u.tk.images {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		u.tk.imageOrder = keys
	}
	st := &ticketImageState{}
	u.tk.images[ref] = st
	u.tk.imageOrder = append(u.tk.imageOrder, ref)
	for len(u.tk.images) > ticketImageCacheLimit && len(u.tk.imageOrder) > 0 {
		victim := u.tk.imageOrder[0]
		u.tk.imageOrder = u.tk.imageOrder[1:]
		if victim == ref {
			// Keep the image being requested and evict the next oldest.
			u.tk.imageOrder = append(u.tk.imageOrder, victim)
			continue
		}
		delete(u.tk.images, victim)
	}
	if u.app == nil {
		st.err = i18n.T("图片不可用", "Image unavailable")
		return st
	}
	u.ticketFetchImage(ref)
	return st
}

// touchTicketImage moves ref to the most-recent end of the cache order.
func (u *UI) touchTicketImage(ref string) {
	for i, key := range u.tk.imageOrder {
		if key != ref {
			continue
		}
		copy(u.tk.imageOrder[i:], u.tk.imageOrder[i+1:])
		u.tk.imageOrder[len(u.tk.imageOrder)-1] = ref
		return
	}
	u.tk.imageOrder = append(u.tk.imageOrder, ref)
}

func (u *UI) ticketFetchImage(ref string) {
	st := u.tk.images[ref]
	session := u.ticketSession()
	if st == nil || session == nil {
		return
	}
	st.loading = true
	st.err = ""
	u.ticketAsync(session, 30*time.Second, func(ctx context.Context) func() {
		data, err := u.app.TicketImage(ctx, ref)
		var src ui.ImageSource
		if err == nil {
			src, err = ui.DecodeImage(data)
			if err != nil {
				err = errors.New(i18n.T("无法解析这张图片，请确认格式正确", "Couldn't read this image; check that it is valid"))
			}
		}
		return func() {
			if u.tk.images[ref] != st {
				return
			}
			st.loading = false
			if err != nil {
				st.err = err.Error()
				st.src = nil
			} else {
				st.err = ""
				st.src = src
			}
			u.tk.imageRev.Set(u.tk.imageRev.Peek() + 1)
		}
	})
}

func (u *UI) ticketRetryImage(ref string) {
	if u.app == nil {
		return
	}
	st := u.ticketImage(ref)
	if st.loading {
		return
	}
	u.ticketFetchImage(ref)
	u.tk.imageRev.Set(u.tk.imageRev.Peek() + 1)
}

func (u *UI) ticketMessageImages(p *pal, refs []string, phone bool, mi int) {
	size := float32(112)
	if phone {
		size = 96
	}
	ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Start)).Children(func() {
		for ii, ref := range refs {
			ref, ii := ref, ii
			ui.Dynamic(func() {
				_ = u.tk.imageRev.Get()
				st := u.ticketImage(ref)
				key := fmt.Sprintf("ticket-image-%d-%d", mi, ii)
				ui.Box().Key(key).Style(style.Width(size), style.Height(size), style.Radius(p.r(radiusCard)), style.Overflow(style.Clip),
					style.BorderWidth(1), style.BorderColor(p.hair), style.Background(p.hair2), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					switch {
					case st == nil || st.loading:
						ui.Text(i18n.T("加载中…", "Loading…")).Style(style.FontSize(textMeta), style.TextColor(p.mute))
					case st.err != "":
						b := ui.ButtonBase().Key(key + "-retry").Label(i18n.T("加载失败，点击重试", "Couldn't load; try again")).OnClick(func() {
							u.ticketRetryImage(ref)
						})
						b.Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(space2), style.Align(style.Center), style.Justify(style.Center), style.Gap(2),
							style.Background(p.paper), style.Pressed(style.Background(p.hair2)))
						b.Children(func() {
							ui.Text(i18n.T("加载失败", "Couldn't load")).Style(style.FontSize(textMeta), style.FontWeight(600), style.TextColor(p.signal))
							ui.Text(i18n.T("点击重试", "Try again")).Style(style.FontSize(textMeta), style.TextColor(p.mute))
						})
					default:
						b := ui.ButtonBase().Key(key + "-view").Label(i18n.T("查看图片", "View image")).OnClick(func() {
							u.tk.viewer.Set(&ticketImageView{Src: st.src})
						})
						b.Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(0), style.Pressed(style.Opacity(.82)))
						b.Children(func() {
							ui.Image(func() ui.ImageSource { return st.src }).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
						})
					}
				})
			})
		}
	})
}

func (u *UI) ticketImageViewer(p *pal) {
	ui.DialogFor(u.tk.viewer, func(v *ticketImageView, panel ui.Element) {
		panel.Key("ticket-image-viewer")
		dialogBox(panel, p, 820, func() {
			ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
				title := i18n.T("查看图片", "View image")
				if v.Name != "" {
					title = v.Name
				}
				ui.Text(title).Style(style.FontSize(textSection), style.FontWeight(600), style.TextColor(p.ink), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.Ellipsis("…"))
				b := button(p, i18n.T("关闭", "Close"), ctlPlain, ctlS).Key("ticket-image-close")
				b.OnClick(func() { u.tk.viewer.Set(nil) })
			})
			ui.Box().Style(style.Width(style.Fill), style.Height(func() float32 {
				win := ui.Current().Size().Get()
				return max(160, min(620, win.Height-210))
			}), style.Radius(p.r(radiusCard)), style.Background(p.hair2), style.Overflow(style.Clip)).Children(func() {
				ui.Image(func() ui.ImageSource { return v.Src }).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill))
			})
		})
	})
}

// ticketReplyBox is the text area of a reply or a new ticket.
func (u *UI) ticketArea(p *pal, sig *ui.Signal[string], key, placeholder string, lines int) {
	in := ui.TextAreaBase(sig).Lines(lines, lines+3).Placeholder(placeholder).Key(key).Label(placeholder)
	in.Style(style.Width(style.Fill), style.MinHeight(float32(38+lines*20)), style.Padding(8, 10), style.Radius(p.r(ctlR)), controlEdge(p),
		style.FontSize(textBody), style.Background(p.paper), style.TextColor(p.ink)).FocusRing(false)
	fieldState(in, p)
}

func (u *UI) ticketReplyComposer(p *pal, id int, phone bool) {
	var padX float32 = paneX
	if phone {
		padX = phoneX
	}
	ui.Column().Style(style.NoShrink(true), style.Gap(space2), style.Padding(space2, padX, space3, padX), style.BorderColor(p.hair), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		u.ticketArea(p, u.tk.reply, "ticket-reply-input", i18n.T("写下回复…", "Write a reply…"), 2)
		u.ticketImagePicker(p, u.tk.replyImages, "ticket-reply-images", phone)
		u.ticketsErrorLine(p)
		ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
			if !phone {
				u.ticketCloseButton(p, id, ctlDanger, ctlS)
			}
			ui.Spacer()
			if phone {
				u.ticketCloseButton(p, id, ctlQuiet, ctlS)
			}
			ui.DynamicOn(u.tk.replying.Get, func(busy bool) {
				word := i18n.T("发送回复", "Send reply")
				if busy {
					word = i18n.T("发送中…", "Sending…")
				}
				var b ui.Element
				if phone {
					b = phoneBtn(p, word, true).Key("ticket-reply-send")
					if busy {
						b.Disabled(true).Busy(true)
					}
				} else {
					b = button(p, word, ctlPrimary, ctlS).Key("ticket-reply-send")
					if busy {
						b.Disabled(true).Busy(true)
					}
				}
				b.OnClick(func() {
					if !busy {
						u.ticketReply(id)
					}
				})
			})
		})
	})
}

func (u *UI) ticketCloseButton(p *pal, id int, kind ctlKind, h float32) {
	b := button(p, i18n.T("关闭工单", "Close ticket"), kind, h).Key("ticket-close")
	b.OnClick(func() { u.tk.actionErr.Set(""); u.tk.closeID.Set(id); u.tk.closeDlg.Set(true) })
}

func (u *UI) ticketAreaField(p *pal, sig *ui.Signal[string], key, placeholder string) {
	u.xbCaption(p, placeholder)
	u.ticketArea(p, sig, key, placeholder, 3)
}

func (u *UI) ticketLevelRow(p *pal) {
	u.xbCaption(p, i18n.T("优先级", "Priority"))
	ui.Row().Style(style.Gap(space2), style.Align(style.Center)).Children(func() {
		for lv := 0; lv <= 2; lv++ {
			lv := lv
			sel := func() bool { return u.tk.level.Get() == lv }
			b := ui.ButtonBase().Key("ticket-level-" + strconv.Itoa(lv)).Label(TicketLevelName(lv)).OnClick(func() { u.tk.level.Set(lv) })
			b.Style(style.Height(ctlM), style.Padding(0, 14), style.Radius(p.r(ctlR)), style.BorderWidth(1), style.Align(style.Center), style.Justify(style.Center),
				style.BorderColor(func() style.Color {
					if sel() {
						return p.accent
					}
					return p.hair
				}),
				style.Background(func() style.Color {
					if sel() {
						return p.accent.Mix(p.card, .76)
					}
					return p.card
				}), style.Pressed(style.Background(p.hair2)))
			b.Children(func() {
				ui.Text(TicketLevelName(lv)).Style(style.FontSize(textMeta), style.FontWeight(600), style.TextColor(func() style.Color {
					if sel() {
						return p.ink
					}
					return p.ink2
				}))
			})
		}
	})
}

func (u *UI) ticketsComposeDialog(p *pal) {
	ui.Dialog(u.tk.compose, func(panel ui.Element) {
		panel.Key("ticket-compose-dialog")
		dialogBox(panel, p, 480, func() {
			dialogTitle(p, i18n.T("新建工单", "New ticket"))
			u.xbCaption(p, i18n.T("主题", "Subject"))
			sub := ui.TextInput(u.tk.subject).Placeholder(i18n.T("一句话说明问题", "One line about the problem")).Key("ticket-subject").Label(i18n.T("主题", "Subject")).OnChange(func() {
				if u.tk.actionErr.Peek() != "" {
					u.tk.actionErr.Set("")
				}
			})
			ctlField(sub, p, ctlM).Style(style.Width(style.Fill))
			u.ticketLevelRow(p)
			u.ticketAreaField(p, u.tk.body, "ticket-body", i18n.T("请描述遇到的问题", "Describe the problem"))
			u.ticketImagePicker(p, u.tk.newImages, "ticket-new-images", false)
			u.ticketsErrorLine(p)
			ui.DynamicOn(u.tk.sending.Get, func(busy bool) {
				dialogFoot(func() {
					cancel := button(p, i18n.T("取消", "Cancel"), ctlPlain, ctlM).Key("ticket-cancel")
					if busy {
						cancel.Disabled(true)
					}
					cancel.OnClick(func() {
						if !busy {
							u.tk.compose.Set(false)
						}
					})
					word := i18n.T("提交工单", "Submit ticket")
					if busy {
						word = i18n.T("提交中…", "Submitting…")
					}
					send := button(p, word, ctlPrimary, ctlM).Key("ticket-submit")
					if busy {
						send.Disabled(true).Busy(true)
					}
					send.OnClick(func() {
						if !busy {
							u.ticketSubmit(func() { u.tk.compose.Set(false) })
						}
					})
				})
			})
		})
	})
}

func (u *UI) ticketsCloseDialog(p *pal) {
	ui.Dialog(u.tk.closeDlg, func(panel ui.Element) {
		panel.Key("ticket-close-dialog")
		id := u.tk.closeID.Get()
		dialogBox(panel, p, 400, func() {
			dialogTitle(p, i18n.T("关闭工单？", "Close this ticket?"))
			dialogText(p, i18n.T("关闭后将不能再回复；如有需要，可以新建另一张工单。", "Once closed it can't be replied to; you can open another ticket if needed."))
			u.ticketsErrorLine(p)
			ui.DynamicOn(u.tk.closing.Get, func(busy bool) {
				dialogFoot(func() {
					cancel := button(p, i18n.T("取消", "Cancel"), ctlPlain, ctlM).Key("ticket-close-cancel")
					if busy {
						cancel.Disabled(true)
					}
					cancel.OnClick(func() {
						if !busy {
							u.tk.closeDlg.Set(false)
						}
					})
					word := i18n.T("确认关闭", "Close ticket")
					if busy {
						word = i18n.T("正在关闭…", "Closing…")
					}
					ok := button(p, word, ctlDanger, ctlM).Key("ticket-close-ok")
					if busy {
						ok.Disabled(true).Busy(true)
					}
					ok.OnClick(func() {
						if !busy {
							u.ticketClose(id)
						}
					})
				})
			})
		})
	})
}

// ---- Phone ----

func (u *UI) ticketsPhonePage(p *pal) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.NoShrink(true), style.Align(style.Center), style.Padding(0, phoneX, 0, 0)).Children(func() {
			phoneTitle(p, i18n.T("工单", "Tickets")).Style(style.Grow(1))
			ui.Show(func() bool { return u.xb.has.Get() }, func() { u.ticketsRefreshButton(p) })
		})
		ui.Show(func() bool { return !u.xb.has.Get() }, func() {
			u.ticketsSignedOut(p, true)
		}, func() {
			u.ticketsPhoneList(p)
		})
	})
}

func (u *UI) ticketsPhoneList(p *pal) {
	tickets := ui.NewMemoFunc(func() []TicketView { return u.snap.Get().Tickets }, slices.Equal)
	ui.Show(func() bool { return len(tickets.Get()) == 0 && !u.snap.Get().TicketLoaded && u.tk.refreshing.Get() }, func() {
		ui.Column().Style(style.Grow(1), style.Basis(0), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Text(i18n.T("正在读取工单…", "Loading tickets…")).Style(style.FontSize(phoneTextBody), style.TextColor(p.mute))
		})
	}, func() {
		ui.Show(func() bool { return len(tickets.Get()) == 0 && u.snap.Get().TicketErr != "" }, func() {
			ui.Column().Style(style.Grow(1), style.Basis(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(space3), style.Padding(space4, phoneX)).Children(func() {
				ui.Text(i18n.T("读取工单失败", "Couldn't load tickets")).Style(style.FontSize(phoneTextTitle), style.FontWeight(600), style.TextColor(p.ink))
				ui.Text(u.snap.Get().TicketErr).Style(style.FontSize(phoneTextBody), style.LineHeight(leadText), style.TextColor(p.signal), style.Align(style.Center))
				b := phoneBtn(p, i18n.T("重试", "Try again"), false).Key("tickets-retry")
				b.OnClick(u.ticketRefresh)
			})
		}, func() {
			ui.Show(func() bool { return len(tickets.Get()) == 0 }, func() {
				ui.Column().Style(style.Grow(1), style.Basis(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(space2), style.Padding(space4, phoneX)).Children(func() {
					ui.Text(i18n.T("暂无工单", "No tickets yet")).Style(style.FontSize(phoneTextTitle), style.FontWeight(600), style.TextColor(p.ink))
					ui.Text(i18n.T("点击下方按钮联系客服。", "Choose 新建工单 below to contact support.")).Style(style.FontSize(phoneTextBody), style.TextColor(p.mute))
				})
			}, func() {
				at := ui.NewScrollState()
				phoneTitleEdge(p, at)
				ui.ScrollView().Key("phone-tickets").TrackScroll(at).Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
					ui.Column().Style(style.Padding(space1, 0, space3, 0)).Children(func() {
						ui.For(tickets, func(t TicketView) int { return t.ID }, func(t TicketView) {
							u.ticketPhoneRow(p, t)
						})
					})
				})
			})
		})
	})
	// The dock to open a ticket stays at the foot of the list.
	ui.Column().Style(style.NoShrink(true), style.Padding(space2, phoneX, space3, phoneX), style.BorderColor(p.hair), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		u.ticketsErrorLine(p)
		ui.Show(func() bool { return u.snap.Get().TicketErr != "" && len(tickets.Get()) > 0 }, func() {
			ui.Text(u.snap.Get().TicketErr).Style(style.FontSize(phoneTextMeta), style.LineHeight(leadText), style.TextColor(p.signal))
		})
		b := phoneBtn(p, i18n.T("新建工单", "New ticket"), true).Key("ticket-new-phone")
		b.Style(style.Width(style.Fill))
		b.OnClick(func() {
			u.ticketResetCompose()
			u.phonePush("/tickets/new")
		})
	})
}

func (u *UI) ticketPhoneRow(p *pal, t TicketView) {
	word, col := ticketState(t)
	b := ui.ButtonBase().Key("ticket-phone-row-" + strconv.Itoa(t.ID)).Label(t.Subject)
	b.Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.MinHeight(64), style.Padding(space2, phoneX), style.Gap(space3), style.Align(style.Center), style.Pressed(style.Background(p.hair2)))
	b.OnClick(func() { u.phonePush("/tickets/" + strconv.Itoa(t.ID)) })
	b.Children(func() {
		if t.Unread {
			ui.Box().Style(style.Width(8), style.Height(8), style.Radius(p.r(radiusPill)), style.Background(p.signal), style.NoShrink(true))
		}
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(t.Subject).Style(style.FontSize(phoneTextRow), style.FontWeight(600), style.TextColor(p.ink), style.MaxLines(1), style.Ellipsis("…"))
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Text(word).Style(style.FontSize(phoneTextMeta), style.TextColor(col(p)))
				ui.Text(TicketLevelName(t.Level)).Style(style.FontSize(phoneTextMeta), style.TextColor(ticketLevelCol(p, t.Level)))
				ui.Text(ticketTime(t.UpdatedAt)).Style(style.FontSize(phoneTextMeta), style.TextColor(p.faint))
			})
		})
		phoneChevron(p.faint, false)
	})
}

func init() {
	phonePage("/tickets/new", func(u *UI, p *pal, r *ui.Route) {
		r.Title(i18n.T("新建工单", "New ticket"))
		u.ticketPhoneCompose(p, r)
	})
	phonePage("/tickets/{id}", func(u *UI, p *pal, r *ui.Route) {
		id, _ := strconv.Atoi(r.Param("id"))
		u.ticketPhoneDetail(p, r, id)
	})
}

func (u *UI) ticketPhoneCompose(p *pal, r *ui.Route) {
	shown := func() bool { return u.phoneShown(r) }
	ui.Watch(shown, func(on, _ bool) {
		if on && u.tk.subject.Peek() == "" && u.tk.body.Peek() == "" && len(u.tk.newImages.Peek()) == 0 {
			u.ticketResetCompose()
		}
	})
	ui.Column().Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
		ui.ScrollView().Key("ticket-compose").Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Gap(space2), style.Padding(space2, phoneX, space3, phoneX)).Children(func() {
				u.xbCaption(p, i18n.T("主题", "Subject"))
				sub := ui.TextInput(u.tk.subject).Placeholder(i18n.T("一句话说明问题", "One line about the problem")).Key("ticket-subject").Label(i18n.T("主题", "Subject")).OnChange(func() {
					if u.tk.actionErr.Peek() != "" {
						u.tk.actionErr.Set("")
					}
				})
				ctlField(sub, p, ctlM).Style(style.Width(style.Fill))
				u.ticketLevelRow(p)
				u.ticketAreaField(p, u.tk.body, "ticket-body", i18n.T("请描述遇到的问题", "Describe the problem"))
				u.ticketImagePicker(p, u.tk.newImages, "ticket-new-images", true)
				u.ticketsErrorLine(p)
				ui.DynamicOn(u.tk.sending.Get, func(busy bool) {
					word := i18n.T("提交工单", "Submit ticket")
					if busy {
						word = i18n.T("提交中…", "Submitting…")
					}
					b := phoneBtn(p, word, true).Key("ticket-submit-phone")
					b.Style(style.Width(style.Fill))
					if busy {
						b.Disabled(true).Busy(true)
					}
					b.OnClick(func() {
						if !busy {
							u.ticketSubmit(func() {
								u.phoneBack()
								u.ticketRefresh()
							})
						}
					})
				})
			})
		})
	})
	u.ticketImageViewer(p)
}

func (u *UI) ticketPhoneDetail(p *pal, r *ui.Route, id int) {
	shown := func() bool { return u.phoneShown(r) }
	ui.Watch(shown, func(on, _ bool) {
		if on {
			u.ticketLoad(id)
		}
	})
	title := ui.NewMemoFunc(func() string {
		th := u.tk.detail.Get()
		if th.id == id && th.ticket.Subject != "" {
			return th.ticket.Subject
		}
		for _, tv := range u.snap.Get().Tickets {
			if tv.ID == id {
				return tv.Subject
			}
		}
		return i18n.T("工单", "Ticket")
	}, func(a, b string) bool { return a == b })
	r.Title(title)
	ui.Column().Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
		ui.Show(shown, func() {
			ui.Dynamic(func() {
				th := u.tk.detail.Get()
				if th.id != id {
					th = ticketThread{id: id}
				}
				ui.Column().Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
					// Meta line under the page's title.
					ui.Show(func() bool { return th.ticket.ID != 0 }, func() {
						ui.Row().Style(style.NoShrink(true), style.Padding(0, phoneX, space1, phoneX), style.Gap(space2), style.Align(style.Center)).Children(func() {
							ui.Text(TicketLevelName(th.ticket.Level)).Style(style.FontSize(phoneTextMeta), style.TextColor(ticketLevelCol(p, th.ticket.Level)))
							if th.ticket.Status == xboard.TicketStatusClosed {
								ui.Text(i18n.T("已关闭", "Closed")).Style(style.FontSize(phoneTextMeta), style.TextColor(p.faint))
							} else if th.ticket.ReplyStatus == xboard.TicketReplyReplied {
								ui.Text(i18n.T("客服已回复", "Replied by support")).Style(style.FontSize(phoneTextMeta), style.TextColor(p.good))
							} else {
								ui.Text(i18n.T("等待客服回复", "Waiting for support")).Style(style.FontSize(phoneTextMeta), style.TextColor(p.mute))
							}
							ui.Text("#"+strconv.Itoa(th.ticket.ID)).Style(style.FontSize(phoneTextMeta), style.TextColor(p.faint))
						})
					})
					ui.ScrollView().Key("ticket-thread-phone").Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
						ui.Column().Style(style.Gap(space3), style.Padding(space2, phoneX, space3, phoneX)).Children(func() {
							ui.Show(func() bool { return u.tk.loading.Get() }, func() {
								ui.Text(i18n.T("正在读取…", "Loading…")).Style(style.FontSize(phoneTextMeta), style.TextColor(p.mute))
							})
							ui.Show(func() bool { return u.tk.detailErr.Get() != "" }, func() {
								ui.Column().Style(style.Gap(space2)).Children(func() {
									ui.Text(u.tk.detailErr.Get).Style(style.FontSize(phoneTextBody), style.LineHeight(leadText), style.TextColor(p.signal))
									b := phoneBtn(p, i18n.T("重试", "Try again"), false).Key("ticket-thread-retry")
									b.OnClick(func() { u.ticketLoad(id) })
								})
							})
							ui.Show(func() bool { return th.loaded && len(th.messages) == 0 }, func() {
								ui.Text(i18n.T("这张工单还没有消息。", "This ticket has no messages yet.")).Style(style.FontSize(phoneTextBody), style.TextColor(p.mute))
							})
							for mi, m := range th.messages {
								u.ticketMessageBubble(p, m, true, mi)
							}
						})
					})
					ui.Show(func() bool { return th.ticket.ID != 0 && th.ticket.Status != xboard.TicketStatusClosed }, func() {
						u.ticketReplyComposer(p, id, true)
					})
				})
			})
		})
	})
	u.ticketImageViewer(p)
}
