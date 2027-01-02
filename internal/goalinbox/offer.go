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
	RefusedNotText    Refusal = "not_utf8"
	RefusedEmpty      Refusal = "empty"
	RefusedTooLarge   Refusal = "too_large"
	RefusedNotReady   Refusal = "not_ready"
	RefusedDayCap     Refusal = "day_cap"
)

type Offer struct {
	Source    string
	Device    string
	Project   string
	Content   []byte
	Phrase    string
	Readiness Readiness
}

type Settings struct {
	SourceOn       bool
	Paused         bool
	ProjectEnabled bool
	ReviewsToday   int
}

func Admit(o Offer, s Settings) (goal string, refusal Refusal) {
	if strings.TrimSpace(o.Source) == "" || strings.TrimSpace(o.Device) == "" || strings.TrimSpace(o.Project) == "" {
		return "", RefusedIncomplete
	}
	if !s.SourceOn {
		return "", RefusedSourceOff
	}
	if s.Paused {
		return "", RefusedPaused
	}
	if !s.ProjectEnabled {
		return "", RefusedProject
	}
	if len(o.Content) > MaxGoalBytes {
		return "", RefusedTooLarge
	}
	if !utf8.Valid(o.Content) {
		return "", RefusedNotText
	}
	if o.Readiness != ReadyPhrase && o.Readiness != ReadyQuiet {
		return "", RefusedNotReady
	}
	goal, has := SplitGoal(string(o.Content), o.Phrase)
	if has != (o.Readiness == ReadyPhrase) {
		return "", RefusedNotReady
	}
	if strings.TrimSpace(goal) == "" {
		return "", RefusedEmpty
	}
	if s.ReviewsToday >= ReviewsPerDay {
		return "", RefusedDayCap
	}
	return goal, Accepted
}

func ReviewsSince(opened []time.Time, now time.Time) int {
	n := 0
	for _, at := range opened {
		if !at.IsZero() && !at.After(now) && now.Sub(at) < ReviewDay {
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
	ReviewOpened  Event = "review_opened"
	ReviewChanged Event = "review_changed"
	Confirm       Event = "confirm"
	Decline       Event = "decline"
	Expire        Event = "expire"
	Voided        Event = "voided"
	LaunchStarted Event = "launch_started"
	LaunchUnknown Event = "launch_unknown"
	LaunchFailed  Event = "launch_failed"
)

type VoidReason string

const (
	VoidChanged   VoidReason = "changed"
	VoidRemoved   VoidReason = "removed"
	VoidSourceOff VoidReason = "source_off"
)

func ValidVoidReason(r VoidReason) bool {
	return r == VoidChanged || r == VoidRemoved || r == VoidSourceOff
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
		LaunchStarted: Started,
		LaunchUnknown: Unknown,
		LaunchFailed:  Failed,
	},
}

func Step(s State, e Event) (State, bool) {
	next, ok := steps[s][e]
	if !ok {
		return s, false
	}
	return next, true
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
	case SurfaceStudio, SurfaceTerminal, SurfaceTelegram:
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
	Expires            time.Time
	Paused             bool
	SourceOn           bool
	ProjectEnabled     bool
	ProjectStopped     bool
	Standing           Standing
	DigestMatches      bool
}

type Answer string

const (
	AnswerStart          Answer = "start"
	AnswerAgentSession   Answer = "agent_session"
	AnswerSurface        Answer = "surface_not_allowed"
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
	case !SurfaceAllowed(c.Surface, c.StartWithoutAsking):
		return Verdict{Answer: AnswerSurface}
	case !c.IDPresented || !c.IDMatches:
		return Verdict{Answer: AnswerNoSuchReview}
	case c.State != Reviewing:
		return Verdict{Answer: AnswerAlreadyClosed}
	case c.Now.IsZero() || c.Expires.IsZero():
		return Verdict{Answer: AnswerClock}
	case !c.Now.Before(c.Expires):
		return Verdict{Answer: AnswerExpired, Event: Expire}
	case c.Paused:
		return Verdict{Answer: AnswerPaused}
	case !c.SourceOn:
		return Verdict{Answer: AnswerSourceOff, Event: Voided, Reason: VoidSourceOff}
	case !c.ProjectEnabled:
		return Verdict{Answer: AnswerProject}
	case c.ProjectStopped:
		return Verdict{Answer: AnswerProjectStopped}
	case c.Standing == StandsChanged:
		return Verdict{Answer: AnswerGoalChanged, Event: Voided, Reason: VoidChanged}
	case c.Standing == StandsRemoved:
		return Verdict{Answer: AnswerGoalRemoved, Event: Voided, Reason: VoidRemoved}
	case c.Standing != Stands:
		return Verdict{Answer: AnswerGoalUnread}
	case !c.DigestMatches:
		return Verdict{Answer: AnswerReviewChanged, Event: ReviewChanged}
	}
	return Verdict{Answer: AnswerStart, Event: Confirm}
}

func ReviewExpired(s State, now, expires time.Time) bool {
	return s == Reviewing && !now.IsZero() && !expires.IsZero() && !now.Before(expires)
}
