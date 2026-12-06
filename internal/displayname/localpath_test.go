package displayname

import (
	"strings"
	"testing"
)

// All paths below are fictional.
func TestMaskLocalPaths(t *testing.T) {
	cases := []struct{ in, want string }{
		{"open /Users/example-user/.config/looptender/example-loop/looptender.yaml: permission denied",
			"open [path]/looptender.yaml: permission denied"},
		{"note at /home/example-user/.bb/thread-storage/thr_example/notes.md.",
			"note at [path]/notes.md."},
		{"waiting in ~/.bb/thread-storage/thr_example", "waiting in [path]"},
		{"home is /Users/example.user", "home is [path]"},
		{`read "C:\Users\example\AppData\Roaming\looptender\state.json"`, `read "[path]/state.json"`},
		{`share \\example-host\share\loops\a.log`, `share [path]/a.log`},
		{"see file:///Users/example-user/work/plan.md", "see [path]/plan.md"},
		{"climbed ../../example-user/secrets", "climbed [path]"},
		{"~example-user/projects", "[path]"},
		{"handed to the new thread: send /status", "handed to the new thread: send /status"},
		{"see https://example.com/a/b and docs/plan.md, route claude/opus at v0.4.0",
			"see https://example.com/a/b and docs/plan.md, route claude/opus at v0.4.0"},
		{"no_progress_timeout", "no_progress_timeout"},
		{"key:/Users/example-user/a/b", "key:[path]"},
		{"(see:/Users/example-user/a)", "(see:[path])"},
		{"err:/home/example-user/.config/looptender/looptender.yaml", "err:[path]/looptender.yaml"},
		{"see https://example.com/a/b at 12:30", "see https://example.com/a/b at 12:30"},
	}
	for _, c := range cases {
		got, changed := MaskLocalPaths(c.in)
		if got != c.want || changed != (c.in != c.want) {
			t.Errorf("MaskLocalPaths(%q) = %q, %v; want %q", c.in, got, changed, c.want)
		}
		if strings.Contains(got, "example-user") || strings.Contains(got, "thread-storage") {
			t.Errorf("MaskLocalPaths(%q) left a local identifier: %q", c.in, got)
		}
	}
}
