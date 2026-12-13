package main

import "os"

var (
	initTTYPending = ttyPendingInput
	initTTYFlush   = ttyFlushInput
)

func ttyPendingUnsupported(*os.File) (int, bool) { return 0, false }

func ttyFlushUnsupported(*os.File) bool { return false }
