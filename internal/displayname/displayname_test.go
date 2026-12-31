package displayname

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/state"
)

func TestResolveDisplayLabelPolicy(t *testing.T) {
	const slug, thread = "example-old-route", "thr_examplecurrent"
	for _, tc := range []struct {
		name         string
		record       *state.DisplayName
		err          error
		thread       string
		title        *state.ThreadTitle
		want, source string
	}{
		{name: "slug fallback", want: slug, source: "slug"},
		{name: "current title", thread: thread, title: &state.ThreadTitle{Thread: thread, Title: "Example work (Codex)"}, want: "Example work (Codex)", source: state.DisplayNameThreadTitle},
		{name: "other thread", thread: thread, title: &state.ThreadTitle{Thread: "thr_exampleold", Title: "Old work"}, want: slug, source: "slug"},
		{name: "unknown destination", title: &state.ThreadTitle{Thread: thread, Title: "Old work"}, want: slug, source: "slug"},
		{name: "unknown provenance pinned", record: &state.DisplayName{Name: "Pinned work", Source: "legacy_unknown"}, thread: thread, title: &state.ThreadTitle{Thread: thread, Title: "New work"}, want: "Pinned work", source: "legacy_unknown"},
		{name: "invalid provenance file", err: errors.New("unavailable"), thread: thread, title: &state.ThreadTitle{Thread: thread, Title: "New work"}, want: slug, source: "slug"},
		{name: "auto inheritance fallback", record: &state.DisplayName{Name: "Inherited work", Source: state.DisplayNameInheritedTitle}, want: "Inherited work", source: state.DisplayNameInheritedTitle},
		{name: "blank title", thread: thread, title: &state.ThreadTitle{Thread: thread, Title: "\x00\u202e\n"}, want: slug, source: "slug"},
		{name: "unsafe custom tokens", record: &state.DisplayName{Name: "Work\nhttps://example.com/private\x1b", Source: state.DisplayNameSet}, want: "Work [hidden]", source: state.DisplayNameSet},
		{name: "continued by name", thread: thread, title: &state.ThreadTitle{Thread: thread, Title: "Example Notes · Coordinator (Claude Code) · continued 0a1b2c3d"}, want: "Example Notes · Coordinator (Claude Code)", source: state.DisplayNameThreadTitle},
		{name: "earlier handoff title", thread: thread, title: &state.ThreadTitle{Thread: thread, Title: "From “Repair the example index” · keepgoing: example-old-route (continued, 0a1b2c3d)"}, want: "Repair the example index", source: state.DisplayNameThreadTitle},
		{name: "a person's own continued", thread: thread, title: &state.ThreadTitle{Thread: thread, Title: "Example work · continued tomorrow"}, want: "Example work · continued tomorrow", source: state.DisplayNameThreadTitle},
		{name: "long current title", thread: thread, title: &state.ThreadTitle{Thread: thread, Title: strings.Repeat("界", 200)}, want: strings.Repeat("界", state.MaxDisplayName), source: state.DisplayNameThreadTitle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, source := Resolve(slug, tc.thread, tc.record, tc.err, tc.title)
			if got != tc.want || source != tc.source {
				t.Fatalf("Resolve = %q (%s), want %q (%s)", got, source, tc.want, tc.source)
			}
			if !utf8.ValidString(got) || utf8.RuneCountInString(got) > state.MaxDisplayName || strings.ContainsAny(got, "\r\n\x00\x1b\u202e") {
				t.Fatalf("unbounded or unsafe label: %q", got)
			}
		})
	}
}

func TestContinuedTitleNamesTheNewProviderOnly(t *testing.T) {
	for _, tc := range []struct{ name, provider, want string }{
		{"Example Notes · Coordinator (Codex)", "claude-code", "Example Notes · Coordinator (Claude Code) · continued 0a1b2c3d"},
		{"Example Notes · Coordinator 2 (Claude Code)", "codex", "Example Notes · Coordinator 2 (Codex) · continued 0a1b2c3d"},
		{"Codex Tools · Coordinator (Codex)", "claude-code", "Codex Tools · Coordinator (Claude Code) · continued 0a1b2c3d"},
		{"Example Notes · index (Codex)", "claude-code", "Example Notes · index · continued 0a1b2c3d"},
		{"Repair the example index", "claude-code", "Repair the example index · continued 0a1b2c3d"},
	} {
		got := ContinuedTitle(tc.name, tc.provider, "0a1b2c3d")
		if got != tc.want {
			t.Errorf("ContinuedTitle(%q, %q) = %q, want %q", tc.name, tc.provider, got, tc.want)
		}
		if again := ContinuedTitle(WithoutContinuation(got), tc.provider, "0a1b2c3d"); again != got {
			t.Errorf("a second handoff gives %q", again)
		}
	}
}
