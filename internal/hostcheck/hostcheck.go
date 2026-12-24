package hostcheck

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"
)

const Bound = 2 * time.Second

const (
	OK          = "ok"
	Unavailable = "unavailable"
	Unknown     = "unknown"
	NotHere     = "not_applicable"
	NotChecked  = "not_checked"
)

type Session struct {
	Available bool   `json:"available"`
	Keychain  string `json:"keychain"`
	DNS       string `json:"dns"`
	Console   string `json:"console"`
}

const Message = "the login session or network of the computer running Looptender is unavailable to background processes (looptender signed nothing out and read no credentials)"

type Readers struct {
	Keychain          func(ctx context.Context) error
	Resolve           func(ctx context.Context) error
	Console           func() (bool, bool)
	LoadAverage       func() (float64, error)
	Cores             func() int
	MemoryFreePercent func() int
}

var System = systemReaders()

const FixedEnv = "LOOPTENDER_TEST_FIXED_HOST"

var FixedByEnv bool

const FixedMessage = "host readings are fixed by " + FixedEnv + "; detection is off for this process"

func init() {
	System = fromEnv(os.Getenv, System)
	FixedByEnv = os.Getenv(FixedEnv) == "1"
}

func fromEnv(get func(string) string, sys Readers) Readers {
	if get(FixedEnv) == "1" {
		return Fixed()
	}
	return sys
}

func Fixed() Readers {
	return Readers{
		Keychain:          func(context.Context) error { return nil },
		Resolve:           func(context.Context) error { return nil },
		Console:           func() (bool, bool) { return true, true },
		LoadAverage:       func() (float64, error) { return 1, nil },
		Cores:             func() int { return 8 },
		MemoryFreePercent: func() int { return 50 },
	}
}

func PinForTests(r Readers) {
	if !testing.Testing() {
		panic("hostcheck: PinForTests called outside a test binary")
	}
	System = r
	FixedByEnv = false
}

func (r Readers) ReadSession(ctx context.Context) Session {
	s := Session{Keychain: NotHere, DNS: NotChecked, Console: NotHere}
	if r.Keychain != nil {
		s.Keychain = bounded(ctx, r.Keychain)
	}
	if r.Console != nil {
		if present, known := r.Console(); !known {
			s.Console = Unknown
		} else if present {
			s.Console = OK
		} else {
			s.Console = Unavailable
		}
	}
	s.Available = s.Keychain != Unavailable
	return s
}

func (r Readers) ReadNames(ctx context.Context) string {
	if r.Resolve == nil {
		return Unknown
	}
	return bounded(ctx, r.Resolve)
}

func bounded(ctx context.Context, f func(context.Context) error) string {
	c, cancel := context.WithTimeout(ctx, Bound)
	defer cancel()
	if err := f(c); err != nil {
		if c.Err() != nil {
			return Unknown
		}
		return Unavailable
	}
	return OK
}

const (
	LoadOK         = "ok"
	LoadHigh       = "high"
	LoadOverloaded = "overloaded"
	LoadUnknown    = "unknown"
)

const (
	HighPerCore       = 2.0
	OverloadedPerCore = 4.0
	LowMemoryPercent  = 10
)

type Load struct {
	Level             string  `json:"level"`
	Load1             float64 `json:"load1"`
	Cores             int     `json:"cores"`
	PerCore           float64 `json:"perCore"`
	MemoryFreePercent int     `json:"memoryFreePercent"`
}

func (r Readers) ReadLoad() Load {
	l := Load{Level: LoadUnknown, MemoryFreePercent: -1}
	if r.Cores != nil {
		l.Cores = r.Cores()
	}
	if l.Cores <= 0 {
		l.Cores = runtime.NumCPU()
	}
	if r.MemoryFreePercent != nil {
		l.MemoryFreePercent = r.MemoryFreePercent()
	}
	if r.LoadAverage == nil {
		return l
	}
	avg, err := r.LoadAverage()
	if err != nil || avg < 0 {
		return l
	}
	l.Load1 = avg
	l.PerCore = avg / float64(l.Cores)
	switch {
	case l.PerCore >= OverloadedPerCore:
		l.Level = LoadOverloaded
	case l.PerCore >= HighPerCore || (l.MemoryFreePercent >= 0 && l.MemoryFreePercent < LowMemoryPercent):
		l.Level = LoadHigh
	default:
		l.Level = LoadOK
	}
	return l
}

const ResolveName = "github.com"
