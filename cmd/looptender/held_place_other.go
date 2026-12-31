//go:build !darwin && !linux && !windows

package main

import "time"

func placeOf(string) (id string, changed time.Time) { return "", time.Time{} }
