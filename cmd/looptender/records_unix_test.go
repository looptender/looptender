//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/recordsign"
)

func withRecordsStore(t *testing.T) recordsign.Store {
	t.Helper()
	s := recordsign.Store{Dir: filepath.Join(t.TempDir(), "records-key")}
	old, oldRandom, oldChain := recordsStore, recordsRandom, recordsChain
	recordsStore = func() (recordsign.Store, error) { return s, nil }
	recordsRandom = bytes.NewReader(bytes.Repeat([]byte{9}, 64))
	t.Cleanup(func() { recordsStore, recordsRandom, recordsChain = old, oldRandom, oldChain })
	return s
}

func signRecordsRun(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), append([]string{"records"}, args...), &out, &errb)
	return code, out.String(), errb.String()
}

func TestKeyCreationIsRefusedOutsideAPersonsTerminal(t *testing.T) {
	s := withRecordsStore(t)
	for _, marker := range completionMarkers {
		for _, value := range []string{"thr_example", ""} {
			asPerson(t)
			withReviewLevelChain(t, false)
			recordsChain = reviewLevelChain
			t.Setenv(marker, value)
			code, out, errs := signRecordsRun("key", "create", "--yes")
			if code != exitFailed || !strings.Contains(errs, "refused") || out != "" {
				t.Fatalf("%s=%q: %d %q %q", marker, value, code, out, errs)
			}
			if _, err := s.ReadPublic(); err != recordsign.ErrNoKey {
				t.Fatalf("%s=%q: a key was written", marker, value)
			}
			if _, err := os.Lstat(s.Dir); !os.IsNotExist(err) {
				t.Fatalf("%s=%q: the key folder was made", marker, value)
			}
		}
	}
	asPerson(t)
	withReviewLevelChain(t, true)
	recordsChain = reviewLevelChain
	if code, _, errs := signRecordsRun("key", "create", "--yes"); code != exitFailed || !strings.Contains(errs, "refused") {
		t.Fatalf("an agent among the parent processes: %d %s", code, errs)
	}
	recordsChain = fakeProcs{}
	if code, _, _ := signRecordsRun("key", "create", "--yes"); code != exitFailed {
		t.Fatal("an unreadable process chain counted as a person")
	}
	if _, err := s.ReadPublic(); err != recordsign.ErrNoKey {
		t.Fatal("a key was written")
	}
}

func TestAPersonCreatesShowsAndRetiresTheKey(t *testing.T) {
	s := withRecordsStore(t)
	asPerson(t)
	withReviewLevelChain(t, false)
	recordsChain = reviewLevelChain
	old := recordsAnswer
	t.Cleanup(func() { recordsAnswer = old })
	recordsAnswer = strings.NewReader("n\n")
	if code, out, _ := signRecordsRun("key", "create"); code != exitFailed || !strings.Contains(out, "nothing written") {
		t.Fatalf("declined: %d %s", code, out)
	}
	recordsAnswer = strings.NewReader("y\n")
	code, out, errs := signRecordsRun("key", "create")
	if code != exitOK {
		t.Fatalf("create: %d %s %s", code, out, errs)
	}
	secret, _ := os.ReadFile(filepath.Join(s.Dir, recordsign.SecretName))
	p, _ := s.ReadPublic()
	if !strings.Contains(out, "created key "+p.Fingerprint()) || strings.Contains(out, strings.TrimSpace(string(secret))) {
		t.Fatalf("create output: %s", out)
	}
	for _, word := range []string{"verified", "trusted", "secure"} {
		if strings.Contains(strings.ToLower(out), word) {
			t.Errorf("create says %q", word)
		}
	}
	if code, _, errs := signRecordsRun("key", "create", "--yes"); code != exitFailed || !strings.Contains(errs, "already has key") {
		t.Fatalf("second key: %d %s", code, errs)
	}
	t.Setenv("BB_THREAD_ID", "thr_example")
	code, shown, _ := signRecordsRun("key", "show", "--json")
	var v struct{ Key map[string]any }
	if code != exitOK || json.Unmarshal([]byte(shown), &v) != nil || v.Key["key"] != p.Fingerprint() || strings.Contains(shown, strings.TrimSpace(string(secret))) {
		t.Fatalf("show from an agent session: %d %s", code, shown)
	}
	if code, _, errs := signRecordsRun("key", "retire", "--yes"); code != exitFailed || !strings.Contains(errs, "refused") {
		t.Fatalf("retire from an agent session: %d %s", code, errs)
	}
	asPerson(t)
	if code, out, errs := signRecordsRun("key", "retire", "--yes"); code != exitOK || !strings.Contains(out, "retired key "+p.Fingerprint()) {
		t.Fatalf("retire: %d %s %s", code, out, errs)
	}
	if _, err := os.Lstat(filepath.Join(s.Dir, recordsign.SecretName)); !os.IsNotExist(err) {
		t.Fatal("retire left the secret")
	}
	if code, out, _ := signRecordsRun("key", "show"); code != exitOK || !strings.Contains(out, "no signing key") {
		t.Fatalf("show after retire: %d %s", code, out)
	}
}

func TestSigningIsTurnedOnOnlyByAPersonAndAnUnstampedBuildDoesNotSign(t *testing.T) {
	withRecordsStore(t)
	asPerson(t)
	withReviewLevelChain(t, false)
	recordsChain = reviewLevelChain
	if code, out, errs := signRecordsRun("key", "create", "--yes"); code != exitOK {
		t.Fatalf("create: %d %s %s", code, out, errs)
	}
	r := runRecordLane(t, func(r recordRig) {
		t.Setenv("LOOPTENDER_SUPERVISED_LOOP", "")
		if code, _, errs := signRecordsRun("signing", "-c", r.cfg, "on"); code != exitFailed || !strings.Contains(errs, "refused") {
			t.Fatalf("signing on from a supervised session: %d %s", code, errs)
		}
		if nativelane.SigningOn(r.stateDir) {
			t.Fatal("signing turned on")
		}
		asPerson(t)
		if code, out, errs := signRecordsRun("signing", "-c", r.cfg, "on"); code != exitOK || !strings.Contains(out, "on") {
			t.Fatalf("signing on: %d %s %s", code, out, errs)
		}
	})
	code, shown, _ := r.cli("lanes", "show", "-c", r.cfg, "docs")
	if code != exitOK || !strings.Contains(shown, "signature: none (this build has no commit stamped in it)") {
		t.Fatalf("show: %d %s", code, shown)
	}
	if code, _, errs := r.cli("lanes", "record", "-c", r.cfg, "docs", "--bundle"); code != exitFailed || !strings.Contains(errs, "no signed bundle") {
		t.Fatalf("bundle: %d %s", code, errs)
	}
	code, view, _ := r.cli("lanes", "show", "-c", r.cfg, "--json", "docs")
	var v struct {
		Record struct {
			Written   bool
			Signature struct {
				Signed bool
				Reason string
			}
		}
	}
	if code != exitOK || json.Unmarshal([]byte(view), &v) != nil || !v.Record.Written || v.Record.Signature.Signed || v.Record.Signature.Reason != nativelane.ReasonBuildNotStamped {
		t.Fatalf("json: %d %s", code, view)
	}
	for _, marker := range completionMarkers {
		t.Setenv(marker, "")
		if code, _, errs := signRecordsRun("signing", "-c", r.cfg, "off"); code != exitFailed || !strings.Contains(errs, "refused") {
			t.Fatalf("signing off with %s set: %d %s", marker, code, errs)
		}
		if !nativelane.SigningOn(r.stateDir) {
			t.Fatalf("signing turned off with %s set", marker)
		}
		asPerson(t)
	}
	if code, out, _ := signRecordsRun("signing", "-c", r.cfg, "off"); code != exitOK || !strings.Contains(out, ": off") {
		t.Fatalf("off: %d %s", code, out)
	}
}

func TestTheRecordHeaderNamesWhoseKeySigned(t *testing.T) {
	for origin, want := range map[string]string{
		nativelane.KeyThisDevice:    "signed by this device's key",
		nativelane.KeyRetiredDevice: "signed by a key this device retired",
		nativelane.KeyOther:         "signed by a key that is not this device's",
		nativelane.KeyNoDevice:      "signed; this device has no key to compare",
	} {
		if got := recordSignedHeader(nativelane.SignState{Signed: true, KeyOrigin: origin}); got != want {
			t.Errorf("%s: %q, want %q", origin, got, want)
		}
	}
	if got := recordSignedHeader(nativelane.SignState{KeyOrigin: nativelane.KeyThisDevice}); got != "unsigned" {
		t.Errorf("an unsigned record: %q", got)
	}
}
