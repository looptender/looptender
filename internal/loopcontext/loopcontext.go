package loopcontext

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

const SchemaVersion = 1

const NotSetByLooptender = "not set by looptender"

const NoOwnerRecorded = "none recorded"

const IdentityEvidence = "configuration_only"

const CallerIdentity = "Caller identity is taken from BB_THREAD_ID, which is checked only for its form and not with BB. A command run without it has no caller identity and is treated as an ordinary terminal."

var RetainedAuthority = []string{
	"Supervision grants no permission.",
	"Supervision adds no permission beyond the permission settings this context lists.",
	"A session must not clear a hold; resume is for a person. The one exception is a hold of the owning thread's own, an await-user it set or the hold a transfer left it, which that thread may clear with resume while it owns the loop. These checks trust BB_THREAD_ID; looptender does not otherwise enforce this.",
	"looptender never merges or edits a repository, and never reads transcript text to make a decision.",
	"Lanes are not supervised by implication.",
}

type Input struct {
	Loop          config.Loop
	CommandPrefix string
	ConfigArg     string
	Control       *control.File
	State         *state.File
	TargetAgent   *config.Agent
	TargetCreated bool
	TargetPending bool
	SendsUsed     *int64
	SendsError    string
	Progress      *state.Progress
	ProgressError string
	Window        Window
	Now           time.Time
	Caller        string
	PersonClaim   *PersonClaim
	MovesLanes    bool
	SpawnsLanes   bool
}

type PersonClaim struct {
	State string    `json:"state"`
	Since time.Time `json:"since,omitzero"`
	Until time.Time `json:"until,omitzero"`
	Text  string    `json:"text"`
}

type Window struct {
	Set    bool   `json:"set"`
	Inside bool   `json:"inside"`
	Text   string `json:"text"`
	Error  string `json:"error,omitempty"`
}

type View struct {
	SchemaVersion     int          `json:"schemaVersion"`
	Loop              string       `json:"loop"`
	Adapter           string       `json:"adapter"`
	Target            *Target      `json:"target,omitempty"`
	TargetUnavailable string       `json:"targetUnavailable,omitempty"`
	Owner             Owner        `json:"owner"`
	CallerIdentity    string       `json:"callerIdentity"`
	CallerStatus      string       `json:"callerStatus"`
	ControlState      string       `json:"controlState"`
	Holds             []string     `json:"holds"`
	PersonClaim       *PersonClaim `json:"personClaim,omitempty"`
	Note              string       `json:"note,omitempty"`
	Bounds            Bounds       `json:"bounds"`
	Permissions       Permissions  `json:"permissions"`
	Lanes             LanePolicy   `json:"lanes"`
	SessionCommands   []Command    `json:"sessionCommands"`
	RetainedAuthority []string     `json:"retainedAuthority"`
	Unavailable       []string     `json:"unavailable"`
}

type Target struct {
	Route            string `json:"route"`
	Adapter          string `json:"adapter"`
	Provider         string `json:"provider,omitempty"`
	BBThread         string `json:"bbThread,omitempty"`
	Workdir          string `json:"workdir,omitempty"`
	IdentityEvidence string `json:"identityEvidence"`
}

type Owner struct {
	Recorded   bool   `json:"recorded"`
	BBThread   string `json:"bbThread,omitempty"`
	Generation uint64 `json:"generation,omitempty"`
	Text       string `json:"text"`
}

type Bounds struct {
	Unbounded bool    `json:"unbounded"`
	Note      string  `json:"note,omitempty"`
	Warning   string  `json:"warning,omitempty"`
	Limits    []Bound `json:"limits"`
	Window    Window  `json:"window"`
}

type Bound struct {
	Key           string `json:"key"`
	Scope         string `json:"scope"`
	Set           bool   `json:"set"`
	Max           *int64 `json:"max,omitempty"`
	Used          *int64 `json:"used,omitempty"`
	Remaining     *int64 `json:"remaining,omitempty"`
	Limit         string `json:"limit,omitempty"`
	RemainingTime string `json:"remainingTime,omitempty"`
	Reached       bool   `json:"reached"`
	Unavailable   string `json:"unavailable,omitempty"`
	Text          string `json:"text"`
}

const (
	ScopeLoop    = "loop"
	ScopeEpisode = "error_episode"
	ScopeStall   = "stalled_turn"
)

type Permissions struct {
	PermissionMode       string `json:"permissionMode"`
	PermissionModeSource string `json:"permissionModeSource,omitempty"`
	Sandbox              string `json:"sandbox"`
	SandboxSource        string `json:"sandboxSource,omitempty"`
	ExtraArgs            string `json:"extraArgs,omitempty"`
}

type LanePolicy struct {
	Supervised    bool     `json:"supervised"`
	RetryErrored  bool     `json:"retryErrored"`
	MaxPerCheck   int      `json:"maxPerCheck,omitempty"`
	MaxPerEpisode int      `json:"maxPerEpisode,omitempty"`
	Text          []string `json:"text"`
}

type Command struct {
	Name    string `json:"name"`
	Command string `json:"command"`
	Use     string `json:"use"`
}

const (
	laneNotSupervised  = "Lanes, the conversations this session starts, are not supervised by implication: looptender does not message or create them, and this context does not cover them."
	laneMovesOn        = "Lanes, the conversations this session starts, are not supervised by implication: looptender does not create them, and this context does not cover them. With lanes: same on a step of the list, looptender may change the model of a lane that stopped at a usage limit and tell it \"Please continue.\"; it sends a lane nothing else. Once that limit has passed it may put an idle lane back on the model and effort it had, and sends nothing for that; a lane whose last turn failed at a limit is told the same \"Please continue.\" once, when its earlier model is free again or its limit has reset."
	laneSpawnsOn       = "Looptender lanes are on for this loop. looptender starts one only when this session or a person asks, with lanes spawn or, for a person, in Studio, and only within the caps a person set. This context does not list them; lanes list does."
	laneFinishedSilent = " looptender sends this session nothing about a finished lane: lanes wait, lanes list and lanes show give its result."
	laneFinishedWakes  = " A wake can name lanes that have finished; lanes list and lanes show give their results."
	laneBBFollows      = "For the BB threads this session starts itself, which are not Looptender lanes: "
	laneRetryOff       = "Lane recovery is off: looptender does not retry a lane's failed turn."
	laneStop           = "looptender stops a lane only for stop --lanes, which is for a person. looptender does not enforce this."
)

func Quote(s string) string {
	if runtime.GOOS == "windows" {
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func Build(in Input) View {
	l := in.Loop
	v := View{
		SchemaVersion:     SchemaVersion,
		Loop:              l.Name,
		Adapter:           l.Adapter,
		CallerIdentity:    CallerIdentity,
		CallerStatus:      "unknown",
		Holds:             []string{},
		RetainedAuthority: append([]string(nil), RetainedAuthority...),
		Unavailable:       []string{},
	}
	if in.Control == nil {
		v.Unavailable = append(v.Unavailable, control.FileName)
		v.ControlState = "unavailable"
		v.Owner = Owner{Text: "unavailable: " + control.FileName + " could not be read"}
	} else {
		v.ControlState = in.Control.Summary()
		v.Holds = holds(*in.Control)
		v.Note = in.Control.Note
		v.Owner = owner(*in.Control)
		v.CallerStatus = callerStatus(*in.Control, in.Caller)
	}
	if in.State == nil {
		v.Unavailable = append(v.Unavailable, state.FileName)
	}
	v.PersonClaim = in.PersonClaim
	v.Target, v.TargetUnavailable = target(in)
	v.Bounds = bounds(in)
	v.Permissions = permissions(in)
	v.Lanes = lanes(in.TargetAgent, in.MovesLanes, in.SpawnsLanes, config.ObservedOnly(in.Loop.Adapter))
	v.SessionCommands = commands(in.CommandPrefix, in.ConfigArg)
	return v
}

func holds(c control.File) []string {
	h := []string{}
	if c.PendingTransfer != nil {
		h = append(h, "transfer pending")
	}
	if c.Stop {
		h = append(h, "stop requested")
	}
	if c.Paused {
		h = append(h, "paused")
	}
	if c.AwaitingUser {
		h = append(h, "awaiting a person")
	}
	if c.Completed {
		h = append(h, "completed")
	}
	return h
}

func callerStatus(c control.File, caller string) string {
	switch {
	case c.Ownership == nil:
		return "no_owner_recorded"
	case caller == "":
		return "no_identity"
	case control.CheckOwner(c, caller, false) == nil || c.Ownership.FollowedFrom(caller):
		return "owner"
	case errors.Is(control.CheckOwner(c, caller, false), control.ErrOwnerConflict):
		return "not_owner"
	}
	return "unknown"
}

func owner(c control.File) Owner {
	o := c.Ownership
	if o == nil {
		return Owner{Text: NoOwnerRecorded}
	}
	if control.CheckOwner(c, "", false) != nil {
		return Owner{Recorded: true, Text: "invalid ownership record; a person must restore control.json"}
	}
	return Owner{Recorded: true, BBThread: o.ThreadID, Generation: o.Generation,
		Text: fmt.Sprintf("BB thread %s, generation %d", o.ThreadID, o.Generation)}
}

func target(in Input) (*Target, string) {
	if in.State == nil {
		return nil, state.FileName + " could not be read, so the active route is unknown"
	}
	route := in.State.Target()
	a := in.TargetAgent
	if a == nil {
		if in.TargetPending {
			return nil, fmt.Sprintf("the active route %q starts a new BB thread, and its thread has not been recorded yet", route)
		}
		return nil, fmt.Sprintf("the active route %q is missing or switched off in the configuration", route)
	}
	t := &Target{Route: route, Adapter: a.Adapter, Provider: a.Provider, IdentityEvidence: IdentityEvidence}
	switch {
	case a.BB != nil:
		t.BBThread = a.BB.Thread
	case a.Claude != nil:
		t.Workdir = a.Claude.Workdir
	case a.Codex != nil:
		t.Workdir = a.Codex.Workdir
	case a.Cursor != nil:
		t.Workdir = a.Cursor.Workdir
	}
	return t, ""
}

func count(n int64) *int64 { return &n }

func countBound(key, scope string, max, used int64, usedKnown bool, unavailable, what string) Bound {
	b := Bound{Key: key, Scope: scope, Set: true, Max: count(max)}
	if !usedKnown {
		b.Unavailable = unavailable
		b.Text = fmt.Sprintf("at most %d %s; used unavailable (%s)", max, what, unavailable)
		return b
	}
	remaining := max - used
	if remaining < 0 {
		remaining = 0
	}
	b.Used, b.Remaining, b.Reached = count(used), count(remaining), used >= max
	b.Text = fmt.Sprintf("%d of %d %s used; %d remaining", used, max, what, remaining)
	return b
}

func unset(key string) Bound {
	return Bound{Key: key, Scope: ScopeLoop, Text: "unset"}
}

func bounds(in Input) Bounds {
	l := in.Loop
	lim := l.Limits
	b := Bounds{Limits: []Bound{}, Window: in.Window}
	if l.Unbounded() {
		b.Unbounded, b.Warning = true, config.UnboundedWarning
	} else if len(lim.Configured()) == 0 {
		b.Note = config.ObservedBoundsNote
	}
	stateGone := state.FileName + " could not be read"

	if lim.Deadline == "" {
		b.Limits = append(b.Limits, unset("loop.limits.deadline"))
	} else {
		d := Bound{Key: "loop.limits.deadline", Scope: ScopeLoop, Set: true, Limit: lim.Deadline, Reached: lim.DeadlineReached(in.Now)}
		if at, err := time.Parse(time.RFC3339, lim.Deadline); err == nil && !d.Reached {
			d.RemainingTime = at.Sub(in.Now).Round(time.Second).String()
			d.Text = fmt.Sprintf("%s; %s remaining", lim.Deadline, d.RemainingTime)
		} else {
			d.Text = lim.Deadline + "; reached"
		}
		b.Limits = append(b.Limits, d)
	}
	if lim.MaxSends <= 0 {
		b.Limits = append(b.Limits, unset("loop.limits.max_sends"))
	} else {
		var used int64
		if in.SendsUsed != nil {
			used = *in.SendsUsed
		}
		why := in.SendsError
		if why == "" {
			why = "sends.json could not be read"
		}
		b.Limits = append(b.Limits, countBound("loop.limits.max_sends", ScopeLoop, lim.MaxSends, used, in.SendsUsed != nil, why, "sends"))
	}
	if timeout := lim.NoProgressTimeout.Duration; timeout <= 0 {
		b.Limits = append(b.Limits, unset("loop.limits.no_progress_timeout"))
	} else {
		p := Bound{Key: "loop.limits.no_progress_timeout", Scope: ScopeLoop, Set: true, Limit: timeout.String()}
		switch {
		case in.ProgressError != "":
			p.Unavailable = in.ProgressError
			p.Text = fmt.Sprintf("%s without a verified change; remaining unavailable (%s)", p.Limit, p.Unavailable)
		case in.Progress == nil:
			p.RemainingTime = p.Limit
			p.Text = fmt.Sprintf("%s without a verified change; awaiting the first verified baseline", p.Limit)
		default:
			p.Reached = in.Progress.Reached(in.Now, timeout)
			left := in.Progress.TimeoutStart().Add(timeout).Sub(in.Now)
			if left < 0 {
				left = 0
			}
			p.RemainingTime = left.Round(time.Second).String()
			p.Text = fmt.Sprintf("%s without a verified change; %s remaining", p.Limit, p.RemainingTime)
		}
		b.Limits = append(b.Limits, p)
	}

	st := in.State
	var newThreads, reprompts, nudges int64
	if st != nil {
		newThreads, reprompts, nudges = int64(st.NewThreadsCreated), int64(st.Reprompts), int64(st.Nudges)
	}
	b.Limits = append(b.Limits,
		countBound("loop.limits.max_new_threads", ScopeLoop, int64(lim.MaxNewThreads), newThreads, st != nil, stateGone, "BB thread creations for handoffs"),
		countBound("loop.errors.max_reprompts", ScopeEpisode, int64(l.Errors.MaxReprompts), reprompts, st != nil, stateGone, "re-prompts in this error episode"),
		countBound("loop.progress.max_nudges", ScopeStall, int64(l.Progress.MaxNudges), nudges, st != nil, stateGone, "nudge intervals since progress or the last turn end"),
	)
	return b
}

func permissions(in Input) Permissions {
	p := Permissions{PermissionMode: NotSetByLooptender, Sandbox: NotSetByLooptender}
	a := in.TargetAgent
	if a == nil {
		p.PermissionMode, p.Sandbox = "unknown: the active target is unavailable", "unknown: the active target is unavailable"
		return p
	}
	var extra []string
	switch {
	case a.Claude != nil:
		if a.Claude.PermissionMode != "" {
			p.PermissionMode, p.PermissionModeSource = a.Claude.PermissionMode, "claude.permission_mode"
		}
		extra = a.Claude.ExtraArgs
	case a.Codex != nil:
		if a.Codex.Sandbox != "" {
			p.Sandbox, p.SandboxSource = a.Codex.Sandbox, "codex.sandbox"
		}
		if len(a.Codex.WritableRoots) > 0 {
			p.Sandbox += "; also writable: " + strings.Join(a.Codex.WritableRoots, ", ")
		}
		if a.Codex.NetworkAccess {
			p.Sandbox += "; network on"
		}
		extra = a.Codex.ExtraArgs
	case a.Antigravity != nil:
		if a.Antigravity.Mode != "" {
			p.PermissionMode, p.PermissionModeSource = a.Antigravity.Mode, "antigravity.mode"
		}
		if a.Antigravity.Sandbox {
			p.Sandbox, p.SandboxSource = "on", "antigravity.sandbox"
		}
		if len(a.Antigravity.AddDirs) > 0 {
			p.Sandbox += "; also added: " + strings.Join(a.Antigravity.AddDirs, ", ")
		}
	case a.BB != nil && in.TargetCreated:
		p.PermissionMode = a.BB.NewThreadPermission()
		if a.BB.PermissionMode != "" {
			p.PermissionModeSource = "bb.permission_mode, set when looptender created this thread; it may have changed since"
		} else {
			p.PermissionModeSource = "looptender's default, set when it created this thread; it may have changed since"
		}
	}
	if len(extra) > 0 {
		p.ExtraArgs = "extra_args are passed to the agent unchanged and may override the settings above; looptender does not interpret them"
	}
	return p
}

func lanes(a *config.Agent, moves, spawns, observed bool) LanePolicy {
	lp := LanePolicy{Text: []string{laneNotSupervised}}
	switch {
	case spawns && observed:
		lp.Text[0] = laneSpawnsOn + laneFinishedSilent
	case spawns:
		lp.Text[0] = laneSpawnsOn + laneFinishedWakes
	}
	switch {
	case moves && spawns:
		lp.Text = append(lp.Text, laneBBFollows+laneMovesOn)
	case moves:
		lp.Text[0] = laneMovesOn
	}
	var bb *config.BB
	if a != nil {
		bb = a.BB
	}
	if bb.RetryErroredLanes() {
		lp.RetryErrored, lp.MaxPerCheck, lp.MaxPerEpisode = true, bb.LanesPerCheck(), bb.LanesPerEpisode()
		text := "never sends a lane any text"
		if moves {
			text = "sends no text with it"
		}
		lp.Text = append(lp.Text, fmt.Sprintf("Lane recovery is on (bb.children.retry_errored): looptender may ask BB to retry a lane's failed turn by reference, at most %d per check and %d per episode, and %s.", lp.MaxPerCheck, lp.MaxPerEpisode, text))
	} else {
		lp.Text = append(lp.Text, laneRetryOff)
	}
	lp.Text = append(lp.Text, laneStop)
	return lp
}

func commands(prefix, cfg string) []Command {
	run := func(args string) string { return prefix + " " + args + " -c " + cfg }
	return []Command{
		{Name: "context", Command: run("context"), Use: "show this context again; read-only"},
		{Name: "status", Command: run("status"), Use: "show the loop's recorded status; read-only"},
		{Name: "complete", Command: run("complete") + " --note 'Task completed and verified'", Use: "declare the entire task completed and verified; the loop holds until it is resumed, which is for a person"},
		{Name: "await-user", Command: run("await-user") + " --note 'Human input required; see the conversation'", Use: "ask for a person when all remaining work needs one; the loop holds until a person resumes it, or until this thread clears that same hold with resume while it owns the loop and nothing else holds it"},
	}
}

func (v View) Text() string {
	var b strings.Builder
	line := func(label, format string, a ...any) {
		fmt.Fprintf(&b, "%-10s %s\n", label+":", fmt.Sprintf(format, a...))
	}
	line("context", "schema version %d", v.SchemaVersion)
	line("loop", "%s", v.Loop)
	line("adapter", "%s", v.Adapter)
	if t := v.Target; t != nil {
		id := ""
		switch {
		case t.BBThread != "":
			id = ", BB thread " + t.BBThread
		case t.Workdir != "":
			id = ", working directory " + t.Workdir
		}
		line("target", "%s (%s%s; identity from configuration only, not verified with the provider)", t.Route, t.Adapter, id)
	} else {
		line("target", "unavailable (%s)", v.TargetUnavailable)
	}
	line("owner", "%s", v.Owner.Text)
	line("caller", "%s", v.CallerIdentity)
	if v.CallerStatus == "not_owner" {
		line("caller", "this caller is not the owner: the control commands below would be refused for it. They are for the owning conversation; use context --here there.")
	}
	line("control", "%s", v.ControlState)
	switch {
	case v.ControlState == "unavailable":
		line("holds", "unavailable (%s could not be read)", control.FileName)
	case len(v.Holds) == 0:
		line("holds", "none")
	default:
		line("holds", "%s", strings.Join(v.Holds, ", "))
	}
	if v.PersonClaim != nil {
		line("claim", "%s", v.PersonClaim.Text)
	}
	if v.Note != "" {
		line("note", "%s", v.Note)
	}
	if v.Bounds.Unbounded {
		line("bounds", "warning: %s", v.Bounds.Warning)
	} else if v.Bounds.Note != "" {
		line("bounds", "%s", v.Bounds.Note)
	}
	for _, x := range v.Bounds.Limits {
		fmt.Fprintf(&b, "  %s: %s\n", x.Key, x.Text)
	}
	w := v.Bounds.Window
	switch {
	case w.Error != "":
		line("window", "unavailable (%s)", w.Error)
	case !w.Set:
		line("window", "%s", w.Text)
	default:
		state := "outside"
		if w.Inside {
			state = "inside"
		}
		line("window", "%s now (%s)", state, w.Text)
	}
	pm := v.Permissions.PermissionMode
	if v.Permissions.PermissionModeSource != "" {
		pm += " (" + v.Permissions.PermissionModeSource + ")"
	}
	line("permission", "%s", pm)
	sb := v.Permissions.Sandbox
	if v.Permissions.SandboxSource != "" {
		sb += " (" + v.Permissions.SandboxSource + ")"
	}
	line("sandbox", "%s", sb)
	if v.Permissions.ExtraArgs != "" {
		line("extra args", "%s", v.Permissions.ExtraArgs)
	}
	for _, s := range v.Lanes.Text {
		line("lanes", "%s", s)
	}
	b.WriteString("commands:\n")
	for _, c := range v.SessionCommands {
		fmt.Fprintf(&b, "  %s\n    %s\n", c.Command, c.Use)
	}
	b.WriteString("authority:\n")
	for _, s := range v.RetainedAuthority {
		fmt.Fprintf(&b, "  %s\n", s)
	}
	if len(v.Unavailable) > 0 {
		line("unreadable", "%s", strings.Join(v.Unavailable, ", "))
	}
	return b.String()
}
