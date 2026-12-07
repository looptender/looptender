package sharedpaths

type cleanupUnknownError struct{}

func (cleanupUnknownError) Error() string { return "shared paths cleanup unknown" }
func (cleanupUnknownError) Unwrap() error { return errUnavailable }

var errCleanupUnknown error = cleanupUnknownError{}
