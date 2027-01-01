package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

const (
	modelSwitchUsage     = "usage: model-switch set (-c CONFIG | --loop NAME) [--model MODEL] [--effort LEVEL] [--for 12h] [--dry-run] | show (-c CONFIG | --loop NAME) [--json] | end (-c CONFIG | --loop NAME)"
	modelSwitchNotPerson = "a timed model switch is a person's action: run it from an ordinary terminal outside BB and outside any agent or supervised session; nothing changed"
	defaultModelSwitch   = 12 * time.Hour
	modelSwitchReadTime  = 30 * time.Second
)

var (
	modelSwitchAnswer io.Reader = os.Stdin
	modelSwitchNow              = time.Now
)

func modelSwitchByPerson() bool {
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		if value != "" && envvar.IsSupervisorSession(name) {
			return false
		}
	}
	return !fromAgentSession()
}

func modelSwitchCommand(e env, args []string) int {
	if len(args) == 0 || (args[0] != "set" && args[0] != "show" && args[0] != "end") {
		e.errf("%s", modelSwitchUsage)
		return exitUsage
	}
	verb := args[0]
	fs := flag.NewFlagSet("model-switch "+verb, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("c", "", configFlagHelp("configuration"))
	loopName := fs.String("loop", "", "a registered loop, by name")
	var set state.ModelSwitchValues
	length, dryRun, asJSON := defaultModelSwitch, false, false
	switch verb {
	case "set":
		fs.StringVar(&set.Model, "model", "", "the model for the window")
		fs.StringVar(&set.Effort, "effort", "", "the effort for the window")
		fs.DurationVar(&length, "for", defaultModelSwitch, "how long, from 15m to 72h")
		fs.BoolVar(&dryRun, "dry-run", false, "print the review and change nothing")
	case "show":
		fs.BoolVar(&asJSON, "json", false, "print the switch as JSON")
	}
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 || (*path != "" && *loopName != "") {
		e.errf("%s", modelSwitchUsage)
		return exitUsage
	}
	if verb != "show" && !modelSwitchByPerson() {
		e.errf("model-switch %s refused: %s", verb, modelSwitchNotPerson)
		return exitFailed
	}
	if *loopName != "" {
		p, err := registeredConfigPath(*loopName, "")
		if err != nil {
			e.errf("model-switch %s: %v; nothing changed", verb, err)
			return exitFailed
		}
		*path = p
	} else if !configDefault(e, "model-switch "+verb, fs, path) {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("model-switch %s: configuration cannot be read or validated; run doctor for diagnostics", verb)
		return exitUsage
	}
	switch verb {
	case "set":
		return modelSwitchSet(e, cfg, set, length, dryRun)
	case "end":
		return modelSwitchEnd(e, cfg)
	}
	return modelSwitchShow(e, cfg, asJSON)
}

type modelSwitchReview struct {
	request state.ModelSwitchRequest
	thread  decide.ThreadOptions
	before  state.ModelSwitchValues
	live    *state.ModelSwitch
	waiting *state.ModelSwitchRequest
	held    string
}

func reviewModelSwitch(ctx context.Context, cfg *config.Config, set state.ModelSwitchValues, length time.Duration, now time.Time) (modelSwitchReview, error) {
	var r modelSwitchReview
	dir := cfg.Loop.StateDir
	ctl, err := control.Load(dir)
	if err != nil {
		return r, errors.New("the loop's controls cannot be read")
	}
	st, err := state.Load(dir)
	if err != nil {
		return r, errors.New("the loop's state cannot be read")
	}
	if r.live, err = state.LoadModelSwitch(dir); err != nil {
		return r, fmt.Errorf("the switch on record cannot be read (%w); check the conversation's model in BB, then move the file aside", err)
	}
	if r.live != nil && !r.live.State.Live() {
		r.live = nil
	}
	r.waiting, _ = state.LoadModelSwitchRequest(dir)
	route := st.Target()
	agent := activeAgent(cfg)
	if agent.Adapter != "bb" || agent.BB == nil || agent.BB.Thread == "" {
		return r, fmt.Errorf("the loop is on route %s, which is not a BB thread; a timed switch works only on BB threads so far", route)
	}
	if step, err := state.LoadModelStep(dir); err != nil || step != nil && !step.Failed && !step.StoodDown && set.Model != "" {
		return r, errors.New("a model step-down is in force on this conversation or its record cannot be read; set the model after it steps back, or turn step-down off with model-step --off")
	}
	a, err := factory.New(agent, dir, route)
	if err != nil {
		return r, errors.New("the route's adapter could not be built")
	}
	if reader, ok := a.(adapter.ThreadOptionsReader); ok {
		readCtx, cancel := context.WithTimeout(ctx, modelSwitchReadTime)
		r.thread = reader.ThreadOptions(readCtx)
		cancel()
	}
	if !r.thread.Read || !r.thread.OptionsKnown || r.thread.Provider == "" {
		return r, errors.New("BB did not report the conversation's provider, model and effort, so the switch cannot be reviewed")
	}
	if agent.Provider != "" && agent.Provider != r.thread.Provider {
		return r, fmt.Errorf("the conversation is on provider %s, and route %s is configured for %s", r.thread.Provider, route, agent.Provider)
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return r, err
	}
	at := now.UTC().Truncate(time.Second)
	r.request = state.ModelSwitchRequest{ModelSwitchTerms: state.ModelSwitchTerms{
		Version: state.ModelSwitchVersion, ID: "ms-" + hex.EncodeToString(id[:]), Route: route, Provider: r.thread.Provider,
		Set: set, By: state.ModelSwitchByCommand, ConfirmedAt: at, EndsAt: at.Add(length)}}
	after := r.request.Pending()
	if r.live != nil {
		after = r.live.ReplacedBy(r.request)
	}
	b := supervise.ModelSwitchBounds(cfg.Loop, route, agent, true, r.thread.Provider, after.Set, r.thread)
	for _, c := range []struct {
		refused bool
		why     decide.SwitchRefusal
	}{{b.OutsidePolicy, decide.SwitchOutsidePolicy}, {b.AboveCeiling, decide.SwitchAboveCeiling}, {b.RouteRefuses, decide.SwitchRouteRefuses}} {
		if c.refused {
			return r, errors.New(supervise.ModelSwitchReason(string(c.why)))
		}
	}
	if after.Set.Model != "" {
		r.before.Model = r.thread.Model
		if after.BeforeModel != nil {
			r.before.Model = after.BeforeModel.Value
		}
	}
	if after.Set.Effort != "" {
		r.before.Effort = r.thread.Reasoning
		if after.BeforeEffort != nil {
			r.before.Effort = after.BeforeEffort.Value
		}
	}
	if r.before.Model == "" && after.Set.Model != "" || r.before.Effort == "" && after.Set.Effort != "" {
		return r, errors.New("BB did not report the value the conversation would go back to")
	}
	r.held = modelSwitchHeld(ctl)
	return r, nil
}

func modelSwitchHeld(ctl control.File) string {
	switch g := ctl.Gate(); {
	case ctl.SupersededBy != "":
		return "the loop is superseded"
	case g.Stop:
		return "the loop is stopped"
	case !g.Enabled:
		return "the loop is off"
	case g.Paused:
		return "the loop is paused"
	case g.AwaitingUser:
		return "the loop is waiting for a person"
	case g.Completed:
		return "the loop is completed"
	}
	return ""
}

func modelSwitchTime(t time.Time) string { return t.Local().Format("2006-01-02 15:04 MST") }

func printModelSwitchReview(w io.Writer, name string, r modelSwitchReview) {
	q := r.request
	fmt.Fprintf(w, "Model for a while: %s\n", name)
	fmt.Fprintf(w, "  route:     %s (%s)\n", q.Route, q.Provider)
	fmt.Fprintf(w, "  now:       %s\n", state.ModelSwitchValues{Model: r.thread.Model, Effort: r.thread.Reasoning}.Words())
	fmt.Fprintf(w, "  switch to: %s, from the next turn boundary until %s\n", q.Set.Words(), modelSwitchTime(q.EndsAt))
	fmt.Fprintf(w, "  then back: %s\n", r.before.Words())
	if r.live != nil {
		fmt.Fprintf(w, "  replaces:  %s until %s\n", r.live.Set.Words(), modelSwitchTime(r.live.EndsAt))
	}
	if r.waiting != nil {
		fmt.Fprintf(w, "  replaces:  a request for %s that no check has taken yet\n", r.waiting.Set.Words())
	}
	fmt.Fprintln(w, "  lanes:     not changed")
	if r.held != "" {
		fmt.Fprintf(w, "  note:      %s, so nothing changes until that ends; a check that comes more than 30 minutes from now refuses this request\n", r.held)
	}
}

func modelSwitchSet(e env, cfg *config.Config, set state.ModelSwitchValues, length time.Duration, dryRun bool) int {
	if !set.Valid() {
		e.errf("model-switch set: name a model with --model, an effort with --effort, or both, as the provider spells them")
		return exitUsage
	}
	if length < state.MinModelSwitch || length > state.MaxModelSwitch {
		e.errf("model-switch set: --for is from 15m to 72h")
		return exitUsage
	}
	dir := cfg.Loop.StateDir
	if err := checkOwnership(dir, nil); err != nil {
		return ownershipError(e, err)
	}
	if a, err := control.LoadArchive(dir); err != nil || a != nil {
		e.errf("model-switch set refused: the loop is archived or its archive record cannot be read; nothing changed")
		return exitFailed
	}
	if refuseChangedConfig(e, cfg, "model-switch set") {
		return exitFailed
	}
	r, err := reviewModelSwitch(e.ctx, cfg, set, length, modelSwitchNow())
	if err != nil {
		e.errf("model-switch set refused: %v; nothing changed", err)
		return exitFailed
	}
	printModelSwitchReview(e.stdout, cfg.Loop.Name, r)
	if dryRun {
		fmt.Fprintln(e.stdout, "dry run: nothing changed")
		return exitOK
	}
	fmt.Fprint(e.stdout, "Set this switch? [y/N] ")
	line, _ := bufio.NewReader(io.LimitReader(modelSwitchAnswer, 64)).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
		fmt.Fprintln(e.stdout, "\nnothing changed")
		return exitFailed
	}
	raw, err := state.EncodeModelSwitchRequest(r.request)
	if err != nil {
		e.errf("model-switch set: %v; nothing changed", err)
		return exitFailed
	}
	if err := control.IssueModelSwitch(dir, state.ModelSwitchRequestName, raw); err != nil {
		e.errf("model-switch set: the request could not be saved: %v; nothing changed", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "%s: asked for %s until %s; the loop's next check takes it at a turn boundary\n", cfg.Loop.Name, r.request.Set.Words(), modelSwitchTime(r.request.EndsAt))
	return exitOK
}

func modelSwitchEnd(e env, cfg *config.Config) int {
	dir := cfg.Loop.StateDir
	l, err := lock.Acquire(dir)
	if errors.Is(err, lock.ErrHeld) {
		e.errf("a tick is running; try again in a moment")
		return exitSkipped
	}
	if err != nil {
		e.errf("lock: %v", err)
		return exitFailed
	}
	defer l.Release()
	if err := checkOwnership(dir, nil); err != nil {
		return ownershipError(e, err)
	}
	before, _ := state.LoadModelSwitch(dir)
	waiting, waitErr := state.LoadModelSwitchRequest(dir)
	if (before == nil || !before.State.Live()) && waiting == nil && waitErr == nil {
		if _, err := state.LoadModelSwitch(dir); err == nil {
			fmt.Fprintf(e.stdout, "%s: no model switch to end\n", cfg.Loop.Name)
			return exitOK
		}
	}
	build := factory.New
	record, changed := configChanged(cfg)
	if changed {
		build = func(config.Agent, string, string) (adapter.Adapter, error) { return nil, errors.New(record.note()) }
	}
	rec, err := supervise.EndModelSwitch(e.ctx, cfg, supervise.EndModelSwitchOptions{Now: modelSwitchNow(), NewAdapter: build, ProviderRestrictionsDir: providerRestrictionsDir(), Warn: e.errf})
	if err != nil {
		e.errf("model-switch end: %v", err)
		switch {
		case rec == nil || rec.State != decide.SwitchRevertUnconfirmed:
		case changed:
			fmt.Fprintf(e.stdout, "%s: the switch is ended, but the conversation stays on the switched model or effort until the configuration is moved; after that a check puts it back at its next turn boundary\n", cfg.Loop.Name)
		default:
			fmt.Fprintf(e.stdout, "%s: the switch is ended; a check puts the conversation back at its next turn boundary\n", cfg.Loop.Name)
		}
		return exitFailed
	}
	if rec == nil || before == nil || !before.State.Live() {
		fmt.Fprintf(e.stdout, "%s: the waiting request is removed; no model was changed\n", cfg.Loop.Name)
		return exitOK
	}
	if rec.State == decide.SwitchRevertUnconfirmed {
		fmt.Fprintf(e.stdout, "%s: the switch is ended; the conversation is not back on %s yet, so a check puts it back at its next turn boundary\n", cfg.Loop.Name, rec.BeforeWords())
		return exitOK
	}
	printModelSwitch(e.stdout, describeModelSwitch(cfg.Loop.StateDir, control.File{Enabled: true}, time.Time{}, modelSwitchNow()))
	return exitOK
}

func modelSwitchShow(e env, cfg *config.Config, asJSON bool) int {
	ctl, _ := control.Load(cfg.Loop.StateDir)
	st, _ := state.Load(cfg.Loop.StateDir)
	v := describeModelSwitch(cfg.Loop.StateDir, ctl, st.CheckedAt, modelSwitchNow())
	switch {
	case asJSON:
		_ = json.NewEncoder(e.stdout).Encode(struct {
			SchemaVersion int              `json:"schemaVersion"`
			ModelSwitch   *modelSwitchView `json:"modelSwitch"`
		}{1, v})
	case v == nil:
		fmt.Fprintln(e.stdout, "model switch: none")
	default:
		printModelSwitch(e.stdout, v)
	}
	if v != nil && v.Unreadable {
		return exitFailed
	}
	return exitOK
}

type modelSwitchView struct {
	Unreadable bool                      `json:"unreadable,omitempty"`
	Requested  *state.ModelSwitchRequest `json:"requested,omitempty"`
	Record     *state.ModelSwitch        `json:"record,omitempty"`
	Due        bool                      `json:"due,omitempty"`
	Waiting    string                    `json:"waiting,omitempty"`
	Reason     string                    `json:"reason,omitempty"`
	Text       []string                  `json:"text"`

	failing bool
}

func (v *modelSwitchView) recent(now time.Time) bool {
	return v != nil && (v.Unreadable || v.Requested != nil || v.Record != nil && (v.Record.State.Live() || now.Sub(v.Record.EndedAt) <= state.ModelSwitchShownFor))
}

func describeModelSwitch(stateDir string, ctl control.File, checkedAt, now time.Time) *modelSwitchView {
	v := &modelSwitchView{}
	rec, err := state.LoadModelSwitch(stateDir)
	if err != nil {
		v.Unreadable = true
		v.Text = append(v.Text, "a switch is on record and cannot be read, so no model is changed for it: check the conversation's model in BB, then move "+state.ModelSwitchName+" aside")
	}
	req, reqErr := state.LoadModelSwitchRequest(stateDir)
	switch {
	case reqErr != nil:
		v.Text = append(v.Text, "a request for a switch cannot be read; the next check removes it and changes nothing")
	case req != nil:
		v.Requested = req
		v.Text = append(v.Text, req.Set.Words()+" asked for until "+modelSwitchTime(req.EndsAt)+"; the next check takes it")
	}
	if rec != nil {
		v.Record = rec
		v.Due = rec.State.Live() && (rec.State == decide.SwitchRevertUnconfirmed || !now.Before(rec.EndsAt))
		if held := modelSwitchHeld(ctl); held != "" {
			v.Waiting = held
		} else if v.Due && checkedAt.Before(rec.EndsAt) && rec.State != decide.SwitchRevertUnconfirmed {
			v.Waiting = "no check has run since"
		}
		if changes, err := state.LoadModelSwitchChanges(stateDir); err == nil {
			for _, c := range changes {
				if c.ID == rec.ID {
					v.Reason = c.Reason
				}
			}
		}
		v.Text = append(v.Text, modelSwitchText(*v, now))
	}
	if len(v.Text) == 0 {
		return nil
	}
	return v
}

func modelSwitchText(v modelSwitchView, now time.Time) string {
	r := v.Record
	set, until, reason := r.Set.Words(), modelSwitchTime(r.EndsAt), ""
	if v.Reason != "" {
		reason = supervise.ModelSwitchReason(v.Reason)
	}
	ended := "ended at " + until
	if r.State == decide.SwitchRevertUnconfirmed && now.Before(r.EndsAt) || !r.EndedAt.IsZero() && r.EndedAt.Before(r.EndsAt) {
		ended = "ended early"
	}
	left := ""
	if r.ModelStoodDown {
		left = "; the model is left as it is: changed by hand"
	}
	if r.EffortStoodDown {
		left += "; the effort is left as it is: changed by hand"
	}
	switch r.State {
	case decide.SwitchRefused:
		if reason == "" {
			reason = "the reason was not recorded"
		}
		return set + " was refused, and nothing was changed: " + reason
	case decide.SwitchExpired:
		if r.EndedAt.Before(r.EndsAt) {
			return set + " was ended by a person before it was applied"
		}
		return set + " " + ended + " before it could be applied"
	case decide.SwitchReverted:
		if reason != "" {
			reason = " (" + reason + ")"
		}
		return ended + "; put back to " + r.BeforeWords() + " at " + modelSwitchTime(r.EndedAt) + reason + left
	case decide.SwitchEndedLeft:
		return ended + "; left as it is: changed by hand during the window"
	case decide.SwitchEndedElsewhere:
		return ended + " while the loop was on another route, so nothing was put back: the conversation of route " + r.Route + " may still be on " + set
	case decide.SwitchStoodDown:
		if v.Reason == supervise.SwitchNotConfirmed {
			return ended + "; BB did not confirm putting it back for a day, so it is left as it is: check that it is on " + r.BeforeWords()
		}
		return set + " stood down: the conversation was changed by hand, and is left as it is"
	}
	if v.Due {
		why := v.Waiting
		if why == "" {
			why = "a check tries again at the next turn boundary"
		}
		return ended + "; not put back to " + r.BeforeWords() + " yet: " + why
	}
	switch r.State {
	case decide.SwitchPending:
		text := set + " from the next turn boundary until " + until
		if v.Waiting != "" {
			text += "; waiting: " + v.Waiting
		}
		return text
	case decide.SwitchApplyUnconfirmed:
		return set + " was sent to BB and not confirmed; it is not tried again, and what it set is put back at " + until
	}
	return set + " until " + until + " (in " + modelSwitchIn(r.EndsAt.Sub(now)) + "), then back to " + r.BeforeWords() + left
}

func modelSwitchIn(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%dm", max(1, int(d.Round(time.Minute)/time.Minute)))
	}
	return fmt.Sprintf("%dh", int(d.Round(time.Hour)/time.Hour))
}

func printModelSwitch(w io.Writer, v *modelSwitchView) {
	if v == nil {
		return
	}
	for _, text := range v.Text {
		fmt.Fprintf(w, "model: %s\n", text)
	}
}

func modelSwitchNotice(l dockLoop, name string, now time.Time) (panelNotice, bool) {
	v := l.ModelSwitch
	if v == nil || v.Record == nil || !v.recent(now) {
		return panelNotice{}, false
	}
	r := v.Record
	n := panelNotice{Kind: noticeModelStep, Severity: sevNormal, Since: r.ConfirmedAt}
	what := "left"
	switch {
	case r.State == decide.SwitchPending && !v.Due:
		return panelNotice{}, false
	case r.State.Live() && v.Due:
		what = "due"
		n.Text, n.GroupText = name+"'s timed model switch is over and its conversation is not put back yet", "{n} loops' timed model switches are over and not put back yet."
		if v.Waiting != "" {
			n.Text += ": " + v.Waiting
		}
		n.Text += "."
	case r.State == decide.SwitchInForce:
		what, n.Severity = "on", sevInfo
		n.Text, n.GroupText = name+" runs on a model a person set until "+noticeTime(r.EndsAt.In(now.Location()))+".", "{n} loops run on a model a person set for a while."
		if v.failing {
			what, n.Severity = "error", sevNormal
			n.Text += " Its last turn failed; the switch may be the cause. End it with looptender model-switch end."
		}
	case r.State == decide.SwitchApplyUnconfirmed:
		what = "unconfirmed"
		n.Text, n.GroupText = name+"'s timed model switch was sent to BB and not confirmed. It is not tried again.", "{n} loops' timed model switches were not confirmed."
	case r.State == decide.SwitchRefused:
		what = "refused"
		n.Text, n.GroupText = name+"'s timed model switch was refused; nothing was changed.", "{n} loops' timed model switches were refused."
	case r.State == decide.SwitchEndedElsewhere, r.State == decide.SwitchStoodDown, r.State == decide.SwitchEndedLeft:
		n.Text, n.GroupText = name+"'s timed model switch is over and its conversation was left as it is; status says why.", "{n} loops' timed model switches are over and their conversations were left as they are."
	default:
		return panelNotice{}, false
	}
	n.Group = noticeModelStep + ".switch_" + what
	n.ID = noticeID(noticeModelStep, l.Key, r.ConfirmedAt, "switch_"+what)
	return n, true
}
