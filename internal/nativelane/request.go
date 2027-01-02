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
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/textfile"
)

const (
	RequestVersion  = 1
	MaxRequests     = 50
	MaxRefusals     = 50
	RequestTTL      = 24 * time.Hour
	RequestsDirName = "requests"
	RefusedDirName  = "refused"
	requestSuffix   = ".json"
	maxRequestBytes = MaxPrompt + 16<<10
	maxRefusalBytes = 8 << 10
	maxDirEntries   = 4096
	refusalKept     = 7 * 24 * time.Hour
	RequestSkew     = time.Minute
	seenName        = "request-seen.json"

	RequestLockName  = ".tmp-admission"
	requestLockFile  = RequestLockName + ".lock"
	requestLockWait  = 10 * time.Second
	requestLockRetry = 25 * time.Millisecond
)

var ErrRequestBusy = errors.New("native lanes: another lane request is still being written; try again")

var ErrNoRequestFolder = errors.New("native lanes: the lane request folder is missing; a person runs `looptender lanes enable`, or the loop's supervisor creates it at its next check")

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

func (r SpawnRequest) ExpiresAt() time.Time { return r.RequestedAt.Add(RequestTTL) }

type Refusal struct {
	Version     int       `json:"version"`
	ID          string    `json:"id"`
	Reason      string    `json:"reason"`
	RequestedAt time.Time `json:"requestedAt"`
	RefusedAt   time.Time `json:"refusedAt"`
}

func RequestsDir(stateDir string) string { return filepath.Join(Dir(stateDir), RequestsDirName) }

func RefusedDir(stateDir string) string { return filepath.Join(Dir(stateDir), RefusedDirName) }

func EnsureRequestsDir(stateDir string) error {
	if err := os.MkdirAll(Dir(stateDir), 0o700); err != nil {
		return err
	}
	p := RequestsDir(stateDir)
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.Mkdir(p, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		fi, err = os.Lstat(p)
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("native lanes: %s is not a directory", p)
	}
	if fi.Mode().Perm() != 0o700 {
		return os.Chmod(p, 0o700)
	}
	return nil
}

func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

type entry struct {
	id, name string
}

var errRequestOverflow = errors.New("native lanes: request folder exceeds 4096 entries, including temporary files; scan incomplete")

type readNames func(*os.File, int) ([]string, error)

func listEntries(dir string, checkLimit bool) ([]entry, int, error) {
	return scanEntries(dir, checkLimit, (*os.File).Readdirnames)
}

func scanEntries(dir string, checkLimit bool, read readNames) ([]entry, int, error) {
	f, err := os.Open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	limit := maxDirEntries
	if checkLimit {
		limit += 4
	}
	names, err := read(f, limit)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, 0, err
	}
	names = slices.DeleteFunc(names, func(n string) bool {
		return n == requestLockFile || n == AwaitRequestName || n == CompletionRequestName
	})
	var scanErr error
	if len(names) > maxDirEntries {
		names = names[:maxDirEntries]
		scanErr = errRequestOverflow
	}
	var out []entry
	for _, n := range names {
		if strings.HasPrefix(n, ".tmp-") {
			continue
		}
		id, _ := strings.CutSuffix(n, requestSuffix)
		out = append(out, entry{id: id, name: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, len(names), scanErr
}

type BadRequest struct {
	Name   string
	Reason string
}

func decodeSpawnRequest(b []byte, r *SpawnRequest) bool {
	return utf8.Valid(b) && json.Unmarshal(b, r) == nil && control.ExactJSONShape(json.NewDecoder(bytes.NewReader(b)), reflect.TypeOf(*r))
}

func PendingRequests(stateDir, loop string) ([]SpawnRequest, []BadRequest, error) {
	entries, _, err := listRequests(stateDir)
	if err != nil {
		return nil, nil, err
	}
	good, bad := readRequests(stateDir, loop, entries)
	return good, bad, nil
}

func readRequests(stateDir, loop string, entries []entry) ([]SpawnRequest, []BadRequest) {
	var good []SpawnRequest
	var bad []BadRequest
	for _, e := range entries {
		if !strings.HasSuffix(e.name, requestSuffix) || !ValidID(e.id) || ReservedID(e.id) {
			bad = append(bad, BadRequest{Name: e.name, Reason: "not a lane request file name"})
			continue
		}
		b, _, err := textfile.ReadRegularNoFollow(filepath.Join(RequestsDir(stateDir), e.name), maxRequestBytes)
		if errors.Is(err, textfile.ErrNotExist) {
			continue
		}
		if err != nil {
			bad = append(bad, BadRequest{Name: e.name, Reason: "unreadable: not a regular file, or too large"})
			continue
		}
		var r SpawnRequest
		if !decodeSpawnRequest(b, &r) || r.Version != RequestVersion || r.ID != e.id || r.Loop != loop {
			bad = append(bad, BadRequest{Name: e.name, Reason: "not a lane request for this loop that this build can read"})
			continue
		}
		good = append(good, r)
	}
	sort.Slice(good, func(i, j int) bool {
		if !good[i].RequestedAt.Equal(good[j].RequestedAt) {
			return good[i].RequestedAt.Before(good[j].RequestedAt)
		}
		return good[i].ID < good[j].ID
	})
	return good, bad
}

func PendingCount(stateDir string) (int, error) {
	entries, _, err := listRequests(stateDir)
	if err != nil {
		return 0, err
	}
	return len(entries), nil
}

func Refusals(stateDir string) []Refusal {
	entries, _, err := listEntries(RefusedDir(stateDir), false)
	if err != nil {
		return nil
	}
	var out []Refusal
	for _, e := range entries {
		if !ValidID(e.id) || !strings.HasSuffix(e.name, requestSuffix) {
			continue
		}
		b, _, err := textfile.ReadRegularNoFollow(filepath.Join(RefusedDir(stateDir), e.name), maxRefusalBytes)
		if err != nil {
			continue
		}
		var r Refusal
		if decodeStrict(b, &r) != nil || r.Version != RequestVersion || r.ID != e.id {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RefusedAt.Before(out[j].RefusedAt) })
	return out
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

func writeExclusive(dir, name string, b []byte, beforeLink func() error) error {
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
	if beforeLink != nil {
		if err := beforeLink(); err != nil {
			return err
		}
	}
	return os.Link(tmp.Name(), filepath.Join(dir, name))
}

func acquireRequestLock(dir string, wait func() bool) (*lock.Lock, error) {
	fi, err := os.Lstat(filepath.Join(dir, requestLockFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil && !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", requestLockFile)
	}
	for {
		l, err := lock.AcquireNamed(dir, RequestLockName)
		if !errors.Is(err, lock.ErrHeld) {
			return l, err
		}
		if !wait() {
			return nil, ErrRequestBusy
		}
	}
}

func waitUpTo(limit time.Duration) func() bool {
	deadline := time.Now().Add(limit)
	return func() bool {
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(requestLockRetry)
		return true
	}
}

type requestSteps struct {
	read readNames
	wait func() bool
}

func RequestSpawn(r Request, now time.Time) (SpawnRequest, error) {
	return requestSpawn(r, now, requestSteps{read: (*os.File).Readdirnames, wait: waitUpTo(requestLockWait)})
}

func requestSpawn(r Request, now time.Time, steps requestSteps) (SpawnRequest, error) {
	if !ValidID(r.ID) || ReservedID(r.ID) {
		return SpawnRequest{}, errors.New("native lanes: --id must be 1-40 lowercase letters, digits or dashes, and not requests or refused")
	}
	if r.Branch == "" || r.Base == "" || strings.HasPrefix(r.Branch, "-") || strings.HasPrefix(r.Base, "-") {
		return SpawnRequest{}, errors.New("native lanes: --branch and --base are required")
	}
	if !RepoAllowed(r.AllowedRepos, r.Repo) {
		return SpawnRequest{}, errors.New("native lanes: a lane request may name only this loop's own repositories (loop.progress.repositories, or the primary route's working directory)")
	}
	if r.Agent.BillingBasis() == billing.Metered {
		return SpawnRequest{}, ErrMetered
	}
	if err := checkBounds(r); err != nil {
		return SpawnRequest{}, err
	}
	prompt, err := resolvePrompt(r)
	if err != nil {
		return SpawnRequest{}, err
	}
	if _, err := LaneAgentWith(r.Agent, filepath.Join(LaneDir(r.StateDir, r.ID), worktreeName), HandoffPath(r.StateDir, r.ID), r.ID, r.OwnFolders); err != nil {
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
	if f.HasReservedLane() {
		return SpawnRequest{}, errors.New("native lanes: this loop has a lane named requests or refused, so it cannot take lane requests")
	}
	if err := f.CheckLaneRoute(r.StateDir, r.Agent); err != nil {
		return SpawnRequest{}, err
	}
	fi, err := os.Lstat(RequestsDir(r.StateDir))
	if err != nil || !fi.IsDir() {
		return SpawnRequest{}, ErrNoRequestFolder
	}
	held, err := acquireRequestLock(RequestsDir(r.StateDir), steps.wait)
	if errors.Is(err, ErrRequestBusy) {
		return SpawnRequest{}, err
	}
	if err != nil {
		return SpawnRequest{}, fmt.Errorf("native lanes: the request folder could not be locked: %w", err)
	}
	defer held.Release()
	entries, total, err := scanEntries(RequestsDir(r.StateDir), true, steps.read)
	if err != nil {
		return SpawnRequest{}, err
	}
	if total >= maxDirEntries {
		return SpawnRequest{}, fmt.Errorf("%w: request folder has no room under the %d entry scan limit", ErrCap, maxDirEntries)
	}
	pending := len(entries)
	refused := Refusals(r.StateDir)
	dayAgo := now.Add(-24 * time.Hour)
	switch {
	case len(f.Lanes)+pending >= MaxLanes || pending >= MaxRequests:
		return SpawnRequest{}, fmt.Errorf("%w: the record holds %d lanes and %d requests, its limit", ErrCap, len(f.Lanes), pending)
	case ActiveOrUnknown(f)+pending >= f.MaxActive:
		return SpawnRequest{}, fmt.Errorf("%w: %d lane(s) running, unknown or requested, max-active %d", ErrCap, ActiveOrUnknown(f)+pending, f.MaxActive)
	case SpawnedSince(f, dayAgo)+pending+refusedSince(refused, dayAgo) >= f.MaxPerDay:
		return SpawnRequest{}, fmt.Errorf("%w: max-per-day %d reached, counting requests and refused requests", ErrCap, f.MaxPerDay)
	}
	if _, dup := f.Find(r.ID); dup {
		return SpawnRequest{}, fmt.Errorf("native lanes: lane %q already exists", r.ID)
	}
	req := SpawnRequest{Version: RequestVersion, ID: r.ID, Loop: r.Loop, Route: r.Route, Repo: filepath.Clean(r.Repo), Base: r.Base, Branch: r.Branch, RequestedAt: now.UTC(), Prompt: prompt}
	b, err := json.Marshal(req)
	if err != nil {
		return SpawnRequest{}, err
	}
	checkStaged := func() error {
		_, _, err := scanEntries(RequestsDir(r.StateDir), true, steps.read)
		return err
	}
	if err := writeExclusive(RequestsDir(r.StateDir), r.ID+requestSuffix, append(b, '\n'), checkStaged); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return SpawnRequest{}, fmt.Errorf("native lanes: lane %q is already requested", r.ID)
		}
		return SpawnRequest{}, fmt.Errorf("native lanes: the request could not be written: %w", err)
	}
	return req, nil
}

type Started struct {
	RequestRemoved  bool `json:"-"`
	RefusalRecorded bool `json:"-"`
	ID              string
	Lane            Lane
	Refused         string
	Err             error
}

type StartDeps struct {
	MoveRoutes *config.Fallbacks
	Deps
	Admitted     func() bool
	SpentUntil   func(route string) (time.Time, error)
	AllowedRepos []string
	OwnFolders   bool
	LoopAgents   []config.Agent
	Agreement    func() prompt.WorkingAgreement
	Bounds       func() config.LaneBounds
}

type seenRecord struct {
	Version int                  `json:"version"`
	Seen    map[string]time.Time `json:"seen"`
}

func loadSeen(stateDir string) map[string]time.Time {
	b, _, err := textfile.ReadRegularNoFollow(filepath.Join(Dir(stateDir), seenName), 64<<10)
	if err != nil {
		return map[string]time.Time{}
	}
	var r seenRecord
	if decodeStrict(b, &r) != nil || r.Version != RequestVersion || r.Seen == nil {
		return map[string]time.Time{}
	}
	return r.Seen
}

func noteSeen(stateDir string, pending []SpawnRequest, now time.Time) map[string]time.Time {
	old := loadSeen(stateDir)
	seen := make(map[string]time.Time, len(pending))
	for _, r := range pending {
		at, ok := old[r.ID]
		if !ok || at.After(now) {
			at = now.UTC()
		}
		seen[r.ID] = at
	}
	b, err := json.Marshal(seenRecord{Version: RequestVersion, Seen: seen})
	if err == nil {
		_ = snapshot.WriteFileAtomic(filepath.Join(Dir(stateDir), seenName), append(b, '\n'), 0o600, true)
	}
	return seen
}

func RequestExpired(req SpawnRequest, firstSeen, now time.Time) (bool, string) {
	switch {
	case req.RequestedAt.After(now.Add(RequestSkew)):
		return true, "dated in the future: requested at " + req.RequestedAt.UTC().Format(time.RFC3339)
	case !now.Before(req.ExpiresAt()):
		return true, fmt.Sprintf("expired: not started within %s of the request", RequestTTL)
	case !firstSeen.IsZero() && !now.Before(firstSeen.Add(RequestTTL)):
		return true, fmt.Sprintf("expired: not started within %s of the supervisor first seeing it", RequestTTL)
	}
	return false, ""
}

func StartRequested(ctx context.Context, stateDir, loop string, resolve Resolver, d StartDeps) ([]Started, error) {
	if f, _, err := Load(stateDir); err == nil && f.HasReservedLane() {
		return nil, nil
	}
	if err := EnsureRequestsDir(stateDir); err != nil {
		return nil, err
	}
	now := d.Now()
	pending, bad, err := PendingRequests(stateDir, loop)
	if err != nil {
		return nil, err
	}
	seen := noteSeen(stateDir, pending, now)
	var out []Started
	for _, b := range bad {
		out = append(out, refuseEntry(stateDir, b.Name, SpawnRequest{}, now, "the request file was refused: "+b.Reason))
	}
	for _, req := range pending {
		expired, why := RequestExpired(req, seen[req.ID], now)
		switch {
		case expired:
			out = append(out, refuse(stateDir, req, now, why))
			continue
		case !RepoAllowed(d.AllowedRepos, req.Repo):
			out = append(out, refuse(stateDir, req, now, "the repository is not one of this loop's own repositories"))
			continue
		}
		if !d.Admitted() {
			break
		}
		spentUntil, err := d.SpentUntil(req.Route)
		if err != nil {
			out = append(out, refuse(stateDir, req, now, strings.TrimPrefix(err.Error(), "native lanes: ")))
			continue
		}
		agent, ok := resolve(req.Route)
		if !ok {
			out = append(out, refuse(stateDir, req, now, fmt.Sprintf("route %s is no longer the primary or an enabled candidate of this loop", req.Route)))
			continue
		}
		deps := d.Deps
		start := d.Start
		deps.Start = func(ctx context.Context, a config.Agent, turnDir, prompt string) error {
			if err := removeRequest(stateDir, req.ID+requestSuffix); err != nil {
				return fmt.Errorf("the request could not be removed before starting: %w", err)
			}
			return start(ctx, a, turnDir, prompt)
		}
		var agreement prompt.WorkingAgreement
		if d.Agreement != nil {
			agreement = d.Agreement()
		}
		var bounds config.LaneBounds
		if d.Bounds != nil {
			bounds = d.Bounds()
		}
		lane, err := Spawn(ctx, Request{MoveRoutes: d.MoveRoutes, StateDir: stateDir, Loop: loop, ID: req.ID, Route: req.Route, Agent: agent, LoopAgents: d.LoopAgents,
			Repo: req.Repo, Base: req.Base, Branch: req.Branch, PromptText: req.Prompt, SpentUntil: spentUntil, OwnFolders: d.OwnFolders, Agreement: agreement, Bounds: bounds}, deps)
		switch {
		case lane.ID != "":
			_ = removeRequest(stateDir, req.ID+requestSuffix)
			out = append(out, Started{ID: req.ID, Lane: lane, Err: err})
		default:
			out = append(out, refuse(stateDir, req, now, strings.TrimPrefix(err.Error(), "native lanes: ")))
		}
	}
	pruneRefusals(stateDir, now)
	return out, nil
}

func RefusePending(stateDir, loop string, now time.Time, reason string) ([]Started, error) {
	if f, _, err := Load(stateDir); err == nil && f.HasReservedLane() {
		return nil, nil
	}
	entries, _, scanErr := listRequests(stateDir)
	if scanErr != nil && !errors.Is(scanErr, errRequestOverflow) {
		return nil, scanErr
	}
	pending, bad := readRequests(stateDir, loop, entries)
	var out []Started
	for _, b := range bad {
		out = append(out, refuseEntry(stateDir, b.Name, SpawnRequest{}, now, "the request file was refused: "+b.Reason))
	}
	for _, req := range pending {
		out = append(out, refuse(stateDir, req, now, reason))
	}
	pruneRefusals(stateDir, now)
	return out, scanErr
}

func refuse(stateDir string, req SpawnRequest, now time.Time, reason string) Started {
	return refuseEntry(stateDir, req.ID+requestSuffix, req, now, reason)
}

func refuseEntry(stateDir, name string, req SpawnRequest, now time.Time, reason string) Started {
	if len(reason) > 1000 {
		reason = reason[:1000]
	}
	rerr := removeRequest(stateDir, name)
	removed := rerr == nil
	if errors.Is(rerr, fs.ErrNotExist) {
		rerr = nil
	} else if rerr != nil {
		rerr = fmt.Errorf("could not remove the lane request: %w", rerr)
	}
	id := req.ID
	if id == "" {
		id, _ = strings.CutSuffix(name, requestSuffix)
	}
	if !ValidID(id) {
		return Started{ID: name, Refused: reason, RequestRemoved: removed, Err: rerr}
	}
	var werr error
	if err := os.MkdirAll(RefusedDir(stateDir), 0o700); err != nil {
		werr = err
	} else {
		r := Refusal{Version: RequestVersion, ID: id, Reason: reason, RequestedAt: req.RequestedAt, RefusedAt: now.UTC()}
		b, _ := json.Marshal(r)
		_ = os.Remove(filepath.Join(RefusedDir(stateDir), id+requestSuffix))
		werr = writeExclusive(RefusedDir(stateDir), id+requestSuffix, append(b, '\n'), nil)
	}
	if werr != nil {
		werr = fmt.Errorf("could not record the refusal for lane %s: %w", id, werr)
	}
	return Started{ID: id, Refused: reason, RequestRemoved: removed, RefusalRecorded: werr == nil, Err: errors.Join(werr, rerr)}
}

func pruneRefusals(stateDir string, now time.Time) {
	entries, _, err := listEntries(RefusedDir(stateDir), false)
	if err != nil {
		return
	}
	kept := Refusals(stateDir)
	valid := map[string]bool{}
	for _, r := range kept {
		valid[r.ID+requestSuffix] = true
	}
	for _, e := range entries {
		if !valid[e.name] {
			_ = os.Remove(filepath.Join(RefusedDir(stateDir), e.name))
		}
	}
	var fresh []Refusal
	for _, r := range kept {
		if now.Sub(r.RefusedAt) > refusalKept {
			_ = os.Remove(filepath.Join(RefusedDir(stateDir), r.ID+requestSuffix))
			continue
		}
		fresh = append(fresh, r)
	}
	for i := 0; len(fresh)-i > MaxRefusals; i++ {
		_ = os.Remove(filepath.Join(RefusedDir(stateDir), fresh[i].ID+requestSuffix))
	}
}
