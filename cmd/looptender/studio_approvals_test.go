package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

type studioFakePresence struct {
	available bool
	ok        bool
	asked     *atomic.Int32
}

func (f studioFakePresence) Available() error {
	if f.available {
		return nil
	}
	return errNoPresence
}

func (f studioFakePresence) Ask(_ context.Context, req presenceRequest) (presenceReply, error) {
	if f.asked != nil {
		f.asked.Add(1)
	}
	if !f.available {
		return presenceReply{}, errNoPresence
	}
	outcome := "cancelled"
	if f.ok {
		outcome = presenceConfirmed
	}
	return signedPresenceReply(req, req.Digest, outcome), nil
}

func studioApprovalsAsPerson(t *testing.T) {
	t.Helper()
	for _, name := range completionMarkers {
		t.Setenv(name, "unset-by-test")
		_ = os.Unsetenv(name)
	}
}

func studioApprovalsNewLoop(t *testing.T, regDir, name string) (cfgPath, runtimeDir, key string) {
	t.Helper()
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "runtime")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	runtimeDir, err := filepath.EvalSymlinks(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	workDir := filepath.Join(dir, "work")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath = filepath.Join(dir, config.FileName)
	yamlText := "version: 1\nloop:\n  name: " + name + "\n  adapter: antigravity\n  state_dir: " + runtimeDir + "\n  prompt: \"Continue the loop.\"\n  antigravity:\n    workdir: " + workDir + "\n"
	if err := os.WriteFile(cfgPath, []byte(yamlText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(runtimeDir, control.File{Enabled: false, Paused: true}); err != nil {
		t.Fatal(err)
	}
	entry, err := registry.Add(regDir, name, cfgPath, runtimeDir)
	if err != nil {
		t.Fatal(err)
	}
	return cfgPath, runtimeDir, dockKey(entry.ID)
}

func studioFileLocalEnroll(t *testing.T, cfgPath string, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	full := append([]string{"enroll", "-c", cfgPath, "--request"}, args...)
	code := localCommand(env{ctx: context.Background(), stdout: &stdout, stderr: &stderr}, full)
	if code != exitOK {
		t.Fatalf("local enroll %v failed (%d): %s %s", full, code, stdout.String(), stderr.String())
	}
	for _, line := range strings.Split(stdout.String(), "\n") {
		if _, after, ok := strings.Cut(line, "Digest: "); ok {
			return strings.TrimSpace(after)
		}
		if _, after, ok := strings.Cut(line, "--approve "); ok {
			return strings.TrimSpace(after)
		}
	}
	t.Fatalf("no digest in local enroll output: %s", stdout.String())
	return ""
}

func newStudioApprovalsWorld(t *testing.T, allowChanges, personSession bool, presence PresenceVerifier) (studioWorld, *dockReader, string) {
	t.Helper()
	w, d := newStudioWorld(t, "")
	studioApprovalsAsPerson(t)
	panelDir := filepath.Join(t.TempDir(), "panel")
	if err := os.MkdirAll(panelDir, 0o700); err != nil {
		t.Fatal(err)
	}
	d.panelDir = panelDir
	w.h.changes.controlsOnly = !allowChanges
	w.h.changes.presence = presence
	sess, err := w.h.state.newSessionFor(personSession)
	if err != nil {
		t.Fatal(err)
	}
	w.session = sess
	return w, d, w.h.changes.prepareValue(sess)
}

func studioPostApproval(t *testing.T, w studioWorld, step, form string, payload any) (int, panelChangeReply, string) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	rec := w.request(http.MethodPost, studioApprovalsPrefix+step, string(raw), func(r *http.Request) {
		if form != "" {
			r.Header.Set(panelFormHeader, form)
		}
	})
	var reply panelChangeReply
	_ = json.Unmarshal(rec.Body.Bytes(), &reply)
	return rec.Code, reply, rec.Body.String()
}

func TestStudioApprovalsSnapshotProjectionAndRedaction(t *testing.T) {
	now := dockNow
	exp := now.Add(time.Hour)
	digest := strings.Repeat("a", 64)
	r := dockReport{
		ReadAt:   now,
		Complete: true,
		NeedsYou: []dockNeed{{Kind: "waiting", Waiting: "asked", By: "agent", Key: "l000000000001", Loop: "Example API", Reason: "Its own thread asked for a person", Since: &now}},
		Loops: []dockLoop{
			{Key: "l000000000001", Name: "example-api", State: "waiting_for_you", Phrase: "Waiting for you", Can: []string{"resume", "stop"}},
		},
		HandoffRequests: []dockHandoffRequest{
			{
				ID:             "hreq_example01",
				Kind:           handoffKindContinue,
				Predecessor:    "Example API",
				PredecessorKey: "l000000000001",
				TargetLoop:     "example-api-next",
				TargetProvider: "claude-code",
				TargetThread:   "thr_secret_should_not_appear",
				RequestedBy:    "thr_secret_requester",
				CreatedAt:      now,
				ExpiresAt:      exp,
				Digest:         digest,
				Summary:        "Continue Example API in new loop example-api-next (claude-code).",
				ActionNote:     "Approving creates the new loop switched off.",
			},
		},
		LocalEnrollRequests: []dockLocalEnrollRequest{
			{Key: "l000000000001", Loop: "example-api", Action: control.LocalEnroll, Principal: "example-coordinator", Digest: digest, RequestedAt: now, Grants: true},
			{Key: "l000000000001", Loop: "example-api", Action: control.LocalWithdraw, Digest: strings.Repeat("b", 64), RequestedAt: now, Grants: false},
		},
	}

	snap := buildStudioSnapshot(r, "v0.5.0")
	if snap.Summary.NeedsYou != 4 || len(snap.NeedsYou) != 4 {
		t.Fatalf("expected 4 needsYou items (1 loop hold + 1 handoff + 2 local claims), got summary=%d len=%d", snap.Summary.NeedsYou, len(snap.NeedsYou))
	}
	if snap.NeedsYou[1].Kind != "handoff_approval" || snap.NeedsYou[1].ApprovalID != "hreq_example01" || snap.NeedsYou[1].Grants || snap.NeedsYou[1].RequiresPresence {
		t.Fatalf("handoff need mismatch: %+v", snap.NeedsYou[1])
	}
	if snap.NeedsYou[2].Kind != "local_claim_approval" || snap.NeedsYou[2].ApprovalAction != control.LocalEnroll || !snap.NeedsYou[2].Grants || !snap.NeedsYou[2].RequiresPresence {
		t.Fatalf("enroll need mismatch: %+v", snap.NeedsYou[2])
	}
	if snap.NeedsYou[3].Kind != "local_claim_approval" || snap.NeedsYou[3].ApprovalAction != control.LocalWithdraw || snap.NeedsYou[3].Grants || snap.NeedsYou[3].RequiresPresence {
		t.Fatalf("withdraw need mismatch: %+v", snap.NeedsYou[3])
	}
	raw, _ := json.Marshal(snap)
	for _, secret := range []string{"thr_secret_should_not_appear", "thr_secret_requester"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("snapshot leaked %q: %s", secret, raw)
		}
	}
}

func TestStudioApprovalsGetEndpointAndMethodGuards(t *testing.T) {
	w, d, form := newStudioApprovalsWorld(t, true, true, noPresence{why: errors.New("helper missing")})
	cfgPath, _, key := studioApprovalsNewLoop(t, d.directory, "example-coord")
	digest := studioFileLocalEnroll(t, cfgPath, "--principal", "example-coord", "--enrollment-ref", "example:ref-1")

	rec := w.request(http.MethodGet, studioApprovalsPath, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET approvals: %d %s", rec.Code, rec.Body.String())
	}
	var doc studioApprovalsDocument
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != 2 || !doc.CanApprove || doc.CanGrant || doc.PresenceAvailable || doc.PresenceReason == "" {
		t.Fatalf("unexpected approvals doc without presence: %+v", doc)
	}
	if len(doc.Items) != 1 || doc.Items[0].Kind != studioApprovalKindLocalClaim || doc.Items[0].Subkind != control.LocalEnroll || doc.Items[0].Key != key || doc.Items[0].Digest != digest || !doc.Items[0].Grants || !doc.Items[0].RequiresPresence {
		t.Fatalf("unexpected approval items: %+v", doc.Items)
	}

	w.h.changes.presence = studioFakePresence{available: true, ok: true}
	recInfo := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if err := json.Unmarshal(recInfo.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if !info.Person || !info.Presence {
		t.Fatalf("expected person=true presence=true in info, got %+v", info)
	}
	rec2 := w.request(http.MethodGet, studioApprovalsPath, "", nil)
	var doc2 studioApprovalsDocument
	if err := json.Unmarshal(rec2.Body.Bytes(), &doc2); err != nil {
		t.Fatal(err)
	}
	if !doc2.CanApprove || !doc2.CanGrant || !doc2.PresenceAvailable || doc2.PresenceReason != "" {
		t.Fatalf("unexpected approvals doc with presence: %+v", doc2)
	}

	recPost := w.request(http.MethodPost, studioApprovalsPath, `{}`, func(r *http.Request) {
		r.Header.Set(panelFormHeader, form)
	})
	if recPost.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST api/v2/approvals expected 405, got %d", recPost.Code)
	}
}

func TestStudioApprovalsLocalClaimLifecycleWithPresence(t *testing.T) {
	var asked atomic.Int32
	w, d, form := newStudioApprovalsWorld(t, true, true, noPresence{})
	cfgPath, runtimeDir, key := studioApprovalsNewLoop(t, d.directory, "example-claim")
	digest := studioFileLocalEnroll(t, cfgPath, "--principal", "example-claim", "--enrollment-ref", "example:ref-1")

	code, prep, _ := studioPostApproval(t, w, "prepare", form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: digest,
	})
	if code != http.StatusOK || prep.SchemaVersion != 2 || prep.Preview != nil || prep.Result == nil || prep.Result.Outcome != "refused" || !strings.Contains(prep.Result.Text, "not installed") {
		t.Fatalf("grant prepare without presence must fail closed: code=%d reply=%+v", code, prep)
	}
	if asked.Load() != 0 {
		t.Fatalf("expected 0 presence calls when unavailable, got %d", asked.Load())
	}

	w.h.changes.presence = studioFakePresence{available: true, ok: false, asked: &asked}
	code, prep, _ = studioPostApproval(t, w, "prepare", form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: digest,
	})
	if code != http.StatusOK || prep.Preview == nil || prep.Preview.Form == "" {
		t.Fatalf("prepare enroll failed: code=%d reply=%+v", code, prep)
	}
	code, conf, _ := studioPostApproval(t, w, "confirm", prep.Preview.Form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: digest,
	})
	if code != http.StatusOK || conf.Result == nil || conf.Result.Outcome != "refused" || asked.Load() != 1 {
		t.Fatalf("declined presence must refuse: code=%d reply=%+v asked=%d", code, conf, asked.Load())
	}
	if raw, _ := os.ReadFile(filepath.Join(runtimeDir, control.FileName)); func() bool { _, err := control.DecodeLocalControl(raw); return err == nil }() {
		t.Fatal("control record modified after declined presence")
	}

	w.h.changes.presence = studioFakePresence{available: true, ok: true, asked: &asked}
	_, prep, _ = studioPostApproval(t, w, "prepare", form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: digest,
	})
	w.h.changes.presence = noPresence{}
	_, conf, _ = studioPostApproval(t, w, "confirm", prep.Preview.Form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: digest,
	})
	if conf.Result == nil || conf.Result.Outcome != "refused" || !strings.Contains(conf.Result.Text, "not installed") {
		t.Fatalf("confirm after presence disappeared must fail closed: %+v", conf)
	}
	if runtime.GOOS == "windows" {
		t.Skip("documented in docs/operations.md: local claim enrollment is for macOS and Linux")
	}

	w.h.changes.presence = studioFakePresence{available: true, ok: true, asked: &asked}
	_, prep, _ = studioPostApproval(t, w, "prepare", form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: digest,
	})
	_, conf, _ = studioPostApproval(t, w, "confirm", prep.Preview.Form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: digest,
	})
	if conf.SchemaVersion != 2 || conf.Result == nil || conf.Result.Outcome != "done" || asked.Load() != 2 {
		t.Fatalf("confirmed enroll failed: reply=%+v asked=%d", conf, asked.Load())
	}
	raw, err := os.ReadFile(filepath.Join(runtimeDir, control.FileName))
	if err != nil {
		t.Fatal(err)
	}
	lc, err := control.DecodeLocalControl(raw)
	if err != nil || lc.Owner.Generation != 1 {
		t.Fatalf("expected enrolled generation 1, got %+v err=%v", lc, err)
	}

	advDigest := studioFileLocalEnroll(t, cfgPath, "--advance")
	_, prep, _ = studioPostApproval(t, w, "prepare", form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: advDigest,
	})
	_, conf, _ = studioPostApproval(t, w, "confirm", prep.Preview.Form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: advDigest,
	})
	if conf.Result == nil || conf.Result.Outcome != "done" || asked.Load() != 3 {
		t.Fatalf("confirmed advance failed: reply=%+v asked=%d", conf, asked.Load())
	}

	reenrollDigest := studioFileLocalEnroll(t, cfgPath, "--reenroll", "--principal", "example-claim-2", "--enrollment-ref", "example:ref-2")
	_, prep, _ = studioPostApproval(t, w, "prepare", form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: reenrollDigest,
	})
	_, conf, _ = studioPostApproval(t, w, "confirm", prep.Preview.Form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: reenrollDigest,
	})
	if conf.Result == nil || conf.Result.Outcome != "done" || asked.Load() != 4 {
		t.Fatalf("confirmed reenroll failed: reply=%+v asked=%d", conf, asked.Load())
	}

	w.h.changes.presence = studioFakePresence{available: false, ok: false, asked: &asked}
	wdDigest := studioFileLocalEnroll(t, cfgPath, "--withdraw")
	_, prep, _ = studioPostApproval(t, w, "prepare", form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: wdDigest,
	})
	if prep.Preview == nil || prep.Preview.Form == "" {
		t.Fatalf("withdraw prepare must succeed without presence: %+v", prep)
	}
	_, conf, _ = studioPostApproval(t, w, "confirm", prep.Preview.Form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: wdDigest,
	})
	if conf.Result == nil || conf.Result.Outcome != "done" || asked.Load() != 4 {
		t.Fatalf("withdraw must succeed without calling presence: reply=%+v asked=%d", conf, asked.Load())
	}

	rejDigest := studioFileLocalEnroll(t, cfgPath, "--principal", "example-reject", "--enrollment-ref", "example:ref-3")
	_, prep, _ = studioPostApproval(t, w, "prepare", form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffReject,
		Key:    key,
		Digest: rejDigest,
	})
	if prep.Preview == nil || prep.Preview.Form == "" {
		t.Fatalf("reject prepare must succeed without presence: %+v", prep)
	}
	_, conf, _ = studioPostApproval(t, w, "confirm", prep.Preview.Form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffReject,
		Key:    key,
		Digest: rejDigest,
	})
	if conf.Result == nil || conf.Result.Outcome != "done" || asked.Load() != 4 {
		t.Fatalf("reject must succeed without calling presence: reply=%+v asked=%d", conf, asked.Load())
	}
}

func TestStudioApprovalsHandoffApproveAndRejectNeverCallPresence(t *testing.T) {
	var asked atomic.Int32
	w, d, form := newStudioApprovalsWorld(t, true, true, studioFakePresence{available: false, ok: false, asked: &asked})
	cfgPath, runtimeDir, _ := studioApprovalsNewLoop(t, d.directory, "example-handoff")
	ctl, err := control.Load(runtimeDir)
	if err != nil {
		t.Fatal(err)
	}
	clientsDir := panelClientsDir(d.panelDir)

	reqRej := handoffRequest{
		ID:        "hreq_" + strings.Repeat("1", 32),
		Kind:      handoffKindArchive,
		Status:    handoffStatusPending,
		CreatedAt: dockNow,
		ExpiresAt: dockNow.Add(time.Hour),
		Predecessor: handoffPredecessor{
			Loop:          "example-handoff",
			ConfigPath:    cfgPath,
			StateDir:      runtimeDir,
			ControlDigest: controlDigest(ctl),
		},
		Archive: &handoffArchiveSpec{Note: "reject me"},
	}
	reqRej.Digest = reqRej.ComputeDigest()
	if err := addPendingHandoffRequest(clientsDir, reqRej, dockNow); err != nil {
		t.Fatal(err)
	}

	_, badDigest, _ := studioPostApproval(t, w, "prepare", form, studioApprovalRequest{
		Kind:   studioApprovalKindHandoff,
		Action: panelHandoffReject,
		ID:     reqRej.ID,
		Digest: strings.Repeat("0", 64),
	})
	if badDigest.Preview != nil || badDigest.Result == nil || badDigest.Result.Outcome != "refused" {
		t.Fatalf("mismatched handoff digest must be refused: %+v", badDigest)
	}

	_, prep, _ := studioPostApproval(t, w, "prepare", form, studioApprovalRequest{
		Kind:   studioApprovalKindHandoff,
		Action: panelHandoffReject,
		ID:     reqRej.ID,
		Digest: reqRej.Digest,
	})
	if prep.Preview == nil || prep.Preview.Form == "" {
		t.Fatalf("handoff reject prepare failed: %+v", prep)
	}
	_, conf, _ := studioPostApproval(t, w, "confirm", prep.Preview.Form, studioApprovalRequest{
		Kind:   studioApprovalKindHandoff,
		Action: panelHandoffReject,
		ID:     reqRej.ID,
	})
	if conf.Result == nil || conf.Result.Outcome != "done" || asked.Load() != 0 {
		t.Fatalf("handoff reject failed: reply=%+v asked=%d", conf, asked.Load())
	}

	reqApp := handoffRequest{
		ID:        "hreq_" + strings.Repeat("2", 32),
		Kind:      handoffKindArchive,
		Status:    handoffStatusPending,
		CreatedAt: dockNow,
		ExpiresAt: dockNow.Add(time.Hour),
		Predecessor: handoffPredecessor{
			Loop:          "example-handoff",
			ConfigPath:    cfgPath,
			StateDir:      runtimeDir,
			ControlDigest: controlDigest(ctl),
		},
		Archive: &handoffArchiveSpec{Note: "archive via studio"},
	}
	reqApp.Digest = reqApp.ComputeDigest()
	if err := addPendingHandoffRequest(clientsDir, reqApp, dockNow); err != nil {
		t.Fatal(err)
	}
	_, prep, _ = studioPostApproval(t, w, "prepare", form, studioApprovalRequest{
		Kind:   studioApprovalKindHandoff,
		Action: panelHandoffApprove,
		ID:     reqApp.ID,
	})
	if prep.Preview == nil || prep.Preview.Form == "" {
		t.Fatalf("handoff approve prepare failed: %+v", prep)
	}
	_, conf, _ = studioPostApproval(t, w, "confirm", prep.Preview.Form, studioApprovalRequest{
		Kind:   studioApprovalKindHandoff,
		Action: panelHandoffApprove,
		ID:     reqApp.ID,
	})
	if conf.Result == nil || conf.Result.Outcome != "done" || asked.Load() != 0 {
		t.Fatalf("handoff approve failed: reply=%+v asked=%d", conf, asked.Load())
	}
	arch, err := control.LoadArchive(runtimeDir)
	if err != nil || arch == nil {
		t.Fatalf("expected loop archived after handoff approval, arch=%+v err=%v", arch, err)
	}
}

func TestStudioApprovalsTokenBindingAndBadRequests(t *testing.T) {
	w, d, form := newStudioApprovalsWorld(t, true, true, studioFakePresence{available: true, ok: true})
	cfgPath, _, key := studioApprovalsNewLoop(t, d.directory, "example-bind")
	digest := studioFileLocalEnroll(t, cfgPath, "--principal", "example-bind", "--enrollment-ref", "example:ref-bind")

	for _, bad := range []string{
		`{}`,
		`{"kind":"local_claim","action":"approve","key":"` + key + `","digest":"` + digest + `","extra":1}`,
		`{"kind":"unknown","action":"approve","key":"` + key + `","digest":"` + digest + `"}`,
		`{"kind":"local_claim","action":"pause","key":"` + key + `","digest":"` + digest + `"}`,
		`{"kind":"local_claim","action":"approve","key":"bad","digest":"` + digest + `"}`,
		`{"kind":"handoff","action":"approve","id":"bad id"}`,
	} {
		rec := w.request(http.MethodPost, studioApprovalsPrefix+"prepare", bad, func(r *http.Request) {
			r.Header.Set(panelFormHeader, form)
		})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("bad body %s expected 400, got %d", bad, rec.Code)
		}
	}

	code, _, _ := studioPostApproval(t, w, "prepare", "forged-csrf", studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: digest,
	})
	if code != http.StatusForbidden {
		t.Fatalf("forged CSRF expected 403, got %d", code)
	}

	_, prep, _ := studioPostApproval(t, w, "prepare", form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffReject,
		Key:    key,
		Digest: digest,
	})
	if prep.Preview == nil {
		t.Fatalf("prepare reject failed: %+v", prep)
	}

	_, wrongAction, _ := studioPostApproval(t, w, "confirm", prep.Preview.Form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    key,
		Digest: digest,
	})
	if wrongAction.Result == nil || wrongAction.Result.Outcome != "review_again" {
		t.Fatalf("mismatched action token must return review_again: %+v", wrongAction)
	}

	_, replay, _ := studioPostApproval(t, w, "confirm", prep.Preview.Form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffReject,
		Key:    key,
		Digest: digest,
	})
	if replay.Result == nil || replay.Result.Outcome != "review_again" {
		t.Fatalf("spent token replay must return review_again: %+v", replay)
	}

	_, prep2, _ := studioPostApproval(t, w, "prepare", form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffReject,
		Key:    key,
		Digest: digest,
	})
	otherSess, _ := w.h.state.newSessionFor(true)
	wOther := w
	wOther.session = otherSess
	_, crossSess, _ := studioPostApproval(t, wOther, "confirm", prep2.Preview.Form, studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffReject,
		Key:    key,
		Digest: digest,
	})
	if crossSess.Result == nil || crossSess.Result.Outcome != "review_again" {
		t.Fatalf("cross-session token must return review_again: %+v", crossSess)
	}
}

func TestStudioApprovalsStrict403Guards(t *testing.T) {
	payload := studioApprovalRequest{
		Kind:   studioApprovalKindLocalClaim,
		Action: panelHandoffApprove,
		Key:    "l000000000001",
		Digest: strings.Repeat("a", 64),
	}

	t.Run("read-only", func(t *testing.T) {
		w, _, form := newStudioApprovalsWorld(t, true, true, studioFakePresence{available: true, ok: true})
		w.h.changes = nil
		for _, step := range []string{"prepare", "confirm"} {
			code, _, _ := studioPostApproval(t, w, step, form, payload)
			if code != http.StatusForbidden {
				t.Fatalf("read-only %s expected 403, got %d", step, code)
			}
		}
	})

	t.Run("controls-only", func(t *testing.T) {
		w, _, form := newStudioApprovalsWorld(t, false, true, studioFakePresence{available: true, ok: true})
		for _, step := range []string{"prepare", "confirm"} {
			code, _, _ := studioPostApproval(t, w, step, form, payload)
			if code != http.StatusForbidden {
				t.Fatalf("controls-only %s expected 403, got %d", step, code)
			}
		}
	})

	t.Run("non-person-session", func(t *testing.T) {
		w, _, form := newStudioApprovalsWorld(t, true, false, studioFakePresence{available: true, ok: true})
		for _, step := range []string{"prepare", "confirm"} {
			code, _, _ := studioPostApproval(t, w, step, form, payload)
			if code != http.StatusForbidden {
				t.Fatalf("non-person session %s expected 403, got %d", step, code)
			}
		}
	})

	t.Run("bb-thread-caller", func(t *testing.T) {
		w, _, form := newStudioApprovalsWorld(t, true, true, studioFakePresence{available: true, ok: true})
		w.h.changes.caller = "thr_example_agent"
		for _, step := range []string{"prepare", "confirm"} {
			code, _, _ := studioPostApproval(t, w, step, form, payload)
			if code != http.StatusForbidden {
				t.Fatalf("BB caller %s expected 403, got %d", step, code)
			}
		}
	})

	t.Run("supervised-loop", func(t *testing.T) {
		w, _, form := newStudioApprovalsWorld(t, true, true, studioFakePresence{available: true, ok: true})
		w.h.changes.supervised = true
		for _, step := range []string{"prepare", "confirm"} {
			code, _, _ := studioPostApproval(t, w, step, form, payload)
			if code != http.StatusForbidden {
				t.Fatalf("supervised %s expected 403, got %d", step, code)
			}
		}
	})

	t.Run("studio-dir", func(t *testing.T) {
		w, _, form := newStudioApprovalsWorld(t, true, true, studioFakePresence{available: true, ok: true})
		w.h.state.filesServed = true
		for _, step := range []string{"prepare", "confirm"} {
			code, _, _ := studioPostApproval(t, w, step, form, payload)
			if code != http.StatusForbidden {
				t.Fatalf("studio-dir %s expected 403, got %d", step, code)
			}
		}
	})

	t.Run("remote-server", func(t *testing.T) {
		h := newRemoteHarness(t)
		h.pairAndSignIn()
		wGet := h.do(http.MethodGet, "/api/v2/approvals", nil, nil)
		if wGet.Code != http.StatusForbidden {
			t.Fatalf("remote GET /api/v2/approvals expected 403, got %d %s", wGet.Code, wGet.Body.String())
		}
		for _, path := range []string{"/api/v2/approvals/prepare", "/api/v2/approvals/confirm"} {
			wPost := h.do(http.MethodPost, path, map[string]string{"kind": "local_claim", "action": "approve"}, nil)
			if wPost.Code != http.StatusForbidden {
				t.Fatalf("remote POST %s expected 403, got %d %s", path, wPost.Code, wPost.Body.String())
			}
		}
	})
}
