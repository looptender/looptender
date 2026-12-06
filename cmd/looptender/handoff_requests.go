package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

// Pending handoff requests: a bounded, digest-bound queue in the user's private
// state directory (0600) for handoff operations that require person authority:
//
//   1. continue: continuing a loop whose predecessor has a succession hold
//      (predecessor_held), instead of passing --accept-predecessor-hold from a
//      terminal or through BB plugin RPC (which never accepts it).
//   2. archive: archiving a retired or dead predecessor loop whose owning BB
//      thread can no longer archive it itself.
//   3. lane-cleanup: freeing the worktrees and caches `looptender lanes
//      cleanup --request` listed for a loop's finished lanes (lanes_cleanup.go).
//      The "predecessor" is then the loop whose lanes they are.
//
// Filing a request mutates zero loop controls, loop state, or registry entries.
// Approval and rejection execute only inside the Looptender panel server
// started outside BB (no BB_THREAD_ID and no LOOPTENDER_SUPERVISED_LOOP),
// protected by loopback-only binding, Host/Origin/Sec-Fetch-Site checks,
// HttpOnly Strict session cookie, and HMAC-bound two-step prepare/confirm
// forms. On approval, the panel re-verifies the request digest and the
// predecessor's live control digest under the predecessor's locks before
// executing with person authority.
//
// Security boundary note: because an unsandboxed local process running as the
// same OS user shares filesystem and process privileges with the user, this is
// a cooperative boundary against agents and BB plugin RPC callers rather than
// OS-level isolation. Hardware-backed presence confirmation (such as Touch ID
// .userPresence signing) is a future enhancement.

const (
	handoffRequestFile = "handoff-requests.json"
	// handoffRequestLock is listed in migrateLockNames (migrate.go).
	handoffRequestLock         = "handoff-requests"
	handoffRequestSchema       = 1
	handoffRequestTTL          = 24 * time.Hour
	handoffRequestResolvedTTL  = time.Hour
	handoffRequestMaxPending   = 16
	handoffRequestMaxResolved  = 16
	handoffRequestMaxFileBytes = 512 << 10
	handoffRequestMaxTaskBytes = 32 << 10
	handoffRequestMaxNoteRunes = 240

	handoffKindContinue = "continue"
	handoffKindArchive  = "archive"
	// handoffKindLaneCleanup frees a loop's finished lanes' worktrees and caches.
	handoffKindLaneCleanup = "lane-cleanup"

	handoffStatusPending  = "pending"
	handoffStatusApproved = "approved"
	handoffStatusRejected = "rejected"
)

var handoffRequestIDPattern = regexp.MustCompile(`^hreq_[0-9a-f]{32}$`)

type handoffRequestStore struct {
	SchemaVersion int              `json:"schemaVersion"`
	Requests      []handoffRequest `json:"requests"`
}

type handoffPredecessor struct {
	Loop           string `json:"loop"`
	DisplayName    string `json:"displayName,omitempty"`
	ConfigPath     string `json:"configPath"`
	StateDir       string `json:"stateDir"`
	RegistryID     string `json:"registryId,omitempty"`
	ControlDigest  string `json:"controlDigest"`
	SuccessionHold string `json:"successionHold,omitempty"`
	HoldReason     string `json:"holdReason,omitempty"`
}

type handoffContinueSpec struct {
	Name                  string   `json:"name"`
	DisplayName           string   `json:"displayName,omitempty"`
	Project               string   `json:"project"`
	Directory             string   `json:"directory"`
	ThreadID              string   `json:"threadId"`
	Provider              string   `json:"provider"`
	Task                  string   `json:"task"`
	WithGoal              bool     `json:"withGoal,omitempty"`
	FollowStandard        bool     `json:"followStandard,omitempty"`
	NoIdleSpacing         bool     `json:"noIdleSpacing,omitempty"`
	DecisionsRecord       string   `json:"decisionsRecord,omitempty"`
	CreateDecisionsRecord bool     `json:"createDecisionsRecord,omitempty"`
	NoDecisionsRecord     bool     `json:"noDecisionsRecord,omitempty"`
	Repositories          []string `json:"repositories,omitempty"`
	TakeoverProvider      string   `json:"takeoverProvider,omitempty"`
	TakeoverModel         string   `json:"takeoverModel,omitempty"`
}

type handoffArchiveSpec struct {
	Note string `json:"note,omitempty"`
}

type handoffRequest struct {
	ID                string               `json:"id"`
	Kind              string               `json:"kind"`
	Status            string               `json:"status"`
	CreatedAt         time.Time            `json:"createdAt"`
	ExpiresAt         time.Time            `json:"expiresAt"`
	ResolvedAt        *time.Time           `json:"resolvedAt,omitempty"`
	RequestedBy       string               `json:"requestedBy,omitempty"`
	Predecessor       handoffPredecessor   `json:"predecessor"`
	Continue          *handoffContinueSpec `json:"continue,omitempty"`
	Archive           *handoffArchiveSpec  `json:"archive,omitempty"`
	LaneCleanup       *laneCleanupSpec     `json:"laneCleanup,omitempty"`
	Digest            string               `json:"digest"`
	CreatedLoop       string               `json:"createdLoop,omitempty"`
	CreatedConfigPath string               `json:"createdConfigPath,omitempty"`
	CreatedRegistryID string               `json:"createdRegistryId,omitempty"`
}

// handoffDigestPayload holds every immutable field bound into a request's
// SHA-256 digest. Any edit to the identity, lifetime, requester, target,
// predecessor binding, hold code, task, or archive note invalidates the digest
// and causes the panel to refuse it.
type handoffDigestPayload struct {
	SchemaVersion int                  `json:"schemaVersion"`
	ID            string               `json:"id"`
	Kind          string               `json:"kind"`
	CreatedAt     time.Time            `json:"createdAt"`
	ExpiresAt     time.Time            `json:"expiresAt"`
	RequestedBy   string               `json:"requestedBy,omitempty"`
	Predecessor   handoffPredecessor   `json:"predecessor"`
	Continue      *handoffContinueSpec `json:"continue,omitempty"`
	Archive       *handoffArchiveSpec  `json:"archive,omitempty"`
	LaneCleanup   *laneCleanupSpec     `json:"laneCleanup,omitempty"`
}

func (r handoffRequest) ComputeDigest() string {
	b, _ := json.Marshal(handoffDigestPayload{
		SchemaVersion: handoffRequestSchema,
		ID:            r.ID,
		Kind:          r.Kind,
		CreatedAt:     r.CreatedAt.UTC(),
		ExpiresAt:     r.ExpiresAt.UTC(),
		RequestedBy:   r.RequestedBy,
		Predecessor:   r.Predecessor,
		Continue:      r.Continue,
		Archive:       r.Archive,
		LaneCleanup:   r.LaneCleanup,
	})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// contentDigest hashes the operation-level request parameters so identical
// repeated requests with distinct IDs/timestamps are deduplicated cleanly.
func (r handoffRequest) contentDigest() string {
	b, _ := json.Marshal(handoffDigestPayload{
		SchemaVersion: handoffRequestSchema,
		Kind:          r.Kind,
		Predecessor:   r.Predecessor,
		Continue:      r.Continue,
		Archive:       r.Archive,
		LaneCleanup:   r.LaneCleanup,
	})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (r handoffRequest) validShape() bool {
	if !handoffRequestIDPattern.MatchString(r.ID) {
		return false
	}
	if r.Kind != handoffKindContinue && r.Kind != handoffKindArchive && r.Kind != handoffKindLaneCleanup {
		return false
	}
	if r.Status != handoffStatusPending && r.Status != handoffStatusApproved && r.Status != handoffStatusRejected {
		return false
	}
	if r.Predecessor.Loop == "" || r.Predecessor.ConfigPath == "" || r.Predecessor.StateDir == "" || len(r.Predecessor.ControlDigest) != 64 {
		return false
	}
	if r.Kind == handoffKindContinue && (r.Continue == nil || r.Continue.Name == "" || r.Continue.ThreadID == "" || r.Continue.Provider == "" || r.Predecessor.SuccessionHold == "") {
		return false
	}
	if r.Kind == handoffKindArchive && r.Archive == nil {
		return false
	}
	if r.Kind == handoffKindLaneCleanup && !r.LaneCleanup.valid() {
		return false
	}
	if r.CreatedAt.IsZero() || r.ExpiresAt.IsZero() || !r.ExpiresAt.After(r.CreatedAt) || r.ExpiresAt.Sub(r.CreatedAt) > handoffRequestTTL+time.Minute {
		return false
	}
	return true
}

func (r handoffRequest) validDigest() bool {
	if r.Status == handoffStatusPending {
		return r.Digest != "" && r.Digest == r.ComputeDigest()
	}
	// Resolved continue receipts strip Continue.Task so resolving never fails on
	// the store byte bound; preserve and verify hex digest length there, and still
	// verify the full digest whenever Task was not stripped (or for archives).
	if len(r.Digest) != 64 {
		return false
	}
	if _, err := hex.DecodeString(r.Digest); err != nil {
		return false
	}
	if r.Kind == handoffKindArchive || r.Kind == handoffKindLaneCleanup || (r.Continue != nil && r.Continue.Task != "") {
		return r.Digest == r.ComputeDigest()
	}
	return true
}

func (r handoffRequest) Valid(now time.Time) bool {
	if !r.validShape() || !r.validDigest() {
		return false
	}
	switch r.Status {
	case handoffStatusPending:
		return r.ResolvedAt == nil && now.Before(r.ExpiresAt)
	case handoffStatusApproved, handoffStatusRejected:
		return r.ResolvedAt != nil && now.Sub(*r.ResolvedAt) < handoffRequestResolvedTTL
	default:
		return false
	}
}

func newHandoffRequestID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "hreq_" + hex.EncodeToString(b), nil
}

func sanitizeHandoffNote(raw string) string {
	s := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, raw)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > handoffRequestMaxNoteRunes {
		runes := []rune(s)
		s = string(runes[:handoffRequestMaxNoteRunes])
	}
	return s
}

func pruneHandoffRequests(reqs []handoffRequest, now time.Time) []handoffRequest {
	var pending, resolved []handoffRequest
	for _, r := range reqs {
		if !r.Valid(now) {
			continue
		}
		switch r.Status {
		case handoffStatusPending:
			pending = append(pending, r)
		case handoffStatusApproved, handoffStatusRejected:
			resolved = append(resolved, r)
		}
	}
	if len(resolved) > handoffRequestMaxResolved {
		resolved = resolved[len(resolved)-handoffRequestMaxResolved:]
	}
	out := make([]handoffRequest, 0, len(pending)+len(resolved))
	out = append(out, pending...)
	out = append(out, resolved...)
	return out
}

func readHandoffRequestFile(dir string) (handoffRequestStore, error) {
	store := handoffRequestStore{SchemaVersion: handoffRequestSchema}
	if dir == "" {
		return store, nil
	}
	if err := registry.CheckDirectory(dir); err != nil {
		return store, errors.New("panel state directory permissions or type are invalid")
	}
	path := filepath.Join(dir, handoffRequestFile)
	info, err := snapshot.LstatRecord(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return store, nil
		}
		return store, err
	}
	if !info.Mode().IsRegular() || info.Size() > handoffRequestMaxFileBytes {
		return store, errors.New("handoff request store is not a bounded regular file")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return store, errors.New("handoff request store permissions are not private")
	}
	f, err := snapshot.OpenRecord(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return store, nil
		}
		return store, err
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil || !os.SameFile(info, finfo) || !finfo.Mode().IsRegular() || finfo.Size() > handoffRequestMaxFileBytes {
		return store, errors.New("handoff request store changed or is not a bounded regular file")
	}
	if runtime.GOOS != "windows" && finfo.Mode().Perm()&0o077 != 0 {
		return store, errors.New("handoff request store permissions are not private")
	}
	b, err := io.ReadAll(io.LimitReader(f, handoffRequestMaxFileBytes+1))
	if err != nil {
		return store, err
	}
	if len(b) > handoffRequestMaxFileBytes {
		return store, errors.New("handoff request store exceeds size bound")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&store); err != nil {
		return handoffRequestStore{}, err
	}
	if err := d.Decode(new(any)); !errors.Is(err, io.EOF) {
		return handoffRequestStore{}, errors.New("unexpected trailing data in handoff request store")
	}
	if store.SchemaVersion != handoffRequestSchema {
		return handoffRequestStore{}, errors.New("unsupported handoff request store schema version")
	}
	return store, nil
}

// loadPendingHandoffRequests returns unexpired, digest-verified pending
// requests from dir. Missing files return nil without error.
func loadPendingHandoffRequests(dir string, now time.Time) []handoffRequest {
	store, err := readHandoffRequestFile(dir)
	if err != nil {
		return nil
	}
	var out []handoffRequest
	for _, r := range store.Requests {
		if r.Status == handoffStatusPending && r.Valid(now) {
			out = append(out, r)
		}
	}
	return out
}

func findHandoffRequest(dir, id string, now time.Time) (handoffRequest, string, error) {
	if !handoffRequestIDPattern.MatchString(id) {
		return handoffRequest{}, "not_found", nil
	}
	store, err := readHandoffRequestFile(dir)
	if err != nil {
		return handoffRequest{}, "", err
	}
	for _, r := range store.Requests {
		if r.ID != id {
			continue
		}
		if !r.validShape() || !r.validDigest() {
			return handoffRequest{}, "", errors.New("handoff request digest mismatch")
		}
		if r.Status == handoffStatusPending && !now.Before(r.ExpiresAt) {
			return r, "expired", nil
		}
		if (r.Status == handoffStatusApproved || r.Status == handoffStatusRejected) && r.ResolvedAt != nil && now.Sub(*r.ResolvedAt) >= handoffRequestResolvedTTL {
			return handoffRequest{}, "not_found", nil
		}
		if !r.Valid(now) {
			return handoffRequest{}, "", errors.New("handoff request failed validation")
		}
		return r, r.Status, nil
	}
	return handoffRequest{}, "not_found", nil
}

func marshalBoundedHandoffStore(reqs []handoffRequest) ([]byte, error) {
	trimmed := append([]handoffRequest(nil), reqs...)
	for {
		store := handoffRequestStore{SchemaVersion: handoffRequestSchema, Requests: trimmed}
		b, err := json.MarshalIndent(store, "", "  ")
		if err != nil {
			return nil, err
		}
		if len(b) <= handoffRequestMaxFileBytes {
			return b, nil
		}
		dropped := false
		for i, r := range trimmed {
			if r.Status == handoffStatusApproved || r.Status == handoffStatusRejected {
				trimmed = append(trimmed[:i], trimmed[i+1:]...)
				dropped = true
				break
			}
		}
		if !dropped {
			return nil, errors.New("handoff request store exceeds size bound")
		}
	}
}

func mutateHandoffRequests(dir string, now time.Time, fn func(reqs []handoffRequest) ([]handoffRequest, error)) error {
	if dir == "" {
		return errors.New("panel state directory unavailable")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := registry.CheckDirectory(dir); err != nil {
		return errors.New("panel state directory permissions or type are invalid")
	}
	lk, err := lock.AcquireNamed(dir, handoffRequestLock)
	if err != nil {
		return err
	}
	defer lk.Release()
	store, err := readHandoffRequestFile(dir)
	if err != nil {
		return err
	}
	reqs := pruneHandoffRequests(store.Requests, now)
	next, err := fn(reqs)
	if err != nil {
		return err
	}
	next = pruneHandoffRequests(next, now)
	b, err := marshalBoundedHandoffStore(next)
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(filepath.Join(dir, handoffRequestFile), b, 0o600, true)
}

func addPendingHandoffRequest(dir string, req handoffRequest, now time.Time) error {
	if req.Status != handoffStatusPending || !req.Valid(now) {
		return errors.New("invalid pending handoff request")
	}
	return mutateHandoffRequests(dir, now, func(reqs []handoffRequest) ([]handoffRequest, error) {
		pending := 0
		wantContent := req.contentDigest()
		for _, r := range reqs {
			if r.Status == handoffStatusPending {
				pending++
				if r.Digest == req.Digest || r.contentDigest() == wantContent {
					return nil, errors.New("an identical handoff approval request is already pending in Looptender's panel")
				}
			}
		}
		if pending >= handoffRequestMaxPending {
			return nil, fmt.Errorf("too many pending handoff requests (%d maximum); review or reject existing requests in Looptender's panel first", handoffRequestMaxPending)
		}
		return append(reqs, req), nil
	})
}

func resolveHandoffRequest(dir, id, expectedDigest, status string, createdLoop, createdConfig, createdRegID string, now time.Time) error {
	return mutateHandoffRequests(dir, now, func(reqs []handoffRequest) ([]handoffRequest, error) {
		found := false
		for i := range reqs {
			if reqs[i].ID != id {
				continue
			}
			if reqs[i].Status != handoffStatusPending {
				return nil, errors.New("handoff request is no longer pending")
			}
			if expectedDigest != "" && reqs[i].Digest != expectedDigest {
				return nil, errors.New("handoff request changed before resolution")
			}
			at := now.UTC()
			reqs[i].Status = status
			reqs[i].ResolvedAt = &at
			reqs[i].CreatedLoop = createdLoop
			reqs[i].CreatedConfigPath = createdConfig
			reqs[i].CreatedRegistryID = createdRegID
			// Strip the bulky task body on resolution so resolving never deadlocks
			// on the 512 KiB store bound.
			if reqs[i].Continue != nil {
				specCopy := *reqs[i].Continue
				specCopy.Task = ""
				reqs[i].Continue = &specCopy
			}
			found = true
			break
		}
		if !found {
			return nil, errors.New("handoff request is no longer pending")
		}
		return reqs, nil
	})
}

func resolveHandoffRequestWithRetry(dir, id, expectedDigest, status string, createdLoop, createdConfig, createdRegID string, now time.Time) error {
	var err error
	for _, wait := range []time.Duration{25 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond, 0} {
		err = resolveHandoffRequest(dir, id, expectedDigest, status, createdLoop, createdConfig, createdRegID, now)
		if !errors.Is(err, lock.ErrHeld) || wait == 0 {
			return err
		}
		time.Sleep(wait)
	}
	return err
}

func lookupRegisteredPredecessor(regOverride string, predCfg *config.Config, predPath string) (registry.Entry, error) {
	regDir, err := registryDirectory(regOverride)
	if err != nil {
		return registry.Entry{}, err
	}
	regFile, err := registry.Load(regDir)
	if err != nil {
		return registry.Entry{}, err
	}
	for _, e := range regFile.Entries {
		if e.Loop == predCfg.Loop.Name && samePath(e.ConfigPath, predPath) && samePath(e.StateDir, predCfg.Loop.StateDir) {
			return e, nil
		}
	}
	return registry.Entry{}, errors.New("predecessor loop is not registered with matching configuration and state directory")
}

// handoffRequestView is the redacted JSON view printed by `looptender
// handoff-request create|list|status --json`. Raw filesystem paths are withheld
// unless --private is passed explicitly.
type handoffRequestView struct {
	ID                string    `json:"id"`
	Kind              string    `json:"kind"`
	Status            string    `json:"status"`
	Digest            string    `json:"digest"`
	CreatedAt         time.Time `json:"createdAt"`
	ExpiresAt         time.Time `json:"expiresAt"`
	PredecessorLoop   string    `json:"predecessorLoop"`
	PredecessorName   string    `json:"predecessorDisplayName,omitempty"`
	SuccessionHold    string    `json:"successionHold,omitempty"`
	HoldReason        string    `json:"holdReason,omitempty"`
	TargetLoop        string    `json:"targetLoop,omitempty"`
	TargetThread      string    `json:"targetThread,omitempty"`
	TargetProvider    string    `json:"targetProvider,omitempty"`
	ArchiveNote       string    `json:"archiveNote,omitempty"`
	CreatedLoop       string    `json:"createdLoop,omitempty"`
	CreatedRegistryID string    `json:"createdRegistryId,omitempty"`
	CreatedConfigPath string    `json:"createdConfigPath,omitempty"`
}

func viewHandoffRequest(r handoffRequest, status string, private bool) handoffRequestView {
	v := handoffRequestView{
		ID:                r.ID,
		Kind:              r.Kind,
		Status:            status,
		Digest:            r.Digest,
		CreatedAt:         r.CreatedAt,
		ExpiresAt:         r.ExpiresAt,
		PredecessorLoop:   r.Predecessor.Loop,
		PredecessorName:   r.Predecessor.DisplayName,
		SuccessionHold:    r.Predecessor.SuccessionHold,
		HoldReason:        r.Predecessor.HoldReason,
		CreatedLoop:       r.CreatedLoop,
		CreatedRegistryID: r.CreatedRegistryID,
	}
	if r.Continue != nil {
		v.TargetLoop = r.Continue.Name
		v.TargetThread = r.Continue.ThreadID
		v.TargetProvider = r.Continue.Provider
	}
	if r.Archive != nil {
		v.ArchiveNote = r.Archive.Note
	}
	if private {
		v.CreatedConfigPath = r.CreatedConfigPath
	}
	return v
}

func handoffRequestCommand(e env, args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(e.stderr, "Usage: looptender handoff-request <create|list|status> [flags]")
		fmt.Fprintln(e.stderr, "File or inspect pending handoff approval requests for Looptender's panel. Filing changes no loop controls or state.")
		return exitUsage
	}
	switch args[0] {
	case "create":
		return handoffRequestCreateCommand(e, args[1:], os.Stdin, exec.LookPath, time.Now)
	case "list":
		return handoffRequestListCommand(e, args[1:], time.Now)
	case "status":
		return handoffRequestStatusCommand(e, args[1:], time.Now)
	default:
		e.errf("handoff-request: unknown subcommand %q (expected create, list, or status)", args[0])
		return exitUsage
	}
}

func handoffRequestCreateCommand(e env, args []string, input io.Reader, lookPath func(string) (string, error), nowFn func() time.Time) int {
	fs := flag.NewFlagSet("handoff-request create", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	kind := fs.String("kind", "", "request kind: continue or archive")
	cfgPath := fs.String("c", "", "predecessor config path (for --kind archive)")
	succeeds := fs.String("succeeds", "", "predecessor config path (for --kind continue)")
	note := fs.String("note", "", "optional archive note (for --kind archive)")
	name := fs.String("name", "", "new loop slug (for --kind continue)")
	displayName := fs.String("display-name", "", "optional display name (for --kind continue)")
	project := fs.String("project", "", "project directory (for --kind continue)")
	directory := fs.String("directory", "", "new private setup directory (for --kind continue)")
	thread := fs.String("thread", "", "existing BB thread ID (for --kind continue)")
	provider := fs.String("provider", "", "existing BB thread provider (for --kind continue)")
	task := fs.String("task", "", "task text (for --kind continue)")
	taskFile := fs.String("task-file", "", "task file path or '-' for stdin (for --kind continue)")
	withGoal := fs.Bool("with-goal", false, "record goal for the new loop")
	routes := fs.String("routes", "", "route mode: standard or own")
	noIdleSpacing := fs.Bool("no-idle-spacing", false, "omit idle spacing")
	decisionsRecord := fs.String("decisions-record", "", "decisions record path")
	createDecisions := fs.Bool("create-decisions-record", false, "create decisions record file if absent")
	noDecisions := fs.Bool("no-decisions-record", false, "do not carry over decisions record")
	var repos repositoryFlags
	fs.Var(&repos, "repository", "additional repository to track (repeatable)")
	takeoverProvider := fs.String("new-thread-provider", "", "optional takeover provider")
	takeoverModel := fs.String("new-thread-model", "", "optional takeover model")
	panelDirFlag := fs.String("panel-dir", "", "private panel state directory override")
	asJSON := fs.Bool("json", false, "print JSON output")
	private := fs.Bool("private", false, "include private paths in JSON output")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() != 0 {
		e.errf("handoff-request create: unexpected positional arguments")
		return exitUsage
	}
	dir, err := panelDirectory(*panelDirFlag)
	if err != nil {
		e.errf("handoff-request create: %v", err)
		return exitFailed
	}
	now := nowFn().UTC()
	reqID, err := newHandoffRequestID()
	if err != nil {
		e.errf("handoff-request create: no random source")
		return exitFailed
	}
	requestedBy := strings.TrimSpace(os.Getenv("BB_THREAD_ID"))
	var req handoffRequest

	switch *kind {
	case handoffKindContinue:
		if *succeeds == "" {
			e.errf("handoff-request create: --kind continue requires --succeeds")
			return exitUsage
		}
		if *task != "" && *taskFile != "" {
			e.errf("handoff-request create: choose --task or --task-file, not both")
			return exitUsage
		}
		taskText := *task
		if *taskFile == "-" {
			taskText, err = readInitTask(e.ctx, input)
			if err != nil {
				e.errf("handoff-request create: %v", err)
				return exitUsage
			}
		} else if *taskFile != "" {
			b, rerr := readSetupTask(*taskFile)
			if rerr != nil {
				e.errf("handoff-request create: %v", rerr)
				return exitUsage
			}
			taskText = string(b)
		}
		if len(taskText) > handoffRequestMaxTaskBytes {
			e.errf("handoff-request create: task exceeds %d bytes for a panel approval request", handoffRequestMaxTaskBytes)
			return exitUsage
		}
		cleanDisplay := ""
		if *displayName != "" {
			cleanDisplay = state.CleanDisplayName(*displayName)
			if cleanDisplay == "" {
				e.errf("handoff-request create: --display-name must contain visible text")
				return exitUsage
			}
		}
		predPath, err := filepath.Abs(*succeeds)
		if err != nil {
			e.errf("handoff-request create: %v", err)
			return exitUsage
		}
		if resolved, rerr := filepath.EvalSymlinks(predPath); rerr == nil {
			predPath = resolved
		}
		predCfg, err := config.Load(predPath)
		if err != nil {
			e.errf("handoff-request create: predecessor config: %v", err)
			return exitUsage
		}
		predEntry, regErr := lookupRegisteredPredecessor("", predCfg, predPath)
		if regErr != nil {
			e.errf("handoff-request create: %v", regErr)
			return exitFailed
		}
		// Validate target init options with planInit without writing anything.
		o := initOptions{
			nonInteractive:  true,
			dryRun:          true,
			name:            *name,
			displayName:     cleanDisplay,
			project:         *project,
			directory:       *directory,
			agent:           "bb",
			thread:          *thread,
			provider:        *provider,
			task:            taskText,
			withGoal:        *withGoal,
			routes:          *routes,
			noIdleSpacing:   *noIdleSpacing,
			decisionsPath:   *decisionsRecord,
			createDecisions: *createDecisions,
			noDecisions:     *noDecisions,
			succeeds:        predPath,
			repositoryFlags: repos,
			interval:        5 * time.Minute,
			wake:            time.Hour,
			stall:           30 * time.Minute,
			backoff:         10 * time.Minute,
			nudges:          3,
			reprompts:       3,
			probeCap:        2,
		}
		if *takeoverProvider != "" && *takeoverProvider != "none" {
			o.newThread.Provider = *takeoverProvider
			o.newThread.Model = *takeoverModel
		}
		if _, cfg, perr := planInit(e.ctx, &o, lookPath); perr != nil {
			e.errf("handoff-request create: %v", perr)
			return exitUsage
		} else if err := planInitDecisions(e, &o, cfg); err != nil {
			e.errf("handoff-request create: %v", err)
			return exitUsage
		} else if msg := refuseSecondLoop(cfg, findOtherLoops(cfg), "init"); msg != "" {
			e.errf("handoff-request create: %s", msg)
			return exitFailed
		}
		// Read the predecessor's control digest and hold under its locks.
		release, lerr := lockPredecessor(predCfg, false)
		if lerr != nil {
			e.errf("handoff-request create: %v", lerr)
			if errors.Is(lerr, lock.ErrHeld) {
				return exitSkipped
			}
			return exitFailed
		}
		ctl, cerr := control.Load(predCfg.Loop.StateDir)
		holdCode := control.SuccessionHold(successionGuardInput(predCfg, now))
		release()
		if cerr != nil {
			e.errf("handoff-request create: cannot read predecessor controls: %v", cerr)
			return exitFailed
		}
		if holdCode == "" {
			e.errf("handoff-request create: predecessor loop %s has no succession hold; run normal init --succeeds instead", predCfg.Loop.Name)
			return exitFailed
		}
		predName, _ := inheritedName(predCfg)
		if predName == predCfg.Loop.Name {
			predName = ""
		}
		spec := &handoffContinueSpec{
			Name:                  o.name,
			DisplayName:           cleanDisplay,
			Project:               o.project,
			Directory:             o.directory,
			ThreadID:              o.thread,
			Provider:              o.provider,
			Task:                  o.task,
			WithGoal:              o.withGoal,
			FollowStandard:        o.routes == config.RoutesStandard,
			NoIdleSpacing:         o.noIdleSpacing,
			DecisionsRecord:       o.decisionsPath,
			CreateDecisionsRecord: o.createDecisions,
			NoDecisionsRecord:     o.noDecisions,
			Repositories:          o.repositoryFlags,
			TakeoverProvider:      o.newThread.Provider,
			TakeoverModel:         o.newThread.Model,
		}
		req = handoffRequest{
			ID:          reqID,
			Kind:        handoffKindContinue,
			Status:      handoffStatusPending,
			CreatedAt:   now,
			ExpiresAt:   now.Add(handoffRequestTTL),
			RequestedBy: requestedBy,
			Predecessor: handoffPredecessor{
				Loop:           predEntry.Loop,
				DisplayName:    predName,
				ConfigPath:     predPath,
				StateDir:       predCfg.Loop.StateDir,
				RegistryID:     predEntry.ID,
				ControlDigest:  controlDigest(ctl),
				SuccessionHold: holdCode,
				HoldReason:     control.SuccessionHoldText(holdCode),
			},
			Continue: spec,
		}
		req.Digest = req.ComputeDigest()

	case handoffKindArchive:
		targetCfg := *cfgPath
		if targetCfg == "" {
			targetCfg = *succeeds
		}
		if targetCfg == "" {
			e.errf("handoff-request create: --kind archive requires -c <config>")
			return exitUsage
		}
		predPath, err := filepath.Abs(targetCfg)
		if err != nil {
			e.errf("handoff-request create: %v", err)
			return exitUsage
		}
		if resolved, rerr := filepath.EvalSymlinks(predPath); rerr == nil {
			predPath = resolved
		}
		predCfg, err := config.Load(predPath)
		if err != nil {
			e.errf("handoff-request create: %v", err)
			return exitUsage
		}
		predEntry, regErr := lookupRegisteredPredecessor("", predCfg, predPath)
		if regErr != nil {
			e.errf("handoff-request create: %v", regErr)
			return exitFailed
		}
		lk, lerr := lock.AcquireNamed(predCfg.Loop.StateDir, lock.Control)
		if lerr != nil {
			e.errf("handoff-request create: control lock busy: %v", lerr)
			if errors.Is(lerr, lock.ErrHeld) {
				return exitSkipped
			}
			return exitFailed
		}
		ctl, cerr := control.Load(predCfg.Loop.StateDir)
		arch, aerr := control.LoadArchive(predCfg.Loop.StateDir)
		lk.Release()
		if cerr != nil || aerr != nil {
			e.errf("handoff-request create: cannot read loop controls or archive record")
			return exitFailed
		}
		if arch != nil {
			e.errf("handoff-request create: loop %s is already archived", predCfg.Loop.Name)
			return exitFailed
		}
		predName, _ := inheritedName(predCfg)
		if predName == predCfg.Loop.Name {
			predName = ""
		}
		req = handoffRequest{
			ID:          reqID,
			Kind:        handoffKindArchive,
			Status:      handoffStatusPending,
			CreatedAt:   now,
			ExpiresAt:   now.Add(handoffRequestTTL),
			RequestedBy: requestedBy,
			Predecessor: handoffPredecessor{
				Loop:          predEntry.Loop,
				DisplayName:   predName,
				ConfigPath:    predPath,
				StateDir:      predCfg.Loop.StateDir,
				RegistryID:    predEntry.ID,
				ControlDigest: controlDigest(ctl),
			},
			Archive: &handoffArchiveSpec{Note: sanitizeHandoffNote(*note)},
		}
		req.Digest = req.ComputeDigest()

	default:
		e.errf("handoff-request create: --kind must be continue or archive")
		return exitUsage
	}

	if err := addPendingHandoffRequest(dir, req, now); err != nil {
		e.errf("handoff-request create: %v", err)
		return exitFailed
	}
	if *asJSON {
		out := struct {
			SchemaVersion int                `json:"schemaVersion"`
			Request       handoffRequestView `json:"request"`
		}{SchemaVersion: handoffRequestSchema, Request: viewHandoffRequest(req, handoffStatusPending, *private)}
		_ = json.NewEncoder(e.stdout).Encode(out)
		return exitOK
	}
	fmt.Fprintf(e.stdout, "Handoff request %s filed (%s for loop %s).\nWaiting for your approval in Looptender's panel (run `looptender panel` outside BB). Nothing was changed.\n", req.ID, req.Kind, req.Predecessor.Loop)
	return exitOK
}

func handoffRequestListCommand(e env, args []string, nowFn func() time.Time) int {
	fs := flag.NewFlagSet("handoff-request list", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	panelDirFlag := fs.String("panel-dir", "", "private panel state directory override")
	asJSON := fs.Bool("json", false, "print JSON output")
	private := fs.Bool("private", false, "include private paths in JSON output")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return exitUsage
	}
	dir, err := panelDirectory(*panelDirFlag)
	if err != nil {
		e.errf("handoff-request list: %v", err)
		return exitFailed
	}
	reqs := loadPendingHandoffRequests(dir, nowFn().UTC())
	if *asJSON {
		views := make([]handoffRequestView, 0, len(reqs))
		for _, r := range reqs {
			views = append(views, viewHandoffRequest(r, handoffStatusPending, *private))
		}
		_ = json.NewEncoder(e.stdout).Encode(struct {
			SchemaVersion int                  `json:"schemaVersion"`
			Requests      []handoffRequestView `json:"requests"`
		}{SchemaVersion: handoffRequestSchema, Requests: views})
		return exitOK
	}
	if len(reqs) == 0 {
		fmt.Fprintln(e.stdout, "No pending handoff requests.")
		return exitOK
	}
	for _, r := range reqs {
		fmt.Fprintf(e.stdout, "%s\t%s\t%s\texpires=%s\n", r.ID, r.Kind, r.Predecessor.Loop, r.ExpiresAt.Format(time.RFC3339))
	}
	return exitOK
}

func handoffRequestStatusCommand(e env, args []string, nowFn func() time.Time) int {
	fs := flag.NewFlagSet("handoff-request status", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	id := fs.String("id", "", "handoff request ID")
	panelDirFlag := fs.String("panel-dir", "", "private panel state directory override")
	asJSON := fs.Bool("json", false, "print JSON output")
	private := fs.Bool("private", false, "include private paths in JSON output")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *id == "" {
		return exitUsage
	}
	dir, err := panelDirectory(*panelDirFlag)
	if err != nil {
		e.errf("handoff-request status: %v", err)
		return exitFailed
	}
	req, st, err := findHandoffRequest(dir, *id, nowFn().UTC())
	if err != nil {
		e.errf("handoff-request status: %v", err)
		return exitFailed
	}
	if *asJSON {
		out := struct {
			SchemaVersion int                 `json:"schemaVersion"`
			ID            string              `json:"id"`
			Status        string              `json:"status"`
			Request       *handoffRequestView `json:"request,omitempty"`
		}{SchemaVersion: handoffRequestSchema, ID: *id, Status: st}
		if st != "not_found" {
			v := viewHandoffRequest(req, st, *private)
			out.Request = &v
		}
		_ = json.NewEncoder(e.stdout).Encode(out)
		return exitOK
	}
	fmt.Fprintf(e.stdout, "%s\t%s\n", *id, st)
	return exitOK
}

// initOptionsFromHandoffContinue converts a validated continue request spec
// into initOptions for person-approved execution inside the panel server.
func initOptionsFromHandoffContinue(r handoffRequest) initOptions {
	s := r.Continue
	o := initOptions{
		nonInteractive:        true,
		name:                  s.Name,
		displayName:           s.DisplayName,
		project:               s.Project,
		directory:             s.Directory,
		agent:                 "bb",
		thread:                s.ThreadID,
		provider:              s.Provider,
		task:                  s.Task,
		withGoal:              s.WithGoal,
		noIdleSpacing:         s.NoIdleSpacing,
		decisionsPath:         s.DecisionsRecord,
		createDecisions:       s.CreateDecisionsRecord,
		noDecisions:           s.NoDecisionsRecord,
		succeeds:              r.Predecessor.ConfigPath,
		acceptPredecessorHold: true,
		repositoryFlags:       append([]string(nil), s.Repositories...),
		interval:              5 * time.Minute,
		wake:                  time.Hour,
		stall:                 30 * time.Minute,
		backoff:               10 * time.Minute,
		nudges:                3,
		reprompts:             3,
		probeCap:              2,
	}
	if s.FollowStandard {
		o.routes = config.RoutesStandard
	}
	if s.TakeoverProvider != "" {
		o.newThread.Provider = s.TakeoverProvider
		o.newThread.Model = s.TakeoverModel
	}
	return o
}
