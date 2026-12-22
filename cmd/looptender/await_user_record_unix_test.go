//go:build unix

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
)

func TestAwaitUserWarnsWhenWithdrawalRecordCannotBeSaved(t *testing.T) {
	t.Setenv("LOOPTENDER_WEBHOOK_URL", "")
	t.Setenv("LOOPTENDER_WEBHOOK_SECRET", "")
	f := ownedFixture(t)
	dir := archiveFixtureDir(t, f)
	record := filepath.Join(dir, control.OwnQuestionFileName)
	if err := os.Mkdir(record, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(record, "blocker"), []byte("fictional"), 0o600); err != nil {
		t.Fatal(err)
	}

	const note = "fictional-private-question"
	code, out, errs := f.run("await-user", "--note", note)
	held := ctlOf(t, f)
	if !held.AwaitingUser || held.Note != note {
		t.Fatal("await-user did not save the hold and its note")
	}
	if code != exitOK || out != "example-loop: awaiting user\n" {
		t.Errorf("await-user exit %d, stdout %q", code, out)
	}
	if !strings.Contains(errs, "could not save the withdrawal record") || !strings.Contains(errs, "Only a person can resume") {
		t.Error("missing withdrawal record warning or resume guidance")
	}
	if strings.Contains(errs, note) || strings.Contains(errs, dir) || strings.Contains(errs, control.OwnQuestionFileName) {
		t.Error("await-user disclosed the private note or state path on stderr")
	}

	code, _, errs = f.run("await-user", "--withdraw", "--note", "fictional question resolved")
	if code != exitFailed || !strings.Contains(errs, "no await-user set by this loop's own thread is on record") {
		t.Error("expected withdrawal to be refused for lack of a readable record")
	}
	if !reflect.DeepEqual(ctlOf(t, f), held) {
		t.Error("refused withdrawal changed the saved hold")
	}
}

func TestAwaitUserWarnsWhenWithdrawalRecordExceedsReadLimit(t *testing.T) {
	t.Setenv("LOOPTENDER_WEBHOOK_URL", "")
	t.Setenv("LOOPTENDER_WEBHOOK_SECRET", "")
	f := ownedFixture(t)
	note := strings.Repeat("x", 34<<10)
	code, _, errs := f.run("await-user", "--note", note)
	if code != exitOK || !ctlOf(t, f).AwaitingUser {
		t.Fatalf("await-user exit %d", code)
	}
	if _, err := control.LoadSelfHold(archiveFixtureDir(t, f), control.OwnQuestionFileName); err == nil {
		t.Fatal("fixture did not exceed the withdrawal record read limit")
	}
	if !strings.Contains(errs, "could not read back the withdrawal record") || !strings.Contains(errs, "Only a person can resume") || strings.Contains(errs, note) {
		t.Error("missing guidance or disclosed the private note")
	}
}
