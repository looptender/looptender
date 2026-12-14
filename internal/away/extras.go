package away

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	ExtraAnswer  = "answer-coordinators"
	ExtraDeploy  = "deploy-on-merge"
	ExtraPublish = "publish-seen-drafts"
)

var Extras = []string{ExtraAnswer, ExtraDeploy, ExtraPublish}

var (
	ErrExtra      = fmt.Errorf("an extra is one of %s", strings.Join(Extras, ", "))
	ErrExtraLevel = errors.New("extras belong to the extended level")
	ErrNoExtra    = errors.New("extended needs at least one extra; without one it is routine")
	ErrNotHeld    = errors.New("that extra is not part of this absence")
	ErrPresence   = errors.New("extended needs the Touch ID or password check at the device")
)

var extraMeanings = map[string]string{
	ExtraAnswer:  "answer-coordinators: the coordinator may also answer a question from another coordinator of a project in this absence's scope, and records each answer; never for a project outside it, and the other coordinator's own gates stay.",
	ExtraDeploy:  "deploy-on-merge: the coordinator may also merge a change that the project itself deploys on merge, where the project's rules let it merge; a deploy that needs the person's sign-in or a consent page waits.",
	ExtraPublish: "publish-seen-drafts: the coordinator may also publish a draft that a decision record names as already seen by the person, unchanged since; anything new in the person's name waits.",
}

func ParseExtras(names []string) ([]string, error) {
	var out []string
	for _, n := range names {
		n = strings.TrimSpace(n)
		if !slices.Contains(Extras, n) {
			return nil, fmt.Errorf("%w: %q", ErrExtra, n)
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, nil
}

func validExtras(level string, extras []string) bool {
	if level != Extended {
		return len(extras) == 0
	}
	same, err := ParseExtras(extras)
	return err == nil && len(extras) > 0 && slices.Equal(same, extras)
}

func StartExtras(cur *Record, level string, extras []string, now time.Time) []string {
	if len(extras) == 0 && level == Extended && cur != nil && cur.Standing(now) && cur.Level == Extended {
		return slices.Clone(cur.Extras)
	}
	return extras
}

func DropExtra(cur *Record, extra, by string, now time.Time) (Record, error) {
	if cur == nil || !cur.Standing(now) {
		return Record{}, ErrNotAway
	}
	i := slices.Index(cur.Extras, extra)
	if i < 0 {
		return Record{}, fmt.Errorf("%w: %q", ErrNotHeld, extra)
	}
	next := *cur
	next.Extras = slices.Delete(slices.Clone(cur.Extras), i, i+1)
	if len(next.Extras) == 0 {
		next.Level, next.Extras = Routine, nil
	}
	next.Changes = changed(*cur, next.Level, next.Extras, by, now)
	next.ChangedAt, next.Generation = now, cur.Generation+1
	return next, nil
}
