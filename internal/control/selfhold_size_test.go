package control

import (
	"strings"
	"testing"
	"time"
)

func TestSelfHoldTooLargeToReadBackIsNotSaved(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	small := SelfHold{Caller: "terminal", SetAt: at, Note: "example", After: File{UpdatedAt: at}}
	if err := SaveSelfHold(dir, WaitFileName, small); err != nil {
		t.Fatal(err)
	}
	note := strings.Repeat("example ", 8<<10)
	large := SelfHold{Caller: "terminal", SetAt: at, Note: note, After: File{UpdatedAt: at, Note: note}}
	if err := SaveSelfHold(dir, WaitFileName, large); err == nil {
		t.Error("a record over the read limit was saved")
	}
	got, err := LoadSelfHold(dir, WaitFileName)
	if err != nil || got == nil || got.Note != "example" {
		t.Fatalf("earlier record: %v, %v", got != nil, err)
	}
}
