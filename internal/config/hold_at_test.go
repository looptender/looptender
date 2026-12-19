package config

import (
	"strings"
	"testing"
)

func TestHoldAtConfigValidation(t *testing.T) {
	baseNoFallbacks := `
version: 1
loop:
  name: example-loop
  state_dir: /fictional/state
  adapter: bb
  provider: claude-code
  bb: { thread: thr_example }
  prompt: continue
`

	t.Run("off by default", func(t *testing.T) {
		cfg, err := Parse([]byte(baseNoFallbacks))
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		if cfg.Loop.HoldAt != nil {
			t.Fatalf("expected HoldAt nil by default, got %+v", cfg.Loop.HoldAt)
		}
	})

	t.Run("valid share without window or fallbacks", func(t *testing.T) {
		cfg, err := Parse([]byte(baseNoFallbacks + "  hold_at:\n    share: 0.8\n"))
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		if cfg.Loop.HoldAt == nil || cfg.Loop.HoldAt.Share != 0.8 || cfg.Loop.HoldAt.Window != "" {
			t.Fatalf("HoldAt = %+v", cfg.Loop.HoldAt)
		}
	})

	t.Run("valid share=1 and named window with colon and punctuation", func(t *testing.T) {
		cfg, err := Parse([]byte(baseNoFallbacks + "  hold_at:\n    window: claude:seven_day-1.0\n    share: 1.0\n"))
		if err != nil {
			t.Fatalf("Parse() error = %v", err)
		}
		if cfg.Loop.HoldAt == nil || cfg.Loop.HoldAt.Share != 1.0 || cfg.Loop.HoldAt.Window != "claude:seven_day-1.0" {
			t.Fatalf("HoldAt = %+v", cfg.Loop.HoldAt)
		}
	})

	for _, tc := range []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "zero share",
			yaml: baseNoFallbacks + "  hold_at:\n    share: 0\n",
			want: "loop.hold_at.share",
		},
		{
			name: "missing share",
			yaml: baseNoFallbacks + "  hold_at:\n    window: seven_day\n",
			want: "loop.hold_at.share",
		},
		{
			name: "negative share",
			yaml: baseNoFallbacks + "  hold_at:\n    share: -0.1\n",
			want: "loop.hold_at.share",
		},
		{
			name: "share above 1",
			yaml: baseNoFallbacks + "  hold_at:\n    share: 1.01\n",
			want: "loop.hold_at.share",
		},
		{
			name: "NaN share",
			yaml: baseNoFallbacks + "  hold_at:\n    share: .nan\n",
			want: "loop.hold_at.share",
		},
		{
			name: "positive Inf share",
			yaml: baseNoFallbacks + "  hold_at:\n    share: .inf\n",
			want: "loop.hold_at.share",
		},
		{
			name: "negative Inf share",
			yaml: baseNoFallbacks + "  hold_at:\n    share: -.inf\n",
			want: "loop.hold_at.share",
		},
		{
			name: "window with whitespace",
			yaml: baseNoFallbacks + "  hold_at:\n    window: \"seven day\"\n    share: 0.8\n",
			want: "loop.hold_at.window",
		},
		{
			name: "window with control char",
			yaml: baseNoFallbacks + "  hold_at:\n    window: \"seven\\nday\"\n    share: 0.8\n",
			want: "loop.hold_at.window",
		},
		{
			name: "window with slash",
			yaml: baseNoFallbacks + "  hold_at:\n    window: \"seven/day\"\n    share: 0.8\n",
			want: "loop.hold_at.window",
		},
		{
			name: "window too long",
			yaml: baseNoFallbacks + "  hold_at:\n    window: " + strings.Repeat("a", 65) + "\n    share: 0.8\n",
			want: "loop.hold_at.window",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse() err = %v, want %q", err, tc.want)
			}
		})
	}
}
