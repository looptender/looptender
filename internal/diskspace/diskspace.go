package diskspace

import "fmt"

const (
	LowBytes    = 1 << 30
	LowFraction = 0.02
	FloorBytes  = 100 << 20
)

const (
	OK       = "ok"
	Low      = "low"
	Critical = "critical"
	Unknown  = "unknown"
)

type Reading struct {
	Available, Total uint64
	Known            bool
}

var Measure = measure

func Of(dir string) Reading {
	r, err := Measure(dir)
	if err != nil || r.Total == 0 {
		return Reading{}
	}
	r.Known = true
	return r
}

func (r Reading) LowAt() uint64 {
	if f := uint64(float64(r.Total) * LowFraction); f > LowBytes {
		return f
	}
	return LowBytes
}

func (r Reading) Level() string {
	switch {
	case !r.Known:
		return Unknown
	case r.Available < FloorBytes:
		return Critical
	case r.Available < r.LowAt():
		return Low
	}
	return OK
}

func Size(n uint64) string {
	switch {
	case n >= 10<<30:
		return fmt.Sprintf("%d GiB", n>>30)
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return fmt.Sprintf("%d KiB", n>>10)
}

func SizesApart(a, b uint64) (string, string) {
	if x, y := Size(a), Size(b); x != y || a >= b {
		return x, y
	}
	for _, f := range []struct {
		unit  float64
		name  string
		least uint64
	}{{1 << 30, "GiB", 1 << 30}, {1 << 20, "MiB", 1 << 20}, {1 << 10, "KiB", 0}} {
		if a < f.least {
			continue
		}
		for decimals := 1; decimals <= 3; decimals++ {
			x := fmt.Sprintf("%.*f %s", decimals, float64(a)/f.unit, f.name)
			y := fmt.Sprintf("%.*f %s", decimals, float64(b)/f.unit, f.name)
			if x != y {
				return x, y
			}
		}
	}
	return fmt.Sprintf("%d bytes", a), fmt.Sprintf("%d bytes", b)
}

func (r Reading) Sentence() string {
	of := " free of " + Size(r.Total)
	switch r.Level() {
	case Critical:
		free, floor := SizesApart(r.Available, FloorBytes)
		return "the volume that holds the state directory is nearly full (" + free + of + ", below " + floor + "): any record may fail to save, and a check that cannot save the record of a send sends nothing. Free space on it now"
	case Low:
		free, low := SizesApart(r.Available, r.LowAt())
		return "the volume that holds the state directory is filling (" + free + of + ", below " + low + "): free space on it before records fail to save"
	case Unknown:
		return "the free space on the volume that holds the state directory could not be read"
	}
	return ""
}
