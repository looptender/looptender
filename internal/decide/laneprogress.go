package decide

import "time"

const (
	LaneStarted         = "lane_started"
	LaneFinished        = "lane_finished"
	NativeLaneStarted   = "looptender_lane_started"
	NativeLaneFinished  = "looptender_lane_finished"
	GitProgressEvidence = "git"
	LaneGone            = "gone"
)

const (
	DefaultLaneExtensions = 3
	MaxLaneExtensions     = 20
	MaxLaneRoster         = 200
)

const NoLaneProgressReason = "no Git progress within loop.limits.no_progress_timeout, and no lane started or finished a turn; inspect the work, its lanes and progress tracking before resuming"

const LaneExtensionsSpentReason = "no Git progress within loop.limits.no_progress_timeout, and the lane extensions allowed without Git progress (progress.lane_extensions) are spent; inspect the work, its lanes and progress tracking before resuming"

type LaneEvidence struct {
	Started  int
	Finished int
}

func (e LaneEvidence) Counted() bool {
	return e.Started+e.Finished > 0
}

func (e LaneEvidence) Kind() string {
	if e.Finished > 0 {
		return LaneFinished
	}
	if e.Started > 0 {
		return LaneStarted
	}
	return ""
}

func LaneRoster(c *DirectChildren) (map[string]string, bool) {
	if c == nil || !c.Complete || len(c.States) > MaxLaneRoster {
		return nil, false
	}
	r := make(map[string]string, len(c.States))
	for id, s := range c.States {
		r[ChildHashes([]string{id})[0]] = s.Execution
	}
	return r, true
}

func LaneProgress(prev, cur map[string]string) LaneEvidence {
	var e LaneEvidence
	if prev == nil {
		return e
	}
	for k, now := range cur {
		was, known := prev[k]
		switch {
		case !known && now == "active":
			e.Started++
		case known && was == "active" && now == "idle":
			e.Finished++
		}
	}
	return e
}

func MergeRoster(prev, cur map[string]string) (map[string]string, bool) {
	next := make(map[string]string, len(cur))
	for k, v := range cur {
		next[k] = v
	}
	for k := range prev {
		if _, ok := next[k]; !ok {
			next[k] = LaneGone
		}
	}
	if len(next) > MaxLaneRoster {
		return cur, false
	}
	return next, true
}

type LaneExtension struct {
	ChangedAt  time.Time
	EvidenceAt time.Time
	Now        time.Time
	Timeout    time.Duration
	Used       int
	Max        int
}

func ExtendForLanes(x LaneExtension) (time.Time, bool) {
	due := x.Timeout > 0 && !x.Now.Before(x.ChangedAt.Add(x.Timeout))
	if !due || x.Used >= x.Max || !x.EvidenceAt.After(x.ChangedAt) || x.EvidenceAt.After(x.Now) || !x.Now.Before(x.EvidenceAt.Add(x.Timeout)) {
		return x.ChangedAt, false
	}
	return x.EvidenceAt, true
}
