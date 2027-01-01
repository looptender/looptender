package pointer

import (
	"bytes"
	"strings"
)

type Cut struct {
	At  int    `json:"at"`
	Len int    `json:"len"`
	Was string `json:"was,omitempty"`
}

func uncut(b []byte, from int, cuts []Cut) []byte {
	var out []byte
	at := 0
	for _, c := range cuts {
		out = append(append(out, b[at:c.At-from]...), c.Was...)
		at = c.At - from + c.Len
	}
	return append(out, b[at:]...)
}

func track(cuts []Cut, before, after []byte) []Cut {
	from, same := 0, min(len(before), len(after))
	for from < same && before[from] == after[from] {
		from++
	}
	tail := 0
	for tail < same-from && before[len(before)-1-tail] == after[len(after)-1-tail] {
		tail++
	}
	to, grown := len(before)-tail, len(after)-len(before)
	var left, touched, right []Cut
	for _, c := range cuts {
		switch {
		case c.At+c.Len < from:
			left = append(left, c)
		case c.At > to:
			right = append(right, Cut{At: c.At + grown, Len: c.Len, Was: c.Was})
		default:
			touched = append(touched, c)
		}
	}
	if len(touched) > 0 {
		last := touched[len(touched)-1]
		from, to = min(from, touched[0].At), max(to, last.At+last.Len)
	}
	one := Cut{At: from, Len: to - from + grown, Was: string(uncut(before[from:to], from, touched))}
	return append(append(left, one), right...)
}

func onlyInserted(cuts []Cut) bool {
	for _, c := range cuts {
		if strings.TrimSpace(c.Was) != "" {
			return false
		}
	}
	return true
}

func within(cuts []Cut, size int) bool {
	end := 0
	for _, c := range cuts {
		if c.At < end || c.At > size || c.Len < 0 || c.Len > size-c.At {
			return false
		}
		end = c.At + c.Len
	}
	return true
}

func restore(settings []byte, rec Record) ([]byte, bool) {
	if !within(rec.Inserted, len(settings)) {
		return nil, false
	}
	out := uncut(settings, 0, rec.Inserted)
	return out, digest(out) == rec.OriginalDigest
}

func WithoutCopy(settings []byte, rec Record) Record {
	if len(rec.Original) == 0 {
		return rec
	}
	next := rec
	next.Original, next.Written = nil, ""
	if digest(settings) != rec.Written {
		return next
	}
	secret := Unpointed
	if !rec.Unpointed {
		_, at, err := env(settings)
		if err != nil {
			return rec
		}
		headers, _, err := value(settings, at, KeyHeaders)
		if err != nil {
			return rec
		}
		secret = secretIn(headers)
	}
	again, made, err := Point(rec.Original, Pointer{BaseURL: rec.BaseURL, Secret: secret, TrustFile: rec.TrustFile})
	if err == nil && rec.Unpointed {
		again, made, err = Unpoint(again, made)
	}
	if err != nil || made.OriginalDigest == "" || !bytes.Equal(again, settings) {
		return rec
	}
	next.Pointed, next.OriginalDigest, next.Inserted = made.Pointed, made.OriginalDigest, made.Inserted
	return next
}

func WithoutCopyFile(path string, rec Record) Record {
	if len(rec.Original) == 0 {
		return rec
	}
	b, _, exists, err := read(path)
	if err != nil || !exists {
		return rec
	}
	return WithoutCopy(b, rec)
}
