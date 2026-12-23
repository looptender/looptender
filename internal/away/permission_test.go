package away

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

var permissionDamage = map[string]func([]byte) []byte{
	"empty":     func([]byte) []byte { return nil },
	"truncated": func(b []byte) []byte { return b[:len(b)-len(b)/6] },
	"garbage":   func([]byte) []byte { return []byte("\x00\x01not a record{") },
	"a claim that cannot be read": func(b []byte) []byte {
		return bytes.Replace(b, []byte(`"event":"claimed"`), []byte(`"event":"claimed`), 1)
	},
	"a claim that does not validate": func(b []byte) []byte {
		return bytes.Replace(b, []byte(`"by":"person_phone"`), []byte(`"by":""`), 1)
	},
}

func TestDamagedPermissionRecordsAnswerAndAskNothing(t *testing.T) {
	for name, damage := range permissionDamage {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "away")
			p, _, err := AskPermission(dir, permissionAsk("int_example", true), []byte("x"), t0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ClaimPermission(dir, p.Absence, p.Ref, AnswerAllow, t0); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, PermissionsName)
			good, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			damaged := damage(good)
			if bytes.Equal(damaged, good) {
				t.Fatal("nothing was damaged")
			}
			if err := os.WriteFile(path, damaged, 0o600); err != nil {
				t.Fatal(err)
			}
			named := func(what string, err error) {
				t.Helper()
				if err == nil || !strings.Contains(err.Error(), PermissionsName) {
					t.Errorf("%s = %v", what, err)
				}
			}
			_, err = ClaimPermission(dir, p.Absence, p.Ref, AnswerAllow, t0)
			named("a second claim", err)
			_, _, err = FindPermission(dir, p.Absence, p.Ref)
			named("find", err)
			_, _, err = AskPermission(dir, permissionAsk("int_other", true), []byte("x"), t0)
			named("ask", err)
			_, err = PermissionNotices(dir, p.Absence, t0)
			named("notices", err)
			if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, damaged) {
				t.Fatalf("the damaged records changed: %q %v", now, err)
			}
			if err := os.Rename(path, path+".damaged"); err != nil {
				t.Fatal(err)
			}
			if _, fresh, err := AskPermission(dir, permissionAsk("int_example", true), []byte("x"), t0); err != nil || !fresh {
				t.Fatalf("after the file is moved aside: %t %v", fresh, err)
			}
		})
	}
}

func TestPermissionLinesThatAreNotDamageAreSkipped(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "away")
	p, _, err := AskPermission(dir, permissionAsk("int_example", true), []byte("x"), t0)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, PermissionsName)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	later := bytes.Replace(good, []byte(`"event":"asked"`), []byte(`"event":"example_later_event"`), 1)
	other := bytes.Replace(good, []byte(p.Absence), []byte("aw-0e01"), 1)
	if err := os.WriteFile(path, slices.Concat(other[:len(other)-20], []byte("\n"), good, later), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, state, err := FindPermission(dir, p.Absence, p.Ref); err != nil || state != "" {
		t.Fatalf("a later build's event, or another absence's cut line: %q %v", state, err)
	}
	if _, err := PermissionNotices(dir, "aw-0e01", t0); err == nil {
		t.Fatal("the absence whose line was cut reads as complete")
	}
}
