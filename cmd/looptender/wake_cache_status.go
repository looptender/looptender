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
	// TimesLeanWarm is set when any label was made from turn times: such a
	// label is an estimate that leans warm near the lifetime, because the
	// cache's clock starts at the turn's last request, before the turn ends.
	TimesLeanWarm bool `json:"timesLeanWarm"`
	// SpacingPastLifetime is set when loop.progress.idle_spacing is on and
	// its max is longer than the lifetime: its longest waits can then come
	// past it. A wait runs from a wake's send and the lifetime from that
	// wake's turn's end, so whether a given wait does depends on how long
	// the turn ran.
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
	out.TimesLeanWarm = warm+cold > tokens
	if _, max := p.IdleSpacingWaits(); max > 0 && max > lifetime {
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
		// What the warm and cold labels were made from; said beside them,
		// not beside the unknown count, which has no source.
		how := ""
		switch labelled := *s.Warm + *s.Cold; {
		case labelled == 0:
		case *s.FromTokens == labelled:
			how = "; warm and cold labelled from their turns' token counts"
		case *s.FromTokens > 0:
			how = fmt.Sprintf("; warm and cold labelled from turn times against a lifetime of %s, an estimate that leans warm near the lifetime, except %d labelled from their turns' token counts", s.Lifetime, *s.FromTokens)
		default:
			how = fmt.Sprintf("; warm and cold labelled from turn times against a lifetime of %s, an estimate that leans warm near the lifetime", s.Lifetime)
		}
		fmt.Fprintf(w, "idle wakes and the prompt cache: of %d idle wake(s) counted on UTC days since %s, %d warm, %d cold%s; %d unknown (nothing on record to label them from); lifetime %s (%s); none was withheld or moved",
			total, s.Since, *s.Warm, *s.Cold, how, *s.Unknown, s.Lifetime, s.LifetimeSource)
		if s.SpacingPastLifetime {
			fmt.Fprintf(w, "; idle_spacing.max %s is longer than that lifetime, so its longest waits can come past it and wake cold, depending on how long the turn before ran", s.SpacingMax)
		}
		fmt.Fprintln(w)
	}
}
