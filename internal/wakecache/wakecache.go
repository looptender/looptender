// Package wakecache labels an idle wake by whether the provider's prompt
// cache for the conversation was probably still alive when the wake was
// sent. It is pure: every function is a function of its arguments, and what
// it returns is evidence for a person. No decision reads a label.
package wakecache

import "time"

// Label says how a wake stands to the prompt cache of the turn before it.
type Label string

const (
	// Warm: the wake came inside the cache lifetime, or its turn read most
	// of its input from the cache.
	Warm Label = "warm"
	// Cold: the wake came at or past the cache lifetime, or its turn read
	// less than half of its input from the cache.
	Cold Label = "cold"
	// Unknown: what a label needs was not there. It is never a guess.
	Unknown Label = "unknown"
)

// Source says what a label was made from.
type Source string

const (
	// FromTimes: the time the previous turn ended, the time of the wake and
	// a configured cache lifetime. An estimate.
	FromTimes Source = "turn_times"
	// FromTokens: the token counts the wake's own turn reported.
	FromTokens Source = "token_counts"
	// NoSource goes with Unknown.
	NoSource Source = ""
)

// DefaultLifetime is the cache lifetime assumed when none is configured. It
// is not a provider guarantee. Anthropic's documentation gives five minutes
// as the default lifetime of a cached prompt and one hour as the longer
// option, both counted from the start of the request that wrote or read the
// cache; which one a subscription session gets is not documented. One hour
// is what a Claude Code client has stated for its own subscription sessions.
const DefaultLifetime = time.Hour

// ByTimes labels a wake sent at wake from the time the previous turn ended.
// With no end time on record, a lifetime that is not positive, or an end
// time after the wake (a clock that moved), it is Unknown. Otherwise the
// wake is Warm when it came less than lifetime after the turn ended, and
// Cold when it came lifetime or more after.
//
// It is an estimate, and it leans warm: the cache's own clock started at the
// turn's last request, which is somewhat before the turn ended, so a wake
// labelled Warm close to the lifetime may have missed the cache. A wake
// labelled Cold came after the lifetime by either clock.
func ByTimes(turnEnded, wake time.Time, lifetime time.Duration) Label {
	if turnEnded.IsZero() || wake.IsZero() || lifetime <= 0 || wake.Before(turnEnded) {
		return Unknown
	}
	if wake.Sub(turnEnded) < lifetime {
		return Warm
	}
	return Cold
}

// ByTokens labels a wake from the token counts its own turn reported. It
// reads one shape only, the one an agent reports today: input tokens, with
// the tokens read from the cache as a part of them, and no separate count of
// tokens written to the cache. The wake is Warm when at least half of the
// input was read from the cache and Cold when less was. Any other shape (a
// count missing, a cache-write count present, no input, a negative count, or
// more cached than input) is Unknown: counts with another meaning are never
// read as this one.
func ByTokens(input, cachedInput, cacheWriteInput *int64) Label {
	if input == nil || cachedInput == nil || cacheWriteInput != nil || *input <= 0 || *cachedInput < 0 || *cachedInput > *input {
		return Unknown
	}
	if *cachedInput >= *input-*cachedInput {
		return Warm
	}
	return Cold
}
