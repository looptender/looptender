//go:build !windows

package conformance

import "testing"

func trackFixtureWrappers(t *testing.T, project string) func(int) error {
	return func(int) error { return nil }
}
