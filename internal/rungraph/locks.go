package rungraph

import "github.com/looptender/looptender/internal/lock"

func InspectLocks(dir string) []lock.Inspection {
	return []lock.Inspection{lock.Inspect(dir, lock.Tick), lock.Inspect(dir, lock.Daemon)}
}
