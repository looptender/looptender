package schedule

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCronValueWithStepOfOneRunsToTheMaximum(t *testing.T) {
	c, err := ParseCron("0 9/1 * * *")
	if err != nil {
		t.Fatal(err)
	}
	got, ok := c.Next(utc("2026-12-07T09:00:00Z"), time.UTC)
	if want := utc("2026-12-07T10:00:00Z"); !ok || !got.Equal(want) {
		t.Fatalf("Next = %v %v, want %s", got, ok, want)
	}
}

func TestAMinuteWithAStepOfOneIsRefusedByTheMinimumSpacing(t *testing.T) {
	err := Trigger{Kind: KindCron, Cron: "5/1 * * * *", Timezone: "UTC"}.Validate(utc("2026-12-07T09:00:00Z"))
	if err == nil || !strings.Contains(err.Error(), "less than 15m0s apart") {
		t.Fatalf("Validate = %v", err)
	}
}

func TestASavedStepOfOneWaitsForAReviewBeforeItRunsMoreOften(t *testing.T) {
	for cron, allowed := range map[string]bool{"0 9/1 * * *": true, "5/1 * * * *": false} {
		f := newFixture(t)
		s := f.add(hourlyUTC)
		if err := f.st.Update(func(file *File) error {
			saved, _ := file.Find(s.ID)
			saved.Trigger = Trigger{Kind: KindCron, Cron: cron, Timezone: "UTC"}
			raw, _ := json.Marshal(struct {
				Name, PromptFile, PromptSHA256, Workdir, Missed, Timeout string
				Trigger                                                  Trigger
				Route                                                    Route
			}{saved.Name, saved.PromptFile, saved.PromptSHA256, saved.Workdir, saved.Missed, saved.Timeout, saved.Trigger, f.routes["example-large"]})
			sum := sha256.Sum256(raw)
			saved.Revision = "r" + hex.EncodeToString(sum[:8])
			saved.EnabledRevision, saved.EnabledAt, saved.EvaluatedThrough = saved.Revision, f.now, f.now
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		r := &fakeRunner{result: ok0()}
		f.now = utc("2026-12-07T10:10:20Z")
		f.pass(r)
		if len(r.jobs) != 0 {
			t.Fatalf("%s ran %d times without a review", cron, len(r.jobs))
		}
		saved := f.load().Schedules[0]
		rev, err := saved.CurrentRevision(f.lookup)
		if err != nil || rev == saved.EnabledRevision {
			t.Fatalf("%s: revision %s, %v", cron, rev, err)
		}
		err = f.st.Enable(s.ID, rev, f.now, f.lookup)
		if allowed != (err == nil) || !allowed && !strings.Contains(err.Error(), "less than 15m0s apart") {
			t.Fatalf("%s: enable = %v", cron, err)
		}
	}
}
