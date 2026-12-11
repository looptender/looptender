package decide

const (
	LaneStarted         = "lane_started"
	LaneFinished        = "lane_finished"
	NativeLaneStarted   = "looptender_lane_started"
	NativeLaneFinished  = "looptender_lane_finished"
	GitProgressEvidence = "git"
)

const NoLaneProgressReason = "no Git progress within loop.limits.no_progress_timeout, and no lane started or finished a turn; inspect the work, its lanes and progress tracking before resuming"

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
	if c == nil || !c.Complete || len(c.States) > maxRoster {
		return nil, false
	}
	r := make(map[string]string, len(c.States))
	for id, s := range c.States {
		r[ChildHashes([]string{id})[0]] = s.Execution
	}
	return r, true
}

const maxRoster = 200

func LaneProgress(prev, cur map[string]string) LaneEvidence {
	var e LaneEvidence
	if prev == nil {
		return e
	}
	for k, now := range cur {
		was, known := prev[k]
		switch {
		case !known && now != "error":
			e.Started++
		case known && was == "active" && now == "idle":
			e.Finished++
		}
	}
	return e
}
