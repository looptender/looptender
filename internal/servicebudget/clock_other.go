//go:build !darwin && !linux

package servicebudget

func platformSample() (Sample, error) { return Sample{}, unknown }
