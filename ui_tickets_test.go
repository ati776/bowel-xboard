package main

import (
	"testing"
	"time"

	"github.com/oboo/moho/internal/xboard"
)

func ticketSnap(u *UI) {
	u.xb.has.Set(true)
	u.editSnap(func(s *Snapshot) {
		s.TicketLoaded = true
		s.TicketUnread = 2
		s.Tickets = []TicketView{
			{ID: 30, Level: 0, Subject: "APP test", ReplyStatus: 1, Status: 0, UpdatedAt: 1795606988, Unread: true},
			{ID: 28, Level: 1, Subject: "测试工单：连不上", ReplyStatus: 1, Status: 0, UpdatedAt: 1794899339, Unread: true},
			{ID: 23, Level: 2, Subject: "已关闭的工单", ReplyStatus: 0, Status: 1, UpdatedAt: 1790174768},
		}
	})
}

func TestTicketsTabAndDeskList(t *testing.T) {
	onTablet(t)
	u := fixtureUI()
	ticketSnap(u)
	u.page.Set("tickets")
	tt := boardTester(u, 1280, 800)
	defer tt.Close()
	if !tt.HasText("工单") {
		t.Fatalf("tabs: %q", tt.Texts())
	}
	if tt.HasText("提供商") {
		t.Errorf("old tab label is still there: %q", tt.Texts())
	}
	for _, s := range []string{"2 条未读", "APP test", "测试工单：连不上", "已关闭的工单", "新建工单", "刷新"} {
		if !tt.HasText(s) {
			t.Errorf("desk tickets missing %q: %q", s, tt.Texts())
		}
	}
	if err := tt.Click("APP test"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	noUntracked(t, tt)
}

func TestTicketsDeskOpenTicket(t *testing.T) {
	onTablet(t)
	u := fixtureUI()
	ticketSnap(u)
	u.page.Set("tickets")
	u.tk.open.Set(30)
	u.tk.detail.Set(ticketThread{id: 30, loaded: true, ticket: xboard.Ticket{ID: 30, Level: 0, Subject: "APP test", ReplyStatus: 1, Status: 0, UpdatedAt: 1795606988}, messages: []xboard.TicketMessage{
		{ID: 1, TicketID: 30, IsMe: true, Message: "from app", CreatedAt: 1795606988},
		{ID: 2, TicketID: 30, IsMe: false, Message: "请重新连接", CreatedAt: 1795607000},
	}})
	tt := boardTester(u, 1280, 800)
	defer tt.Close()
	for _, s := range []string{"客服已回复", "from app", "请重新连接", "关闭工单", "发送回复"} {
		if !tt.HasText(s) {
			t.Errorf("thread missing %q: %q", s, tt.Texts())
		}
	}
	if err := tt.Click("关闭工单"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText("关闭工单？") {
		t.Errorf("no close dialog: %q", tt.Texts())
	}
}

func TestTicketsComposeDialog(t *testing.T) {
	onTablet(t)
	u := fixtureUI()
	ticketSnap(u)
	u.page.Set("tickets")
	tt := boardTester(u, 1280, 800)
	defer tt.Close()
	if err := tt.Click("新建工单"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	for _, s := range []string{"新建工单", "主题", "优先级", "请描述遇到的问题", "提交工单"} {
		if !tt.HasText(s) {
			t.Errorf("compose missing %q: %q", s, tt.Texts())
		}
	}
}

func TestTicketsPhoneListAndBadge(t *testing.T) {
	u, tt := phoneFixture(t)
	ticketSnap(u)
	u.page.Set("tickets")
	phoneSettle(tt)
	for _, s := range []string{"工单", "2", "APP test", "未读", "新建工单"} {
		if !tt.HasText(s) {
			t.Errorf("phone tickets missing %q: %q", s, tt.Texts())
		}
	}
	if err := tt.Click("APP test"); err != nil {
		t.Fatal(err)
	}
	phoneSettle(tt)
	if !tt.HasText("APP test") || !tt.HasText("未登录大水牛Pro账号") {
		t.Errorf("after opening ticket: %q", tt.Texts())
	}
}

func TestTicketsSignedOut(t *testing.T) {
	u, tt := phoneFixture(t)
	u.page.Set("tickets")
	phoneSettle(tt)
	if !tt.HasText("登录后查看工单") {
		t.Errorf("signed-out phone page: %q", tt.Texts())
	}
}
