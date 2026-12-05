package sharedpaths

// Cleanup uncertainty remains distinguishable while retaining the existing
// unavailable error identity for internal callers. It is never settlement.
type cleanupUnknownError struct{}

func (cleanupUnknownError) Error() string { return "shared paths cleanup unknown" }
func (cleanupUnknownError) Unwrap() error { return errUnavailable }

var errCleanupUnknown error = cleanupUnknownError{}
