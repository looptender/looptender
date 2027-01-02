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

	checkQuestionRecordWarning(t, f, "fictional-private-question", "save")
}

func TestAwaitUserWarnsWhenWithdrawalRecordWouldExceedReadLimit(t *testing.T) {
	t.Setenv("LOOPTENDER_WEBHOOK_URL", "")
	t.Setenv("LOOPTENDER_WEBHOOK_SECRET", "")
	f := ownedFixture(t)
	checkQuestionRecordWarning(t, f, "fictional-private-question-"+strings.Repeat("x", 34<<10), "save")
}

func checkQuestionRecordWarning(t *testing.T, f *fixture, note, operation string) {
	t.Helper()
	code, out, errs := f.run("await-user", "--note", note)
	held := ctlOf(t, f)
	if !held.AwaitingUser || held.Note != note {
		t.Fatal("await-user did not save the hold and its note")
	}
	if code != exitOK || out != "example-loop: awaiting user\nThis loop stays on hold after the question is answered. It continues when the hold is cleared.\n" {
		t.Errorf("unexpected await-user result, exit %d", code)
	}
	want := "warning: await-user saved the question but could not " + operation + " the withdrawal record. Check looptender status and ask a person for help.\n"
	if errs != want {
		t.Error("missing or unexpected withdrawal record diagnostic")
	}
	if h, err := control.LoadSelfHold(archiveFixtureDir(t, f), control.OwnQuestionFileName); err == nil && h != nil {
		t.Fatal("expected no readable withdrawal record")
	}
	origin, err := control.DecideSelfResume(control.SelfResumeRequest{Caller: "thr_exampleowner", Control: held})
	if err != nil || origin != control.HoldOriginOwnerRequest {
		t.Fatal("a failed withdrawal record changed the owner request origin or eligibility")
	}
	code, _, errs = f.run("await-user", "--withdraw", "--note", "fictional question resolved")
	if code != exitFailed || !strings.Contains(errs, "no await-user set by this loop's own thread is on record") {
		t.Error("expected withdrawal to be refused for lack of a readable record")
	}
	if !reflect.DeepEqual(ctlOf(t, f), held) {
		t.Error("refused withdrawal changed the saved hold")
	}
}
