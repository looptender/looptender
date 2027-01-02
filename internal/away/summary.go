package away

import (
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	HoldStop       = "stop"
	HoldPaused     = "paused"
	HoldQuestion   = "question"
	HoldRefused    = "refused"
	HoldRestricted = "restricted"
	HoldAwaitUser  = "await_user"
	HoldSpend      = "spend"
	HoldEpisode    = "episode"
	HoldBrief      = "brief"

	FailCheck = "check"
	FailLane  = "lane"

	maxRows = 50
)

var sendActions = []string{"wake", "nudge", "reprompt", "handoff", "switch_back"}

type Event struct {
	At      time.Time
	Event   string
	Action  string
	Reason  string
	Outcome string
	Failed  bool
}

type Lane struct {
	ID        string
	State     string
	Outcome   string
	Error     string
	Failed    bool
	Finished  bool
	SpawnedAt time.Time
	SettledAt time.Time
}

type Decision struct {
	File string
	At   time.Time
	By   string
	Away string
}

type Loop struct {
	ID              string
	Key             string
	Name            string
	Project         string
	ProjectKey      string
	Hold            string
	HoldSince       time.Time
	Events          []Event
	EventsRead      bool
	SendsUsed       int64
	SendsCap        int64
	SendsRead       bool
	Lanes           []Lane
	Decisions       []Decision
	DecisionsUnread bool
	ControlUnread   bool
	StateUnread     bool
	LanesUnread     bool
	ConfigUnread    bool
	ConfigChanged   bool
}

type Counts struct {
	NeedsYou int   `json:"needsYou"`
	Decided  int   `json:"decided"`
	Failed   int   `json:"failed"`
	Sends    int64 `json:"sends"`
	SendsCap int64 `json:"sendsCap"`
	Checks   int   `json:"checks"`
	Lanes    int   `json:"lanes"`

	Questions   int `json:"questions,omitempty"`
	Delegated   int `json:"delegated,omitempty"`
	AfterReturn int `json:"afterReturn,omitempty"`
}

type Need struct {
	Loop  string    `json:"loop"`
	Key   string    `json:"key"`
	Kind  string    `json:"kind"`
	Since time.Time `json:"since,omitzero"`
}

type Control struct {
	Loop   string    `json:"loop"`
	At     time.Time `json:"at"`
	Action string    `json:"action"`
}

type Failure struct {
	Loop   string    `json:"loop"`
	At     time.Time `json:"at"`
	Kind   string    `json:"kind"`
	Detail string    `json:"detail,omitempty"`
}

type LaneRow struct {
	Loop      string    `json:"loop"`
	ID        string    `json:"id"`
	State     string    `json:"state"`
	Outcome   string    `json:"outcome,omitempty"`
	SpawnedAt time.Time `json:"spawnedAt"`
	SettledAt time.Time `json:"settledAt,omitzero"`
}

type DecisionRow struct {
	Loop string    `json:"loop"`
	File string    `json:"file"`
	At   time.Time `json:"at"`
	By   string    `json:"by"`

	Away        string `json:"away,omitempty"`
	AfterReturn bool   `json:"afterReturn,omitempty"`
}

type QuestionRow struct {
	Question string    `json:"question"`
	Loop     string    `json:"loop"`
	At       time.Time `json:"at"`
	Bytes    int       `json:"bytes"`
	Text     string    `json:"text,omitempty"`
	Withheld string    `json:"withheld,omitempty"`
}

type PermissionRow struct {
	Loop    string    `json:"loop,omitempty"`
	State   string    `json:"state"`
	Tries   int       `json:"tries,omitempty"`
	Prompts int       `json:"prompts,omitempty"`
	LastAt  time.Time `json:"lastAt,omitzero"`
	RetryAt time.Time `json:"retryAt,omitzero"`
}

type SendRow struct {
	Loop string `json:"loop"`
	Sent int64  `json:"sent"`
	Used int64  `json:"used"`
	Cap  int64  `json:"cap,omitempty"`
}

type Summary struct {
	Device    string        `json:"device,omitempty"`
	ID        string        `json:"id"`
	Level     string        `json:"level"`
	Extras    []string      `json:"extras,omitempty"`
	Scope     []string      `json:"scope"`
	Since     time.Time     `json:"since"`
	Until     time.Time     `json:"until,omitzero"`
	EndedAt   time.Time     `json:"endedAt,omitzero"`
	EndedBy   string        `json:"endedBy,omitempty"`
	Ongoing   bool          `json:"ongoing"`
	BuiltAt   time.Time     `json:"builtAt"`
	AllClear  bool          `json:"allClear"`
	Loops     int           `json:"loops"`
	Counts    Counts        `json:"counts"`
	NeedsYou  []Need        `json:"needsYou"`
	Approvals int           `json:"approvals"`
	Controls  []Control     `json:"controls"`
	Failures  []Failure     `json:"failures"`
	Lanes     []LaneRow     `json:"lanes"`
	Decisions []DecisionRow `json:"decisions"`
	Sends     []SendRow     `json:"sends"`
	Unread    []string      `json:"unread"`
	Truncated bool          `json:"truncated,omitempty"`

	Questions []QuestionRow `json:"questions,omitempty"`

	LevelChanges []LevelChange `json:"levelChanges,omitempty"`

	ForwardsFailed  int          `json:"forwardsFailed,omitempty"`
	ForwardFailedAt time.Time    `json:"forwardFailedAt,omitzero"`
	ForwardsFolded  int          `json:"forwardsFolded,omitempty"`
	Progress        *ProgressBar `json:"progress,omitempty"`

	PermissionNotices        []PermissionRow `json:"permissionNotices,omitempty"`
	PermissionNoticesOmitted int             `json:"permissionNoticesOmitted,omitempty"`

	UnreadLoops     int    `json:"-"`
	TelegramNotices string `json:"-"`
}

func Build(r Record, loops []Loop, approvals int, now time.Time) Summary {
	end := now
	if !r.Active() {
		end = r.EndedAt
	}
	in := func(t time.Time) bool { return !t.Before(r.Since) && !t.After(end) }
	s := Summary{ID: r.ID, Level: r.Level, Extras: slices.Clone(r.Extras), Scope: slices.Clone(r.Scope), Since: r.Since, Until: r.Until, EndedAt: r.EndedAt, EndedBy: r.EndedBy, Ongoing: r.Active(), BuiltAt: now, Approvals: approvals, LevelChanges: slices.Clone(r.Changes),
		NeedsYou: []Need{}, Controls: []Control{}, Failures: []Failure{}, Lanes: []LaneRow{}, Decisions: []DecisionRow{}, Sends: []SendRow{}, Unread: []string{}}
	s.ForwardsFailed, s.ForwardFailedAt = r.ForwardsFailed()
	s.ForwardsFolded = r.ForwardsFolded()
	for _, l := range loops {
		reported := r.InScope(l.ProjectKey, l.Name)
		if l.ConfigUnread || l.ConfigChanged {
			reported = r.ReportsUncertain(l.ID, l.Name)
		}
		if !reported {
			continue
		}
		_, listed := r.AtStart(l.ID)
		unread := len(s.Unread)
		s.Loops++
		if l.Hold != "" {
			s.NeedsYou = append(s.NeedsYou, Need{Loop: l.Name, Key: l.Key, Kind: l.Hold, Since: l.HoldSince})
		}
		switch {
		case l.ConfigUnread && !listed && !r.InScope("", l.Name):
			s.Unread = append(s.Unread, l.Name+": configuration, so its project is unknown")
		case l.ConfigUnread:
			s.Unread = append(s.Unread, l.Name+": configuration")
		case l.ConfigChanged && listed:
			s.Unread = append(s.Unread, l.Name+": configuration, which changed, so its decisions were not read")
		case l.ConfigChanged:
			s.Unread = append(s.Unread, l.Name+": configuration, which changed, so its project may be another and its decisions were not read")
		}
		if l.ControlUnread {
			s.Unread = append(s.Unread, l.Name+": controls and holds")
		}
		if l.StateUnread {
			s.Unread = append(s.Unread, l.Name+": state")
		}
		if l.LanesUnread {
			s.Unread = append(s.Unread, l.Name+": lanes")
		}
		if !l.EventsRead {
			s.Unread = append(s.Unread, l.Name+": run log")
		}
		if l.DecisionsUnread {
			s.Unread = append(s.Unread, l.Name+": decisions journal")
		}
		var sent int64
		for _, e := range l.Events {
			if !in(e.At) {
				continue
			}
			switch {
			case e.Event == "tick":
				s.Counts.Checks++
				if e.Failed {
					s.Failures = append(s.Failures, Failure{Loop: l.Name, At: e.At, Kind: FailCheck, Detail: e.Reason})
				}
				if slices.Contains(sendActions, e.Action) && e.Outcome == "succeeded" {
					sent++
				}
				if e.Action == "await_user" && e.Outcome == "succeeded" {
					s.Controls = append(s.Controls, Control{Loop: l.Name, At: e.At, Action: "await_user"})
				}
			case e.Event == "control" || strings.HasPrefix(e.Event, "control_"):
				s.Controls = append(s.Controls, Control{Loop: l.Name, At: e.At, Action: firstNonEmpty(e.Action, strings.TrimPrefix(e.Event, "control_"))})
			}
		}
		if l.SendsRead {
			s.Sends = append(s.Sends, SendRow{Loop: l.Name, Sent: sent, Used: l.SendsUsed, Cap: l.SendsCap})
			s.Counts.Sends += sent
			if l.SendsCap > 0 {
				s.Counts.SendsCap += l.SendsCap
			}
		} else {
			s.Unread = append(s.Unread, l.Name+": sends")
		}
		for _, ln := range l.Lanes {
			started, settled := in(ln.SpawnedAt), !ln.SettledAt.IsZero() && in(ln.SettledAt)
			if !started && !settled {
				continue
			}
			s.Lanes = append(s.Lanes, LaneRow{Loop: l.Name, ID: ln.ID, State: ln.State, Outcome: ln.Outcome, SpawnedAt: ln.SpawnedAt, SettledAt: ln.SettledAt})
			if ln.Failed && (settled || !ln.Finished) {
				at := ln.SettledAt
				if at.IsZero() {
					at = ln.SpawnedAt
				}
				s.Failures = append(s.Failures, Failure{Loop: l.Name, At: at, Kind: FailLane, Detail: firstNonEmpty(ln.Error, ln.Outcome, ln.State)})
			}
		}
		for _, d := range l.Decisions {
			row := DecisionRow{Loop: l.Name, File: d.File, At: d.At, By: d.By}
			if d.Away == r.ID {
				row.Away = d.Away
			}
			switch {
			case in(d.At):
				s.Counts.Decided++
				if row.Away != "" {
					s.Counts.Delegated++
				}
			case row.Away != "" && !r.Active() && d.At.After(end):
				row.AfterReturn = true
				s.Counts.AfterReturn++
			default:
				continue
			}
			s.Decisions = append(s.Decisions, row)
		}
		if len(s.Unread) > unread {
			s.UnreadLoops++
		}
	}
	sort.SliceStable(s.NeedsYou, func(i, j int) bool {
		if a, b := holdRank(s.NeedsYou[i].Kind), holdRank(s.NeedsYou[j].Kind); a != b {
			return a < b
		}
		return s.NeedsYou[i].Loop < s.NeedsYou[j].Loop
	})
	byTime := func(a, b time.Time) bool { return a.After(b) }
	sort.SliceStable(s.Controls, func(i, j int) bool { return byTime(s.Controls[i].At, s.Controls[j].At) })
	sort.SliceStable(s.Failures, func(i, j int) bool { return byTime(s.Failures[i].At, s.Failures[j].At) })
	sort.SliceStable(s.Lanes, func(i, j int) bool { return byTime(s.Lanes[i].SpawnedAt, s.Lanes[j].SpawnedAt) })
	sort.SliceStable(s.Decisions, func(i, j int) bool { return byTime(s.Decisions[i].At, s.Decisions[j].At) })
	sort.SliceStable(s.Sends, func(i, j int) bool { return s.Sends[i].Loop < s.Sends[j].Loop })
	s.Counts.NeedsYou = len(s.NeedsYou) + approvals
	s.Counts.Failed = len(s.Failures)
	s.Counts.Lanes = len(s.Lanes)
	s.AllClear = s.Counts.NeedsYou == 0 && s.Counts.Failed == 0 && len(s.Unread) == 0
	s.Controls, s.Truncated = clip(s.Controls, s.Truncated)
	s.Failures, s.Truncated = clip(s.Failures, s.Truncated)
	s.Lanes, s.Truncated = clip(s.Lanes, s.Truncated)
	s.Decisions, s.Truncated = clip(s.Decisions, s.Truncated)
	return s
}

func (s Summary) WithQuestions(queued []Question, read bool) Summary {
	if !read {
		s.Unread = append(s.Unread, "the queued questions")
		s.AllClear = false
		s.UnreadLoops = -1
	}
	for _, q := range queued {
		s.Questions = append(s.Questions, QuestionRow{Question: q.Question, Loop: q.Loop, At: q.At, Bytes: q.Bytes})
	}
	s.Counts.Questions = len(s.Questions)
	s.Counts.NeedsYou += len(s.Questions)
	s.AllClear = s.AllClear && len(s.Questions) == 0
	return s
}

func (s Summary) WithPermissionNotices(rows []PermissionRow) Summary {
	for _, row := range rows {
		if !row.Final() {
			continue
		}
		s.ForwardsFailed++
		if row.LastAt.After(s.ForwardFailedAt) {
			s.ForwardFailedAt = row.LastAt
		}
	}
	s.PermissionNotices = rows
	if len(rows) > maxRows {
		s.PermissionNotices, s.PermissionNoticesOmitted = rows[:maxRows], len(rows)-maxRows
	}
	return s
}

func (r PermissionRow) Final() bool {
	return r.RetryAt.IsZero() && slices.Contains([]string{NoticeFailed, NoticeUnknown, NoticeChanged}, r.State)
}

func clip[T any](rows []T, truncated bool) ([]T, bool) {
	if len(rows) > maxRows {
		return rows[:maxRows], true
	}
	return rows, truncated
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func holdRank(kind string) int {
	switch kind {
	case HoldRefused, HoldRestricted:
		return 0
	}
	return 1
}
