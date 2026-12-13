package cortexjournal

import (
	"strings"
	"testing"
	"time"
)

func TestByShape(t *testing.T) {
	for _, c := range []struct {
		by  By
		ok  bool
		lbl string
	}{
		{By{Kind: ByPerson}, true, "person"},
		{By{Kind: ByLoop, Loop: "example-coordinator"}, true, "loop example-coordinator"},
		{By{Kind: ByLane, Lane: "example-lane", Loop: "example-coordinator"}, true, "lane example-lane · loop example-coordinator"},
		{By{Kind: ByAutomation, Loop: "example-sweep"}, true, "automation example-sweep"},
		{By{Kind: ByLoop}, false, ""},
		{By{Kind: ByLoop, Loop: "example-coordinator", Person: "acct-1"}, false, ""},
		{By{Kind: ByLane, Lane: "example-lane", Person: "acct-1"}, false, ""},
		{By{Kind: ByUnattributed}, false, ""},
		{By{Kind: ByLoop, Loop: "bad\nname"}, false, ""},
	} {
		err := c.by.Validate()
		if (err == nil) != c.ok {
			t.Fatalf("%+v: %v", c.by, err)
		}
		if c.ok && c.by.Label() != c.lbl {
			t.Fatalf("label %q", c.by.Label())
		}
	}
	at := time.Date(2030, 1, 2, 3, 4, 59, 0, time.FixedZone("x", 3600))
	if s := Stamp(at, By{Kind: ByLoop, Loop: "example-coordinator"}); s != "2030-01-02 02:04 UTC · loop example-coordinator" {
		t.Fatal(s)
	}
}

func TestAppendNumbersAndKeepsNoText(t *testing.T) {
	by := By{Kind: ByLoop, Loop: "example-coordinator"}
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	j, done, err := Append([]byte("not json\n"), Entry{Op: OpAppend, File: "a.md", After: Digest([]byte("x")), Size: 1, Time: at, By: by})
	if err != nil || len(done) != 1 || done[0].Seq != 1 {
		t.Fatal(err, done)
	}
	j, done, err = Append(j, Entry{Op: OpAppend, File: "a.md", After: Digest([]byte("xy")), Size: 2, Time: at, By: by}, Entry{Op: OpDecision, File: "b.md", After: Digest(nil), Time: at, By: by})
	if err != nil || done[0].Seq != 2 || done[1].Seq != 3 {
		t.Fatal(err, done)
	}
	entries, bad := Parse(j)
	if len(entries) != 3 || bad != 1 || LastSeq(entries) != 3 {
		t.Fatal(entries, bad)
	}
	if strings.Contains(string(j), `"text"`) {
		t.Fatal("journal carries text")
	}
	if _, _, err := Append(nil, Entry{File: "a.md", After: "d", By: By{Kind: "someone"}}); err == nil {
		t.Fatal("invalid by accepted")
	}
}

func TestUnattributedComparesLatestDigest(t *testing.T) {
	by := By{Kind: ByLoop, Loop: "example-coordinator"}
	entries := []Entry{
		{Seq: 1, File: "a.md", After: Digest([]byte("one")), Size: 3, By: by},
		{Seq: 2, File: "a.md", After: Digest([]byte("one two")), Size: 7, By: by},
		{Seq: 3, File: "b.md", After: Digest([]byte("b")), Size: 1, By: by},
		{Seq: 4, File: "c.md", After: Digest([]byte("c")), Size: 1, By: by},
	}
	files := map[string]string{"a.md": "one two", "b.md": "b edited", "c.md": ""}
	got := Unattributed(entries, func(f string) Observed {
		if f == "c.md" {
			return Observed{Missing: true}
		}
		return Observed{Size: int64(len(files[f])), Digest: Digest([]byte(files[f]))}
	})
	if len(got) != 2 || got[0].File != "b.md" || got[0].State != DriftChanged || got[0].LastSeq != 3 || got[1].File != "c.md" || got[1].State != DriftMissing {
		t.Fatalf("%+v", got)
	}
}
