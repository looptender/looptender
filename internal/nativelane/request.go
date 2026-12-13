package nativelane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
)

const (
	RequestVersion   = 1
	MaxRequests      = 50
	requestsDirName  = "requests"
	refusedDirName   = "refused"
	requestSuffix    = ".json"
	maxRequestBytes  = MaxPrompt + 16<<10
	maxRefusalBytes  = 8 << 10
	refusalRetention = 7 * 24 * time.Hour
)

type SpawnRequest struct {
	Version     int       `json:"version"`
	ID          string    `json:"id"`
	Loop        string    `json:"loop"`
	Route       string    `json:"route"`
	Repo        string    `json:"repo"`
	Base        string    `json:"base"`
	Branch      string    `json:"branch"`
	RequestedAt time.Time `json:"requestedAt"`
	Prompt      string    `json:"prompt"`
}

type Refusal struct {
	Version     int       `json:"version"`
	ID          string    `json:"id"`
	Reason      string    `json:"reason"`
	RequestedAt time.Time `json:"requestedAt"`
	RefusedAt   time.Time `json:"refusedAt"`
}

func RequestsDir(stateDir string) string { return filepath.Join(Dir(stateDir), requestsDirName) }

func RefusedDir(stateDir string) string { return filepath.Join(Dir(stateDir), refusedDirName) }

func requestPath(stateDir, id string) string {
	return filepath.Join(RequestsDir(stateDir), id+requestSuffix)
}

func readBounded(path string, limit int64) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > limit {
		return nil, ErrRecord
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, ErrRecord
	}
	return b, nil
}

func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func listJSON(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), requestSuffix)
		if !ok || !ValidID(id) {
			continue
		}
		ids = append(ids, id)
	}
	if len(ids) > MaxRequests {
		return nil, fmt.Errorf("native lanes: %s holds more than %d entries", filepath.Base(dir), MaxRequests)
	}
	return ids, nil
}

func PendingRequests(stateDir, loop string) ([]SpawnRequest, error) {
	ids, err := listJSON(RequestsDir(stateDir))
	if err != nil {
		return nil, err
	}
	out := make([]SpawnRequest, 0, len(ids))
	for _, id := range ids {
		b, err := readBounded(requestPath(stateDir, id), maxRequestBytes)
		if err != nil {
			return nil, fmt.Errorf("native lanes: request %s: %w", id, err)
		}
		var r SpawnRequest
		if decodeStrict(b, &r) != nil || r.Version != RequestVersion || r.ID != id || r.Loop != loop {
			return nil, fmt.Errorf("native lanes: request %s: %w", id, ErrRecord)
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].RequestedAt.Equal(out[j].RequestedAt) {
			return out[i].RequestedAt.Before(out[j].RequestedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func PendingCount(stateDir string) int {
	ids, err := listJSON(RequestsDir(stateDir))
	if err != nil {
		return MaxRequests
	}
	return len(ids)
}

func Refusals(stateDir string) ([]Refusal, error) {
	ids, err := listJSON(RefusedDir(stateDir))
	if err != nil {
		return nil, err
	}
	out := make([]Refusal, 0, len(ids))
	for _, id := range ids {
		b, err := readBounded(filepath.Join(RefusedDir(stateDir), id+requestSuffix), maxRefusalBytes)
		if err != nil {
			continue
		}
		var r Refusal
		if decodeStrict(b, &r) != nil || r.Version != RequestVersion || r.ID != id {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RefusedAt.Before(out[j].RefusedAt) })
	return out, nil
}

func refusedSince(rs []Refusal, since time.Time) int {
	n := 0
	for _, r := range rs {
		if r.RefusedAt.After(since) {
			n++
		}
	}
	return n
}

func writeExclusive(dir, name string, b []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Link(tmp.Name(), filepath.Join(dir, name))
}

func RequestSpawn(r Request, now time.Time) (SpawnRequest, error) {
	if !ValidID(r.ID) {
		return SpawnRequest{}, errors.New("native lanes: --id must be 1-40 lowercase letters, digits or dashes")
	}
	if r.Branch == "" || r.Base == "" || strings.HasPrefix(r.Branch, "-") || strings.HasPrefix(r.Base, "-") {
		return SpawnRequest{}, errors.New("native lanes: --branch and --base are required")
	}
	if !filepath.IsAbs(r.Repo) {
		return SpawnRequest{}, errors.New("native lanes: --repo must be an absolute path")
	}
	prompt, err := resolvePrompt(r)
	if err != nil {
		return SpawnRequest{}, err
	}
	if _, err := LaneAgent(r.Agent, filepath.Join(LaneDir(r.StateDir, r.ID), worktreeName), HandoffPath(r.StateDir, r.ID), r.ID); err != nil {
		return SpawnRequest{}, err
	}
	if r.SpentUntil.After(now) {
		return SpawnRequest{}, fmt.Errorf("%w: route %s is at a usage limit until %s", ErrWindowSpent, r.Route, r.SpentUntil.UTC().Format(time.RFC3339))
	}
	f, _, err := Load(r.StateDir)
	if err != nil {
		return SpawnRequest{}, err
	}
	if !f.Enabled {
		return SpawnRequest{}, ErrDisabled
	}
	if err := CheckRoute(r.Agent, f.Provider()); err != nil {
		return SpawnRequest{}, err
	}
	pending, err := PendingRequests(r.StateDir, r.Loop)
	if err != nil {
		return SpawnRequest{}, err
	}
	refused, err := Refusals(r.StateDir)
	if err != nil {
		return SpawnRequest{}, err
	}
	dayAgo := now.Add(-24 * time.Hour)
	switch {
	case len(f.Lanes)+len(pending) >= MaxLanes || len(pending) >= MaxRequests:
		return SpawnRequest{}, fmt.Errorf("native lanes: the record holds %d lanes and %d requests, its limit", len(f.Lanes), len(pending))
	case ActiveOrUnknown(f)+len(pending) >= f.MaxActive:
		return SpawnRequest{}, fmt.Errorf("%w: %d lane(s) running, unknown or requested, max-active %d", ErrCap, ActiveOrUnknown(f)+len(pending), f.MaxActive)
	case SpawnedSince(f, dayAgo)+len(pending)+refusedSince(refused, dayAgo) >= f.MaxPerDay:
		return SpawnRequest{}, fmt.Errorf("%w: max-per-day %d reached, counting requests", ErrCap, f.MaxPerDay)
	}
	if _, dup := f.Find(r.ID); dup {
		return SpawnRequest{}, fmt.Errorf("native lanes: lane %q already exists", r.ID)
	}
	req := SpawnRequest{Version: RequestVersion, ID: r.ID, Loop: r.Loop, Route: r.Route, Repo: r.Repo, Base: r.Base, Branch: r.Branch, RequestedAt: now.UTC(), Prompt: prompt}
	b, err := json.Marshal(req)
	if err != nil {
		return SpawnRequest{}, err
	}
	if err := writeExclusive(RequestsDir(r.StateDir), r.ID+requestSuffix, append(b, '\n')); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return SpawnRequest{}, fmt.Errorf("native lanes: lane %q is already requested", r.ID)
		}
		return SpawnRequest{}, fmt.Errorf("native lanes: the request could not be written: %w", err)
	}
	return req, nil
}

type Started struct {
	ID      string
	Lane    Lane
	Refused string
	Err     error
}

type StartDeps struct {
	Deps
	Admitted   func() bool
	SpentUntil func(route string) time.Time
}

func StartRequested(ctx context.Context, stateDir, loop string, resolve Resolver, d StartDeps) ([]Started, error) {
	pending, err := PendingRequests(stateDir, loop)
	if err != nil || len(pending) == 0 {
		return nil, err
	}
	var out []Started
	for _, req := range pending {
		if !d.Admitted() {
			break
		}
		agent, ok := resolve(req.Route)
		if !ok {
			out = append(out, refuse(stateDir, req, d.Now(), fmt.Sprintf("route %s is no longer the primary or an enabled candidate of this loop", req.Route)))
			continue
		}
		path := requestPath(stateDir, req.ID)
		deps := d.Deps
		start := d.Start
		deps.Start = func(ctx context.Context, a config.Agent, turnDir, prompt string) error {
			if err := os.Remove(path); err != nil {
				return fmt.Errorf("the request could not be removed before starting: %w", err)
			}
			return start(ctx, a, turnDir, prompt)
		}
		lane, err := Spawn(ctx, Request{StateDir: stateDir, Loop: loop, ID: req.ID, Route: req.Route, Agent: agent,
			Repo: req.Repo, Base: req.Base, Branch: req.Branch, PromptText: req.Prompt, SpentUntil: d.SpentUntil(req.Route)}, deps)
		switch {
		case lane.ID != "":
			_ = os.Remove(path)
			out = append(out, Started{ID: req.ID, Lane: lane, Err: err})
		default:
			out = append(out, refuse(stateDir, req, d.Now(), strings.TrimPrefix(err.Error(), "native lanes: ")))
		}
	}
	pruneRefusals(stateDir, d.Now())
	return out, nil
}

func refuse(stateDir string, req SpawnRequest, now time.Time, reason string) Started {
	if len(reason) > 1000 {
		reason = reason[:1000]
	}
	r := Refusal{Version: RequestVersion, ID: req.ID, Reason: reason, RequestedAt: req.RequestedAt, RefusedAt: now.UTC()}
	b, _ := json.Marshal(r)
	dir := RefusedDir(stateDir)
	_ = os.Remove(filepath.Join(dir, req.ID+requestSuffix))
	werr := writeExclusive(dir, req.ID+requestSuffix, append(b, '\n'))
	rerr := os.Remove(requestPath(stateDir, req.ID))
	return Started{ID: req.ID, Refused: reason, Err: errors.Join(werr, rerr)}
}

func pruneRefusals(stateDir string, now time.Time) {
	rs, err := Refusals(stateDir)
	if err != nil {
		return
	}
	for _, r := range rs {
		if now.Sub(r.RefusedAt) > refusalRetention {
			_ = os.Remove(filepath.Join(RefusedDir(stateDir), r.ID+requestSuffix))
		}
	}
}
