package config

import (
	"fmt"
	"strings"
	"testing"
)

func TestNoProgressConfig(t *testing.T) {
	for _, tc := range []struct {
		duration string
		repos    bool
		valid    bool
	}{{"0s", false, true}, {"1h", true, true}, {"1m", true, true}, {"1h", false, false}, {"-1h", true, false}, {"1s", true, false}} {
		text := valid + fmt.Sprintf("  limits: {no_progress_timeout: %s}\n", tc.duration)
		if tc.repos {
			text += "  progress: {repositories: [/example/repo]}\n"
		}
		_, err := Parse([]byte(text))
		if (err == nil) != tc.valid {
			t.Fatalf("%+v %v", tc, err)
		}
	}
}

func TestIdleSpacingConfig(t *testing.T) {
	c, err := Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	if first, max := c.Loop.Progress.IdleSpacingWaits(); first != 0 || max != 0 {
		t.Fatalf("default is not off: %v %v", first, max)
	}
	for _, tc := range []struct {
		block      string
		valid      bool
		first, max string
	}{
		{"{}", true, "10m0s", "2h0m0s"},
		{"{first: 5m}", true, "5m0s", "2h0m0s"},
		{"{first: 3h}", true, "3h0m0s", "3h0m0s"},
		{"{first: 15m, max: 1h}", true, "15m0s", "1h0m0s"},
		{"{first: 30s}", false, "", ""},
		{"{first: 1h, max: 30m}", false, "", ""},
		{"{max: 25h}", false, "", ""},
		{"{every: 5m}", false, "", ""},
	} {
		c, err := Parse([]byte(valid + "  progress: {idle_spacing: " + tc.block + "}\n"))
		if (err == nil) != tc.valid {
			t.Fatalf("%s: %v", tc.block, err)
		}
		if err != nil {
			continue
		}
		first, max := c.Loop.Progress.IdleSpacingWaits()
		if first.String() != tc.first || max.String() != tc.max {
			t.Fatalf("%s: %v %v", tc.block, first, max)
		}
	}
}

func TestIdleSpacingHoldAfterConfig(t *testing.T) {
	c, err := Parse([]byte(valid))
	if err != nil || c.Loop.Progress.IdleSpacingHoldAfter() != 0 {
		t.Fatalf("default is not off: %v %v", c.Loop.Progress.IdleSpacingHoldAfter(), err)
	}
	const repos = "repositories: [/example/repo], "
	for _, tc := range []struct {
		block string
		valid bool
		want  int
	}{
		{"{idle_spacing: {}}", true, 0},
		{"{idle_spacing: {hold_after: 0}}", true, 0},
		{"{" + repos + "idle_spacing: {hold_after: 0}}", true, 0},
		{"{" + repos + "idle_spacing: {hold_after: 1}}", true, 1},
		{"{" + repos + "idle_spacing: {first: 15m, max: 1h, hold_after: 6}}", true, 6},
		{"{" + repos + "idle_spacing: {hold_after: 1000}}", true, 1000},
		{"{" + repos + "idle_spacing: {hold_after: 1001}}", false, 0},
		{"{" + repos + "idle_spacing: {hold_after: -1}}", false, 0},
		{"{" + repos + "idle_spacing: {hold_after: 2.5}}", false, 0},
		{"{" + repos + "idle_spacing: {hold_after: yes}}", false, 0},
		// Without repositories looptender cannot see a commit: refused,
		// with the key and what it needs named.
		{"{idle_spacing: {hold_after: 3}}", false, 0},
		{"{repositories: [], idle_spacing: {hold_after: 3}}", false, 0},
	} {
		c, err := Parse([]byte(valid + "  progress: " + tc.block + "\n"))
		if (err == nil) != tc.valid {
			t.Fatalf("%s: %v", tc.block, err)
		}
		if err == nil && c.Loop.Progress.IdleSpacingHoldAfter() != tc.want {
			t.Fatalf("%s: %d", tc.block, c.Loop.Progress.IdleSpacingHoldAfter())
		}
	}
	_, err = Parse([]byte(valid + "  progress: {idle_spacing: {hold_after: 3}}\n"))
	if err == nil || !strings.Contains(err.Error(), "loop.progress.idle_spacing.hold_after needs loop.progress.repositories") {
		t.Fatalf("refusal does not name the key and what it needs: %v", err)
	}
}
