package main

import "fmt"

const (
	studioReviewWakeLimit  = "wake_limit"
	studioWakeLimitPercent = 90
)

type studioReview struct {
	Key              string `json:"key"`
	Loop             string `json:"loop"`
	Kind             string `json:"kind"`
	Reason           string `json:"reason"`
	ThresholdPercent int    `json:"thresholdPercent,omitempty"`
}

func studioNearWakeLimit(s *studioSends) bool {
	return s != nil && s.Max > 0 && s.Used*100 >= s.Max*studioWakeLimitPercent
}

func studioToReviewOf(loops []studioLoop) []studioReview {
	var out []studioReview
	for _, l := range loops {
		if l.Archived || l.Inactive || !studioNearWakeLimit(l.Sends) {
			continue
		}
		out = append(out, studioReview{Key: l.Key, Loop: l.InternalName, Kind: studioReviewWakeLimit,
			Reason:           fmt.Sprintf("It is close to its wake limit (%d/%d).", l.Sends.Used, l.Sends.Max),
			ThresholdPercent: studioWakeLimitPercent})
	}
	return out
}
