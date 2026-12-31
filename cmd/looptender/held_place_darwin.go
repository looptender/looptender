package main

import (
	"syscall"
	"time"
)

func madeAt(string) string { return "" }

func changedAt(s *syscall.Stat_t) time.Time { return time.Unix(s.Ctimespec.Unix()) }
