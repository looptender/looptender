package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/telegram"
)

type awayPermissionPass struct {
	e          env
	ctx, reads context.Context
	dir, cli   string
	loop       string
	thread     string
	record     away.Record
	client     *telegram.Client
	chat       int64
	now        time.Time
	known      map[string]away.PermissionNotice
	asks       int
	shows      int
	read       bool
	stopped    bool
	tried      map[string]bool
	gap        away.PermissionGap
	gapsUnread bool
}

func (p *awayPermissionPass) run() error {
	notices, err := away.PermissionNotices(p.dir, p.record.ID, p.now)
	if err != nil {
		return err
	}
	p.known, p.asks = map[string]away.PermissionNotice{}, len(notices)
	for _, n := range notices {
		if n.Asked.Thread == p.thread {
			p.known[n.Asked.Prompt] = n
		}
	}
	var before away.PermissionGap
	gaps, err := away.PermissionGaps(p.dir, p.record.ID)
	if err != nil {
		p.e.errf("warning: %v; it was left as it is, and prompts are still sent; a person moves it out of the away folder", err)
	}
	p.gapsUnread = err != nil
	for _, g := range gaps {
		if g.Thread == p.thread {
			before = g
		}
	}
	p.gap = away.PermissionGap{Loop: p.loop, Thread: p.thread, Since: p.now, At: p.now}
	if p.client == nil {
		return p.unsent(before)
	}
	for _, id := range before.First {
		p.handle(id, true)
	}
	pending, err := awayBBPending(p.reads, p.cli, p.thread)
	if err != nil {
		p.gap.Unlisted = true
		for _, id := range before.Last {
			p.readLast(id)
		}
	} else {
		p.close(pending)
		for _, id := range p.order(pending, before.Last) {
			p.handle(id, false)
		}
	}
	if p.gapsUnread || before.Empty() && p.gap.Empty() {
		return nil
	}
	return away.SetPermissionGap(p.dir, p.record.ID, p.gap)
}

func (p *awayPermissionPass) unsent(before away.PermissionGap) error {
	p.gap.First, p.gap.Last = before.First, before.Last
	pending, err := awayBBPending(p.reads, p.cli, p.thread)
	if err != nil {
		p.gap.Unlisted = true
	} else {
		p.close(pending)
	}
	for _, id := range pending {
		if _, known := p.known[id]; !known && !slices.Contains(before.Last, id) {
			p.gap.Waiting++
		}
	}
	if p.gapsUnread || before.Empty() && p.gap.Empty() {
		return nil
	}
	return away.SetPermissionGap(p.dir, p.record.ID, p.gap)
}

func (p *awayPermissionPass) order(pending, last []string) []string {
	var fresh, again, late []string
	for _, id := range pending {
		_, known := p.known[id]
		switch {
		case slices.Contains(last, id):
			late = append(late, id)
		case known:
			again = append(again, id)
		default:
			fresh = append(fresh, id)
		}
	}
	return slices.Concat(fresh, again, late)
}

func (p *awayPermissionPass) close(pending []string) {
	for id, n := range p.known {
		if n.State == away.NoticeSent || n.State == away.NoticeClosed || slices.Contains(pending, id) {
			continue
		}
		if err := away.SettleNotice(p.dir, n.Asked, away.NoticeClosed, time.Time{}, p.now); err != nil {
			p.e.errf("warning: an answered permission prompt was not recorded: %v", err)
		}
	}
}

func (p *awayPermissionPass) readLast(id string) {
	if !slices.Contains(p.gap.Last, id) && len(p.gap.Last) < away.MaxGapPrompts {
		p.gap.Last = append(p.gap.Last, id)
	}
}

func (p *awayPermissionPass) readFirst(id string) {
	if len(p.gap.First) == 0 {
		p.gap.First = []string{id}
	}
}

func (p *awayPermissionPass) handle(id string, carried bool) {
	if p.tried[id] {
		return
	}
	n, known := p.known[id]
	if known && !n.Due(p.now) {
		return
	}
	if !known && p.asks >= away.MaxPermissionAsks {
		p.gap.Capped++
		return
	}
	waiting := func() {
		if !known {
			p.gap.Waiting++
		}
	}
	if p.stopped || p.shows >= awayBBShowsPerCheck {
		waiting()
		return
	}
	if p.reads.Err() != nil {
		waiting()
		if !p.read {
			p.readFirst(id)
		}
		return
	}
	p.tried[id] = true
	p.shows++
	a, approval, err := awayBBRead(p.reads, p.cli, p.thread, id)
	switch {
	case err != nil && p.reads.Err() != nil && !carried && !p.read:
		waiting()
		p.readFirst(id)
		return
	case err != nil:
		waiting()
		p.readLast(id)
		return
	}
	p.read = true
	switch {
	case !approval:
		p.readLast(id)
	case a.Status != "pending":
	case known:
		p.again(n, a)
	default:
		p.ask(a)
	}
}

func (p *awayPermissionPass) ask(a bbApproval) {
	details := a.Payload
	if len(details) > away.MaxPermissionDetails {
		details = details[:away.MaxPermissionDetails]
	}
	asked, fresh, err := away.AskPermission(p.dir, away.PermissionEntry{Absence: p.record.ID, Loop: p.loop, Thread: p.thread, Harness: away.HarnessBB, Prompt: a.ID, Kind: a.Subject, Class: 3, Shown: a.shown(), Allow: a.allow(), Details: a.digest()}, details, p.now)
	switch {
	case errors.Is(err, away.ErrPermissionCap):
		p.asks = away.MaxPermissionAsks
		p.gap.Capped++
	case err != nil:
		p.gap.Waiting++
		p.e.errf("warning: a permission prompt was not recorded: %v", err)
	case fresh:
		p.asks++
		p.send(asked, a, false)
	}
}

func (p *awayPermissionPass) again(n away.PermissionNotice, a bbApproval) {
	if a.digest() != n.Asked.Details {
		if err := away.SettleNotice(p.dir, n.Asked, away.NoticeChanged, time.Time{}, p.now); err != nil {
			p.e.errf("warning: a changed permission prompt was not recorded: %v", err)
		}
		return
	}
	err := away.StartNoticeRetry(p.dir, p.record.ID, n.Asked.Ref, p.now)
	if errors.Is(err, away.ErrNoticeNotDue) {
		return
	}
	if err != nil {
		p.e.errf("warning: a permission prompt notice was not sent again, because that could not be recorded: %v", err)
		return
	}
	p.send(n.Asked, a, n.Unknowns > 0)
}

func (p *awayPermissionPass) send(asked away.PermissionEntry, a bbApproval, repeated bool) {
	text, keyboard := awayPermissionMessage(p.record, a, asked.Ref)
	if repeated {
		text += "\nSent again: an earlier copy may have arrived. It is one prompt, answered once."
	}
	_, err := p.client.SendMessage(p.ctx, telegram.SendMessageRequest{ChatID: p.chat, Text: text, ReplyMarkup: keyboard, LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true}})
	now := awayNow().UTC()
	event, retryAt := away.NoticeSent, time.Time{}
	switch {
	case err == nil:
	case telegram.NotDelivered(err):
		event = away.NoticeFailed
		var api *telegram.APIError
		if errors.As(err, &api) {
			if api.RetryAfter > 0 {
				retryAt = now.Add(time.Duration(api.RetryAfter) * time.Second)
			}
			p.stopped = api.HTTPStatus == http.StatusTooManyRequests || api.ErrorCode == http.StatusTooManyRequests
		}
		p.e.errf("warning: a permission prompt notice did not reach Telegram: %v", err)
	default:
		event = away.NoticeUnknown
		p.e.errf("warning: Telegram did not confirm a permission prompt notice, so it may not have arrived: %v", err)
	}
	if err := away.SettleNotice(p.dir, asked, event, retryAt, now); err != nil {
		p.e.errf("warning: the outcome of a permission prompt notice was not recorded: %v", err)
	}
}

const (
	awayPermissionWaiting  = "not_sent_yet"
	awayPermissionCapped   = "over_the_cap"
	awayPermissionUnlisted = "prompts_unread"
	awayPermissionUnread   = "records_unread"
)

func awayPermissionRows(r away.Record, now time.Time) []away.PermissionRow {
	dir, err := awayDir()
	if err != nil {
		return nil
	}
	notices, err := away.PermissionNotices(dir, r.ID, now)
	if err != nil {
		return []away.PermissionRow{{State: awayPermissionUnread}}
	}
	var out []away.PermissionRow
	for _, n := range notices {
		if !r.Active() {
			n.RetryAt = time.Time{}
		}
		if n.Undelivered() {
			out = append(out, away.PermissionRow{Loop: n.Asked.Loop, State: n.State, Tries: n.Tries, Prompts: 1, LastAt: n.LastAt, RetryAt: n.RetryAt})
		}
	}
	gaps, err := away.PermissionGaps(dir, r.ID)
	if err != nil {
		out = append(out, away.PermissionRow{State: awayPermissionUnread})
	}
	for _, g := range slices.Backward(gaps) {
		if g.Unlisted {
			out = append(out, away.PermissionRow{Loop: g.Loop, State: awayPermissionUnlisted, LastAt: g.At})
		}
		if g.Waiting > 0 {
			out = append(out, away.PermissionRow{Loop: g.Loop, State: awayPermissionWaiting, Prompts: g.Waiting, LastAt: g.At})
		}
		if g.Capped > 0 {
			out = append(out, away.PermissionRow{Loop: g.Loop, State: awayPermissionCapped, Prompts: g.Capped, LastAt: g.At})
		}
	}
	return out
}

func awayPermissionText(v away.PermissionRow) string {
	at := v.LastAt.Local().Format("2006-01-02 15:04")
	next := "it is not sent again, so answer it in BB"
	if !v.RetryAt.IsZero() {
		next = fmt.Sprintf("it is sent again after %s if it still waits", v.RetryAt.Local().Format("15:04"))
	}
	prompts := awayCount(v.Prompts, "permission prompt", "permission prompts")
	switch v.State {
	case away.NoticeFailed:
		return fmt.Sprintf("%s: a permission prompt did not reach your phone (%s, last at %s); %s", v.Loop, awayCount(v.Tries, "try", "tries"), at, next)
	case away.NoticeUnknown:
		return fmt.Sprintf("%s: a permission prompt may not have reached your phone (%s, last at %s, not confirmed by Telegram); %s", v.Loop, awayCount(v.Tries, "try", "tries"), at, next)
	case away.NoticeChanged:
		return fmt.Sprintf("%s: a permission prompt changed before its notice was confirmed (%s); %s", v.Loop, at, next)
	case awayPermissionWaiting:
		return fmt.Sprintf("%s: %s not sent to your phone as of the check at %s; answer in BB if it is urgent", v.Loop, prompts, at)
	case awayPermissionCapped:
		return fmt.Sprintf("%s: %s not sent to your phone, over the %d an absence, as of the check at %s; answer in BB", v.Loop, prompts, away.MaxPermissionAsks, at)
	case awayPermissionUnlisted:
		return fmt.Sprintf("%s: BB did not list this loop's prompts at the check at %s, so one may be waiting that your phone has not shown", v.Loop, at)
	}
	return "The permission prompt records (" + away.PermissionsName + " and " + away.PermissionGapName + " in the away folder) could not all be read, so a prompt may be waiting that your phone has not shown; answer in BB"
}
