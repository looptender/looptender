//go:build unix

package nativelane

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/recordsign"
)

func withDeviceKeys(t *testing.T, s recordsign.Store) {
	t.Helper()
	old := deviceKeys
	deviceKeys = func() (string, []string) {
		var cur string
		if p, err := s.ReadPublic(); err == nil {
			cur = p.KeySha256
		}
		var ret []string
		for _, p := range s.Retired() {
			ret = append(ret, p.KeySha256)
		}
		return cur, ret
	}
	t.Cleanup(func() { deviceKeys = old })
}

func withKeyStore(t *testing.T) recordsign.Store {
	t.Helper()
	s := recordsign.Store{Dir: filepath.Join(t.TempDir(), "records-key")}
	if _, err := s.Create(context.Background(), exampleObserved, bytes.NewReader(bytes.Repeat([]byte{9}, 32))); err != nil {
		t.Fatal(err)
	}
	withDeviceKeys(t, s)
	withKeyLoader(t, func(ctx context.Context) (*recordsign.Key, error) {
		k, _, err := s.Load(ctx)
		return k, err
	})
	return s
}

func withKeyLoader(t *testing.T, f func(context.Context) (*recordsign.Key, error)) *int {
	t.Helper()
	calls := 0
	old := recordKey
	recordKey = func(ctx context.Context) (*recordsign.Key, error) { calls++; return f(ctx) }
	t.Cleanup(func() { recordKey = old })
	return &calls
}

func withStampedBuild(t *testing.T, b Build) {
	t.Helper()
	old := recordBuild
	recordBuild = func() Build { return b }
	t.Cleanup(func() { recordBuild = old })
}

func signedFixture(t *testing.T) (string, Lane) {
	t.Helper()
	withDeviceKeys(t, recordsign.Store{Dir: filepath.Join(t.TempDir(), "no-key")})
	dir, l, sp, _ := recordFixture(t)
	writeLanes(t, dir, l)
	writeSpawn(t, dir, sp)
	withStampedBuild(t, exampleBuild)
	return dir, l
}

func recordFiles(t *testing.T, dir, id string) []string {
	t.Helper()
	entries, _ := os.ReadDir(RecordsDir(dir, id))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func TestSigningOffLeavesRecordsExactlyAsBefore(t *testing.T) {
	dir, _ := signedFixture(t)
	calls := withKeyLoader(t, func(context.Context) (*recordsign.Key, error) {
		t.Fatal("a key was read with signing off")
		return nil, nil
	})
	settleOnce(t, context.Background(), dir, true)
	if got := recordFiles(t, dir, "docs"); !reflect.DeepEqual(got, []string{RecordName, LocalRecordName, spawnFactsName}) {
		t.Fatalf("files %v", got)
	}
	if *calls != 0 || SignStatus(dir, "docs") != (SignState{}) {
		t.Fatalf("calls %d status %+v", *calls, SignStatus(dir, "docs"))
	}
}

func TestNoKeyMeansNoSignatureAndNoError(t *testing.T) {
	dir, _ := signedFixture(t)
	if err := SetSigning(dir, true, exampleObserved); err != nil {
		t.Fatal(err)
	}
	empty := recordsign.Store{Dir: filepath.Join(t.TempDir(), "records-key")}
	withKeyLoader(t, func(ctx context.Context) (*recordsign.Key, error) { k, _, err := empty.Load(ctx); return k, err })
	s := settleOnce(t, context.Background(), dir, true)
	if _, ok := s.Records["docs"]; !ok {
		t.Fatal("no record written")
	}
	if got := recordFiles(t, dir, "docs"); !reflect.DeepEqual(got, []string{RecordName, LocalRecordName, spawnFactsName}) {
		t.Fatalf("files %v", got)
	}
	if st := SignStatus(dir, "docs"); st.Signed || st.Reason != "" {
		t.Fatalf("status %+v", st)
	}
}

func TestASignedRecordNamesTheBytesKeptInMemory(t *testing.T) {
	dir, _ := signedFixture(t)
	SetSigning(dir, true, exampleObserved)
	store := withKeyStore(t)
	s := settleOnce(t, context.Background(), dir, true)
	mem := s.Records["docs"].Publishable
	bundle, err := ReadBundle(dir, "docs")
	if err != nil {
		t.Fatal(err)
	}
	c, err := recordsign.Check(bundle, mem)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := store.ReadPublic()
	if c.KeySha256 != p.KeySha256 || c.SubjectSha256 != hexSum(mem) {
		t.Fatalf("checked %+v", c)
	}
	if fi, _ := os.Stat(filepath.Join(RecordsDir(dir, "docs"), BundleName)); fi.Mode().Perm() != 0o400 {
		t.Fatalf("bundle mode %v", fi.Mode())
	}
	st := SignStatus(dir, "docs")
	if !st.Signed || st.Fingerprint != p.Fingerprint() || st.KeyOrigin != KeyThisDevice || !strings.Contains(DescribeSignState(st), "this device's key") {
		t.Fatalf("status %+v", st)
	}
	var b recordsign.Bundle
	json.Unmarshal(bundle, &b)
	payload, _ := base64.StdEncoding.DecodeString(b.Envelope.Payload)
	for _, private := range []string{"rocinante-personal", "Fictional report", "declaredBy", dir} {
		if strings.Contains(string(payload), private) || strings.Contains(string(bundle), private) {
			t.Errorf("the bundle carries %q", private)
		}
	}
	if !strings.Contains(string(payload), `"commit":"`+exampleTool+`"`) || !strings.Contains(string(payload), recordsign.SpecCommit) {
		t.Errorf("provenance missing: %s", payload)
	}
	if got := settleOnce(t, context.Background(), dir, true); len(got.Records) != 0 {
		t.Fatal("a later check wrote again")
	}
	again, _ := ReadBundle(dir, "docs")
	if !bytes.Equal(again, bundle) {
		t.Fatal("the bundle was rewritten")
	}
}

func TestAnUnstampedBuildDoesNotSign(t *testing.T) {
	for _, tc := range []struct {
		build  Build
		reason string
	}{
		{Build{Version: "dev", Reason: ReasonBuildNotStamped}, ReasonBuildNotStamped},
		{Build{Version: "dev", Reason: ReasonBuildModified}, ReasonBuildModified},
		{Build{Version: "dev", Commit: strings.Repeat("a", 64)}, SignBuildCommit},
	} {
		dir, _ := signedFixture(t)
		withStampedBuild(t, tc.build)
		SetSigning(dir, true, exampleObserved)
		calls := withKeyLoader(t, func(context.Context) (*recordsign.Key, error) { return nil, recordsign.ErrNoKey })
		settleOnce(t, context.Background(), dir, true)
		if _, err := ReadBundle(dir, "docs"); err == nil {
			t.Errorf("%s: signed", tc.reason)
		}
		if st := SignStatus(dir, "docs"); st.Reason != tc.reason || *calls != 0 {
			t.Errorf("%s: status %+v, key reads %d", tc.reason, st, *calls)
		}
	}
}

func TestAnUnreadableKeyIsReportedForEveryLaneAndReadOnce(t *testing.T) {
	dir, l, sp, _ := recordFixture(t)
	other := l
	other.ID = "tests"
	os.MkdirAll(OutDir(dir, "tests"), 0o700)
	writeLanes(t, dir, l, other)
	for _, id := range []string{"docs", "tests"} {
		d, _ := recordsDirFor(dir, id)
		b, _ := json.Marshal(sp)
		createRecordFile(d, spawnFactsName, b, 0o400)
	}
	withStampedBuild(t, exampleBuild)
	SetSigning(dir, true, exampleObserved)
	calls := withKeyLoader(t, func(context.Context) (*recordsign.Key, error) { return nil, recordsign.ErrKeyUnread })
	s := settleOnce(t, context.Background(), dir, true)
	if len(s.Records) != 2 {
		t.Fatalf("records %d", len(s.Records))
	}
	for _, id := range []string{"docs", "tests"} {
		if st := SignStatus(dir, id); st.Signed || st.Reason != SignKeyUnavailable {
			t.Errorf("%s: %+v", id, st)
		}
	}
	if *calls != 1 {
		t.Errorf("the key was read %d times in one check", *calls)
	}
}

func TestASigningFailureChangesNothingElse(t *testing.T) {
	run := func(on bool, loader func(context.Context) (*recordsign.Key, error)) (Summary, []byte) {
		dir, _ := signedFixture(t)
		SetSigning(dir, on, exampleObserved)
		withKeyLoader(t, loader)
		s := settleOnce(t, context.Background(), dir, true)
		lanes, _ := os.ReadFile(filepath.Join(Dir(dir), "lanes.json"))
		s.Records = nil
		return s, lanes
	}
	off, offLanes := run(false, func(context.Context) (*recordsign.Key, error) { return nil, nil })
	failing, failLanes := run(true, func(context.Context) (*recordsign.Key, error) { return nil, recordsign.ErrKeyMismatch })
	norm := func(s Summary) Summary {
		for i := range s.Unannounced {
			s.Unannounced[i].Worktree = ""
		}
		return s
	}
	if !reflect.DeepEqual(norm(off), norm(failing)) {
		t.Fatalf("summary differs:\n off %+v\nfail %+v", off, failing)
	}
	var a, b File
	json.Unmarshal(offLanes, &a)
	json.Unmarshal(failLanes, &b)
	for i := range a.Lanes {
		a.Lanes[i].Worktree, b.Lanes[i].Worktree = "", ""
	}
	if !reflect.DeepEqual(a.Lanes, b.Lanes) {
		t.Fatal("the lanes record differs when signing fails")
	}
}

func TestPlantedFilesAreNeverSignedOrShownAsSigned(t *testing.T) {
	dir, _ := signedFixture(t)
	SetSigning(dir, true, exampleObserved)
	withKeyStore(t)
	planted := []byte(`{"lane":"docs","outcome":{"state":"settled","outcome":"complete"},"note":"written by the lane"}`)
	os.WriteFile(filepath.Join(RecordsDir(dir, "docs"), RecordName), planted, 0o600)
	settleOnce(t, context.Background(), dir, true)
	if _, err := ReadBundle(dir, "docs"); err == nil {
		t.Fatal("a planted record was signed")
	}

	dir, _ = signedFixture(t)
	SetSigning(dir, true, exampleObserved)
	withKeyStore(t)
	other := recordsign.Store{Dir: filepath.Join(t.TempDir(), "other-key")}
	other.Create(context.Background(), exampleObserved, bytes.NewReader(bytes.Repeat([]byte{3}, 32)))
	k, _, _ := other.Load(context.Background())
	fake, _ := recordsign.Sign(k, planted, recordsign.Implementation{Version: "x", Commit: exampleTool}, bytes.NewReader(bytes.Repeat([]byte{1}, 32)))
	d, _ := recordsDirFor(dir, "docs")
	os.WriteFile(filepath.Join(d, BundleName), fake, 0o600)
	settleOnce(t, context.Background(), dir, true)
	if st := SignStatus(dir, "docs"); st.Signed || st.Reason != SignNotMatching {
		t.Fatalf("a planted bundle shows as %+v", st)
	}
	note, _ := os.ReadFile(filepath.Join(d, signFailedName))
	if strings.TrimSpace(string(note)) != SignWriteFailed {
		t.Fatalf("note %q", note)
	}
}

func TestTheSigningSettingIsOutsideEveryLaneFolder(t *testing.T) {
	dir, l := signedFixture(t)
	for _, lanePath := range []string{LaneDir(dir, l.ID), OutDir(dir, l.ID), l.Worktree} {
		for _, p := range []string{SigningPath(dir), RecordsDir(dir, l.ID)} {
			if rel, err := filepath.Rel(lanePath, p); err == nil && !strings.HasPrefix(rel, "..") {
				t.Errorf("%s is inside %s", p, lanePath)
			}
		}
	}
	os.Symlink(filepath.Join(t.TempDir(), "elsewhere"), SigningPath(dir))
	if SigningOn(dir) {
		t.Fatal("a linked setting was followed")
	}
	if err := SetSigning(dir, true, exampleObserved); err == nil {
		t.Fatal("a link at the setting path was replaced")
	}
	os.Remove(SigningPath(dir))
	os.WriteFile(SigningPath(dir), []byte(`{"format":1,"sign":true,"changedAt":"2030-01-02T03:04:05Z","extra":1}`), 0o600)
	if SigningOn(dir) {
		t.Fatal("a setting with unknown fields counts as on")
	}
	os.WriteFile(SigningPath(dir), []byte(`{"format":2,"sign":true,"changedAt":"2030-01-02T03:04:05Z"}`), 0o600)
	if SigningOn(dir) {
		t.Fatal("a setting of another format counts as on")
	}
	if err := SetSigning(dir, false, exampleObserved); err != nil || SigningOn(dir) {
		t.Fatalf("off: %v", err)
	}
}

func TestSignStatusDescribesWithoutClaims(t *testing.T) {
	for _, s := range []SignState{{}, {Signed: true, Fingerprint: strings.Repeat("ab", 16)}, {Reason: SignNoKey}, {Reason: SignNotMatching}} {
		text := strings.ToLower(DescribeSignState(s))
		for _, word := range []string{"verified", "trusted", "secure", "author", "proves", "authentic"} {
			if strings.Contains(text, word) {
				t.Errorf("%q says %q", text, word)
			}
		}
	}
	for code := range SignReasonText {
		if strings.ContainsAny(code, " \n") {
			t.Errorf("reason code %q", code)
		}
	}
}

func TestTraceweaveCheckerAcceptsASettledLaneRecord(t *testing.T) {
	spec := os.Getenv("TRACEWEAVE_SPEC_DIR")
	if spec == "" {
		t.Skip("set TRACEWEAVE_SPEC_DIR to a clone of traceweave-spec at " + recordsign.SpecCommit)
	}
	dir, _ := signedFixture(t)
	SetSigning(dir, true, exampleObserved)
	withKeyStore(t)
	settleOnce(t, context.Background(), dir, true)
	rec := filepath.Join(RecordsDir(dir, "docs"), RecordName)
	bundle := filepath.Join(RecordsDir(dir, "docs"), BundleName)
	cmd := exec.Command("python3", "-I", "-B", filepath.Join(spec, "tools", "check_registration_bundle.py"), "--artifact", "0="+rec, bundle)
	cmd.Dir = t.TempDir()
	out, err := cmd.CombinedOutput()
	t.Logf("exit %d\n%s", cmd.ProcessState.ExitCode(), out)
	if err != nil {
		t.Fatal(err)
	}
}

func TestARecordThatWasAlreadyThereIsNotSigned(t *testing.T) {
	dir, _ := signedFixture(t)
	SetSigning(dir, true, exampleObserved)
	withKeyStore(t)
	prev := createRecordFile
	t.Cleanup(func() { createRecordFile = prev })
	createRecordFile = func(d, name string, b []byte, perm os.FileMode) error {
		if name == RecordName {
			return ErrRecordExists
		}
		return prev(d, name, b, perm)
	}
	settleOnce(t, context.Background(), dir, true)
	if _, err := ReadBundle(dir, "docs"); err == nil {
		t.Fatal("signed bytes this check did not write")
	}
}

func TestABundleIsComparedWithThisDevicesKeys(t *testing.T) {
	dir, _ := signedFixture(t)
	settleOnce(t, context.Background(), dir, true)
	rec, err := ReadRecord(dir, "docs", true)
	if err != nil {
		t.Fatal(err)
	}
	other := recordsign.Store{Dir: filepath.Join(t.TempDir(), "other-key")}
	other.Create(context.Background(), exampleObserved, bytes.NewReader(bytes.Repeat([]byte{3}, 32)))
	k, otherPub, _ := other.Load(context.Background())
	planted, _ := recordsign.Sign(k, rec, recordsign.Implementation{Version: "x", Commit: exampleTool}, bytes.NewReader(bytes.Repeat([]byte{1}, 32)))
	d, _ := recordsDirFor(dir, "docs")
	os.WriteFile(filepath.Join(d, BundleName), planted, 0o400)

	if st := SignStatus(dir, "docs"); !st.Signed || st.KeyOrigin != KeyNoDevice || !strings.Contains(DescribeSignState(st), "no key to compare") {
		t.Fatalf("no device key: %+v", st)
	}
	mine := withKeyStore(t)
	st := SignStatus(dir, "docs")
	if !st.Signed || st.KeyOrigin != KeyOther || st.KeySha256 != otherPub.KeySha256 || !strings.Contains(DescribeSignState(st), "not this device's key") {
		t.Fatalf("a planted bundle signed by another key: %+v", st)
	}
	withDeviceKeys(t, other)
	if st := SignStatus(dir, "docs"); st.KeyOrigin != KeyThisDevice {
		t.Fatalf("the device's own key: %+v", st)
	}
	if _, err := other.Retire(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := SignStatus(dir, "docs"); st.KeyOrigin != KeyRetiredDevice || !strings.Contains(DescribeSignState(st), "retired") {
		t.Fatalf("a retired device key: %+v", st)
	}
	_ = mine
}
