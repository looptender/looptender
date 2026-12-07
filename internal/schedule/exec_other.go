//go:build !unix

package schedule

import "os/exec"

// ownProcessGroup leaves the default: the process itself is ended when the
// attempt is stopped or times out.
func ownProcessGroup(*exec.Cmd) {}
