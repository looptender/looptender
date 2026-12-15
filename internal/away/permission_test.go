package away

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func permissionAsk(prompt string, shown bool) PermissionEntry {
	return PermissionEntry{Absence: "aw-7f3c", Loop: "example-loop", Thread: "thr_example", Harness: HarnessBB, Prompt: prompt, Kind: "command", Class: 3, Shown: shown, Allow: shown, Details: "sha256:0000"}
}

func TestAPermissionPromptIsAskedOnceAndAnsweredOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "away")
	p, fresh, err := AskPermission(dir, permissionAsk("int_example", true), []byte(`{"command":"git status"}`), t0)
	if err != nil || !fresh || !permissionRef.MatchString(p.Ref) {
		t.Fatalf("ask = %+v %t %v", p, fresh, err)
	}
	info, err := os.Stat(PermissionDetailsPath(dir, p))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("details = %v %v", info, err)
	}
	again, fresh, err := AskPermission(dir, permissionAsk("int_example", true), []byte(`{"command":"git status"}`), t0)
	if err != nil || fresh || again.Ref != p.Ref {
		t.Fatalf("asked twice = %+v %t %v", again, fresh, err)
	}
	claim, err := ClaimPermission(dir, p.Absence, p.Ref, AnswerAllow, t0)
	if err != nil || claim.Answer != AnswerAllow || claim.By != ByPersonPhone {
		t.Fatalf("claim = %+v %v", claim, err)
	}
	if _, err := ClaimPermission(dir, p.Absence, p.Ref, AnswerDeny, t0); !errors.Is(err, ErrPermissionAnswered) {
		t.Fatalf("a second claim = %v", err)
	}
	if err := SettlePermission(dir, claim, false, t0); err != nil {
		t.Fatal(err)
	}
	if _, state, err := FindPermission(dir, p.Absence, p.Ref); err != nil || state != PermissionUnknown {
		t.Fatalf("state = %q %v", state, err)
	}
	if _, err := ClaimPermission(dir, p.Absence, p.Ref, AnswerDeny, t0); !errors.Is(err, ErrPermissionAnswered) {
		t.Fatalf("a claim after an unknown outcome = %v", err)
	}
	if _, _, err := FindPermission(dir, p.Absence, "0000000000"); !errors.Is(err, ErrPermissionUnknown) {
		t.Fatalf("an unknown ref = %v", err)
	}
}

func TestAllowIsClaimedOnlyWhenItWasOffered(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "away")
	p, _, err := AskPermission(dir, permissionAsk("int_hidden", false), []byte(`{"kind":"command"}`), t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ClaimPermission(dir, p.Absence, p.Ref, AnswerAllow, t0); err == nil {
		t.Fatal("Allow was claimed for a prompt that did not offer it")
	}
	if _, err := ClaimPermission(dir, p.Absence, p.Ref, AnswerDeny, t0); err != nil {
		t.Fatalf("deny = %v", err)
	}
	bad := permissionAsk("int_bad", false)
	bad.Allow = true
	if _, _, err := AskPermission(dir, bad, []byte("x"), t0); err == nil {
		t.Fatal("Allow was offered for a prompt that was not shown")
	}
}

func TestAnAbsenceAsksAboutAtMostTheCapOfPrompts(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "away")
	for i := range MaxPermissionAsks {
		if _, _, err := AskPermission(dir, permissionAsk(fmt.Sprintf("int_%02d", i), false), []byte("x"), t0); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := AskPermission(dir, permissionAsk("int_more", false), []byte("x"), t0); !errors.Is(err, ErrPermissionCap) {
		t.Fatalf("over the cap = %v", err)
	}
	other := permissionAsk("int_more", false)
	other.Absence = "aw-0e01"
	if _, fresh, err := AskPermission(dir, other, []byte("x"), t0); err != nil || !fresh {
		t.Fatalf("another absence = %t %v", fresh, err)
	}
}
