package main

import "strings"

func studioProviderName(provider string) string {
	if provider == "cursor" {
		return grokBuildShortName
	}
	return accountProviderLabel(provider)
}

func studioAccountLabel(label, provider string) string {
	if provider == "cursor" && strings.EqualFold(strings.TrimSpace(label), "cursor") {
		return grokBuildShortName
	}
	return label
}

func studioLaneAvailability(dock string) string {
	switch dock {
	case "current", "held":
		return "available"
	case "before_hold":
		return "stale"
	case "", "none":
		return "none"
	case "available", "partial", "stale", "unavailable":
		return dock
	default:
		return "unavailable"
	}
}

func studioLaneReason(state, availability string) string {
	if availability == "stale" {
		switch state {
		case "failed":
			return "Reported an error at the last check before this loop was held. It may have finished since."
		case "waiting":
			return "Was waiting for an answer at the last check before this loop was held."
		default:
			return "Recorded at the last check before this loop was held. It may have finished since."
		}
	}
	switch state {
	case "failed":
		return "Its conversation reported an error at the loop's last check."
	case "waiting":
		return "Its conversation is waiting for an answer."
	case "unknown":
		return "Its conversation reported a status Looptender does not recognise."
	}
	return ""
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
