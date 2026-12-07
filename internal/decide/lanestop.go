package decide

const (
	LaneStopMaxDepth   = 3
	LaneStopMaxThreads = 50
)

type LaneNode struct {
	Verified         bool
	Status           string
	Queued           int
	OtherLoop        bool
	OwnershipUnknown bool
	DropQueued       bool
	StopRecorded     bool
}

type LaneStopAction string

const (
	LaneStopRunning          LaneStopAction = "stop"
	LaneStopQueued           LaneStopAction = "stop_queued"
	LaneStopDequeue          LaneStopAction = "dequeue"
	LaneStopKeepQueued       LaneStopAction = "not_started"
	LaneStopIdle             LaneStopAction = "already_idle"
	LaneStopStoppedEarlier   LaneStopAction = "stopped_earlier"
	LaneStopOtherLoop        LaneStopAction = "other_loop"
	LaneStopOwnershipUnknown LaneStopAction = "ownership_unconfirmed"
	LaneStopUnverified       LaneStopAction = "unverified"
	LaneStopUnknown          LaneStopAction = "unknown_status"
)

func LaneStopFor(n LaneNode) LaneStopAction {
	switch {
	case !n.Verified:
		return LaneStopUnverified
	case n.OwnershipUnknown:
		return LaneStopOwnershipUnknown
	case n.OtherLoop:
		return LaneStopOtherLoop
	}
	running, queued := false, false
	switch n.Status {
	case "active", "starting":
		running = true
	case "error":
		running = n.Queued > 0
	case "pending":
		queued = true
	case "idle":
		queued = n.Queued > 0
	case "stopping":
	default:
		return LaneStopUnknown
	}
	if queued {
		if !n.DropQueued {
			return LaneStopKeepQueued
		}
		return LaneStopDequeue
	}
	switch {
	case !running && n.StopRecorded:
		return LaneStopStoppedEarlier
	case !running:
		return LaneStopIdle
	case n.Status == "error":
		return LaneStopQueued
	}
	return LaneStopRunning
}

func LaneStopDescend(a LaneStopAction) bool {
	switch a {
	case LaneStopOtherLoop, LaneStopOwnershipUnknown, LaneStopUnverified:
		return false
	}
	return true
}

func LaneStopsDue(c Control, lanesRequested, done, dryRun bool) bool {
	return c.Stop && lanesRequested && !done && !dryRun
}
