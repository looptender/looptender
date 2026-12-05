package report

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/looptender/looptender/internal/config"
)

var errBBPush = errors.New("BB notification unavailable or unconfirmed; no automatic retry")

const maxBBMetadata = 256 * 1024

type bbPush struct {
	cfg config.Report
	dir string
}

func newBBPush(cfg config.Report, dir string) (Reporter, error) {
	r := &bbPush{cfg: cfg, dir: dir}
	if cfg.ValidateBBPush() != nil || cfg.Timeout.Duration <= 0 {
		return r, errBBPush
	}
	if _, err := resolveBBPushCLI(cfg.BBPush.CLI, os.Getenv("BB_CLI")); err != nil {
		return r, err
	}
	return r, nil
}

func (r *bbPush) Dropped(e Event) error {
	if !r.cfg.ReportsEvent(e.Type) {
		return nil
	}
	now := time.Now().UTC()
	_, err := saveDelivery(r.dir, Delivery{Event: eventName(e.Type), StartedAt: now, UpdatedAt: now, Outcome: "not_sent", Receipt: "unverified", Attempts: []Attempt{}})
	return err
}

func (r *bbPush) Report(ctx context.Context, e Event) error {
	if !r.cfg.ReportsEvent(e.Type) {
		return nil
	}
	if r.cfg.ValidateBBPush() != nil || r.cfg.Timeout.Duration <= 0 {
		return errors.Join(errBBPush, ErrNoRetry)
	}
	ctx, cancel := context.WithTimeout(ctx, r.cfg.Timeout.Duration)
	defer cancel()
	now := time.Now().UTC()
	d := Delivery{Event: eventName(e.Type), StartedAt: now, UpdatedAt: now, Outcome: "prepared", Receipt: "unverified", Attempts: []Attempt{}}
	save := func() error {
		seq, err := saveDelivery(r.dir, d)
		if err == nil {
			d.Sequence = seq
		}
		return err
	}
	// Unlike legacy diagnostic-only HTTP history, BB refuses before any process
	// when its evidence cannot be persisted. Episode ownership stays with callers.
	if err := save(); err != nil {
		return errors.Join(err, ErrNoRetry)
	}
	fail := func(outcome string) error {
		d.Outcome = outcome
		d.UpdatedAt = time.Now().UTC()
		return errors.Join(errBBPush, ErrNoRetry, save())
	}
	b := r.cfg.BBPush
	meta, err := bbPushRun(ctx, b.CLI, maxBBMetadata, "thread", "show", b.Thread, "--json")
	if err != nil || !bbPushThreadMatches(meta, *b) {
		return fail("setup_failed")
	}
	levelRaw, err := bbPushRun(ctx, b.CLI, maxBBPushReply, "push-notifications", "thread", b.Thread, "--json")
	level, ok := bbPushLevel(levelRaw, b.Thread)
	if err != nil || !ok {
		return fail("setup_failed")
	}
	if level == "muted" || (level == "input-only" && e.Type == "complete") {
		return fail("not_sent")
	}
	// Preferences and identity may change after this read. BB manual send has no
	// conditional/mute-aware transaction; this is explicitly not atomic enforcement.
	d.Outcome = "attempt_started"
	d.UpdatedAt = time.Now().UTC()
	d.Attempts = []Attempt{{StartedAt: d.UpdatedAt, Outcome: "unconfirmed"}}
	if err := save(); err != nil {
		return errors.Join(err, ErrNoRetry)
	}
	title, body := bbPushContent(e, r.cfg.Source)
	reply, err := bbPushRun(ctx, b.CLI, maxBBPushReply, "push-notifications", "send", "--title", title, "--body", body, "--thread", b.Thread, "--json")
	d.Outcome = "process_accepted"
	if err != nil {
		d.Outcome = "process_failed"
	} else if !validBBPushReply(reply) {
		d.Outcome = "process_protocol_failed"
	}
	d.UpdatedAt = time.Now().UTC()
	d.Attempts[0].FinishedAt = d.UpdatedAt
	d.Attempts[0].Outcome = d.Outcome
	historyErr := save()
	if d.Outcome != "process_accepted" || historyErr != nil {
		return errors.Join(errBBPush, ErrNoRetry, historyErr)
	}
	return nil
}

// Bounded writer drains excess output without retaining it. stderr is discarded.
type bbPushOutput struct {
	bytes.Buffer
	max      int
	overflow bool
}

func (w *bbPushOutput) Write(p []byte) (int, error) {
	n := len(p)
	remaining := w.max - w.Len()
	if n > remaining {
		w.overflow = true
		p = p[:remaining]
	}
	_, _ = w.Buffer.Write(p)
	return n, nil
}
func bbPushRun(ctx context.Context, selected string, max int, args ...string) ([]byte, error) {
	cli, err := resolveBBPushCLI(selected, os.Getenv("BB_CLI"))
	if err != nil {
		return nil, errBBPush
	}
	if ctx.Err() != nil {
		return nil, errBBPush
	}
	cmd := exec.CommandContext(ctx, cli, args...)
	// Inherit identity/credentials untouched; never execute memory text or shell.
	out := &bbPushOutput{max: max}
	cmd.Stdout = out
	cmd.WaitDelay = 2 * time.Second // inherited pipes cannot hold the check indefinitely
	err = cmd.Run()
	if err != nil || ctx.Err() != nil || out.overflow {
		return nil, errBBPush
	}
	return out.Bytes(), nil
}

// Reject duplicate keys (including consumed nested fields), trailing values and
// excessive nesting before projection. Unknown unrelated metadata remains data.
func bbPushJSON(raw []byte, max int) bool {
	if len(raw) == 0 || len(raw) > max {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var walk func(int) bool
	walk = func(depth int) bool {
		if depth > 64 {
			return false
		}
		t, err := d.Token()
		if err != nil {
			return false
		}
		delim, ok := t.(json.Delim)
		if !ok {
			return true
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				key, err := d.Token()
				k, ok := key.(string)
				if err != nil || !ok || seen[k] {
					return false
				}
				seen[k] = true
				if !walk(depth + 1) {
					return false
				}
			}
			end, err := d.Token()
			return err == nil && end == json.Delim('}')
		case '[':
			for d.More() {
				if !walk(depth + 1) {
					return false
				}
			}
			end, err := d.Token()
			return err == nil && end == json.Delim(']')
		}
		return false
	}
	return walk(0) && d.Decode(new(any)) == io.EOF
}
func bbObject(raw []byte) map[string]json.RawMessage {
	var v map[string]json.RawMessage
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return v
}
func bbString(v map[string]json.RawMessage, key string) string {
	raw, ok := v[key]
	if !ok || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}
func bbPushLevel(raw []byte, thread string) (string, bool) {
	if !bbPushJSON(raw, maxBBPushReply) {
		return "", false
	}
	v := bbObject(raw)
	if len(v) != 4 || bbString(v, "threadId") != thread {
		return "", false
	}
	own, level, source := bbString(v, "own"), bbString(v, "effective"), bbString(v, "source")
	valid := func(s string) bool { return s == "all" || s == "input-only" || s == "muted" }
	if !valid(level) || (own != "inherit" && !valid(own)) {
		return "", false
	}
	switch source {
	case "self", "parent", "ancestor", "global", "child-default":
		return level, true
	}
	return "", false
}
func bbPushThreadMatches(raw []byte, b config.BBPushReport) bool {
	if !bbPushJSON(raw, maxBBMetadata) {
		return false
	}
	v := bbObject(raw)
	if _, ok := v["ok"]; ok {
		return false
	}
	if _, ok := v["error"]; ok {
		return false
	}
	t, e := bbObject(v["thread"]), bbObject(v["environment"])
	return bbString(t, "id") == b.Thread && bbString(t, "projectId") == b.Project && bbString(t, "environmentId") == b.Environment && bbString(e, "id") == b.Environment && bbString(e, "projectId") == b.Project && bbString(e, "hostId") == b.Host && bytes.Equal(t["archivedAt"], []byte("null")) && bytes.Equal(t["deletedAt"], []byte("null"))
}
