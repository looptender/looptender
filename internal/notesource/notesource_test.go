package notesource

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

var t0 = time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)

const quiet = 10 * time.Minute

func TestParseListingReadsTheFolderFlagAndEachNote(t *testing.T) {
	out := "folder\tfalse\nnote\tx-example://note/1\t2027-01-02T09:00:00\t0\tfalse\tfalse\nnote\tx-example://note/2\t2027-01-02T08:30:00\t2\ttrue\ttrue\n"
	got, err := ParseListing(out, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	want := Listing{Notes: []Listed{
		{ID: "x-example://note/1", Modified: t0},
		{ID: "x-example://note/2", Modified: t0.Add(-30 * time.Minute), Attachments: 2, Shared: true, Locked: true},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	empty, err := ParseListing("folder\ttrue\n", time.UTC)
	if err != nil || !empty.FolderShared || len(empty.Notes) != 0 {
		t.Fatalf("%+v %v", empty, err)
	}
}

func TestParseListingUsesTheGivenTimeZone(t *testing.T) {
	zone := time.FixedZone("example", 2*60*60)
	got, err := ParseListing("folder\tfalse\nnote\ta\t2027-01-02T11:00:00\t0\tfalse\tfalse\n", zone)
	if err != nil || !got.Notes[0].Modified.Equal(t0) {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestParseListingRefusesAnythingElse(t *testing.T) {
	for name, out := range map[string]string{
		"nothing":            "",
		"no folder line":     "note\ta\t2027-01-02T09:00:00\t0\tfalse\tfalse\n",
		"folder flag":        "folder\tyes\n",
		"too few fields":     "folder\tfalse\nnote\ta\t2027-01-02T09:00:00\t0\tfalse\n",
		"too many fields":    "folder\tfalse\nnote\ta\t2027-01-02T09:00:00\t0\tfalse\tfalse\textra\n",
		"empty id":           "folder\tfalse\nnote\t \t2027-01-02T09:00:00\t0\tfalse\tfalse\n",
		"date":               "folder\tfalse\nnote\ta\tyesterday\t0\tfalse\tfalse\n",
		"attachment count":   "folder\tfalse\nnote\ta\t2027-01-02T09:00:00\t-1\tfalse\tfalse\n",
		"note flag":          "folder\tfalse\nnote\ta\t2027-01-02T09:00:00\t0\tmaybe\tfalse\n",
		"the same id twice":  "folder\tfalse\nnote\ta\t2027-01-02T09:00:00\t0\tfalse\tfalse\nnote\ta\t2027-01-02T09:00:00\t0\tfalse\tfalse\n",
		"another record":     "folder\tfalse\nbody\ta\t2027-01-02T09:00:00\t0\tfalse\tfalse\n",
		"a line inside text": "folder\tfalse\nnote\ta\t2027-01-02T09:00:00\t0\tfalse\tfalse\nbuild it\n",
	} {
		if _, err := ParseListing(out, time.UTC); !errors.Is(err, ErrListing) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPlanReadsOnlyNewChangedAndQuietNotes(t *testing.T) {
	now := t0.Add(20 * time.Minute)
	marks := map[string]Mark{
		"settled":        {Modified: t0, Settled: true},
		"changed":        {Modified: t0.Add(-time.Hour), Settled: true},
		"quiet":          {Modified: t0},
		"still-writing":  {Modified: now.Add(-time.Minute)},
		"shared-settled": {Modified: t0.Add(-time.Hour), Settled: true},
	}
	l := Listing{Notes: []Listed{
		{ID: "new", Modified: now},
		{ID: "settled", Modified: t0},
		{ID: "changed", Modified: t0},
		{ID: "quiet", Modified: t0},
		{ID: "still-writing", Modified: now.Add(-time.Minute)},
		{ID: "shared", Modified: now, Shared: true},
		{ID: "locked", Modified: now, Locked: true},
		{ID: "shared-settled", Modified: now, Shared: true},
	}}
	want := map[string]Action{"new": Read, "settled": SkipSettled, "changed": Read, "quiet": Read, "still-writing": SkipWaiting,
		"shared": SkipShared, "locked": SkipLocked, "shared-settled": SkipShared}
	steps := Plan(marks, l, now, quiet)
	if len(steps) != len(want) {
		t.Fatalf("%d steps", len(steps))
	}
	for _, s := range steps {
		if s.Action != want[s.Note.ID] {
			t.Errorf("%s: %s, want %s", s.Note.ID, s.Action, want[s.Note.ID])
		}
	}
}

func TestPlanReadsNothingInASharedFolder(t *testing.T) {
	if steps := Plan(nil, Listing{FolderShared: true, Notes: []Listed{{ID: "new", Modified: t0}}}, t0, quiet); steps != nil {
		t.Fatalf("%+v", steps)
	}
}

func TestAfterSettlesUnlessTheQuietTimeIsStillAhead(t *testing.T) {
	n := Listed{ID: "a", Modified: t0}
	for name, c := range map[string]struct {
		now     time.Time
		waits   bool
		settled bool
	}{
		"offered":                    {t0.Add(time.Minute), false, true},
		"waits, quiet time ahead":    {t0.Add(time.Minute), true, false},
		"waits, quiet time reached":  {t0.Add(quiet), true, true},
		"waits, clock before change": {t0.Add(-time.Minute), true, false},
	} {
		got := After(n, c.now, quiet, c.waits)
		if got.Settled != c.settled || !got.Modified.Equal(t0) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestKeepDropsMarksOfNotesNoLongerListed(t *testing.T) {
	got := Keep(map[string]Mark{"here": {Modified: t0}, "gone": {Modified: t0}}, Listing{Notes: []Listed{{ID: "here"}, {ID: "unmarked"}}})
	if !reflect.DeepEqual(got, map[string]Mark{"here": {Modified: t0}}) {
		t.Fatalf("%+v", got)
	}
}

func TestRecheckReadsTextOnlyWhenChangedOrConfirming(t *testing.T) {
	l := Listing{Notes: []Listed{{ID: "a", Modified: t0}, {ID: "shared", Modified: t0, Shared: true}, {ID: "locked", Modified: t0, Locked: true}}}
	for name, c := range map[string]struct {
		l          Listing
		id, stamp  string
		confirming bool
		want       Again
	}{
		"unchanged before the review": {l, "a", Stamp(t0), false, AgainStands},
		"unchanged at confirmation":   {l, "a", Stamp(t0), true, AgainRead},
		"changed before the review":   {l, "a", Stamp(t0.Add(-time.Minute)), false, AgainRead},
		"no stamp recorded":           {l, "a", "", false, AgainRead},
		"gone":                        {l, "b", Stamp(t0), true, AgainRemoved},
		"shared since":                {l, "shared", Stamp(t0), true, AgainUnreadable},
		"locked since":                {l, "locked", Stamp(t0), false, AgainUnreadable},
		"folder shared since":         {Listing{FolderShared: true, Notes: l.Notes}, "a", Stamp(t0), true, AgainUnreadable},
	} {
		if _, got := Recheck(c.l, c.id, c.stamp, c.confirming); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}
