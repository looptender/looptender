//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func delegationExternal(t *testing.T) {
	t.Helper()
	for _, key := range completionMarkers {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}
func delegationFixture(t *testing.T) renewalFixture {
	t.Helper()
	f := newRenewalFixture(t)
	delegationExternal(t)
	return f
}
func delegationCall(f renewalFixture, op, review, expect, delegate, id string, expiry time.Time, fault completionDelegationFaults) (completionDelegationReport, int) {
	path := f.request
	if op == "revoke-completion-delegation" {
		path = ""
	}
	return completionDelegation(context.Background(), f.dir, f.entry.ID, op, path, review, expect, delegate, id, expiry, func() time.Time { return f.at }, fault)
}
func delegationReview(t *testing.T, f renewalFixture) (completionDelegationReport, string) {
	t.Helper()
	r, code := delegationCall(f, "review-completion-delegation", "", "", "thr_delegate", "", f.at.Add(time.Hour), completionDelegationFaults{})
	if code != 0 || r.Review == nil || r.Review.TargetThread == "" || (r.Review.OwnerState == "present_bb" && r.Review.OwnerThread == "") {
		t.Fatal(code, r)
	}
	p := filepath.Join(t.TempDir(), "review.json")
	b, _ := json.Marshal(r.Review)
	resumeWrite(t, p, b)
	return r, p
}
func delegationIssue(t *testing.T, f renewalFixture) completionDelegationReport {
	t.Helper()
	r, p := delegationReview(t, f)
	issued, code := delegationCall(f, "issue-completion-delegation", p, r.ReviewDigest, "", "", time.Time{}, completionDelegationFaults{})
	if code != 0 {
		t.Fatal(code, issued)
	}
	return issued
}
func delegationExecute(f renewalFixture, op, ticket, expect, id string, fault completionDelegationFaults) (renewalReport, int) {
	return completionRenewalV2(context.Background(), f.dir, f.entry.ID, op, f.request, ticket, expect, id, false, func() time.Time { return f.at }, fault)
}
func delegationPrepare(t *testing.T, f renewalFixture, id string) renewalReport {
	t.Helper()
	r, code := delegationExecute(f, "prepare-completion-renewal", "", "", id, completionDelegationFaults{})
	if code != 0 {
		t.Fatal(code, r)
	}
	return r
}
func delegationSlot(t *testing.T, f renewalFixture) completionSlotRead {
	t.Helper()
	s, e := readCompletionSlot(f.entry.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func delegationCancel(t *testing.T, f renewalFixture) {
	t.Helper()
	delegationExternal(t)
	s := delegationSlot(t, f)
	r, code := delegationCall(f, "revoke-completion-delegation", "", s.digest, "", s.v2.ID, time.Time{}, completionDelegationFaults{})
	if code != 0 {
		t.Fatal(code, r)
	}
}
func TestClientCompletionDelegationPromotionAndSuccessors(t *testing.T) {
	f := delegationFixture(t)
	legacy := f.prepare(t)
	slotPath := filepath.Join(f.entry.StateDir, renewalTicketFile)
	oldBytes := resumeBytes(t, slotPath)
	review, path := delegationReview(t, f)
	if !bytes.Equal(oldBytes, resumeBytes(t, slotPath)) {
		t.Fatal("review mutated v1")
	}
	old, err := loadRenewalTicket(f.entry.StateDir)
	if err != nil || old.ID != legacy.Ticket {
		t.Fatal(err)
	}
	if saveRenewalTicket(f.entry.StateDir, old) != nil {
		t.Fatal("old writer unavailable before issuance")
	}
	// Legacy serialization is identical; issue promotes exactly that slot.
	issued, code := delegationCall(f, "issue-completion-delegation", path, review.ReviewDigest, "", "", time.Time{}, completionDelegationFaults{})
	if code != 0 {
		t.Fatal(code, issued)
	}
	rejectOld := func() {
		t.Helper()
		before := resumeBytes(t, slotPath)
		if _, e := loadRenewalTicket(f.entry.StateDir); e == nil {
			t.Fatal("old reader accepted v2")
		}
		if saveRenewalTicket(f.entry.StateDir, old) == nil {
			t.Fatal("old writer accepted v2")
		}
		if !bytes.Equal(before, resumeBytes(t, slotPath)) {
			t.Fatal("old writer erased slot")
		}
	}
	rejectOld()
	s := delegationSlot(t, f)
	if s.v2.Previous == nil || !reflect.DeepEqual(s.v2.Previous.Legacy, &old) {
		t.Fatal("legacy receipt lost")
	}
	// Cancel before consumption, including after expiry. Review cannot overwrite it.
	f.at = f.at.Add(2 * time.Hour)
	if _, code := delegationCall(f, "review-completion-delegation", "", "", "thr_delegate", "", f.at.Add(time.Hour), completionDelegationFaults{}); code == 0 {
		t.Fatal("expiry cancelled grant")
	}
	delegationCancel(t, f)
	rejectOld()
	issued = delegationIssue(t, f)
	rejectOld()
	original, _ := control.Load(f.entry.StateDir)
	stateBefore := resumeBytes(t, filepath.Join(f.entry.StateDir, state.FileName))
	var oldTickets []renewalReport
	var oldIDs []string
	for episode := 0; episode < 2; episode++ {
		t.Setenv("BB_THREAD_ID", "thr_delegate")
		for _, oldID := range oldIDs {
			if _, code := delegationExecute(f, "prepare-completion-renewal", "", "", oldID, completionDelegationFaults{}); code == 0 {
				t.Fatal("old grant prepared against new completion")
			}
		}
		prep := delegationPrepare(t, f, issued.Delegation)
		oldTickets = append(oldTickets, prep)
		oldIDs = append(oldIDs, issued.Delegation)
		r, code := delegationExecute(f, "apply-completion-renewal", prep.Ticket, prep.ReviewDigest, issued.Delegation, completionDelegationFaults{})
		if code != 0 || r.ControlSave != "confirmed" {
			t.Fatal(code, r)
		}
		after, _ := control.Load(f.entry.StateDir)
		restored := after
		restored.Completed = true
		restored.UpdatedAt = original.UpdatedAt
		if after.Completed || !reflect.DeepEqual(restored, original) || !bytes.Equal(stateBefore, resumeBytes(t, filepath.Join(f.entry.StateDir, state.FileName))) {
			t.Fatal("effect/history changed")
		}
		saved := delegationSlot(t, f)
		if saved.v2.Status != "applied_confirmed" || saved.v2.Result != renewalHash(after) || !saved.v2.ResultAt.Equal(after.UpdatedAt) {
			t.Fatal("receipt mismatch")
		}
		for i, p := range oldTickets {
			if _, code := delegationExecute(f, "apply-completion-renewal", p.Ticket, p.ReviewDigest, oldIDs[i], completionDelegationFaults{}); code == 0 {
				t.Fatal("old replay")
			}
		}
		if episode == 0 {
			delegationExternal(t)
			f.update(t, func(c *control.File) { c.Completed = true })
			f.at = f.at.Add(time.Second)
			issued = delegationIssue(t, f)
			rejectOld()
		}
	}
}
func TestClientCompletionDelegationOrigins(t *testing.T) {
	target := t.TempDir()
	other := t.TempDir()
	third := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(other, alias); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name         string
		env          map[string]string
		issuer, deny bool
	}{
		{"external", nil, true, false}, {"bb", map[string]string{"BB_THREAD_ID": "thr_delegate"}, true, true}, {"empty-bb", map[string]string{"BB_THREAD_ID": ""}, false, true},
		{"no-marker", map[string]string{"BB_THREAD_ID": "thr_delegate"}, false, false},
		{"old-self", map[string]string{"KEEPGOING_SUPERVISED_LOOP": target}, false, true}, {"new-self", map[string]string{"LOOPTENDER_SUPERVISED_LOOP": target}, false, true},
		{"old-other", map[string]string{"KEEPGOING_SUPERVISED_LOOP": other}, false, false}, {"new-other", map[string]string{"LOOPTENDER_SUPERVISED_LOOP": other}, false, false},
		{"issuer-other", map[string]string{"KEEPGOING_SUPERVISED_LOOP": other}, true, true},
		{"old-empty", map[string]string{"KEEPGOING_SUPERVISED_LOOP": ""}, false, true}, {"new-empty", map[string]string{"LOOPTENDER_SUPERVISED_LOOP": ""}, false, true},
		{"issuer-empty", map[string]string{"LOOPTENDER_SUPERVISED_LOOP": ""}, true, true},
		{"both-self", map[string]string{"LOOPTENDER_SUPERVISED_LOOP": target, "KEEPGOING_SUPERVISED_LOOP": target}, false, true},
		{"both-agree", map[string]string{"LOOPTENDER_SUPERVISED_LOOP": other, "KEEPGOING_SUPERVISED_LOOP": alias}, false, false},
		{"both-conflict", map[string]string{"LOOPTENDER_SUPERVISED_LOOP": other, "KEEPGOING_SUPERVISED_LOOP": third}, false, true},
		{"one-empty", map[string]string{"LOOPTENDER_SUPERVISED_LOOP": other, "KEEPGOING_SUPERVISED_LOOP": ""}, false, true},
		{"missing", map[string]string{"KEEPGOING_SUPERVISED_LOOP": filepath.Join(other, "absent")}, false, true},
		{"relative", map[string]string{"KEEPGOING_SUPERVISED_LOOP": "relative"}, false, true},
		{"overbound", map[string]string{"KEEPGOING_SUPERVISED_LOOP": "/" + strings.Repeat("x", 4096)}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lookup := func(k string) (string, bool) { v, ok := tc.env[k]; return v, ok }
			_, err := completionOrigin(lookup, completionDirectory, target, tc.issuer)
			if (err != nil) != tc.deny {
				t.Fatal(err)
			}
		})
	}
}
func TestClientCompletionDelegationAdmissionAndFinalSeams(t *testing.T) {
	for _, kind := range []string{"issuer-bb", "issuer-old", "wrong-delegate", "self", "old-supervisor", "empty-marker", "changed-owner", "before-publish", "before-save", "after-consume", "expired", "slot-changed", "request-changed"} {
		t.Run(kind, func(t *testing.T) {
			f := delegationFixture(t)
			before := resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))
			if kind == "issuer-bb" || kind == "issuer-old" {
				key := "BB_THREAD_ID"
				val := "thr_delegate"
				if kind == "issuer-old" {
					key = "KEEPGOING_SUPERVISED_LOOP"
					val = f.entry.StateDir
				}
				t.Setenv(key, val)
				if _, code := delegationCall(f, "review-completion-delegation", "", "", "thr_delegate", "", f.at.Add(time.Hour), completionDelegationFaults{}); code == 0 {
					t.Fatal("issuer admitted")
				}
				return
			}
			if kind == "self" {
				if _, code := delegationCall(f, "review-completion-delegation", "", "", "thr_example", "", f.at.Add(time.Hour), completionDelegationFaults{}); code == 0 {
					t.Fatal("self grant")
				}
				return
			}
			issued := delegationIssue(t, f)
			t.Setenv("BB_THREAD_ID", "thr_delegate")
			switch kind {
			case "wrong-delegate":
				t.Setenv("BB_THREAD_ID", "thr_other")
			case "old-supervisor":
				t.Setenv("KEEPGOING_SUPERVISED_LOOP", f.entry.StateDir)
			case "empty-marker":
				t.Setenv("LOOPTENDER_SUPERVISED_LOOP", "")
			case "changed-owner":
				f.update(t, func(c *control.File) { c.Ownership = &control.Ownership{ThreadID: "thr_owner", Generation: 1} })
				before = resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))
			}
			fault := completionDelegationFaults{}
			if kind == "before-publish" {
				fault.BeforePublish = func() error { os.Setenv("KEEPGOING_SUPERVISED_LOOP", f.entry.StateDir); return nil }
				t.Setenv("KEEPGOING_SUPERVISED_LOOP", "")
				os.Unsetenv("KEEPGOING_SUPERVISED_LOOP")
			}
			prep, code := delegationExecute(f, "prepare-completion-renewal", "", "", issued.Delegation, fault)
			if kind == "wrong-delegate" || kind == "old-supervisor" || kind == "empty-marker" || kind == "changed-owner" || kind == "before-publish" {
				if code == 0 {
					t.Fatal("prepare admitted")
				}
				return
			}
			if code != 0 {
				t.Fatal(code, prep)
			}
			fault = completionDelegationFaults{}
			if kind == "before-save" {
				t.Setenv("KEEPGOING_SUPERVISED_LOOP", "")
				os.Unsetenv("KEEPGOING_SUPERVISED_LOOP")
				fault.BeforeSave = func() error { os.Setenv("KEEPGOING_SUPERVISED_LOOP", f.entry.StateDir); return nil }
			}
			if kind == "after-consume" {
				fault.AfterConsume = func() error { return errors.New("fixture interrupt") }
			}
			if kind == "expired" {
				f.at = f.at.Add(2 * time.Hour)
			}
			if kind == "request-changed" {
				b := resumeBytes(t, f.request)
				resumeWrite(t, f.request, bytes.Replace(b, []byte("scope_example"), []byte("scope_changed"), 1))
			}
			if kind == "slot-changed" {
				fault.BeforeSave = func() error {
					s := delegationSlot(t, f)
					bad := *s.v2
					bad.Status = "active"
					bad.Ticket.Consumed = false
					raw, _ := json.Marshal(bad)
					resumeWrite(t, filepath.Join(f.entry.StateDir, renewalTicketFile), raw)
					return nil
				}
			}
			if r, code := delegationExecute(f, "apply-completion-renewal", prep.Ticket, prep.ReviewDigest, issued.Delegation, fault); code == 0 {
				t.Fatal("apply admitted", r)
			}
			if !bytes.Equal(before, resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))) {
				t.Fatal("refusal changed control")
			}
		})
	}
}
func TestClientCompletionDelegationDirectRefreshAndReceipt(t *testing.T) {
	f := delegationFixture(t)
	f.update(t, func(c *control.File) { c.Ownership = &control.Ownership{ThreadID: "thr_owner", Generation: 1} })
	delegationIssue(t, f)
	delegationCancel(t, f)
	t.Setenv("BB_THREAD_ID", "thr_owner")
	first := delegationPrepare(t, f, "")
	a := delegationSlot(t, f)
	f.at = f.at.Add(6 * time.Minute)
	second := delegationPrepare(t, f, "")
	b := delegationSlot(t, f)
	if a.v2.ID != b.v2.ID || a.v2.Serial != b.v2.Serial || first.Ticket == second.Ticket {
		t.Fatal("refresh lost operation or reused ticket")
	}
	if _, code := delegationExecute(f, "apply-completion-renewal", first.Ticket, first.ReviewDigest, "", completionDelegationFaults{}); code == 0 {
		t.Fatal("stale ticket")
	}
	var ack control.File
	r, code := delegationExecute(f, "apply-completion-renewal", second.Ticket, second.ReviewDigest, "", completionDelegationFaults{AfterSave: func(saved control.File) error {
		ack = saved
		// A later unrelated write must not be attributed to this acknowledged save.
		later := saved
		later.Note = "later fictional note"
		return control.Save(f.entry.StateDir, later)
	}})
	if code != 0 {
		t.Fatal(code, r)
	}
	s := delegationSlot(t, f)
	current, _ := control.Load(f.entry.StateDir)
	if s.v2.Result != renewalHash(ack) || s.v2.Result == renewalHash(current) || !s.v2.ResultAt.Equal(ack.UpdatedAt) {
		t.Fatal("receipt used later read")
	}
}
func TestClientCompletionDelegationUnknownAndStrictSlots(t *testing.T) {
	for _, kind := range []string{"consume-ack", "save-ack", "receipt-ack", "consumed-v1", "duplicate", "unknown", "missing-field", "oversize", "serial-exhausted"} {
		t.Run(kind, func(t *testing.T) {
			f := delegationFixture(t)
			if kind == "consumed-v1" {
				p := f.prepare(t)
				ticket, _ := loadRenewalTicket(f.entry.StateDir)
				ticket.Consumed = true
				if saveRenewalTicket(f.entry.StateDir, ticket) != nil {
					t.Fatal("save")
				}
				_ = p
				if _, code := delegationCall(f, "review-completion-delegation", "", "", "thr_delegate", "", f.at.Add(time.Hour), completionDelegationFaults{}); code == 0 {
					t.Fatal("consumed migration")
				}
				return
			}
			issued := delegationIssue(t, f)
			if kind == "duplicate" || kind == "unknown" || kind == "missing-field" || kind == "oversize" {
				path := filepath.Join(f.entry.StateDir, renewalTicketFile)
				raw := resumeBytes(t, path)
				switch kind {
				case "duplicate":
					raw = append([]byte(`{"version":2,`), raw[1:]...)
				case "unknown":
					raw = append([]byte(`{"unexpected":true,`), raw[1:]...)
				case "missing-field":
					raw = bytes.Replace(raw, []byte(`"result":"",`), nil, 1)
				case "oversize":
					raw = append(raw, bytes.Repeat([]byte(" "), completionSlotLimit)...)
				}
				resumeWrite(t, path, raw)
				if _, err := readCompletionSlot(f.entry.StateDir); err == nil {
					t.Fatal("malformed accepted")
				}
				return
			}
			if kind == "serial-exhausted" {
				delegationCancel(t, f)
				s := delegationSlot(t, f)
				v := *s.v2
				v.Serial = math.MaxUint64
				v.Previous = &completionReceipt{Serial: math.MaxUint64 - 1, ID: issued.Delegation, Outcome: "cancelled_before_consumption", RecordDigest: s.digest, RequestDigest: v.RequestDigest, Authority: v.Authority, Before: v.Before, At: f.at}
				v.HistoryDigest = s.digest
				raw, _ := json.Marshal(v)
				resumeWrite(t, filepath.Join(f.entry.StateDir, renewalTicketFile), raw)
				if !completionSlotValid(v) {
					t.Fatal("overflow fixture invalid before serial check")
				}
				delegationSlot(t, f)
				if _, code := delegationCall(f, "review-completion-delegation", "", "", "thr_delegate", "", f.at.Add(time.Hour), completionDelegationFaults{}); code == 0 {
					t.Fatal("overflow")
				}
				return
			}
			t.Setenv("BB_THREAD_ID", "thr_delegate")
			prep := delegationPrepare(t, f, issued.Delegation)
			fault := completionDelegationFaults{}
			if kind == "consume-ack" || kind == "receipt-ack" {
				fault.SaveSlot = func(dir, expected string, s completionSlot) error {
					if err := saveCompletionSlot(dir, expected, s); err != nil {
						return err
					}
					if (kind == "consume-ack" && s.Status == "consumed_unconfirmed") || (kind == "receipt-ack" && s.Status == "applied_confirmed") {
						return errors.New("lost acknowledgement")
					}
					return nil
				}
			}
			if kind == "save-ack" {
				fault.AfterSave = func(control.File) error { return errors.New("save response unavailable") }
			}
			if _, code := delegationExecute(f, "apply-completion-renewal", prep.Ticket, prep.ReviewDigest, issued.Delegation, fault); code == 0 {
				t.Fatal("unknown reported success")
			}
			if _, code := delegationExecute(f, "apply-completion-renewal", prep.Ticket, prep.ReviewDigest, issued.Delegation, completionDelegationFaults{}); code == 0 {
				t.Fatal("unknown replay")
			}
			s := delegationSlot(t, f)
			if kind == "receipt-ack" {
				if s.v2.Status != "applied_confirmed" {
					t.Fatal("lost terminal receipt")
				}
			} else if s.v2.Status != "consumed_unconfirmed" {
				t.Fatal("lost unknown fence")
			}
			delegationExternal(t)
			if _, code := delegationCall(f, "review-completion-delegation", "", "", "thr_delegate", "", f.at.Add(time.Hour), completionDelegationFaults{}); code == 0 {
				t.Fatal("unknown or not-completed successor")
			}
		})
	}
}

// Actual command dispatch in separate test processes, never a provider/thread.
func TestClientCompletionDelegationCLIProcess(t *testing.T) {
	raw := os.Getenv("LOOPTENDER_TEST_DELEGATION_ARGS")
	if raw != "" {
		var args []string
		if json.Unmarshal([]byte(raw), &args) != nil {
			os.Exit(90)
		}
		var out, errs bytes.Buffer
		code := run(context.Background(), args, &out, &errs)
		result, _ := json.Marshal(struct {
			Code     int
			Out, Err string
		}{code, out.String(), errs.String()})
		os.Stdout.Write(result)
		os.Exit(0)
	}
	f := delegationFixture(t)
	command := func(actor string, args ...string) []byte {
		t.Helper()
		args = append([]string{"client"}, args...)
		args = append(args, "--directory", f.dir, "--id", f.entry.ID, "--json")
		raw, _ := json.Marshal(args)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestClientCompletionDelegationCLIProcess$")
		for _, v := range os.Environ() {
			key := strings.SplitN(v, "=", 2)[0]
			if key == "LOOPTENDER_TEST_DELEGATION_ARGS" || key == "BB_THREAD_ID" || key == "LOOPTENDER_SUPERVISED_LOOP" || key == "KEEPGOING_SUPERVISED_LOOP" {
				continue
			}
			cmd.Env = append(cmd.Env, v)
		}
		cmd.Env = append(cmd.Env, "LOOPTENDER_TEST_DELEGATION_ARGS="+string(raw))
		if actor != "" {
			cmd.Env = append(cmd.Env, "BB_THREAD_ID="+actor)
		}
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(output))
		}
		var got struct {
			Code     int
			Out, Err string
		}
		if json.Unmarshal(output, &got) != nil || got.Code != 0 {
			t.Fatal(string(output))
		}
		return []byte(got.Out)
	}
	var review completionDelegationReport
	if json.Unmarshal(command("", "review-completion-delegation", "--request-file", f.request, "--delegate-bb-thread", "thr_delegate", "--expires-at", time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)), &review) != nil || review.Review == nil {
		t.Fatal(review)
	}
	path := filepath.Join(t.TempDir(), "issue.json")
	reviewRaw, _ := json.Marshal(review.Review)
	resumeWrite(t, path, reviewRaw)
	var issued completionDelegationReport
	json.Unmarshal(command("", "issue-completion-delegation", "--request-file", f.request, "--issue-review-file", path, "--expect-review", review.ReviewDigest), &issued)
	var prep renewalReport
	json.Unmarshal(command("thr_delegate", "prepare-completion-renewal", "--request-file", f.request, "--delegation", issued.Delegation), &prep)
	var applied renewalReport
	json.Unmarshal(command("thr_delegate", "apply-completion-renewal", "--request-file", f.request, "--delegation", issued.Delegation, "--ticket", prep.Ticket, "--expect-review", prep.ReviewDigest), &applied)
	if applied.ControlSave != "confirmed" || applied.Outcome != "completion_withdrawn" {
		t.Fatal(applied)
	}
}

func TestClientCompletionDelegationReviewAndPublicationFaults(t *testing.T) {
	for _, kind := range []string{"review-interrupted", "issue-interrupted", "review-expired", "clock-back", "slot-write", "scope", "goal", "control", "owner-null", "issue-origin", "revoke-origin", "active-replacement", "unknown-issue-ack", "receipt-failure"} {
		t.Run(kind, func(t *testing.T) {
			f := delegationFixture(t)
			f.prepare(t)
			slotPath := filepath.Join(f.entry.StateDir, renewalTicketFile)
			original := resumeBytes(t, slotPath)
			if kind == "review-interrupted" {
				_, code := delegationCall(f, "review-completion-delegation", "", "", "thr_delegate", "", f.at.Add(time.Hour), completionDelegationFaults{BeforePublish: func() error { return errors.New("interrupted") }})
				if code == 0 || !bytes.Equal(original, resumeBytes(t, slotPath)) {
					t.Fatal("review changed slot")
				}
				return
			}
			review, path := delegationReview(t, f)
			fault := completionDelegationFaults{}
			switch kind {
			case "issue-interrupted":
				fault.BeforePublish = func() error { return errors.New("interrupted") }
			case "review-expired":
				f.at = f.at.Add(6 * time.Minute)
			case "clock-back":
				f.at = f.at.Add(-time.Second)
			case "slot-write":
				f.prepare(t)
				original = resumeBytes(t, slotPath)
			case "scope":
				b := resumeBytes(t, f.request)
				resumeWrite(t, f.request, bytes.Replace(b, []byte("scope_example"), []byte("changed_scope"), 1))
			case "goal":
				if _, err := control.WriteGoal(f.entry.StateDir, f.entry.Loop, "", control.GoalSpec{Title: "fictional", ObjectiveRefs: []string{"objective:example"}, AcceptanceRefs: []string{"acceptance:example"}}, "", 0); err != nil {
					t.Fatal(err)
				}
			case "control":
				f.update(t, func(c *control.File) { c.Paused = true })
			case "owner-null":
				path := filepath.Join(f.entry.StateDir, control.FileName)
				b := resumeBytes(t, path)
				resumeWrite(t, path, append([]byte(`{"ownership":null,`), b[1:]...))
			case "issue-origin":
				t.Setenv("KEEPGOING_SUPERVISED_LOOP", "")
				os.Unsetenv("KEEPGOING_SUPERVISED_LOOP")
				fault.BeforePublish = func() error { os.Setenv("KEEPGOING_SUPERVISED_LOOP", ""); return nil }
			case "unknown-issue-ack":
				fault.SaveSlot = func(dir, expected string, s completionSlot) error {
					if err := saveCompletionSlot(dir, expected, s); err != nil {
						return err
					}
					return errors.New("lost issue response")
				}
			}
			issued, code := delegationCall(f, "issue-completion-delegation", path, review.ReviewDigest, "", "", time.Time{}, fault)
			if kind == "unknown-issue-ack" {
				if code == 0 || issued.Outcome != "publication_unknown" {
					t.Fatal(code, issued)
				}
				s := delegationSlot(t, f)
				if s.v2 == nil || s.v2.Status != "active" {
					t.Fatal("missing issued readback")
				}
				if _, code := delegationCall(f, "issue-completion-delegation", path, review.ReviewDigest, "", "", time.Time{}, completionDelegationFaults{}); code == 0 {
					t.Fatal("replayed issue")
				}
				return
			}
			if kind != "revoke-origin" && kind != "active-replacement" && kind != "receipt-failure" {
				if code == 0 || !bytes.Equal(original, resumeBytes(t, slotPath)) {
					t.Fatal("stale issue promoted", code, issued)
				}
				return
			}
			if code != 0 {
				t.Fatal(code, issued)
			}
			if kind == "active-replacement" {
				if _, code := delegationCall(f, "review-completion-delegation", "", "", "thr_delegate", "", f.at.Add(time.Hour), completionDelegationFaults{}); code == 0 {
					t.Fatal("active replacement")
				}
				return
			}
			if kind == "revoke-origin" {
				s := delegationSlot(t, f)
				t.Setenv("BB_THREAD_ID", "")
				os.Unsetenv("BB_THREAD_ID")
				_, code := delegationCall(f, "revoke-completion-delegation", "", s.digest, "", s.v2.ID, time.Time{}, completionDelegationFaults{BeforePublish: func() error { os.Setenv("BB_THREAD_ID", "thr_delegate"); return nil }})
				if code == 0 || delegationSlot(t, f).digest != s.digest {
					t.Fatal("origin change cancelled")
				}
				return
			}
			t.Setenv("BB_THREAD_ID", "thr_delegate")
			prep := delegationPrepare(t, f, issued.Delegation)
			_, code = delegationExecute(f, "apply-completion-renewal", prep.Ticket, prep.ReviewDigest, issued.Delegation, completionDelegationFaults{SaveSlot: func(dir, expected string, s completionSlot) error {
				if s.Status == "applied_confirmed" {
					return errors.New("receipt unavailable")
				}
				return saveCompletionSlot(dir, expected, s)
			}})
			s := delegationSlot(t, f)
			ctl, _ := control.Load(f.entry.StateDir)
			if code == 0 || s.v2.Status != "consumed_unconfirmed" || ctl.Completed {
				t.Fatal("receipt uncertainty not retained")
			}
			delegationExternal(t)
			if _, code := delegationCall(f, "revoke-completion-delegation", "", s.digest, "", s.v2.ID, time.Time{}, completionDelegationFaults{}); code == 0 {
				t.Fatal("cancelled consumed")
			}
		})
	}
}
func TestClientCompletionDelegationStateAndDirectBindings(t *testing.T) {
	f := delegationFixture(t)
	issued := delegationIssue(t, f)
	t.Setenv("BB_THREAD_ID", "thr_delegate")
	first := delegationPrepare(t, f, issued.Delegation)
	if err := state.Save(f.entry.StateDir, state.File{LastCheck: &state.Check{At: f.at}}); err != nil {
		t.Fatal(err)
	}
	if _, code := delegationExecute(f, "apply-completion-renewal", first.Ticket, first.ReviewDigest, issued.Delegation, completionDelegationFaults{}); code == 0 {
		t.Fatal("stale state ticket")
	}
	second := delegationPrepare(t, f, issued.Delegation)
	if first.Ticket == second.Ticket {
		t.Fatal("ticket reused")
	}
	if _, code := delegationExecute(f, "apply-completion-renewal", second.Ticket, second.ReviewDigest, issued.Delegation, completionDelegationFaults{}); code != 0 {
		t.Fatal("unchanged authority did not allow refreshed state ticket")
	}
	delegationExternal(t)
	f.update(t, func(c *control.File) {
		c.Completed = true
		c.Ownership = &control.Ownership{ThreadID: "thr_owner", Generation: 1}
	})
	t.Setenv("BB_THREAD_ID", "thr_other")
	if _, code := delegationExecute(f, "prepare-completion-renewal", "", "", "", completionDelegationFaults{}); code == 0 {
		t.Fatal("direct nonowner")
	}
	t.Setenv("BB_THREAD_ID", "thr_owner")
	prep := delegationPrepare(t, f, "")
	// Changed current scope cannot silently abandon/replace the active operation.
	b := resumeBytes(t, f.request)
	resumeWrite(t, f.request, bytes.Replace(b, []byte("scope_example"), []byte("other_scope"), 1))
	before := delegationSlot(t, f)
	if _, code := delegationExecute(f, "prepare-completion-renewal", "", "", "", completionDelegationFaults{}); code == 0 || before.digest != delegationSlot(t, f).digest {
		t.Fatal("active operation erased")
	}
	resumeWrite(t, f.request, b)
	if _, code := delegationExecute(f, "apply-completion-renewal", prep.Ticket, prep.ReviewDigest, "", completionDelegationFaults{}); code != 0 {
		t.Fatal("direct valid owner lost admission")
	}
}

func TestClientCompletionDelegationCreatedTargetAndUnknown(t *testing.T) {
	for _, owned := range []bool{false, true} {
		t.Run(map[bool]string{false: "absent", true: "present"}[owned], func(t *testing.T) {
			f := renewalCreatedTargetFixture(t, owned)
			delegationExternal(t)
			st, err := state.Load(f.entry.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			target := st.NewThreads["alternative"].Thread
			if _, code := delegationCall(f, "review-completion-delegation", "", "", target, "", f.at.Add(time.Hour), completionDelegationFaults{}); code == 0 {
				t.Fatal("actual created self accepted")
			}
			issued := delegationIssue(t, f)
			t.Setenv("BB_THREAD_ID", "thr_delegate")
			prep := delegationPrepare(t, f, issued.Delegation)
			st.NewThreads["alternative"] = state.CreatedThread{CreatedAt: f.at}
			if err := state.Save(f.entry.StateDir, st); err != nil {
				t.Fatal(err)
			}
			before := resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))
			if _, code := delegationExecute(f, "apply-completion-renewal", prep.Ticket, prep.ReviewDigest, issued.Delegation, completionDelegationFaults{}); code == 0 || !bytes.Equal(before, resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))) {
				t.Fatal("unknown target applied")
			}
		})
	}
}
func TestClientCompletionDelegationCrashProcess(t *testing.T) {
	type call struct {
		Directory, ID, Path, Ticket, Expect, Delegation string
		At                                              time.Time
	}
	if raw := os.Getenv("LOOPTENDER_TEST_DELEGATION_CRASH"); raw != "" {
		var c call
		if json.Unmarshal([]byte(raw), &c) != nil {
			os.Exit(91)
		}
		completionRenewalV2(context.Background(), c.Directory, c.ID, "apply-completion-renewal", c.Path, c.Ticket, c.Expect, c.Delegation, false, func() time.Time { return c.At }, completionDelegationFaults{AfterConsume: func() error { os.Exit(0); return nil }})
		os.Exit(92)
	}
	f := delegationFixture(t)
	issued := delegationIssue(t, f)
	t.Setenv("BB_THREAD_ID", "thr_delegate")
	prep := delegationPrepare(t, f, issued.Delegation)
	before := resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))
	raw, _ := json.Marshal(call{f.dir, f.entry.ID, f.request, prep.Ticket, prep.ReviewDigest, issued.Delegation, f.at})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestClientCompletionDelegationCrashProcess$")
	cmd.Env = append(os.Environ(), "LOOPTENDER_TEST_DELEGATION_CRASH="+string(raw))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if delegationSlot(t, f).v2.Status != "consumed_unconfirmed" || !bytes.Equal(before, resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))) {
		t.Fatal("crash fence lost")
	}
	if _, code := delegationExecute(f, "apply-completion-renewal", prep.Ticket, prep.ReviewDigest, issued.Delegation, completionDelegationFaults{}); code == 0 {
		t.Fatal("restart replay")
	}
}

func TestClientCompletionDelegationSlotByteBoundary(t *testing.T) {
	f := delegationFixture(t)
	delegationIssue(t, f)
	path := filepath.Join(f.entry.StateDir, renewalTicketFile)
	raw := resumeBytes(t, path)
	ctl := resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))
	exact := append(append([]byte{}, raw...), bytes.Repeat([]byte(" "), completionSlotLimit-len(raw))...)
	resumeWrite(t, path, exact)
	if _, err := readCompletionSlot(f.entry.StateDir); err != nil {
		t.Fatal("exact byte cap refused", err)
	}
	tooLarge := append(exact, ' ')
	resumeWrite(t, path, tooLarge)
	if _, err := readCompletionSlot(f.entry.StateDir); err == nil {
		t.Fatal("overflow admitted")
	}
	if !bytes.Equal(tooLarge, resumeBytes(t, path)) || !bytes.Equal(ctl, resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))) {
		t.Fatal("oversize changed input/control")
	}
}
func TestClientCompletionDelegationSupervisorDirectoryReplacement(t *testing.T) {
	f := delegationFixture(t)
	issued := delegationIssue(t, f)
	other := filepath.Join(t.TempDir(), "other")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BB_THREAD_ID", "thr_delegate")
	t.Setenv("LOOPTENDER_SUPERVISED_LOOP", other)
	prep := delegationPrepare(t, f, issued.Delegation)
	if err := os.Rename(other, other+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	before := resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))
	if _, code := delegationExecute(f, "apply-completion-renewal", prep.Ticket, prep.ReviewDigest, issued.Delegation, completionDelegationFaults{}); code == 0 || !bytes.Equal(before, resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))) {
		t.Fatal("replaced origin admitted")
	}
}

func TestClientCompletionDelegationRequestUTF8(t *testing.T) {
	f := delegationFixture(t)
	raw := resumeBytes(t, f.request)
	raw = bytes.Replace(raw, []byte("PRIVATE"), []byte{0xff}, 1)
	resumeWrite(t, f.request, raw)
	before := resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))
	if _, code := delegationCall(f, "review-completion-delegation", "", "", "thr_delegate", "", f.at.Add(time.Hour), completionDelegationFaults{}); code == 0 {
		t.Fatal("invalid UTF-8 request accepted")
	}
	if !bytes.Equal(raw, resumeBytes(t, f.request)) || !bytes.Equal(before, resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))) {
		t.Fatal("refusal changed inputs")
	}
}

func TestClientCompletionDelegationKnownUnpublishedConsumption(t *testing.T) {
	f := delegationFixture(t)
	issued := delegationIssue(t, f)
	t.Setenv("BB_THREAD_ID", "thr_delegate")
	prep := delegationPrepare(t, f, issued.Delegation)
	slot := delegationSlot(t, f)
	before := resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))
	r, code := delegationExecute(f, "apply-completion-renewal", prep.Ticket, prep.ReviewDigest, issued.Delegation, completionDelegationFaults{SaveSlot: func(string, string, completionSlot) error { return errCompletionUnpublished }})
	if code == 0 || r.Outcome != "refused" || r.ControlSave != "not_attempted" || delegationSlot(t, f).digest != slot.digest || !bytes.Equal(before, resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))) {
		t.Fatal("known refusal became uncertain/effective", code, r)
	}
	// A separate deliberate preparation may refresh an unchanged, known-unused
	// operation. This is not recovery of an unknown or consumed operation.
	refreshed := delegationPrepare(t, f, issued.Delegation)
	if refreshed.Ticket == prep.Ticket {
		t.Fatal("ticket not refreshed")
	}
}

func TestClientCompletionDelegationInterruptedSuccessorReview(t *testing.T) {
	for _, applied := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancelled", true: "applied"}[applied], func(t *testing.T) {
			f := delegationFixture(t)
			issued := delegationIssue(t, f)
			if applied {
				t.Setenv("BB_THREAD_ID", "thr_delegate")
				prep := delegationPrepare(t, f, issued.Delegation)
				if _, code := delegationExecute(f, "apply-completion-renewal", prep.Ticket, prep.ReviewDigest, issued.Delegation, completionDelegationFaults{}); code != 0 {
					t.Fatal("apply")
				}
				delegationExternal(t)
				f.update(t, func(c *control.File) { c.Completed = true })
			} else {
				delegationCancel(t, f)
			}
			path := filepath.Join(f.entry.StateDir, renewalTicketFile)
			before := resumeBytes(t, path)
			_, code := delegationCall(f, "review-completion-delegation", "", "", "thr_delegate", "", f.at.Add(time.Hour), completionDelegationFaults{BeforePublish: func() error { return errors.New("abandoned successor review") }})
			if code == 0 || !bytes.Equal(before, resumeBytes(t, path)) {
				t.Fatal("terminal predecessor erased")
			}
		})
	}
}
func TestClientCompletionDelegationDirectCancellation(t *testing.T) {
	f := delegationFixture(t)
	delegationIssue(t, f)
	delegationCancel(t, f)
	first := delegationPrepare(t, f, "")
	old := delegationSlot(t, f)
	f.at = f.at.Add(10 * time.Minute)
	delegationCancel(t, f)
	cancelled := delegationSlot(t, f)
	if cancelled.v2.Status != "cancelled_before_consumption" || cancelled.v2.Serial != old.v2.Serial {
		t.Fatal("direct cancellation lost operation")
	}
	next := delegationPrepare(t, f, "")
	current := delegationSlot(t, f)
	if current.v2.Serial != old.v2.Serial+1 || current.v2.ID == old.v2.ID || current.v2.Previous.ID != old.v2.ID {
		t.Fatal("direct successor")
	}
	before := resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))
	if _, code := delegationExecute(f, "apply-completion-renewal", first.Ticket, first.ReviewDigest, "", completionDelegationFaults{}); code == 0 || !bytes.Equal(before, resumeBytes(t, filepath.Join(f.entry.StateDir, control.FileName))) {
		t.Fatal("abandoned direct ticket replay")
	}
	if _, code := delegationExecute(f, "apply-completion-renewal", next.Ticket, next.ReviewDigest, "", completionDelegationFaults{}); code != 0 {
		t.Fatal("direct successor refused")
	}
}
