package nativelane

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/textfile"
)

const (
	RecordVersion    = "looptender-lane-record-draft-1"
	RecordName       = "record.json"
	LocalRecordName  = "record.local.json"
	recordFailedName = "record.failed"
	maxRecordBytes   = 64 << 10
)

const (
	ReasonNoStructuredSource = "no_structured_source"
	ReasonNotAllowListed     = "not_allow_listed"
	ReasonNotRecordedAtSpawn = "not_recorded_at_spawn"
	ReasonNotRecorded        = "not_recorded"
	ReasonWorktreeMissing    = "worktree_missing"
	ReasonGitFailed          = "git_failed"
	ReasonDetachedHead       = "detached_head"
	ReasonNoBranchReflog     = "no_branch_reflog"
	ReasonBaseNotInReflog    = "base_not_in_reflog"
	ReasonNoOriginRemote     = "no_origin_remote"
	ReasonNoHandoffFile      = "no_handoff_file"
	ReasonNoReportFile       = "no_report_file"
	ReasonNotRegularFile     = "not_regular_file"
	ReasonTooLarge           = "too_large"
	ReasonUnreadable         = "unreadable"
	ReasonBuildNotStamped    = "build_not_stamped"
	ReasonBuildModified      = "build_has_local_changes"
)

const (
	WriteEncodeFailed = "encode_failed"
	WriteFailed       = "write_failed"
	WriteNotFound     = "not_found"
)

var WriteReasonText = map[string]string{
	WriteEncodeFailed: "the record could not be encoded",
	WriteFailed:       "the record file could not be written",
	WriteNotFound:     "no record and no reason found; the lane settled before records were written, or both writes failed",
}

var BuildVersion = "dev"

var maxDigestFileBytes int64 = 16 << 20

type Build struct {
	Version string
	Commit  string
	Reason  string
}

func ThisBuild() Build {
	b := Build{Version: BuildVersion, Reason: ReasonBuildNotStamped}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return b
	}
	var rev string
	modified := false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	switch {
	case !hexCommit.MatchString(rev):
	case modified:
		b.Reason = ReasonBuildModified
	default:
		b.Commit, b.Reason = rev, ""
	}
	return b
}

type GitRead func(ctx context.Context, dir string, args ...string) (string, int, error)

func ReadGit(ctx context.Context, dir string, args ...string) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false", "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	}
	return strings.TrimRight(out.String(), "\n"), code, err
}

var hexCommit = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

type RecordInput struct {
	StateDir string
	Lane     Lane
	Git      GitRead
	Build    Build
}

type Records struct {
	Publishable []byte
	Local       []byte
}

func BuildRecord(ctx context.Context, in RecordInput) (Records, error) {
	l := in.Lane
	reasons := map[string]any{}
	null := func(field, reason string) any {
		reasons[field] = reason
		return nil
	}
	head, branch, base, remote := observeGit(ctx, in, null)
	repoURL, repoDigest := any(nil), any(nil)
	if remote != "" {
		sum := sha256.Sum256([]byte(remote))
		repoDigest = hex.EncodeToString(sum[:])
		repoURL = null("repository.url", ReasonNotAllowListed)
	} else {
		reasons["repository.url"] = reasons["repository.urlSha256"]
	}
	started := any(l.SpawnedAt.UTC().Format(time.RFC3339))
	if l.SpawnedAt.IsZero() {
		started = null("startedAt", ReasonNotRecorded)
	}
	settled := any(nil)
	if l.SettledAt != nil && !l.SettledAt.IsZero() {
		settled = l.SettledAt.UTC().Format(time.RFC3339)
	} else {
		settled = null("settledAt", ReasonNotRecorded)
	}
	commit := any(nil)
	if in.Build.Commit != "" {
		commit = in.Build.Commit
	} else {
		commit = null("looptender.commit", in.Build.Reason)
	}
	pub := map[string]any{
		"recordVersion": RecordVersion,
		"draft":         true,
		"repository":    map[string]any{"url": repoURL, "urlSha256": repoDigest},
		"base":          map[string]any{"commit": base},
		"head":          map[string]any{"commit": head, "branch": branch},
		"pullRequest":   null("pullRequest", ReasonNoStructuredSource),
		"loop":          l.Loop,
		"lane":          l.ID,
		"route":         map[string]any{"provider": laneProvider(l.Adapter), "model": null("route.model", ReasonNotRecordedAtSpawn)},
		"startedAt":     started,
		"settledAt":     settled,
		"outcome":       outcomeOf(l, null),
		"handoffSha256": digestOf(HandoffFor(in.StateDir, l.ID), ReasonNoHandoffFile, "handoffSha256", null),
		"reportSha256":  digestOf(reportPath(in.StateDir, l.ID), ReasonNoReportFile, "reportSha256", null),
		"looptender":    map[string]any{"version": in.Build.Version, "commit": commit},
		"nullReasons":   reasons,
	}
	p, err := Canonical(pub)
	if err != nil {
		return Records{}, err
	}
	local := map[string]any{"routeId": l.Route, "baseRef": l.Base, "branch": l.Branch, "worktree": l.Worktree}
	if remote != "" {
		local["repositoryUrl"] = remote
	}
	pub["local"] = local
	lb, err := Canonical(pub)
	if err != nil {
		return Records{}, err
	}
	if len(lb) > maxRecordBytes {
		return Records{}, errors.New("native lanes: the record is too large")
	}
	return Records{Publishable: p, Local: lb}, nil
}

func observeGit(ctx context.Context, in RecordInput, null func(string, string) any) (head, branch, base any, remote string) {
	l := in.Lane
	if fi, err := os.Stat(l.Worktree); l.Worktree == "" || err != nil || !fi.IsDir() {
		r := ReasonWorktreeMissing
		reasons := []string{"head.commit", "head.branch", "base.commit", "repository.urlSha256"}
		for _, f := range reasons {
			null(f, r)
		}
		return nil, nil, nil, ""
	}
	dir := l.Worktree
	if out, _, err := in.Git(ctx, dir, "rev-parse", "--verify", "-q", "HEAD^{commit}"); err == nil && hexCommit.MatchString(out) {
		head = out
		if b, _, err := in.Git(ctx, dir, "symbolic-ref", "-q", "--short", "HEAD"); err == nil && b != "" {
			branch = b
		} else {
			branch = null("head.branch", ReasonDetachedHead)
		}
	} else {
		head = null("head.commit", ReasonGitFailed)
		branch = null("head.branch", ReasonGitFailed)
	}
	base = baseFromReflog(ctx, in, null)
	out, code, err := in.Git(ctx, dir, "config", "--get", "remote.origin.url")
	switch {
	case err == nil && strings.TrimSpace(out) != "":
		remote = withoutUserinfo(strings.TrimSpace(out))
	case code == 1:
		null("repository.urlSha256", ReasonNoOriginRemote)
	default:
		null("repository.urlSha256", ReasonGitFailed)
	}
	return head, branch, base, remote
}

func baseFromReflog(ctx context.Context, in RecordInput, null func(string, string) any) any {
	l := in.Lane
	if l.Branch == "" || strings.HasPrefix(l.Branch, "-") {
		return null("base.commit", ReasonNoBranchReflog)
	}
	out, _, err := in.Git(ctx, l.Worktree, "log", "-g", "--format=%H%x00%gs", "refs/heads/"+l.Branch, "--")
	if err != nil || strings.TrimSpace(out) == "" {
		return null("base.commit", ReasonNoBranchReflog)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	sha, subject, ok := strings.Cut(lines[len(lines)-1], "\x00")
	if !ok || !hexCommit.MatchString(sha) || subject != "branch: Created from "+l.Base {
		return null("base.commit", ReasonBaseNotInReflog)
	}
	return sha
}

var scpLike = regexp.MustCompile(`^[^@/:]+@([^:/]+:.*)$`)

func withoutUserinfo(remote string) string {
	if u, err := url.Parse(remote); err == nil && u.Scheme != "" && u.Host != "" {
		u.User = nil
		return u.String()
	}
	if m := scpLike.FindStringSubmatch(remote); m != nil {
		return m[1]
	}
	return remote
}

func laneProvider(adapter string) string {
	switch adapter {
	case "claude":
		return "claude-code"
	case "":
		return LegacyLaneProvider
	}
	return adapter
}

func outcomeOf(l Lane, null func(string, string) any) map[string]any {
	o := map[string]any{"state": l.State}
	switch l.State {
	case Settled:
		if l.Outcome != "" {
			o["outcome"] = l.Outcome
		} else {
			o["outcome"] = null("outcome.outcome", ReasonNotRecorded)
		}
	case Errored:
		if l.ErrorClass != "" {
			o["errorClass"] = l.ErrorClass
		} else {
			o["errorClass"] = null("outcome.errorClass", ReasonNotRecorded)
		}
	}
	return o
}

func reportPath(stateDir, id string) string {
	p := filepath.Join(OutDir(stateDir, id), ReportName)
	if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Lstat(filepath.Join(LaneDir(stateDir, id), ReportName)); err == nil {
			return filepath.Join(LaneDir(stateDir, id), ReportName)
		}
	}
	return p
}

func digestOf(path, missing, field string, null func(string, string) any) any {
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return null(field, ReasonNotRegularFile)
	}
	b, _, err := textfile.ReadRegularNoFollow(path, maxDigestFileBytes)
	switch {
	case err == nil:
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	case errors.Is(err, textfile.ErrNotExist):
		return null(field, missing)
	case errors.Is(err, textfile.ErrNotRegular):
		return null(field, ReasonNotRegularFile)
	case errors.Is(err, textfile.ErrTooLarge):
		return null(field, ReasonTooLarge)
	}
	return null(field, ReasonUnreadable)
}

var ErrRecordExists = errors.New("native lanes: the lane's record is already written")

var createRecordFile = createOnce

func createOnce(dir, name string, b []byte, perm os.FileMode) error {
	final := filepath.Join(dir, name)
	if _, err := os.Lstat(final); err == nil {
		return ErrRecordExists
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+name+".tmp-"+hex.EncodeToString(suffix[:]))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Link(tmp, final); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return ErrRecordExists
		}
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

func WriteRecord(stateDir, id string, r Records) error {
	dir := LaneDir(stateDir, id)
	if err := createRecordFile(dir, RecordName, r.Publishable, 0o400); err != nil {
		return err
	}
	return createRecordFile(dir, LocalRecordName, r.Local, 0o400)
}

func recordSettled(ctx context.Context, stateDir string, l Lane, git GitRead, build Build) {
	if !l.Finished() {
		return
	}
	if _, err := os.Lstat(filepath.Join(LaneDir(stateDir, l.ID), RecordName)); err == nil {
		return
	}
	r, err := BuildRecord(ctx, RecordInput{StateDir: stateDir, Lane: l, Git: git, Build: build})
	if err != nil {
		noteRecordFailure(stateDir, l.ID, WriteEncodeFailed)
		return
	}
	if err := WriteRecord(stateDir, l.ID, r); err != nil && !errors.Is(err, ErrRecordExists) {
		noteRecordFailure(stateDir, l.ID, WriteFailed)
	}
}

func noteRecordFailure(stateDir, id, reason string) {
	_ = createOnce(LaneDir(stateDir, id), recordFailedName, []byte(reason+"\n"), 0o600)
}

var recordGit GitRead = ReadGit

var recordBuild = ThisBuild

type RecordState struct {
	Written bool   `json:"written"`
	Reason  string `json:"reason,omitempty"`
	Head    string `json:"headCommit,omitempty"`
}

func RecordStatus(stateDir, id string) RecordState {
	if b, err := ReadRecord(stateDir, id, true); err == nil {
		s := RecordState{Written: true}
		var r struct {
			Head struct {
				Commit string `json:"commit"`
			} `json:"head"`
		}
		if json.Unmarshal(b, &r) == nil {
			s.Head = r.Head.Commit
		}
		return s
	}
	b, _, err := textfile.ReadRegularNoFollow(filepath.Join(LaneDir(stateDir, id), recordFailedName), 64)
	if err == nil {
		if code := strings.TrimSpace(string(b)); WriteReasonText[code] != "" {
			return RecordState{Reason: code}
		}
	}
	return RecordState{Reason: WriteNotFound}
}

func ReadRecord(stateDir, id string, publishable bool) ([]byte, error) {
	name := LocalRecordName
	if publishable {
		name = RecordName
	}
	b, _, err := textfile.ReadRegularNoFollow(filepath.Join(LaneDir(stateDir, id), name), maxRecordBytes)
	return b, err
}

type CommitMatch struct {
	Lane         string `json:"lane"`
	HeadCommit   string `json:"headCommit"`
	SettledAt    any    `json:"settledAt"`
	Outcome      any    `json:"outcome"`
	RecordSha256 string `json:"recordSha256"`
}

var commitPrefix = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

func ValidCommitPrefix(s string) bool { return commitPrefix.MatchString(s) }

func FindByCommit(stateDir string, f File, prefix string) []CommitMatch {
	prefix = strings.ToLower(prefix)
	var out []CommitMatch
	for _, l := range f.Lanes {
		b, err := ReadRecord(stateDir, l.ID, true)
		if err != nil {
			continue
		}
		var r struct {
			Head      struct{ Commit string } `json:"head"`
			SettledAt any                     `json:"settledAt"`
			Outcome   any                     `json:"outcome"`
		}
		if json.Unmarshal(b, &r) != nil || r.Head.Commit == "" || !strings.HasPrefix(r.Head.Commit, prefix) {
			continue
		}
		sum := sha256.Sum256(b)
		out = append(out, CommitMatch{Lane: l.ID, HeadCommit: r.Head.Commit, SettledAt: r.SettledAt, Outcome: r.Outcome, RecordSha256: hex.EncodeToString(sum[:])})
	}
	return out
}

func DescribeRecordState(s RecordState, finished bool) string {
	switch {
	case s.Written && s.Head != "":
		return "record: written, head " + s.Head
	case s.Written:
		return "record: written, head unknown"
	case !finished:
		return "record: written when the lane settles"
	}
	return fmt.Sprintf("record: not written (%s)", WriteReasonText[s.Reason])
}
