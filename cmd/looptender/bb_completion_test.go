package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

var productionInitBBPermission func(context.Context, string, string) bbThreadPermission

func bbShown(provider, options string) string {
	return `{"thread":{"id":"thr_example","status":"idle","providerId":"` + provider + `"},"environment":{"id":"env_example","path":"/example/workspace"}` + options + `}`
}

func bbMode(mode string) string { return `,"executionOptions":{"permissionMode":"` + mode + `"}` }

func TestDoctorSaysWhetherABBThreadCanCompleteItsLoop(t *testing.T) {
	const on, off = `{"ok":true,"values":{"sandboxEnabled":true}}`, `{"ok":true,"values":{"sandboxEnabled":false}}`
	for name, c := range map[string]struct {
		shown, setting, status, want string
		asks                         bool
	}{
		"auto, sandbox on":          {bbShown("claude-code", bbMode("auto")), on, "warning", "expected to refuse the loop's state folder", true},
		"accept-edits, sandbox on":  {bbShown("claude-code", bbMode("accept-edits")), on, "warning", "a finished loop keeps sending turns", true},
		"auto, sandbox off":         {bbShown("claude-code", bbMode("auto")), off, "unavailable", "sandbox off", true},
		"auto, setting absent":      {bbShown("claude-code", bbMode("auto")), `{"ok":true,"values":{}}`, "unavailable", "did not report whether its Claude Code sandbox is on", true},
		"auto, setting failed":      {bbShown("claude-code", bbMode("auto")), "", "unavailable", "did not report whether its Claude Code sandbox is on", true},
		"auto, setting not ok":      {bbShown("claude-code", bbMode("auto")), `{"ok":false,"values":{"sandboxEnabled":true}}`, "unavailable", "did not report whether", true},
		"full":                      {bbShown("claude-code", bbMode("full")), on, "ok", "does not apply in that mode", false},
		"another provider":          {bbShown("codex", bbMode("auto")), on, "unavailable", "this provider's commands is not known", false},
		"no options":                {bbShown("claude-code", ""), on, "unavailable", "did not report a permission mode", false},
		"a mode not known":          {bbShown("claude-code", bbMode("example-mode")), on, "unavailable", "did not report a permission mode", false},
		"another thread's identity": {strings.Replace(bbShown("claude-code", bbMode("full")), "thr_example", "thr_other", 1), on, "unavailable", "did not report a permission mode", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDoctorFixture(t)
			asked := false
			code, r, _ := f.run(t, func(ctx context.Context, cli string, args []string, env map[string]string, workdir string) ([]byte, error) {
				switch {
				case args[0] == "thread":
					return []byte(c.shown), nil
				case reflect.DeepEqual(args, []string{"plugin", "config", "provider-claude-code", "--json"}):
					asked = true
					if c.setting == "" {
						return nil, errors.New("example failure")
					}
					return []byte(c.setting), nil
				}
				return successfulDoctorRun(ctx, cli, args, env, workdir)
			})
			got := doctorCheckByID(t, r, "agent.primary.completion")
			if code != exitOK || got.Status != c.status || !strings.Contains(got.Message, c.want) || asked != c.asks {
				t.Fatalf("exit %d, asked %t: %+v", code, asked, got)
			}
			if c.status != "ok" && (!strings.Contains(got.Fix, "docs/operations.md") || !strings.Contains(got.Fix, "Never grant write access to the state folder") || !strings.Contains(got.Fix, "looptender BB plugin (v0.8.0 or later) with `bb looptender complete` or `bb looptender await-user`")) {
				t.Fatal(got.Fix)
			}
		})
	}
	f := newDoctorFixture(t)
	if _, r, _ := f.run(t, nil, "--offline"); doctorCheckByID(t, r, "agent.primary.completion").Status != "unavailable" || !strings.Contains(doctorCheckByID(t, r, "agent.primary.completion").Message, "offline") {
		t.Fatal(doctorCheckByID(t, r, "agent.primary.completion"))
	}
}

func TestAStateFolderInsideTheThreadsFolderIsNotJudged(t *testing.T) {
	on, root := true, t.TempDir()
	status, message, _ := bbCompletionOutlook(bbThreadPermission{Mode: "auto", Provider: "claude-code", Workspace: root, Sandbox: &on}, filepath.Join(root, "state"))
	if status != "unavailable" || !strings.Contains(message, "inside the folder this thread works in") {
		t.Fatal(status, message)
	}
}

func TestInitWarnsBeforeABBThreadThatCannotCompleteItsLoop(t *testing.T) {
	previous := initBBPermission
	t.Cleanup(func() { initBBPermission = previous })
	on := true
	for mode, want := range map[string]string{"auto": "expected to refuse the loop's state folder", "": "did not report a permission mode", "full": ""} {
		t.Run("mode "+mode, func(t *testing.T) {
			f := newSetupFixture(t)
			onTerminal(t, true)
			threadLookup(t, "claude-code", nil)
			initBBPermission = func(_ context.Context, _, thread string) bbThreadPermission {
				if thread != "thr_example" {
					t.Errorf("asked about %q", thread)
				}
				return bbThreadPermission{Mode: mode, Provider: "claude-code", Sandbox: &on}
			}
			args := append(f.shortArgs(), "--dry-run", "--name", "example-loop", "--agent", "bb", "--thread", "thr_example", "--task", "Complete the fictional example task.")
			code, text, errs := f.typed(t, args)
			if code != exitOK || strings.Contains(text, "Completion: ") != (want != "") || !strings.Contains(text, want) {
				t.Fatal(code, text, errs)
			}
		})
	}
}

func TestScriptedInitAsksBBNothingAndPointsAtDoctor(t *testing.T) {
	previous := initBBPermission
	t.Cleanup(func() { initBBPermission = previous })
	initBBPermission = func(context.Context, string, string) bbThreadPermission {
		t.Error("scripted setup asked BB for the permission mode")
		return bbThreadPermission{}
	}
	f := newSetupFixture(t)
	args := []string{"--non-interactive", "--dry-run", "--name", "example-loop", "--agent", "bb", "--thread", "thr_example", "--provider", "claude-code", "--project", f.project, "--directory", f.destination, "--task", "Complete the fictional example task."}
	code, text, errs := f.run(t, args, "")
	if code != exitOK || !strings.Contains(text, "Completion: Scripted setup does not ask BB") || !strings.Contains(text, "Run doctor") {
		t.Fatal(code, text, errs)
	}
	code, out, errs := f.run(t, append(args, "--json"), "")
	var r struct{ Limitations []string }
	if err := json.Unmarshal([]byte(out), &r); code != exitOK || err != nil {
		t.Fatal(code, err, errs)
	}
	if !slices.ContainsFunc(r.Limitations, func(s string) bool { return strings.Contains(s, "Run doctor to check it") }) {
		t.Fatal(r.Limitations)
	}
}
