package main

import (
	"context"
	"errors"
	"testing"
)

func TestResetTicketSessionKeepsSignals(t *testing.T) {
	u := &UI{tk: newTicketsUI()}
	old := u.tk
	old.open.Set(7)
	old.detailID.Set(7)
	old.detail.Set(ticketThread{id: 7, loaded: true})
	old.loading.Set(true)
	old.detailErr.Set("old")
	old.refreshing.Set(true)
	old.sending.Set(true)
	old.replying.Set(true)
	old.closing.Set(true)
	old.actionErr.Set("old")
	old.compose.Set(true)
	old.subject.Set("subject")
	old.body.Set("body")
	old.level.Set(2)
	old.reply.Set("reply")
	old.closeDlg.Set(true)
	old.closeID.Set(7)
	old.closingOne.Set(7)
	old.newImages.Set([]*ticketDraftImage{{Name: "new"}})
	old.replyImages.Set([]*ticketDraftImage{{Name: "reply"}})
	old.viewer.Set(&ticketImageView{Name: "preview"})
	old.images["private"] = &ticketImageState{loading: true}
	old.imageRev.Set(4)

	u.resetTicketSession()
	if u.tk.open != old.open || u.tk.detail != old.detail || u.tk.reply != old.reply ||
		old.open.Peek() != 0 || old.detailID.Peek() != 0 || !sameTicketThread(old.detail.Peek(), ticketThread{}) ||
		old.loading.Peek() || old.detailErr.Peek() != "" || old.refreshing.Peek() || old.sending.Peek() ||
		old.replying.Peek() || old.closing.Peek() || old.actionErr.Peek() != "" || old.compose.Peek() ||
		old.subject.Peek() != "" || old.body.Peek() != "" || old.level.Peek() != 0 || old.reply.Peek() != "" ||
		old.closeDlg.Peek() || old.closeID.Peek() != 0 || old.closingOne.Peek() != 0 ||
		len(old.newImages.Peek()) != 0 || len(old.replyImages.Peek()) != 0 || old.viewer.Peek() != nil ||
		len(old.images) != 0 || old.imageRev.Peek() != 0 {
		t.Fatal("ticket state survived reset or mounted signals were replaced")
	}
}

func TestTicketApplyDropsQueuedResults(t *testing.T) {
	u := &UI{tk: newTicketsUI()}
	ctx, cancel := context.WithCancel(context.Background())
	rev := u.tk.sessionRev
	calls := 0
	apply := func() { calls++ }
	u.ticketApply(ctx, rev, apply)
	cancel()
	u.ticketApply(ctx, rev, apply)
	u.resetTicketSession()
	u.ticketApply(context.Background(), rev, apply)
	if calls != 1 {
		t.Fatalf("applied %d results, want only the live session", calls)
	}
}

func TestTicketReplyDonePreservesNewDraft(t *testing.T) {
	for _, tc := range []string{"switch", "return", "text", "image", "unchanged"} {
		t.Run(tc, func(t *testing.T) {
			u := &UI{tk: newTicketsUI()}
			u.ticketLoad(1)
			rev := u.tk.threadRev
			images := []*ticketDraftImage{{Name: "old"}}
			u.tk.replying.Set(true)
			if tc == "switch" || tc == "return" {
				u.ticketLoad(2)
			}
			if tc == "return" {
				u.ticketLoad(1)
			}
			id := u.tk.detailID.Peek()
			text, current := "draft", images
			if tc == "text" {
				text += " "
			}
			if tc == "image" {
				current = []*ticketDraftImage{{Name: "new"}}
			}
			u.tk.reply.Set(text)
			u.tk.replyImages.Set(current)
			u.ticketReplyDone(1, rev, "draft", images, nil)
			if u.tk.replying.Peek() || u.tk.detailID.Peek() != id {
				t.Fatal("reply left busy state or switched threads")
			}
			got := u.tk.replyImages.Peek()
			if tc == "unchanged" {
				if u.tk.reply.Peek() != "" || len(got) != 0 {
					t.Fatal("sent draft not cleared")
				}
			} else if u.tk.reply.Peek() != text || len(got) != 1 || got[0] != current[0] {
				t.Fatal("old response changed a new draft")
			}
		})
	}
}

func TestTicketImageCacheLRU(t *testing.T) {
	u := &UI{tk: newTicketsUI()}
	refs := make([]string, ticketImageCacheLimit+2)
	for i := range refs {
		refs[i] = "img-" + string(rune('a'+i))
		u.ticketImage(refs[i])
	}
	if len(u.tk.images) != ticketImageCacheLimit {
		t.Fatalf("image cache size = %d, want %d", len(u.tk.images), ticketImageCacheLimit)
	}
	if _, ok := u.tk.images[refs[0]]; ok {
		t.Fatal("least recently used image was not evicted")
	}
	// Touch the oldest surviving image, then add one more: the new oldest
	// goes instead of the touched one.
	u.ticketImage(refs[1])
	u.ticketImage("img-new")
	if _, ok := u.tk.images[refs[1]]; !ok {
		t.Fatal("recently used image was evicted")
	}
	if _, ok := u.tk.images[refs[2]]; ok {
		t.Fatal("oldest surviving image was not evicted")
	}
	if len(u.tk.images) != ticketImageCacheLimit {
		t.Fatalf("image cache grew to %d", len(u.tk.images))
	}
	// Reset clears both the map and its ordering.
	u.resetTicketSession()
	if len(u.tk.images) != 0 || len(u.tk.imageOrder) != 0 {
		t.Fatal("image cache survived session reset")
	}
}

func TestTicketSubmitDonePreservesNewDraft(t *testing.T) {
	u := &UI{tk: newTicketsUI()}
	u.tk.compose.Set(true)
	u.tk.subject.Set("old subject")
	u.tk.body.Set("old body")
	rev := u.tk.composeRev
	oldImages := []*ticketDraftImage{{Name: "old.png"}}
	doneCalls := 0
	u.tk.sending.Set(true)

	// A session reset while the request was in flight: its result must not
	// touch the new draft or close its dialog.
	u.resetTicketSession()
	u.tk.compose.Set(true)
	u.tk.subject.Set("new subject")
	u.tk.body.Set("new body")
	newImages := []*ticketDraftImage{{Name: "new.png"}}
	u.tk.newImages.Set(newImages)
	u.ticketSubmitDone(rev, "old subject", "old body", 0, oldImages, errors.New("network"), func() { doneCalls++ })
	if u.tk.sending.Peek() || doneCalls != 0 || u.tk.actionErr.Peek() != "" {
		t.Fatal("stale submit changed state or ran completion")
	}
	if u.tk.subject.Peek() != "new subject" || u.tk.body.Peek() != "new body" || len(u.tk.newImages.Peek()) != 1 || u.tk.newImages.Peek()[0] != newImages[0] {
		t.Fatal("stale submit altered the new draft")
	}

	// A matching success resets the draft and closes through done.
	rev = u.tk.composeRev
	u.tk.sending.Set(true)
	u.ticketSubmitDone(rev, "new subject", "new body", 0, newImages, nil, func() { doneCalls++ })
	if !u.tk.sending.Peek() == false {
		_ = doneCalls
	}
	if doneCalls != 1 || u.tk.subject.Peek() != "" || u.tk.body.Peek() != "" || len(u.tk.newImages.Peek()) != 0 {
		t.Fatal("successful submit did not reset or complete")
	}
}
