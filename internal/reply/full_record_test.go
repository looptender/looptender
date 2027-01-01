package reply

import (
	"errors"
	"strings"
	"testing"
)

func TestAppendKeepsTheRecordReadable(t *testing.T) {
	for name, c := range map[string]struct {
		target string
		stored int
	}{
		"most replies":    {"thread-example", maxRecords - 2},
		"longest targets": {strings.Repeat("t", 128), maxRecords * 4 / 5},
	} {
		t.Run(name, func(t *testing.T) {
			withdrawn := func() Reply {
				r := mk(t, "words", t0)
				r.Target, r.Text, r.Status, r.SettledAt = c.target, "", Withdrawn, t0
				return r
			}
			f := File{Version: Version}
			for range c.stored {
				f.Replies = append(f.Replies, withdrawn())
			}
			var full error
			for range maxRecords {
				next, err := Append(f, withdrawn())
				if err != nil {
					full = err
					break
				}
				f = next
			}
			if !errors.Is(full, ErrRecordFull) || len(f.Replies) == c.stored {
				t.Fatalf("stored %d replies: %v", len(f.Replies), full)
			}
			dir := t.TempDir()
			if _, err := Update(dir, func(stored *File) (bool, error) { *stored = f; return true, nil }); err != nil {
				t.Fatal(err)
			}
			if got, err := Load(dir); err != nil || len(got.Replies) != len(f.Replies) {
				t.Fatalf("the fullest record cannot be read: %v", err)
			}
		})
	}
}
