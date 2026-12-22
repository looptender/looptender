package main

import "fmt"

const (
	studioNeedWakeLimit    = "wake_limit"
	studioWakeLimitPercent = 90
)

func studioNearWakeLimit(s *studioSends) bool {
	return s != nil && s.Max > 0 && s.Used*100 >= s.Max*studioWakeLimitPercent
}

func studioWakeLimitNeeds(loops []studioLoop) []studioNeed {
	var out []studioNeed
	for _, l := range loops {
		if l.Archived || l.Inactive || !studioNearWakeLimit(l.Sends) {
			continue
		}
		out = append(out, studioNeed{
			Key:              l.Key,
			Loop:             l.InternalName,
			Kind:             studioNeedWakeLimit,
			Reason:           fmt.Sprintf("It is close to its wake limit (%d/%d).", l.Sends.Used, l.Sends.Max),
			Actions:          []string{},
			ThresholdPercent: studioWakeLimitPercent,
		})
	}
	return out
}
