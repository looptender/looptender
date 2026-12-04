package servicebudget

import "golang.org/x/sys/unix"

const scheme = "darwin-monotonic-raw-bootsessionuuid-v1"

func boot() (string, error) { return unix.Sysctl("kern.bootsessionuuid") }
func elapsed() (int64, int64, error) {
	var t unix.Timespec
	e := unix.ClockGettime(unix.CLOCK_MONOTONIC_RAW, &t)
	return t.Sec, t.Nsec, e
}

func platformSample() (Sample, error) { return sample(boot, elapsed, scheme) }
