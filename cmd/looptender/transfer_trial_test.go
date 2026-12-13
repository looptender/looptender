package main

import (
	"bytes"
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
)

func TestTransferPreviewAcrossEnvironmentWithAProviderChangeSaysApplyCannotDoIt(t *testing.T) {
	path, linked, outside := planFixture(t, true, "")
	_ = outside
	args := []string{"--across-environment", "--allow-provider-change", "--provider", "claude-code", "--quota-group", "example-claude", "--model", "example-claude-model", "--reasoning", "medium"}
	_, r, _ := runTransfer(t, path, planRunner(t, linked, linked, func(th, _ map[string]any) { th["providerId"] = "claude-code" }), args...)
	if r.ApplySupported {
		t.Fatalf("a cross-environment preview says apply can perform it: %+v", r)
	}
	for _, c := range r.Checks {
		if c.ID == "apply" {
			if !strings.Contains(c.Message, "transfer apply cannot move a loop to a thread in another BB project, environment") || !strings.Contains(c.Message, "Move to… in Looptender Studio") {
				t.Fatalf("apply check: %q", c.Message)
			}
			return
		}
	}
	t.Fatal("no apply check")
}

func TestTransferApplyAcrossEnvironmentNamesTheSourceEnvironment(t *testing.T) {
	for _, flag := range []string{"--across-environment", "--accept-workspace-outside"} {
		var out, errs bytes.Buffer
		code := transferCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"apply", flag, "--from", "thr_source", "--thread", "thr_destination"}, nil)
		if code != exitUsage || !strings.Contains(errs.String(), "applies only to transfer preview") || !strings.Contains(errs.String(), "source thread's environment") || !strings.Contains(errs.String(), "Move to… in Looptender Studio") {
			t.Fatalf("%s: %d %q", flag, code, errs.String())
		}
	}

	path, dir := transferApplyFixture(t)
	before := transferFiles(t, filepath.Dir(path))
	var out bytes.Buffer
	run := transferRunner(t, func(id string, v map[string]any) {
		if id == "thr_destination" {
			th, en := v["thread"].(map[string]any), v["environment"].(map[string]any)
			th["environmentId"], en["id"] = "env_example_fresh", "env_example_fresh"
		}
	})
	code := transferApply(env{ctx: context.Background(), stdout: &out, stderr: &out}, []string{"apply", "--from", "thr_source", "--thread", "thr_destination", "-c", path}, run, nil)
	text := out.String()
	if code != exitFailed || !strings.Contains(text, "environment env_fixture of project proj_fixture") || !strings.Contains(text, "Move to… in Looptender Studio") || !strings.Contains(text, "Nothing changed") || strings.Contains(text, "PRIVATE-") {
		t.Fatalf("%d %q", code, text)
	}
	delete(before, filepath.Join(dir, "tick.lock"))
	after := transferFiles(t, filepath.Dir(path))
	delete(after, filepath.Join(dir, "tick.lock"))
	if !reflect.DeepEqual(before, after) {
		t.Fatal("a refused apply changed files")
	}
	if ctl, _ := control.Load(dir); ctl.PendingTransfer != nil || ctl.Ownership == nil || ctl.Ownership.ThreadID != "thr_source" {
		t.Fatalf("a refused apply changed controls: %+v", ctl)
	}
}

func TestTransferProviderChangeNamesTheMissingLabels(t *testing.T) {
	path, _ := crossProviderFixture(t)
	var out, errs bytes.Buffer
	code := transferCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"preview", "-c", path, "--thread", "thr_destination", "--allow-provider-change", "--provider", "claude-code"}, nil)
	text := errs.String()
	if code != exitUsage || !strings.Contains(text, "missing --quota-group, --model, --reasoning") || strings.Contains(text, "missing --provider") || !strings.Contains(text, "Move to… in Looptender Studio") {
		t.Fatalf("%d %q", code, text)
	}
}

func TestTransferPreviewHoldTextMatchesTakeOver(t *testing.T) {
	path, _ := transferFixture(t)
	_, r, _ := runTransfer(t, path, transferRunner(t, nil))
	for _, c := range r.Checks {
		if c.ID != "apply" {
			continue
		}
		if strings.Contains(c.Message, "leaves an awaiting-user hold") || !strings.Contains(c.Message, "With --take-over from the destination thread, the loop keeps the control state it had and no hold is added") || !strings.Contains(c.Message, "without it, a running loop is left awaiting resume") {
			t.Fatalf("apply check: %q", c.Message)
		}
		return
	}
	t.Fatal("no apply check")
}
