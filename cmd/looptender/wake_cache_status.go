package main

import (
	"fmt"
	"io"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

// wakeCacheStatus is how the loop's idle wakes stood to the provider's
// prompt cache, from wake-cache.json. It is evidence for a person: nothing
// reads it to decide anything, and no wake is withheld or moved because of
// it.
//
// Availability is recorded, or unavailable with Reason record_unreadable
// when the file cannot be read or is not this build's. The object is absent
// for a loop with no idle wake counted. Lifetime is the cache lifetime the
// labels were made with and LifetimeSource says where that figure comes
// from. Warm, Cold and Unknown count idle wakes; FromTokens is how many of
// Warm and Cold were labelled from the token counts of the wake's own turn,
// the rest being an estimate from turn times.
type wakeCacheStatus struct {
	Availability   string               `json:"availability"`
	Reason         string               `json:"reason,omitempty"`
	Lifetime       string               `json:"lifetime,omitempty"`
	LifetimeSource string               `json:"lifetimeSource,omitempty"`
	Since          string               `json:"since,omitempty"` // first UTC day on record
	Warm           *int                 `json:"warm,omitempty"`
	Cold           *int                 `json:"cold,omitempty"`
	Unknown        *int                 `json:"unknown,omitempty"`
	FromTokens     *int                 `json:"fromTokens,omitempty"`
	Days           []state.WakeCacheDay `json:"days,omitempty"`
	// SpacingPastLifetime is set when loop.progress.idle_spacing is on and
	// its max is at least the lifetime: its longest waits then wake past it.
	SpacingPastLifetime bool   `json:"spacingPastLifetime"`
	SpacingMax          string `json:"spacingMax,omitempty"`
}

// Where the lifetime comes from, in fixed words.
const (
	wakeCacheLifetimeDefault    = "default; an assumption, not a provider guarantee"
	wakeCacheLifetimeConfigured = "loop.progress.prompt_cache_lifetime"
)

// describeWakeCache projects the record. A record made with another
// lifetime than the one configured now is shown with its own lifetime: its
// labels were made with that one, and the next idle wake starts a new record.
func describeWakeCache(f *state.WakeCache, err error, p config.Progress) *wakeCacheStatus {
	if err != nil {
		return &wakeCacheStatus{Availability: "unavailable", Reason: "record_unreadable"}
	}
	if f == nil {
		return nil
	}
	var warm, cold, unknown, tokens int
	for _, d := range f.Days {
		warm, cold, unknown, tokens = warm+d.Warm, cold+d.Cold, unknown+d.Unknown, tokens+d.FromTokens
	}
	if warm+cold+unknown == 0 {
		return nil
	}
	lifetime := time.Duration(f.LifetimeNs)
	out := &wakeCacheStatus{Availability: "recorded", Lifetime: lifetime.String(), LifetimeSource: wakeCacheLifetimeConfigured,
		Since: f.Days[0].Day, Warm: &warm, Cold: &cold, Unknown: &unknown, FromTokens: &tokens, Days: f.Days}
	if p.PromptCacheLifetime.Duration <= 0 || p.CacheLifetime() != lifetime {
		out.LifetimeSource = wakeCacheLifetimeDefault
		if p.CacheLifetime() != lifetime {
			out.LifetimeSource = "the lifetime in force when these wakes were counted; the next idle wake starts a new record"
		}
	}
	if _, max := p.IdleSpacingWaits(); max > 0 && max >= lifetime {
		out.SpacingPastLifetime, out.SpacingMax = true, max.String()
	}
	return out
}

func printWakeCache(w io.Writer, s *wakeCacheStatus) {
	switch {
	case s == nil:
	case s.Availability != "recorded":
		fmt.Fprintf(w, "idle wakes and the prompt cache: unavailable; the record (%s) cannot be read or is not this build's; remove it and counting starts again\n", state.WakeCacheName)
	default:
		total := *s.Warm + *s.Cold + *s.Unknown
		how := "labelled from turn times, an estimate"
		switch labelled := *s.Warm + *s.Cold; {
		case labelled == 0:
			how = "no turn end time or token count was on record for them"
		case *s.FromTokens == labelled:
			how = "labelled from token counts"
		case *s.FromTokens > 0:
			how = fmt.Sprintf("%d labelled from token counts, the rest from turn times, an estimate", *s.FromTokens)
		}
		fmt.Fprintf(w, "idle wakes and the prompt cache: of %d idle wake(s) counted on UTC days since %s, %d warm (inside %s of the previous turn's end), %d cold (past it), %d unknown (%s; lifetime: %s); none was withheld or moved",
			total, s.Since, *s.Warm, s.Lifetime, *s.Cold, *s.Unknown, how, s.LifetimeSource)
		if s.SpacingPastLifetime {
			fmt.Fprintf(w, "; idle_spacing.max %s is not under that lifetime, so its longest waits wake cold", s.SpacingMax)
		}
		fmt.Fprintln(w)
	}
}
