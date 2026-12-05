//go:build !darwin

package sharedpaths

// RunGuardian refuses unsupported platforms before native IO.
func RunGuardian() int { return 2 }
