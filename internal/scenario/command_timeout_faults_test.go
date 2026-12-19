package scenario

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

func (w *World) hangNext(key string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.world, "hang."+key), nil, 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *World) boundedTick(maxWait time.Duration) (*Step, time.Duration) {
	w.t.Helper()
	w.settle()
	ctx, cancel := context.WithTimeout(context.Background(), maxWait)
	defer cancel()
	start := time.Now()
	cmd := exec.CommandContext(ctx, keepgoingBin, "tick", "-c", w.Config, "--now", w.stamp())
	cmd.Dir = w.Root
	cmd.Env = append(append([]string{}, w.env...), "BB_THREAD_ID=")
	cmd.WaitDelay = 5 * time.Second
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	elapsed := time.Since(start)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		w.t.Fatalf("tick exceeded outer bound %s (elapsed %s)\nstdout: %s\nstderr: %s", maxWait, elapsed, out.String(), errb.String())
	}
	code := 0
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		code = exit.ExitCode()
	case err != nil:
		w.t.Fatalf("tick failed to run: %v", err)
	}
	r := Result{Args: []string{"tick", "-c", w.Config, "--now", w.stamp()}, Code: code, Stdout: out.String(), Stderr: errb.String()}
	var line map[string]any
	if r.Code == 0 {
		if err := json.Unmarshal([]byte(strings.TrimSpace(r.Stdout)), &line); err != nil {
			w.t.Fatalf("tick output is not one JSON line: %v\n%s", err, r.Stdout)
		}
	}
	return w.record("tick", r, line), elapsed
}

func (w *World) replaceEnv(name, value string) {
	prefix := name + "="
	for i, kv := range w.env {
		if strings.HasPrefix(kv, prefix) {
			w.env[i] = prefix + value
			return
		}
	}
	w.env = append(w.env, prefix+value)
}

func (w *World) installGitProxy(t *testing.T) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "gitbin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(w.bin, "bb"+exe)
	dst := filepath.Join(dir, "git"+exe)
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	w.replaceEnv("PATH", dir+string(os.PathListSeparator)+w.bin)
	w.replaceEnv("SCENARIO_REAL_GIT", filepath.Join(w.bin, "git"+exe))
}

func TestCommandTimeoutFaults(t *testing.T) {
	t.Parallel()

	t.Run("bb observe timeout", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		w.AllowSignalExits = true
		w.Init("await_user", "error")
		w.Control("enable")
		w.hangNext("bb.show")
		w.Advance(time.Minute)

		s, elapsed := w.boundedTick(50 * time.Second)
		w.Check(s, "observe hang finishes bounded with failed unknown check and no sends", all(
			exit(s, 0),
			action(s, "none"),
			holds(s),
			nothingSent(s),
			check(s.Tick["outcome"] == "failed", "outcome %v, want failed", s.Tick["outcome"]),
			check(s.Tick["state"] == "unknown", "state %v, want unknown", s.Tick["state"]),
			check(s.Status.State.LastCheck.Outcome == "failed", "status lastCheck outcome %q, want failed", s.Status.State.LastCheck.Outcome),
			check(bbCommands(s, "show") == 1, "bb thread show ran %d times, want 1", bbCommands(s, "show")),
			check(elapsed < 45*time.Second, "tick took %s, expected bounded under 45s", elapsed),
		))

		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "loop recovers cleanly once bb answers again", all(
			exit(s, 0),
			action(s, "wake"),
			holds(s),
			sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"}),
		))
	})

	t.Run("bb observe timeout preserves stop hold", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		w.AllowSignalExits = true
		w.Init("await_user", "stop")
		w.Control("enable")
		w.Advance(time.Minute)
		w.setupWake(primaryThread)
		w.Control("stop")
		w.hangNext("bb.show")
		w.Advance(time.Minute)

		s, elapsed := w.boundedTick(50 * time.Second)
		w.Check(s, "stop hold is preserved when observe hangs", all(
			exit(s, 0),
			action(s, "none"),
			holds(s, "stop"),
			nothingSent(s),
			check(s.Tick["outcome"] == "failed", "outcome %v, want failed", s.Tick["outcome"]),
			check(s.Tick["state"] == "unknown", "state %v, want unknown", s.Tick["state"]),
			check(bbCommands(s, "show") == 1, "bb thread show ran %d times, want 1", bbCommands(s, "show")),
			check(bbCommands(s, "stop") == 0, "bb thread stop ran %d times, want 0", bbCommands(s, "stop")),
			check(elapsed < 45*time.Second, "tick took %s, expected bounded under 45s", elapsed),
		))

		w.Advance(time.Minute)
		s = w.Tick()
		w.Check(s, "stop completes cleanly once bb answers again", all(
			exit(s, 0),
			holds(s, "stop"),
			check(bbCommands(s, "stop") == 1, "bb thread stop ran %d times, want 1", bbCommands(s, "stop")),
		))
	})

	t.Run("bb send timeout", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		w.AllowSignalExits = true
		w.Init("await_user")
		w.EditConfig(func(l map[string]any) {
			l["limits"] = map[string]any{"max_sends": 1}
		})
		w.Control("enable")
		w.hangNext("bb.tell")
		w.Advance(time.Minute)

		s, elapsed := w.boundedTick(50 * time.Second)
		used, err := state.LoadSends(w.runtimeDir())
		if err != nil {
			t.Fatalf("load sends.json: %v", err)
		}
		st, err := state.Load(w.runtimeDir())
		if err != nil {
			t.Fatalf("load state.json: %v", err)
		}
		w.Check(s, "hung bb send is bounded and accounted before the call", all(
			exit(s, 0),
			action(s, "wake"),
			holds(s),
			check(s.Tick["outcome"] == "failed", "outcome %v, want failed", s.Tick["outcome"]),
			check(bbCommands(s, "tell") == 1, "bb thread tell ran %d times, want 1", bbCommands(s, "tell")),
			check(used == 1, "sends.json used=%d, want 1", used),
			check(st.LastPromptSend != nil && st.LastPromptSend.Outcome == "adapter_error", "lastPromptSend=%+v, want adapter_error", st.LastPromptSend),
			check(elapsed < 45*time.Second, "tick took %s, expected bounded under 45s", elapsed),
		))

		w.Advance(time.Minute)
		s = w.Tick()
		usedAfter, err := state.LoadSends(w.runtimeDir())
		if err != nil {
			t.Fatalf("load sends.json after follow-up: %v", err)
		}
		w.Check(s, "next check honors max_sends and does not duplicate the timed-out send", all(
			exit(s, 0),
			action(s, "await_user"),
			holds(s, "awaitingUser"),
			nothingSent(s),
			reasonHas(s, "loop send limit reached"),
			check(bbCommands(s, "tell") == 0, "bb thread tell ran %d times, want 0", bbCommands(s, "tell")),
			check(usedAfter == 1, "sends.json used=%d, want 1", usedAfter),
		))

		w.EditConfig(func(l map[string]any) {
			l["limits"] = map[string]any{"max_sends": 2}
		})
		w.Control("resume")
		w.Advance(time.Minute)
		s = w.Tick()
		usedRecovered, err := state.LoadSends(w.runtimeDir())
		if err != nil {
			t.Fatalf("load sends.json after recovery: %v", err)
		}
		stRecovered, err := state.Load(w.runtimeDir())
		if err != nil {
			t.Fatalf("load state.json after recovery: %v", err)
		}
		w.Check(s, "loop recovers cleanly once bb stops hanging", all(
			exit(s, 0),
			action(s, "wake"),
			holds(s),
			sentExactly(s, Send{Kind: "tell", Thread: primaryThread, Mode: "auto"}),
			check(usedRecovered == 2, "sends.json used=%d, want 2", usedRecovered),
			check(stRecovered.LastPromptSend != nil && stRecovered.LastPromptSend.Outcome == "adapter_returned", "lastPromptSend=%+v, want adapter_returned", stRecovered.LastPromptSend),
		))
	})

	t.Run("fallback probe timeout", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		w.AllowSignalExits = true
		w.Thread(altThread)
		w.Init("handoff", "switch_back", "await_user", "degraded", "recovered", "complete")
		fastFallbacks := strings.Replace(fallbacksFile(existingFallback), "probe: {every: 4h, ttl: 6h, timeout: 10s}", "probe: {every: 10m, ttl: 15m, timeout: 2s}", 1)
		w.Fallbacks(fastFallbacks, func(l map[string]any) {
			l["group"] = "claude-account-a"
			errs, _ := l["errors"].(map[string]any)
			errs["failover_on"] = []string{"rate_limit"}
			l["switch_back"] = map[string]any{"enabled": true, "min_after": "1h", "retry_every": "30m"}
			l["probe"] = map[string]any{"cli": w.BinPath("claude")}
		})
		primary := w.Thread(primaryThread)
		w.Control("enable")
		w.Advance(time.Minute)
		w.setupWake(primaryThread)

		w.Advance(20 * time.Minute)
		primary.RateLimited(w.Now.Add(5 * time.Hour))
		w.hangNext("probe")
		w.Advance(time.Minute)

		s, elapsed := w.boundedTick(20 * time.Second)
		reg, err := health.Load(w.runtimeDir())
		if err != nil {
			t.Fatalf("load health.json: %v", err)
		}
		entry := reg.Candidates[altCandidate]
		w.Check(s, "hung probe times out cleanly without promoting fallback", all(
			exit(s, 0),
			targetIs(s, "primary", primaryThread),
			nothingSent(s),
			check(len(s.Probes) >= 1, "expected fallback probe to run, got %d probes", len(s.Probes)),
			check(entry != nil && entry.Last != nil && !entry.Last.OK && entry.Last.TimedOut && entry.Last.Detail == "timeout", "health entry=%+v, want timedOut=true detail=timeout", entry),
			check(elapsed < 15*time.Second, "tick took %s, expected bounded under 15s", elapsed),
		))

		w.Advance(15 * time.Minute)
		s = w.Tick()
		w.Check(s, "healthy follow-up probe promotes fallback cleanly", all(
			exit(s, 0),
			action(s, "handoff"),
			targetIs(s, altCandidate, altThread),
			sentExactly(s, Send{Kind: "tell", Thread: altThread, Mode: "auto"}),
		))
	})

	t.Run("git progress fingerprint timeout", func(t *testing.T) {
		t.Parallel()
		w := NewWorld(t, scenarioStart)
		w.AllowSignalExits = true
		w.Init("await_user")
		w.EditConfig(func(l map[string]any) {
			l["limits"] = map[string]any{"no_progress_timeout": "1h"}
		})
		w.Control("enable")
		w.Advance(time.Minute)
		w.setupWake(primaryThread)
		w.Thread(primaryThread).FinishTurn()

		beforeProg, err := os.ReadFile(filepath.Join(w.runtimeDir(), "progress.json"))
		if err != nil {
			t.Fatalf("read baseline progress.json: %v", err)
		}
		var baseProg state.Progress
		if err := json.Unmarshal(beforeProg, &baseProg); err != nil {
			t.Fatalf("parse baseline progress.json: %v", err)
		}

		w.installGitProxy(t)
		w.hangNext("git")
		w.Advance(20 * time.Minute)

		s, elapsed := w.boundedTick(30 * time.Second)
		var gitCalls [][]string
		readLines(t, filepath.Join(w.world, "git-calls.jsonl"), &gitCalls)
		afterProg, err := os.ReadFile(filepath.Join(w.runtimeDir(), "progress.json"))
		if err != nil {
			t.Fatalf("read progress.json after git hang: %v", err)
		}
		var curProg state.Progress
		if err := json.Unmarshal(afterProg, &curProg); err != nil {
			t.Fatalf("parse progress.json after git hang: %v", err)
		}
		w.Check(s, "hung git fingerprint finishes bounded without fabricating progress", all(
			exit(s, 0),
			holds(s),
			check(len(gitCalls) >= 1, "expected git proxy to be called, got %d calls", len(gitCalls)),
			check(curProg.ChangedAt.Equal(baseProg.ChangedAt), "progress ChangedAt moved from %s to %s during git timeout", baseProg.ChangedAt, curProg.ChangedAt),
			check(state.SameProgress(baseProg.Fingerprint, curProg.Fingerprint), "progress Fingerprint changed during git timeout: %q -> %q", baseProg.Fingerprint, curProg.Fingerprint),
			check(elapsed < 25*time.Second, "tick took %s, expected bounded under 25s", elapsed),
		))

		w.Control("pause")
		w.hangNext("git")
		w.Advance(20 * time.Minute)
		s, elapsed = w.boundedTick(30 * time.Second)
		w.Check(s, "existing pause hold is preserved when git hangs", all(
			exit(s, 0),
			action(s, "none"),
			holds(s, "paused"),
			nothingSent(s),
			check(elapsed < 25*time.Second, "tick took %s, expected bounded under 25s", elapsed),
		))
	})

	t.Run("webhook report timeout", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		var hits atomic.Int64
		srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			hits.Add(1)
			select {
			case <-req.Context().Done():
			case <-release:
			}
		}))
		t.Cleanup(func() {
			close(release)
			srv.Close()
		})

		w := NewWorld(t, scenarioStart)
		w.Init("await_user")
		w.replaceEnv("KEEPGOING_WEBHOOK_URL", srv.URL)
		w.EditConfig(func(l map[string]any) {
			errs, _ := l["errors"].(map[string]any)
			errs["max_reprompts"] = 1
			l["report"] = map[string]any{"events": []string{"await_user"}, "timeout": "1s"}
		})
		w.Control("enable")
		failingTurns(w.Thread(primaryThread))
		w.Advance(time.Minute)
		s := w.Tick()
		w.Check(s, "initial reprompt uses the one allowed attempt", all(
			exit(s, 0),
			action(s, "reprompt"),
			sentExactly(s, Send{Kind: "retry", Thread: primaryThread}),
		))

		w.Advance(11 * time.Minute)
		s, elapsed := w.boundedTick(20 * time.Second)
		deliveries, err := report.LoadDeliveries(w.runtimeDir())
		if err != nil {
			t.Fatalf("load deliveries.json: %v", err)
		}
		hitsAfterFirst := hits.Load()
		w.Check(s, "hung webhook finishes bounded, preserves hold, and records delivery failure", all(
			exit(s, 0),
			action(s, "await_user"),
			holds(s, "awaitingUser"),
			nothingSent(s),
			check(hitsAfterFirst >= 1, "expected webhook server to receive request, got %d", hitsAfterFirst),
			check(len(deliveries.Records) == 1, "deliveries.json records=%d, want 1", len(deliveries.Records)),
			check(len(deliveries.Records) == 1 && deliveries.Records[0].Event == "await_user" && deliveries.Records[0].Outcome == "transport_failed", "delivery record=%+v", deliveries.Records),
			check(elapsed < 15*time.Second, "tick took %s, expected bounded under 15s", elapsed),
		))

		w.Advance(time.Minute)
		s = w.Tick()
		deliveriesAfter, err := report.LoadDeliveries(w.runtimeDir())
		if err != nil {
			t.Fatalf("load deliveries.json after follow-up: %v", err)
		}
		w.Check(s, "next check keeps hold and does not retry or duplicate the report", all(
			exit(s, 0),
			action(s, "none"),
			holds(s, "awaitingUser"),
			nothingSent(s),
			noCalls(s),
			check(hits.Load() == hitsAfterFirst, "webhook received %d requests after follow-up, want %d", hits.Load(), hitsAfterFirst),
			check(len(deliveriesAfter.Records) == 1, "deliveries.json records=%d, want 1", len(deliveriesAfter.Records)),
		))
	})
}
