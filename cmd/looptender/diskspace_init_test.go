package main

import "github.com/looptender/looptender/internal/diskspace"

func init() {
	diskspace.Measure = func(string) (diskspace.Reading, error) {
		return diskspace.Reading{Available: 500 << 30, Total: 1000 << 30}, nil
	}
}
