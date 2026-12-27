package nativelane

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAThreadRequestIsBoundedBoundAndReadBack(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	thread := ThreadBinding{Thread: "thr_example1", OwnerThread: "thr_example1", OwnerGeneration: 3}
	work := CompletionBinding{ControlAt: now, Task: strings.Repeat("a", 64), Thread: thread}
	longest := strings.Repeat("\x01", MaxAwaitNote)
	dir := t.TempDir()
	if _, err := RequestThreadCompletion(dir, "example-loop", ViaBBPlugin, longest, work, now); err != nil {
		t.Fatal("the request did not create its own folder", err)
	}
	if _, err := RequestThreadAwait(dir, "example-loop", ViaBBPlugin, longest, thread, now); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(RequestsDir(dir)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatal(fi, err)
	}
	if r, bad := PendingCompletion(dir, "example-loop"); bad != "" || r.Version != ThreadRequestVersion || r.Via != ViaBBPlugin || r.Note != longest || r.Binding != work || !r.RequestedAt.Equal(now) {
		t.Fatal(bad)
	}
	if r, bad := PendingAwait(dir, "example-loop"); bad != "" || r.Version != ThreadRequestVersion || r.Via != ViaBBPlugin || r.Note != longest || r.Binding != thread {
		t.Fatal(bad)
	}
	if _, err := RequestThreadCompletion(dir, "example-loop", ViaBBPlugin, "", work, now); !errors.Is(err, ErrCompletionPending) {
		t.Fatal(err)
	}
	if _, err := RequestThreadAwait(dir, "example-loop", ViaBBPlugin, "", thread, now); !errors.Is(err, ErrAwaitPending) {
		t.Fatal(err)
	}
	if err := CheckRequestFolder(dir); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string]ThreadBinding{
		"no thread":        {OwnerThread: "thr_example1", OwnerGeneration: 3},
		"no generation":    {Thread: "thr_example1", OwnerThread: "thr_example1"},
		"no owner":         {Thread: "thr_example1", OwnerGeneration: 3},
		"not a thread":     {Thread: "example"},
		"not a thread for": {Thread: "thr_example1", OwnerThread: "example", OwnerGeneration: 3},
	} {
		empty := t.TempDir()
		bound := work
		bound.Thread = b
		if _, err := RequestThreadAwait(empty, "example-loop", ViaBBPlugin, "", b, now); err == nil {
			t.Fatal(name)
		}
		if _, err := RequestThreadCompletion(empty, "example-loop", ViaBBPlugin, "", bound, now); err == nil {
			t.Fatal(name)
		}
	}
}

func TestAVersionOneRequestKeepsItsForm(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	dir := t.TempDir()
	if err := EnsureRequestsDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := RequestCompletion(dir, "example-loop", "", exampleCompletionBinding(now), now); err != nil {
		t.Fatal(err)
	}
	if _, err := RequestAwait(dir, "example-loop", "", now); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		CompletionRequestName: `{"version":1,"loop":"example-loop","requestedAt":"2030-01-02T03:04:05Z","binding":{"session":"00000000-0000-4000-8000-0000000000c2","controlAt":"2030-01-02T03:04:05Z","task":"` + strings.Repeat("a", 64) + `","goalId":"","goalRevision":0},"note":""}`,
		AwaitRequestName:      `{"version":1,"loop":"example-loop","requestedAt":"2030-01-02T03:04:05Z","note":""}`,
	} {
		if b, err := os.ReadFile(filepath.Join(RequestsDir(dir), name)); err != nil || strings.TrimSpace(string(b)) != want {
			t.Fatalf("%v\n%s\n%s", err, b, want)
		}
	}
	mixed := exampleCompletionBinding(now)
	mixed.Thread = ThreadBinding{Thread: "thr_example1"}
	if _, err := RequestCompletion(t.TempDir(), "example-loop", "", mixed, now); err == nil {
		t.Fatal("a Codex request named a thread")
	}
}

func TestAThreadRequestIsNotReadAsAnotherVersion(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	dir := t.TempDir()
	thread := ThreadBinding{Thread: "thr_example1"}
	if _, err := RequestThreadAwait(dir, "example-loop", ViaBBPlugin, "", thread, now); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(RequestsDir(dir), AwaitRequestName)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(map[string]any){
		"version 1":   func(r map[string]any) { r["version"] = 1 },
		"version 3":   func(r map[string]any) { r["version"] = 3 },
		"no way":      func(r map[string]any) { delete(r, "via") },
		"no binding":  func(r map[string]any) { delete(r, "binding") },
		"extra field": func(r map[string]any) { r["resume"] = true },
	} {
		var r map[string]any
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		change(r)
		b, _ := json.Marshal(r)
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		if r, bad := PendingAwait(dir, "example-loop"); r != nil || bad == "" {
			t.Fatal(name, r)
		}
	}
	twice := strings.Replace(string(raw), `"version":2`, `"version":1,"version":2`, 1)
	if err := os.WriteFile(path, []byte(twice), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, bad := PendingAwait(dir, "example-loop"); r != nil || bad == "" {
		t.Fatal("a repeated version was read")
	}
}

func TestARequestSaysWhetherTheCommandOrTheToolAsked(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	thread := ThreadBinding{Thread: "thr_example1"}
	work := CompletionBinding{ControlAt: now, Task: strings.Repeat("a", 64), Thread: thread}
	for via, known := range map[string]bool{"bb-plugin": true, "bb-plugin-tool": true, "bb-plugin-form": false, "example": false, "": false} {
		dir := t.TempDir()
		_, completeErr := RequestThreadCompletion(dir, "example-loop", via, "", work, now)
		_, awaitErr := RequestThreadAwait(dir, "example-loop", via, "", thread, now)
		if (completeErr == nil) != known || (awaitErr == nil) != known {
			t.Fatalf("writing via %q: %v %v", via, completeErr, awaitErr)
		}
		if !known {
			if err := EnsureRequestsDir(dir); err != nil {
				t.Fatal(err)
			}
			for name, body := range map[string]any{
				CompletionRequestName: threadCompletionRequest{Version: 2, Loop: "example-loop", RequestedAt: now, Via: via, Binding: threadCompletionBinding{Thread: "thr_example1", ControlAt: now, Task: work.Task}},
				AwaitRequestName:      threadAwaitRequest{Version: 2, Loop: "example-loop", RequestedAt: now, Via: via, Binding: thread},
			} {
				raw, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(RequestsDir(dir), name), raw, 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		completion, badCompletion := PendingCompletion(dir, "example-loop")
		await, badAwait := PendingAwait(dir, "example-loop")
		if known && (completion == nil || completion.Via != via || await == nil || await.Via != via) || !known && (completion != nil || await != nil || badCompletion != unusableRequest || badAwait != unusableRequest) {
			t.Fatalf("reading via %q: %+v %q %+v %q", via, completion, badCompletion, await, badAwait)
		}
	}
}
