package supervise

import "github.com/looptender/looptender/internal/snapshot"

func init() { snapshot.SkipSyncInTests() }
