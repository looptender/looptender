package servicebudget

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"regexp"
	"strings"
)

var unknown = errors.New("clock unavailable")
var uuid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type Sample struct {
	Known  bool   `json:"known"`
	Domain string `json:"domain,omitempty"`
	NS     int64  `json:"ns,string,omitempty"`
}

func domain(s string) (string, error) {
	s = strings.ToLower(s)
	if !uuid.MatchString(s) || strings.ReplaceAll(s, "-", "") == strings.Repeat("0", 32) {
		return "", unknown
	}
	return s, nil
}
func nanos(sec, nsec int64) (int64, error) {
	if sec < 0 || nsec < 0 || nsec >= 1000000000 || sec > math.MaxInt64/1000000000 {
		return 0, unknown
	}
	base := sec * 1000000000
	if base > math.MaxInt64-nsec {
		return 0, unknown
	}
	return base + nsec, nil
}
func sample(ids func() (string, error), ticks func() (int64, int64, error), scheme string) (Sample, error) {
	a, e := ids()
	if e != nil {
		return Sample{}, unknown
	}
	a, e = domain(a)
	if e != nil {
		return Sample{}, unknown
	}
	sec, ns, e := ticks()
	if e != nil {
		return Sample{}, unknown
	}
	v, e := nanos(sec, ns)
	if e != nil {
		return Sample{}, unknown
	}
	b, e := ids()
	if e != nil {
		return Sample{}, unknown
	}
	b, e = domain(b)
	if e != nil || a != b {
		return Sample{}, unknown
	}
	h := sha256.Sum256([]byte(scheme + "\x00" + a))
	return Sample{true, hex.EncodeToString(h[:]), v}, nil
}

// ReadClock returns no usable sample on any unsupported or uncertain evidence.
func ReadClock() (Sample, error) { return platformSample() }

func zeroOffsets(s string) error {
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || (f[0] != "monotonic" && f[0] != "boottime") || seen[f[0]] || f[1] != "0" || f[2] != "0" {
			return unknown
		}
		seen[f[0]] = true
	}
	if len(seen) != 2 {
		return unknown
	}
	return nil
}
