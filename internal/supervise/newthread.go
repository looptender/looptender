package supervise

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/displayname"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

type ThreadCreator interface {
	PlaceOf(ctx context.Context, thread string) (bb.Place, error)
	FindByTitle(ctx context.Context, p bb.Place, title string) ([]string, error)
	Spawn(ctx context.Context, r bb.SpawnRequest) (string, error)
	ListChildren(ctx context.Context, parent string) ([]bb.ListedChild, error)
	SetParent(ctx context.Context, child, parent string) error
}

func bbThreads(cli string) ThreadCreator { return bb.New(config.BB{CLI: cli}) }

func sourceTitle(ctx context.Context, maker any, source string) string {
	if reader, ok := maker.(interface {
		SourceTitle(context.Context, string) string
	}); ok && source != "" {
		return reader.SourceTitle(ctx, source)
	}
	return ""
}

func continuedTitle(name, provider string) (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return displayname.ContinuedTitle(name, provider, hex.EncodeToString(b)), nil
}

func (t *tick) handoffName(ctx context.Context, maker any, continues string) string {
	label, source := t.shownName(continues)
	if source != "slug" && !state.AutoDisplayNameSource(source) {
		return label
	}
	if title := sourceTitle(ctx, maker, continues); title != "" {
		return title
	}
	return label
}

const (
	newThreadPlaceTime = 10 * time.Second
	newThreadSpawnTime = 30 * time.Second
	newThreadFindTime  = 20 * time.Second
)

func isNewThread(c config.Candidate) bool {
	return c.Adapter == "bb" && c.BB != nil && c.BB.NewThread
}

var errNewThreadUnsettled = errors.New("a new thread may have been created and could not be found")

func (t *tick) beginNewThread(in *state.NewThreadIntent) error {
	saved, err := state.Load(t.loop.StateDir)
	if err != nil {
		return err
	}
	person := in.Reason == personMoveReason
	created := saved.NewThreadsCreated
	if !person {
		created++
	}
	if person {
		if err := control.CountPersonThread(t.loop.StateDir, 1, t.now); err != nil {
			return fmt.Errorf("the count of threads started by a person's move could not be recorded: %w", err)
		}
	}
	saved.NewThreadIntent, saved.NewThreadsCreated, saved.LastNewThreadAt = in, created, t.now
	if err := state.Save(t.loop.StateDir, saved); err != nil {
		if person {
			control.CountPersonThread(t.loop.StateDir, -1, t.now)
		}
		return err
	}
	t.st.NewThreadIntent, t.st.NewThreadsCreated, t.st.LastNewThreadAt = in, created, t.now
	return nil
}

func (t *tick) refundNewThread(previous time.Time) {
	person := t.st.NewThreadIntent != nil && t.st.NewThreadIntent.Reason == personMoveReason
	t.st.NewThreadIntent, t.st.LastNewThreadAt = nil, previous
	if !person && t.st.NewThreadsCreated > 0 {
		t.st.NewThreadsCreated--
	}
	if person {
		if err := control.CountPersonThread(t.loop.StateDir, -1, t.now); err != nil {
			t.warn("the count of threads started by a person's move could not be corrected: %v", err)
		}
	}
	if saved, err := state.Load(t.loop.StateDir); err == nil {
		saved.NewThreadIntent, saved.NewThreadsCreated, saved.LastNewThreadAt = nil, t.st.NewThreadsCreated, previous
		state.Save(t.loop.StateDir, saved)
	}
}

func ownershipNote(loop string, follows bool) string {
	if follows {
		return "\n\nLoop ownership: once keepgoing records this handoff, this conversation owns the \"" + loop + "\" loop, moved from the conversation it continues. " +
			"Supervision continues without anything from you. From here you may run keepgoing pause, stop, await-user and complete for this loop. " +
			"Do not run keepgoing resume or enable, and do not use --take-over, unless a person asks you to.\n"
	}
	return "\n\nLoop ownership: this conversation does not own the \"" + loop + "\" loop. Its owner is unchanged by this handoff. " +
		"From here you may run keepgoing pause, stop, await-user and complete for this loop. " +
		"Do not run keepgoing resume or enable, and do not use --take-over, unless a person asks you to.\n"
}

func (t *tick) createThread(from string, fromAgent config.Agent, c config.Candidate, brief prompt.Message, reason string) (string, error) {
	creator := t.opts.Threads(c.BB.CLI)
	place := bb.Place{Project: c.BB.Project, Environment: c.BB.Environment}
	continues := ""
	if fromAgent.Adapter == "bb" && fromAgent.BB != nil {
		continues = fromAgent.BB.Thread
	}
	metadataCtx, metadataCancel := context.WithTimeout(t.ctx, newThreadPlaceTime)
	defer metadataCancel()
	if place.Project == "" || place.Environment == "" {
		if continues == "" {
			return "", errors.New("no BB conversation to continue: set bb.project and bb.environment on this candidate")
		}
		seen, err := creator.PlaceOf(metadataCtx, continues)
		if err != nil {
			return "", errors.New("could not read the project and environment of the conversation being continued")
		}
		if place.Project == "" {
			place.Project = seen.Project
		}
		if place.Environment == "" {
			place.Environment = seen.Environment
		}
	}
	title, err := continuedTitle(t.handoffName(metadataCtx, creator, continues), c.Provider)
	if err != nil {
		return "", errors.New("could not generate a title")
	}
	metadataCancel()
	previous := t.st.LastNewThreadAt
	intent := &state.NewThreadIntent{Candidate: c.ID, Title: title, Project: place.Project, Environment: place.Environment,
		From: from, Continues: continues, Reason: reason, RequestedAt: t.now}
	if pc := PersonClaimOf(t.loop.StateDir, t.now); pc != decide.PersonClaimNone {
		return "", personClaimError{claim: pc}
	}
	if err := t.beginNewThread(intent); err != nil {
		return "", errors.New("could not record the intent to create a thread; nothing was created")
	}
	if _, err := t.reserveSend("new_thread", c.ID); err != nil {
		t.refundNewThread(previous)
		return "", err
	}
	t.graphSessionOf(from)
	text := brief.Text
	if continues != "" {
		text += "\n\nContinue from @thread:" + continues + ". keepgoing started this conversation for the handoff; the earlier one was left as it was.\n"
	}
	text += ownershipNote(t.loop.Name, t.ownerWillFollow(continues))
	if _, follow := childrenFollow(c); follow && continues != "" {
		text += childrenNote(t.handoffObs, c.BB.ReplacesChildren())
	}
	var sentContext *state.ContextSent
	if t.loop.PromptContext {
		var m prompt.Message
		m, sentContext = t.withContext(prompt.Message{Text: text}, c.ID, "handoff")
		text, brief.ContextBytes = m.Text, m.ContextBytes
	}
	attempt := t.graphBegin(c.ID, "handoff", string(adapter.ModeAuto), brief)
	ctx, cancel := context.WithTimeout(t.ctx, newThreadSpawnTime)
	thread, err := creator.Spawn(ctx, bb.SpawnRequest{Place: place, Provider: c.Provider, Model: c.BB.Model, Reasoning: c.BB.Reasoning,
		Permission: c.BB.NewThreadPermission(), Title: title, Prompt: text})
	cancel()
	outcome := "adapter_returned"
	if err != nil {
		outcome = "adapter_error"
	}
	t.graphFinish(attempt, outcome)
	t.st.LastPromptSend = &state.PromptSend{Version: 1, CheckAt: t.now, Target: c.ID, Action: "handoff", Mode: string(adapter.ModeAuto), Outcome: outcome,
		GoalID: brief.GoalID, GoalRevision: brief.GoalRevision, ContextBytes: brief.ContextBytes, Bytes: len(text), GoalForm: brief.GoalForm}
	started := outcome
	if errors.Is(err, bb.ErrSpawnNotStarted) {
		started = "not_started"
	}
	t.sentContext(sentContext, brief.ContextBytes, started, err)
	t.noteGoalCopy(brief, c.ID, prompt.ConversationHash(thread), err == nil)
	if err == nil {
		t.adoptThread(intent, thread)
		return thread, nil
	}
	intent.NotStarted = errors.Is(err, bb.ErrSpawnNotStarted)
	ctx, cancel = context.WithTimeout(t.ctx, newThreadFindTime)
	ids, findErr := creator.FindByTitle(ctx, place, title)
	cancel()
	switch {
	case findErr == nil && len(ids) == 1:
		t.adoptThread(intent, ids[0])
		return ids[0], nil
	case findErr == nil && len(ids) == 0 && errors.Is(err, bb.ErrSpawnRefused):
		t.refundNewThread(previous)
		return "", err
	}
	return "", errNewThreadUnsettled
}

func (t *tick) adoptThread(in *state.NewThreadIntent, thread string) {
	if t.st.NewThreads == nil {
		t.st.NewThreads = map[string]state.CreatedThread{}
	}
	t.st.NewThreads[in.Candidate] = state.CreatedThread{Thread: thread, Title: in.Title, CreatedAt: t.now, From: in.From, Continues: in.Continues}
	t.st.NewThreadIntent = nil
	t.incidentNewThread = true
}

func (t *tick) moveToCreated(in *state.NewThreadIntent, thread string, note *HandoffNote) {
	t.st.ClearBriefs()
	t.st.ClearChildErrors()
	note.To, note.NewThread, note.Continues = in.Candidate, thread, in.Continues
	t.st.ActiveTarget, t.st.LastHandoffAt, t.st.LastSendAttemptAt = in.Candidate, t.now, t.now
	t.st.TargetSetBy = state.SetByNewThread
	t.routeApplied()
	t.st.Handoffs++
	t.st.Reprompts, t.st.LastRepromptAt = 0, time.Time{}
	t.res.Target = in.Candidate
	t.followOwner(in.Continues, thread, "new_thread")
	t.planChildMove(in.Candidate, in.Continues, thread)
	details := map[string]any{"from": in.From, "to": in.Candidate, "reason": in.Reason, "tried": note.Tried, "newThread": true}
	left := t.workingLanesLeft(details)
	t.report("handoff", fmt.Sprintf("%s: handed off from %s to %s, a new BB thread keepgoing created for this handoff, after a %s error%s", t.loop.Name, in.From, in.Candidate, in.Reason, left), details)
}

func unsettledReason(in *state.NewThreadIntent) string {
	const settle = "Nothing else was created or handed off. Look for it in BB; if it exists under another title, stop or archive it. " +
		"Then resume to look again, or choose where the loop continues with retarget (add --discard-pending-thread when BB does not list the thread) and resume"
	if in.NotStarted {
		return fmt.Sprintf("keepgoing could not start the bb CLI to create a thread titled %q for a handoff, so most likely no thread was created, but that could not be confirmed with BB. "+
			"Check the bb CLI this fallback uses (bb.cli). "+settle, in.Title)
	}
	return fmt.Sprintf("keepgoing asked BB to create a thread titled %q for a handoff and cannot tell whether it exists (it may have been renamed or archived, or BB could not be asked). "+settle, in.Title)
}

func (t *tick) holdForNewThread() {
	d := decide.Decision{Action: decide.AwaitUser, Reason: unsettledReason(t.st.NewThreadIntent)}
	t.res.Action, t.res.Reason = string(d.Action), d.Reason
	if err := t.act(nil, d); err != nil {
		t.warn("could not hold the loop: %v", err)
	}
}

func (t *tick) reconcileNewThread() (moved, held bool) {
	in := t.st.NewThreadIntent
	if in == nil || t.opts.DryRun {
		return false, false
	}
	cli := config.DefaultBBCLI
	c, configured := config.Candidate{}, false
	if t.fb != nil {
		c, configured = t.fb.Find(in.Candidate)
	}
	if configured && c.BB != nil {
		cli = c.BB.CLI
	}
	started := t.opts.Clock()
	ctx, cancel := context.WithTimeout(t.ctx, newThreadFindTime)
	ids, err := t.opts.Threads(cli).FindByTitle(ctx, bb.Place{Project: in.Project, Environment: in.Environment}, in.Title)
	cancel()
	t.observeSpent = min(max(t.opts.Clock().Sub(started), 0), newThreadFindTime)
	if err != nil || len(ids) != 1 {
		t.holdForNewThread()
		return false, true
	}
	thread := ids[0]
	if !configured || c.Disabled || !isNewThread(c) || t.st.Target() != in.From {
		t.adoptThread(in, thread)
		t.warn("new thread for %s was created earlier but the loop has since moved or the candidate changed; supervision was not moved to it", in.Candidate)
		return false, false
	}
	note := &HandoffNote{From: in.From, Reason: in.Reason, Tried: []string{in.Candidate}, Reconciled: true}
	t.res.Handoff = note
	t.adoptThread(in, thread)
	t.moveToCreated(in, thread, note)
	return true, false
}

func (t *tick) newThreadGate(c config.Candidate, reason string) string {
	v := t.newThreadBlock(c, reason)
	t.newThreadCapped = t.newThreadCapped || v == string(decide.NewThreadCapped) && reason != personMoveReason
	return v
}

func (t *tick) newThreadBlock(c config.Candidate, reason string) string {
	if !isNewThread(c) {
		return ""
	}
	if t.st.NewThreadIntent != nil {
		return "new_thread_pending"
	}
	if t.limitAnswered && reason != personMoveReason {
		return limitAnswerNoConversation
	}
	since, any := t.now.Sub(t.st.LastNewThreadAt), !t.st.LastNewThreadAt.IsZero()
	if reason == personMoveReason {
		persons, err := control.LoadPersonThreads(t.loop.StateDir)
		return gateText(decide.PersonNewThreadGate(since, config.MinNewThreadInterval, any, persons.Created, t.loop.Limits.PersonThreads(), err == nil))
	}
	return gateText(decide.NewThreadGate(t.st.NewThreadsCreated, t.loop.Limits.MaxNewThreads, since, config.MinNewThreadInterval, any))
}

func gateText(v decide.NewThreadVerdict) string {
	if v == decide.NewThreadAllowed {
		return ""
	}
	return string(v)
}

type unrecordedCreation struct {
	candidate string
	primary   bool
	title     string
	place     bb.Place
	what      string
}

func (t *tick) unrecordedCreations() []unrecordedCreation {
	var out []unrecordedCreation
	if in := t.st.NewThreadIntent; in != nil {
		out = append(out, unrecordedCreation{candidate: in.Candidate, title: in.Title, place: bb.Place{Project: in.Project, Environment: in.Environment}, what: "the thread created for a handoff"})
	}
	if r := t.st.ChildSuccessors; r != nil && r.Intent != nil && r.Intent.Asked {
		u := unrecordedCreation{title: r.Intent.Title, place: bb.Place{Project: r.Intent.Project, Environment: r.Intent.Environment}, what: "a successor lane"}
		if a := t.loop.Agent; a.Adapter == "bb" && a.BB != nil && a.BB.Thread == r.Coordinator {
			u.primary = true
		}
		for id, c := range t.st.NewThreads {
			if !u.primary && c.Thread == r.Coordinator {
				u.candidate = id
			}
		}
		out = append(out, u)
	}
	return out
}

func (t *tick) stopUnrecordedThreads(in []unrecordedCreation, stopOne func(string, adapter.Adapter), errs []error) (late []func(), _ []error) {
	for _, u := range in {
		late, errs = t.stopUnrecorded(u, stopOne, late, errs)
	}
	return late, errs
}

func (t *tick) stopUnrecorded(u unrecordedCreation, stopOne func(string, adapter.Adapter), late []func(), errs []error) ([]func(), []error) {
	var base config.Agent
	target := u.candidate
	if u.primary {
		base, target = t.loop.Agent, state.Primary
	} else {
		c, ok := config.Candidate{}, false
		if t.fb != nil {
			c, ok = t.fb.Find(u.candidate)
		}
		if !ok || !isNewThread(c) {
			t.warn("%s may have been created (titled %q), and its fallback is no longer configured, so keepgoing cannot stop it: stop it by hand", u.what, u.title)
			return late, errs
		}
		base = c.Agent
	}
	cli := config.DefaultBBCLI
	if base.BB != nil && base.BB.CLI != "" {
		cli = base.BB.CLI
	}
	if t.left() < newThreadFindTime {
		return late, append(errs, fmt.Errorf("no time left to look for %s (titled %q); the next check stops it", u.what, u.title))
	}
	ctx, cancel := context.WithTimeout(t.ctx, newThreadFindTime)
	ids, err := t.opts.Threads(cli).FindByTitle(ctx, u.place, u.title)
	cancel()
	if err != nil {
		return late, append(errs, fmt.Errorf("could not look for %s (titled %q), so it was not stopped; the next check looks again: %w", u.what, u.title, err))
	}
	if len(ids) == 0 {
		t.warn("%s may have been created (titled %q) and BB lists none under that title, so keepgoing could not stop it: if it exists under another title, stop it by hand", u.what, u.title)
		return late, errs
	}
	for _, id := range ids {
		agent := base
		b := *agent.BB
		b.Thread = id
		agent.BB = &b
		a, err := t.newAdapter(agent, t.loop.StateDir, target)
		if err != nil {
			errs = append(errs, fmt.Errorf("stop %s: %w", u.what, err))
			continue
		}
		if t.isCaller(agent) {
			late = append(late, func() {
				t.warn("this command runs in %s; it is stopped last", u.what)
				stopOne(target, a)
			})
			continue
		}
		stopOne(target, a)
	}
	return late, errs
}
