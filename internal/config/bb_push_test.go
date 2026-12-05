package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBBPushConfigDefaultsAndExclusiveBinding(t *testing.T) {
	cli := filepath.Join(t.TempDir(), "fictional-bb")
	raw := valid + "  report:\n    format: bb-push\n    bb_push:\n      cli: " + cli + "\n      thread: thr_example123\n      project: proj_example\n      environment: env_example\n      host: host_example\n"
	// The base fixture names its own thread; bind this explicit destination to it.
	raw = strings.ReplaceAll(raw, "thr_example123", "t")
	c, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if c.Loop.Report.Scheme != "bb-push" || c.Loop.Report.URLEnv != "" || c.Loop.Report.SecretEnv != "" || len(c.Loop.Report.Events) != 3 {
		t.Fatalf("defaults %+v", c.Loop.Report)
	}
	for _, change := range []struct{ old, new string }{
		{"format: bb-push", "format: standard"}, {"thread: t", "thread: other"},
		{"format: bb-push", "format: bb-push\n    events: [all]"},
		{"format: bb-push", "format: bb-push\n    events: [error]"},
		{"format: bb-push", "format: bb-push\n    secret_file: private.env"},
		{"format: bb-push", "format: bb-push\n    delivery: pending"},
		{"cli: " + cli, "cli: bb"}, {"host: host_example", "host: ''"},
	} {
		if _, err := Parse([]byte(strings.Replace(raw, change.old, change.new, 1))); err == nil {
			t.Errorf("accepted %s", change.new)
		}
	}
	if _, err := Parse([]byte(valid)); err != nil {
		t.Fatal(err)
	}
}
