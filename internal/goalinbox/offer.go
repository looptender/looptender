package goalinbox

import (
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxGoalBytes         = 64 << 10
	ReviewLifetime       = 60 * time.Minute
	ReviewsPerDay        = 12
	OpenReviewsPerDevice = 1
	ReviewDay            = 24 * time.Hour
	IDBytes              = 32
)

type Refusal string

const (
	Accepted          Refusal = ""
	RefusedIncomplete Refusal = "incomplete"
	RefusedSourceOff  Refusal = "source_off"
	RefusedPaused     Refusal = "paused"
	RefusedProject    Refusal = "project_not_enabled"
	RefusedStopped    Refusal = "project_stopped"
	RefusedNotText    Refusal = "not_utf8"
	RefusedEmpty      Refusal = "empty"
	RefusedTooLarge   Refusal = "too_large"
	RefusedBadPhrase  Refusal = "bad_phrase"
	RefusedNotReady   Refusal = "not_ready"
	RefusedDayCap     Refusal = "day_cap"
)

type Offer struct {
	Goal                 GoalKey
	Device               string
	Project              string
	Content              []byte
	Phrase               string
	UnchangedSince       time.Time
	Now                  time.Time
	ReviewsWithPhrase    int
	ReviewsWithoutPhrase int
	LastEnd              State
	ChangedSinceLast     bool
}

type Settings struct {
	SourceOn       bool
	Paused         bool
	ProjectEnabled bool
	ProjectStopped bool
	ReviewsToday   int
}

type Admission struct {
	Refusal        Refusal
	Wait           Wait
	Goal           string
	Removed        int
	Readiness      Readiness
	NeedsPerson    bool
	EarlierUnknown bool
	Held           bool
}

func Admit(o Offer, s Settings) Admission {
	if !o.Goal.Valid() || strings.TrimSpace(o.Device) == "" || strings.TrimSpace(o.Project) == "" {
		return Admission{Refusal: RefusedIncomplete}
	}
	if !s.SourceOn {
		return Admission{Refusal: RefusedSourceOff}
	}
	if s.Paused {
		return Admission{Refusal: RefusedPaused}
	}
	if !s.ProjectEnabled {
		return Admission{Refusal: RefusedProject}
	}
	if s.ProjectStopped {
		return Admission{Refusal: RefusedStopped}
	}
	if len(o.Content) > MaxGoalBytes {
		return Admission{Refusal: RefusedTooLarge}
	}
	if !utf8.Valid(o.Content) {
		return Admission{Refusal: RefusedNotText}
	}
	r := Decide(Seen{Text: string(o.Content), Phrase: o.Phrase, UnchangedSince: o.UnchangedSince, Now: o.Now,
		ReviewsWithPhrase: o.ReviewsWithPhrase, ReviewsWithoutPhrase: o.ReviewsWithoutPhrase, LastEnd: o.LastEnd, ChangedSinceLast: o.ChangedSinceLast})
	switch {
	case r.Wait == WaitBadPhrase:
		return Admission{Refusal: RefusedBadPhrase, Wait: r.Wait}
	case r.Wait == WaitEmpty:
		return Admission{Refusal: RefusedEmpty, Wait: r.Wait}
	case r.Readiness != ReadyPhrase && r.Readiness != ReadyQuiet:
		return Admission{Refusal: RefusedNotReady, Wait: r.Wait, Held: r.Held}
	case s.ReviewsToday >= ReviewsPerDay:
		return Admission{Refusal: RefusedDayCap}
	}
	return Admission{Goal: r.Goal, Removed: r.Removed, Readiness: r.Readiness, NeedsPerson: r.NeedsPerson, EarlierUnknown: r.EarlierUnknown}
}

func ReviewsSince(opened []time.Time, now time.Time) int {
	n := 0
	for _, at := range opened {
		if at.IsZero() || at.After(now) || now.Sub(at) < ReviewDay {
			n++
		}
	}
	return n
}

type Opening string

const (
	OpenNow     Opening = "open"
	OpenWaits   Opening = "waits"
	OpenDayCap  Opening = "day_cap"
	OpenPaused  Opening = "paused"
	OpenNothing Opening = "nothing_offered"
)

func DecideOpen(waiting, open, reviewsToday int, paused bool) Opening {
	switch {
	case waiting <= 0:
		return OpenNothing
	case paused:
		return OpenPaused
	case open >= OpenReviewsPerDevice:
		return OpenWaits
	case reviewsToday >= ReviewsPerDay:
		return OpenDayCap
	}
	return OpenNow
}

type State string

const (
	Offered   State = "offered"
	Reviewing State = "reviewing"
	Confirmed State = "confirmed"
	Started   State = "started"
	Unknown   State = "unknown"
	Failed    State = "failed"
	Declined  State = "declined"
	Expired   State = "expired"
	Void      State = "void"
)

type Event string

const (
	ReviewOpened   Event = "review_opened"
	ReviewChanged  Event = "review_changed"
	Confirm        Event = "confirm"
	Decline        Event = "decline"
	Expire         Event = "expire"
	Voided         Event = "voided"
	LaunchStarted  Event = "launch_started"
	LaunchUnknown  Event = "launch_unknown"
	LaunchFailed   Event = "launch_failed"
	FoundConfirmed Event = "found_confirmed"
)

type VoidReason string

const (
	VoidChanged        VoidReason = "changed"
	VoidRemoved        VoidReason = "removed"
	VoidSourceOff      VoidReason = "source_off"
	VoidProjectOff     VoidReason = "project_not_enabled"
	VoidProjectStopped VoidReason = "project_stopped"
)

func ValidVoidReason(r VoidReason) bool {
	switch r {
	case VoidChanged, VoidRemoved, VoidSourceOff, VoidProjectOff, VoidProjectStopped:
		return true
	}
	return false
}

var steps = map[State]map[Event]State{
	Offered: {
		ReviewOpened: Reviewing,
		Voided:       Void,
	},
	Reviewing: {
		Confirm:       Confirmed,
		Decline:       Declined,
		Expire:        Expired,
		Voided:        Void,
		ReviewChanged: Offered,
	},
	Confirmed: {
		LaunchStarted:  Started,
		LaunchUnknown:  Unknown,
		LaunchFailed:   Failed,
		FoundConfirmed: Unknown,
	},
}

func Step(s State, e Event) (State, bool) {
	next, ok := steps[s][e]
	if !ok {
		return s, false
	}
	return next, true
}

func OnLoad(s State) State {
	if next, ok := Step(s, FoundConfirmed); ok {
		return next
	}
	return s
}

func Closed(s State) bool {
	switch s {
	case Started, Unknown, Failed, Declined, Expired, Void:
		return true
	}
	return false
}

func KeepsGoal(s State) bool {
	switch s {
	case Offered, Reviewing, Confirmed, Started, Unknown:
		return true
	}
	return false
}

func HoldsForPerson(s State) bool { return s == Unknown }

type Standing string

const (
	Stands        Standing = "stands"
	StandsChanged Standing = "changed"
	StandsRemoved Standing = "removed"
	StandsUnknown Standing = "unknown"
)

type Surface string

const (
	SurfaceStudio       Surface = "studio"
	SurfaceTerminal     Surface = "terminal"
	SurfaceTelegram     Surface = "telegram"
	SurfaceMenu         Surface = "menu"
	SurfaceNotification Surface = "notification"
	SurfaceReadyPhrase  Surface = "ready_phrase"
)

func SurfaceAllowed(s Surface, startWithoutAsking bool) bool {
	switch s {
	case SurfaceStudio, SurfaceTerminal:
		return true
	}
	return false
}

type Confirmation struct {
	State              State
	Surface            Surface
	StartWithoutAsking bool
	IDPresented        bool
	IDMatches          bool
	FromAgentSession   bool
	Now                time.Time
	Opened             time.Time
	Expires            time.Time
	Paused             bool
	SourceOn           bool
	ProjectEnabled     bool
	ProjectStopped     bool
	Standing           Standing
	DigestMatches      bool
	NeedsPerson        bool
	EarlierUnknown     bool
	UnknownShown       bool
}

type Answer string

const (
	AnswerStart          Answer = "start"
	AnswerAgentSession   Answer = "agent_session"
	AnswerSurface        Answer = "surface_not_allowed"
	AnswerSurfaceWaits   Answer = "surface_waits_for_its_rule"
	AnswerNoSuchReview   Answer = "no_such_review"
	AnswerAlreadyClosed  Answer = "already_answered"
	AnswerExpired        Answer = "expired"
	AnswerPaused         Answer = "paused"
	AnswerSourceOff      Answer = "source_off"
	AnswerProject        Answer = "project_not_enabled"
	AnswerProjectStopped Answer = "project_stopped"
	AnswerGoalChanged    Answer = "goal_changed"
	AnswerGoalRemoved    Answer = "goal_removed"
	AnswerGoalUnread     Answer = "goal_unread"
	AnswerReviewChanged  Answer = "review_changed"
	AnswerClock          Answer = "clock"
	AnswerNeedsPerson    Answer = "needs_a_person"
	AnswerUnknownUnshown Answer = "earlier_unknown_not_shown"
)

type Verdict struct {
	Answer Answer
	Event  Event
	Reason VoidReason
}

func DecideConfirm(c Confirmation) Verdict {
	switch {
	case c.FromAgentSession:
		return Verdict{Answer: AnswerAgentSession}
	case c.Surface == SurfaceTelegram:
		return Verdict{Answer: AnswerSurfaceWaits}
	case c.NeedsPerson && c.Surface == SurfaceReadyPhrase:
		return Verdict{Answer: AnswerNeedsPerson}
	case !SurfaceAllowed(c.Surface, c.StartWithoutAsking):
		return Verdict{Answer: AnswerSurface}
	case !c.IDPresented || !c.IDMatches:
		return Verdict{Answer: AnswerNoSuchReview}
	case c.State != Reviewing:
		return Verdict{Answer: AnswerAlreadyClosed}
	case c.Now.IsZero() || c.Opened.IsZero() || c.Expires.IsZero() || c.Now.Before(c.Opened) || c.Expires.Before(c.Opened):
		return Verdict{Answer: AnswerClock}
	case !c.Now.Before(c.Expires):
		return Verdict{Answer: AnswerExpired, Event: Expire}
	case c.Paused:
		return Verdict{Answer: AnswerPaused}
	case !c.SourceOn:
		return Verdict{Answer: AnswerSourceOff, Event: Voided, Reason: VoidSourceOff}
	case !c.ProjectEnabled:
		return Verdict{Answer: AnswerProject, Event: Voided, Reason: VoidProjectOff}
	case c.ProjectStopped:
		return Verdict{Answer: AnswerProjectStopped, Event: Voided, Reason: VoidProjectStopped}
	case c.Standing == StandsChanged:
		return Verdict{Answer: AnswerGoalChanged, Event: Voided, Reason: VoidChanged}
	case c.Standing == StandsRemoved:
		return Verdict{Answer: AnswerGoalRemoved, Event: Voided, Reason: VoidRemoved}
	case c.Standing != Stands:
		return Verdict{Answer: AnswerGoalUnread}
	case !c.DigestMatches:
		return Verdict{Answer: AnswerReviewChanged, Event: ReviewChanged}
	case c.EarlierUnknown && !c.UnknownShown:
		return Verdict{Answer: AnswerUnknownUnshown}
	}
	return Verdict{Answer: AnswerStart, Event: Confirm}
}

func ReviewExpired(s State, now, opened, expires time.Time) bool {
	if s != Reviewing || now.IsZero() || opened.IsZero() || expires.IsZero() || now.Before(opened) {
		return false
	}
	return !now.Before(expires)
}
