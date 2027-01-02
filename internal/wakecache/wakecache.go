package wakecache

import "time"

type Label string

const (
	Warm    Label = "warm"
	Cold    Label = "cold"
	Unknown Label = "unknown"
)

type Source string

const (
	FromTimes  Source = "turn_times"
	FromTokens Source = "token_counts"
	NoSource   Source = ""
)

const DefaultLifetime = time.Hour

func ByTimes(turnEnded, wake time.Time, lifetime time.Duration) Label {
	if turnEnded.IsZero() || wake.IsZero() || lifetime <= 0 || wake.Before(turnEnded) {
		return Unknown
	}
	if wake.Sub(turnEnded) < lifetime {
		return Warm
	}
	return Cold
}

func ByTokens(uncachedInput, cachedInput, cacheWriteInput *int64) Label {
	if uncachedInput == nil || cachedInput == nil || cacheWriteInput != nil || *uncachedInput < 0 || *cachedInput < 0 || *uncachedInput == 0 && *cachedInput == 0 {
		return Unknown
	}
	if *cachedInput >= *uncachedInput {
		return Warm
	}
	return Cold
}
