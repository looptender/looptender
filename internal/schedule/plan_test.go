package schedule

import (
	"testing"
	"time"
)

// hourly is an enabled fictional schedule firing at the top of every hour.
func hourly(missed string, enabledAt time.Time) Schedule {
	return Schedule{
		ID: "sch_00000000000a", Trigger: Trigger{Kind: KindCron, Cron: "0 * * * *", Timezone: "UTC"},
		Missed: missed, EnabledRevision: "r1", EnabledAt: enabledAt, EvaluatedThrough: enabledAt,
	}
}

func none(string) bool { return false }

func states(recs []Occurrence) map[string]string {
	out := map[string]string{}
	for _, r := range recs {
		out[r.ID] = r.State + "/" + r.Reason
	}
	return out
}

func TestPlanOnTimeSlotFiresOnce(t *testing.T) {
	s := hourly(MissedCoalesce, utc("2026-12-07T09:30:00Z"))
	recs, fire, through := plan(planInput{s: s, now: utc("2026-12-07T10:00:30Z"), exists: none})
	if fire == nil || fire.ID != "sch_00000000000a@20261207T1000Z" || fire.Attempt != fire.ID+"#1" || fire.State != StateAdmitted {
		t.Fatalf("fire = %+v", fire)
	}
	if len(recs) != 0 || !through.Equal(utc("2026-12-07T10:00:30Z")) {
		t.Fatalf("records %v through %s", states(recs), through)
	}
	// The same slot seen again (a second tick, a restart) is not fired again.
	exists := func(id string) bool { return id == fire.ID }
	s.EvaluatedThrough = utc("2026-12-07T09:30:00Z") // even with the cursor lost
	recs, fire, _ = plan(planInput{s: s, now: utc("2026-12-07T10:00:30Z"), exists: exists})
	if fire != nil || len(recs) != 0 {
		t.Fatalf("repeated slot: fire %+v records %v", fire, states(recs))
	}
}

func TestPlanAfterSleepCoalescesIntoOneRun(t *testing.T) {
	s := hourly(MissedCoalesce, utc("2026-12-07T00:30:00Z"))
	recs, fire, _ := plan(planInput{s: s, now: utc("2026-12-07T05:20:00Z"), exists: none})
	if fire == nil || fire.ID != "sch_00000000000a@20261207T0500Z" {
		t.Fatalf("fire = %+v", fire)
	}
	if len(recs) != 4 {
		t.Fatalf("records = %v", states(recs))
	}
	for _, r := range recs {
		if r.State != StateMissed || r.Reason != ReasonCoalesced || r.FiredAs != fire.ID {
			t.Fatalf("record %+v", r)
		}
	}
}

func TestPlanSkipPolicyRecordsLateSlotsWithoutRunning(t *testing.T) {
	s := hourly(MissedSkip, utc("2026-12-07T00:30:00Z"))
	recs, fire, _ := plan(planInput{s: s, now: utc("2026-12-07T02:20:00Z"), exists: none})
	if fire != nil {
		t.Fatalf("late slot fired: %+v", fire)
	}
	got := states(recs)
	if got["sch_00000000000a@20261207T0100Z"] != "missed/late" || got["sch_00000000000a@20261207T0200Z"] != "missed/late" {
		t.Fatalf("records = %v", got)
	}
	// Within the on-time window it fires.
	_, fire, _ = plan(planInput{s: s, now: utc("2026-12-07T02:09:00Z"), exists: none})
	if fire == nil {
		t.Fatal("on-time slot did not fire")
	}
}

func TestPlanLongDowntimeIsBounded(t *testing.T) {
	s := hourly(MissedCoalesce, utc("2026-11-07T00:30:00Z"))
	recs, fire, _ := plan(planInput{s: s, now: utc("2026-12-07T00:30:00Z"), exists: none})
	if fire == nil {
		t.Fatal("no fire")
	}
	if len(recs) != maxRecordsPerPass+1 {
		t.Fatalf("%d records, want %d", len(recs), maxRecordsPerPass+1)
	}
	sum := recs[0]
	if sum.Reason != ReasonMissedRange || sum.Count != 720-maxRecordsPerPass-1 {
		t.Fatalf("summary = %+v", sum)
	}
}

func TestPlanHoldsAndRevisionChangesSkip(t *testing.T) {
	s := hourly(MissedCoalesce, utc("2026-12-07T09:30:00Z"))
	now := utc("2026-12-07T10:01:00Z")
	for _, tc := range []struct {
		in   planInput
		want string
	}{
		{planInput{hold: ReasonUnknownOutcome}, "skipped/unknown_outcome"},
		{planInput{hold: ReasonHeld}, "skipped/held"},
		{planInput{revisionChanged: true}, "skipped/revision_changed"},
		{planInput{lastStart: utc("2026-12-07T09:50:00Z")}, "skipped/spacing"},
		{planInput{busy: []span{{utc("2026-12-07T09:55:00Z"), utc("2026-12-07T10:00:30Z")}}}, "skipped/overlap"},
		{planInput{busy: []span{{utc("2026-12-07T09:55:00Z"), time.Time{}}}}, "skipped/overlap"},
	} {
		tc.in.s, tc.in.now, tc.in.exists = s, now, none
		recs, fire, _ := plan(tc.in)
		if fire != nil {
			t.Fatalf("%s: fired", tc.want)
		}
		if got := states(recs)["sch_00000000000a@20261207T1000Z"]; got != tc.want {
			t.Fatalf("got %q, want %q", got, tc.want)
		}
	}
}

func TestPlanJudgesNothingWhenDisabledOrClockMovedBack(t *testing.T) {
	s := hourly(MissedCoalesce, utc("2026-12-07T09:30:00Z"))
	s.EvaluatedThrough = utc("2026-12-07T12:00:00Z")
	recs, fire, through := plan(planInput{s: s, now: utc("2026-12-07T11:00:00Z"), exists: none})
	if fire != nil || recs != nil || !through.Equal(s.EvaluatedThrough) {
		t.Fatal("clock rollback judged slots or moved the cursor back")
	}
	s.EnabledRevision = ""
	recs, fire, _ = plan(planInput{s: s, now: utc("2026-12-08T11:00:00Z"), exists: none})
	if fire != nil || recs != nil {
		t.Fatal("a disabled schedule was judged")
	}
}

func TestPlanNeverFiresSlotsBeforeEnabling(t *testing.T) {
	s := hourly(MissedCoalesce, utc("2026-12-07T10:00:00Z"))
	s.EvaluatedThrough = time.Time{}
	recs, fire, _ := plan(planInput{s: s, now: utc("2026-12-07T10:30:00Z"), exists: none})
	if fire != nil || len(recs) != 0 {
		t.Fatalf("slot at the enabling instant was judged: %v", states(recs))
	}
}
