package sharedpaths

import (
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func descriptorFixture(t *testing.T) (map[string]any, string) {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	state := filepath.Join(root, "state")
	if e = os.Mkdir(state, 0700); e != nil {
		t.Fatal(e)
	}
	config := []byte("version: 1\nloop:\n  name: example\n  state_dir: state\n  adapter: bb\n  provider: example\n  bb: {thread: thr_parent}\n  prompt: Fictional task.\n  progress:\n    repositories: [" + root + "]\n")
	if e = os.WriteFile(filepath.Join(root, "loop.yaml"), config, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(state, "control.json"), []byte(`{"ownership":{"threadId":"thr_parent","generation":1},"enabled":false,"paused":true,"stop":true,"awaitingUser":true}`), 0600); e != nil {
		t.Fatal(e)
	}
	v := requestFixture(t, "describe")
	r := v["record"].(map[string]any)
	r["configPath"] = filepath.Join(root, "loop.yaml")
	r["project"] = root
	return v, root
}

func TestSharedPathsDescriptorReadOnlyAndClosing(t *testing.T) {
	t.Fatal("control: this job must fail")
	for _, change := range []string{"none", "config", "control", "delete", "pending", "mode", "symlink"} {
		t.Run(change, func(t *testing.T) {
			v, root := descriptorFixture(t)
			raw := requestJSON(t, v)
			r, e := ParseRequest("describe", raw)
			if e != nil {
				t.Fatal(e)
			}
			b := budget{time.Now().Add(time.Second), time.Now}
			a := newAcquisition(b)
			first, code := captureDescriptor(r, a)
			if code != "" {
				t.Fatal(code)
			}
			before := fixtureInventory(t, root)
			path := filepath.Join(root, "state", "control.json")
			switch change {
			case "config":
				path = filepath.Join(root, "loop.yaml")
				f, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
				if e != nil {
					t.Fatal(e)
				}
				_, e = f.WriteString("# changed\n")
				if e != nil {
					t.Fatal(e)
				}
				if e = f.Close(); e != nil {
					t.Fatal(e)
				}
			case "control":
				if e = os.WriteFile(path, []byte(`{"ownership":{"threadId":"thr_parent","generation":2}}`), 0600); e != nil {
					t.Fatal(e)
				}
			case "delete":
				if e = os.Remove(path); e != nil {
					t.Fatal(e)
				}
			case "pending":
				if e = os.WriteFile(path, []byte(`{"ownership":{"threadId":"thr_parent","generation":1},"pendingTransfer":{}}`), 0600); e != nil {
					t.Fatal(e)
				}
			case "mode":
				if e = os.Chmod(path, 0644); e != nil {
					t.Fatal(e)
				}
			case "symlink":
				if e = os.Rename(path, path+"-saved"); e != nil {
					t.Fatal(e)
				}
				if e = os.Symlink(path+"-saved", path); e != nil {
					t.Fatal(e)
				}
			}
			last, code := captureDescriptor(r, a)
			if change == "none" {
				if code != "" || !reflect.DeepEqual(first, last) || a.closeBracket() != nil || !reflect.DeepEqual(before, fixtureInventory(t, root)) {
					t.Fatal("read-only bracket changed")
				}
			} else if code == "" {
				t.Fatal("changed descriptor accepted")
			}
		})
	}
}

func TestSharedPathsOperationTokenAndClosingAdmission(t *testing.T) {
	for _, change := range []string{"none", "token", "selection", "config-during", "control-during", "cleanup-cancel", "cleanup-expiry"} {
		t.Run(change, func(t *testing.T) {
			v, root := descriptorFixture(t)
			describe := PrepareOperation(context.Background(), "describe", requestJSON(t, v), time.Now())
			var d map[string]any
			if e := json.Unmarshal(describe, &d); e != nil || d["outcome"] != "available" {
				t.Fatalf("describe %s", describe)
			}
			c := requestFixture(t, "collect")
			c["record"] = v["record"]
			c["describeToken"] = d["token"]
			c["sources"] = d["sources"]
			if change == "token" {
				c["describeToken"] = strings.Repeat("b", 64)
			}
			if change == "selection" {
				c["selection"] = []any{uint64(2)}
				c["bases"] = []any{map[string]any{"repo": uint64(2), "oid": strings.Repeat("b", 40)}}
			}
			calls := 0
			start := time.Now()
			current := start
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			collect := func(context.Context, budget, []repositoryInput, []memberInput) ([]memberPaths, error) {
				calls++
				if change == "config-during" {
					f, e := os.OpenFile(filepath.Join(root, "loop.yaml"), os.O_APPEND|os.O_WRONLY, 0)
					if e != nil {
						t.Fatal(e)
					}
					_, e = f.WriteString("# changed\n")
					if e != nil {
						t.Fatal(e)
					}
					if e = f.Close(); e != nil {
						t.Fatal(e)
					}
				}
				if change == "control-during" {
					if e := os.Remove(filepath.Join(root, "state", "control.json")); e != nil {
						t.Fatal(e)
					}
				}
				if change == "cleanup-cancel" {
					cancel()
					return nil, errCleanupUnknown
				}
				if change == "cleanup-expiry" {
					current = start.Add(20 * time.Second)
					return nil, errCleanupUnknown
				}
				return []memberPaths{{0, "/fiction/a", map[string]struct{}{"alpha": {}}}, {0, "/fiction/b", map[string]struct{}{"alpha": {}}}}, nil
			}
			run := func(ctx context.Context, r Request, value map[string]any, b budget) (operationResult, string) {
				return runAdmittedOperation(ctx, r, value, b, collect)
			}
			got := prepareOperation(ctx, "collect", requestJSON(t, c), start, func() time.Time { return current }, run)
			var out map[string]any
			if e := json.Unmarshal(got, &out); e != nil {
				t.Fatal(e)
			}
			if change == "none" {
				if out["outcome"] != "available" || calls != 1 {
					t.Fatalf("positive %s", got)
				}
			} else {
				if out["outcome"] != "unavailable" || len(out) != 3 {
					t.Fatalf("failure leaked fields %s", got)
				}
				if strings.HasPrefix(change, "cleanup-") && out["code"] != "cleanup_unknown" {
					t.Fatal("cleanup precedence lost")
				}
				if (change == "token" || change == "selection") && calls != 0 {
					t.Fatal("stale request dispatched")
				}
			}
		})
	}
}

func TestSharedPathsDescriptorFullSourceBinding(t *testing.T) {
	v, root := descriptorFixture(t)
	primary := filepath.Join(root, "loop.yaml")
	raw, e := os.ReadFile(primary)
	if e != nil {
		t.Fatal(e)
	}
	raw = append(raw, []byte("  fallbacks: fallbacks.yaml\n")...)
	if e = os.WriteFile(primary, raw, 0600); e != nil {
		t.Fatal(e)
	}
	fallback := filepath.Join(root, "fallbacks.yaml")
	body := []byte("version: 1\nredundancy: {min_healthy: 1, span: provider}\ncandidates:\n  - id: spare\n    adapter: bb\n    provider: codex\n    bb: {thread: thr_example_spare}\n")
	if e = os.WriteFile(fallback, body, 0600); e != nil {
		t.Fatal(e)
	}
	describe := func() map[string]any {
		t.Helper()
		var out map[string]any
		raw := PrepareOperation(context.Background(), "describe", requestJSON(t, v), time.Now())
		if e := json.Unmarshal(raw, &out); e != nil {
			t.Fatal(e)
		}
		return out
	}
	first := describe()
	if first["outcome"] != "available" {
		t.Fatal(first)
	}
	if e = os.WriteFile(fallback, append(body, []byte("# changed dependency\n")...), 0600); e != nil {
		t.Fatal(e)
	}
	second := describe()
	if second["outcome"] != "available" || first["sources"] == second["sources"] || first["token"] == second["token"] {
		t.Fatal("fallback omitted from full binding")
	}
	if e = os.Chmod(fallback, 0644); e != nil {
		t.Fatal(e)
	}
	if describe()["outcome"] != "unavailable" {
		t.Fatal("nonprivate fallback accepted")
	}
}

func TestSharedPathsAcquisitionCloseErrorPrecedence(t *testing.T) {
	for _, stream := range []string{"file", "fd"} {
		for _, late := range []string{"none", "cancel", "expiry"} {
			t.Run(stream+"/"+late, func(t *testing.T) {
				v, root := descriptorFixture(t)
				before := fixtureInventory(t, root)
				start := time.Now()
				current := start
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				fired := false
				fail := func(e error) error {
					if e != nil {
						t.Fatal(e)
					}
					if fired {
						return nil
					}
					fired = true
					if late == "cancel" {
						cancel()
					}
					if late == "expiry" {
						current = start.Add(20 * time.Second)
					}
					return errors.New("fictional close failure")
				}
				run := func(ctx context.Context, r Request, value map[string]any, b budget) (operationResult, string) {
					a := newAcquisition(b)
					if stream == "file" {
						a.closeFileFn = func(f *os.File) error { return fail(f.Close()) }
					} else {
						a.closeFDFn = func(fd int) error { return fail(unix.Close(fd)) }
					}
					return runObservedOperation(ctx, r, value, b, func(context.Context, budget, []repositoryInput, []memberInput) ([]memberPaths, error) {
						t.Fatal("close failure reached collection")
						return nil, nil
					}, a)
				}
				got := prepareOperation(ctx, "describe", requestJSON(t, v), start, func() time.Time { return current }, run)
				if !fired || string(got) != string(refusal("cleanup_unknown")) {
					t.Fatalf("close uncertainty erased %s", got)
				}
				if !reflect.DeepEqual(before, fixtureInventory(t, root)) {
					t.Fatal("close error wrote input")
				}
			})
		}
	}
}
