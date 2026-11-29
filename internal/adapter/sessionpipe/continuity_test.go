package sessionpipe

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

// Same histories as the immutable reviewer reproductions, with the approved
// Unknown contract at setup as well as after the missing-history transition.
func TestContinuityMissingHistory(t *testing.T) {
	for _, version := range []int{2, 3, readStateVersion} {
		for _, clear := range []bool{false, true} {
			t.Run(fmt.Sprintf("v%d/cleared=%v", version, clear), func(t *testing.T) {
				f := newFixture(t)
				f.append(line("session.started", 1, t0, nil))
				for i := 0; i < 17; i++ {
					f.append(line("attention.needed", i+2, t0, map[string]any{"attention_id": fmt.Sprintf("fictional-q-%d", i), "kind": "question"}))
				}
				assertUncertain(t, f.observe(t0))
				if clear {
					for i := 1; i < 17; i++ {
						f.append(line("attention.cleared", i+18, t0, map[string]any{"attention_id": fmt.Sprintf("fictional-q-%d", i), "how": "answered"}))
					}
					assertUncertain(t, f.observe(t0))
				}
				s := f.a.load()
				fence := s.LastSeq
				s.Version = version
				if version < readStateVersion {
					s.Binding = ""
					s.AttentionOverflow = false
				}
				if err := f.a.save(s); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(f.file, []byte(line("session.started", 1, t0, nil)), 0600); err != nil {
					t.Fatal(err)
				}
				for i := 0; i < 3; i++ {
					f.a = New(config.Sessionpipe{Session: harness + ":" + session, EventsFile: f.file}, f.a.dir)
					assertUncertain(t, f.observe(t0))
					got := f.a.load()
					if !got.AttentionOverflow || got.LastSeq != fence {
						t.Fatalf("lost latch/fence: %+v", got)
					}
				}
				// Former higher-sequence positive is intentionally replaced: no numeric
				// sequence proves sender continuity, even after retained history replay.
				f.append(line("turn.ended", 100, t0, map[string]any{"reason": "stop"}))
				assertUncertain(t, f.observe(t0))
				if err := os.Remove(f.file); err != nil {
					t.Fatal(err)
				}
				o, err := f.a.Observe(t.Context())
				if err == nil {
					t.Fatal("missing file accepted")
				}
				assertUncertain(t, o)
			})
		}
	}
}

func TestContinuityLegacyNeverCertifiesRebuild(t *testing.T) {
	for _, version := range []int{2, 3} {
		for _, hasSeq := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/%v", version, hasSeq), func(t *testing.T) {
				f := newFixture(t)
				// Foreign unbound summary is not evidence for this configured target.
				s := readState{Version: version, Seen: true, HasSeq: hasSeq, LastSeq: 18, Phase: "ended", LastTurnAt: t0, Attention: []string{idToken("foreign")}}
				if err := f.a.save(s); err != nil {
					t.Fatal(err)
				}
				got := f.a.load()
				if got.Seen || got.Phase != "" || len(got.Attention) != 0 || !got.LastTurnAt.IsZero() || !got.AttentionOverflow {
					t.Fatalf("legacy summary trusted: %+v", got)
				}
				f.append(line("session.started", 1, t0, nil), line("turn.ended", 100, t0, map[string]any{"reason": "stop"}))
				assertUncertain(t, f.observe(t0))
				// Simulate old-reader downgrade output and return, not an actual old binary.
				got = f.a.load()
				got.Version = 2
				got.Binding = ""
				got.AttentionOverflow = false
				if err := f.a.save(got); err != nil {
					t.Fatal(err)
				}
				assertUncertain(t, f.observe(t0))
			})
		}
	}
}

func TestContinuityBindingEncodingAndReuse(t *testing.T) {
	seen := map[string]bool{}
	for _, pair := range [][2]string{{"a:b", "c"}, {"a", "b:c"}, {"a", "bc"}, {"ab", "c"}, {"a\x00b", "c"}, {"a", "b\x00c"}, {"", ""}} {
		a := &Adapter{harness: pair[0], id: pair[1]}
		token := a.binding()
		if len(token) != 64 || seen[token] || token != a.binding() {
			t.Fatal("ambiguous or unstable binding")
		}
		seen[token] = true
	}
	f := newFixture(t)
	f.append(line("attention.needed", 100, t0, map[string]any{"attention_id": "fictional-pending", "kind": "question"}))
	f.observe(t0)
	f.a = New(config.Sessionpipe{Session: harness + ":" + other, EventsFile: f.file}, f.a.dir)
	s := f.a.load()
	if s.HasSeq || s.Seen || len(s.Attention) > 0 || s.Phase != "" {
		t.Fatal("foreign state reused")
	}
	f.append(lineFor(other, 0, "session.started", 1, t0, nil))
	if o := f.observe(t0); o.State != decide.Idle {
		t.Fatalf("new target did not use own history: %+v", o)
	}
}

func TestContinuityMalformedStateRemainsUntouched(t *testing.T) {
	for _, raw := range []string{`{`, `{"version":99}`, `{"version":4}`, `{"version":4,"binding":"bad"}`, `{"version":2,"lastSeq":-1}`, `{"version":3,"lastSeq":9007199254740992}`, `{"version":2,"offset":-1}`} {
		t.Run(raw, func(t *testing.T) {
			f := newFixture(t)
			if err := os.MkdirAll(f.a.dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.a.statePath(), []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			f.append(line("session.started", 1, t0, nil))
			o, err := f.a.Observe(t.Context())
			if err == nil {
				t.Fatal("invalid state accepted")
			}
			assertUncertain(t, o)
			got, _ := os.ReadFile(f.a.statePath())
			if string(got) != raw {
				t.Fatal("invalid state silently repaired")
			}
		})
	}
}

func TestContinuityReplacementRetainsKnownAttention(t *testing.T) {
	for _, mode := range []string{"truncate", "prefix", "identity"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			f.append(line("attention.needed", 18, t0, map[string]any{"attention_id": "fictional-pending", "kind": "question"}))
			f.observe(t0)
			body := line("session.started", 1, t0, nil)
			if mode == "prefix" {
				body += strings.Repeat(lineFor(other, 0, "session.heartbeat", 1, t0, nil), 8)
			}
			path := f.file
			if mode == "identity" {
				path += ".new"
			}
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			if path != f.file {
				if err := os.Rename(path, f.file); err != nil {
					t.Fatal(err)
				}
			}
			assertUncertain(t, f.observe(t0))
			s := f.a.load()
			if !s.HasSeq || s.LastSeq != 18 || len(s.Attention) != 1 || !s.AttentionOverflow {
				t.Fatalf("lost known evidence: %+v", s)
			}
		})
	}
}

func TestContinuityUnboundWakeHoldPreservesSpacing(t *testing.T) {
	f := newFixture(t)
	if err := f.a.saveAsk(askRecord{StartedAt: t0, Outcome: "refused", Code: "ask_off"}); err != nil {
		t.Fatal(err)
	}
	f.append(line("turn.ended", 1, t0.Add(time.Minute), map[string]any{"reason": "stop"}))
	f.observe(t0.Add(time.Minute))
	// WakeHold only has a directory, not configured identity. It must not use
	// this bound record for an early release. Existing interval still expires.
	for _, tc := range []struct {
		at   time.Duration
		held bool
	}{{time.Minute, true}, {59 * time.Minute, true}, {time.Hour, false}, {2 * time.Hour, false}} {
		held, _, _, _ := WakeHold(f.a.dir, t0.Add(tc.at), time.Hour)
		if held != tc.held {
			t.Fatalf("at %v held=%v", tc.at, held)
		}
	}
	b, _ := os.ReadFile(f.a.statePath())
	var saved map[string]any
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	if saved["binding"] != f.a.binding() {
		t.Fatal("hold lookup mutated state")
	}
}
