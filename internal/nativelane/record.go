package nativelane

import (
	"bufio"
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
	"unicode/utf8"

	"github.com/looptender/looptender/internal/textfile"
)

const (
	RecordVersion    = "looptender-lane-record-draft-1"
	RecordsDirName   = ".records"
	RecordName       = "record.json"
	LocalRecordName  = "record.local.json"
	spawnFactsName   = "spawn.json"
	recordFailedName = "record.failed"
	maxRecordBytes   = 64 << 10
	maxGitFileBytes  = 4 << 10
	maxPackedRefs    = 16 << 20
	spawnFactsFormat = 1
)

const (
	ReasonNoStructuredSource = "no_structured_source"
	ReasonNotAllowListed     = "not_allow_listed"
	ReasonNotRecordedAtSpawn = "not_recorded_at_spawn"
	ReasonNotRecorded        = "not_recorded"
	ReasonWorktreeMissing    = "worktree_missing"
	ReasonGitLinkChanged     = "git_link_changed"
	ReasonRefUnreadable      = "ref_unreadable"
	ReasonDetachedHead       = "detached_head"
	ReasonNoOriginRemote     = "no_origin_remote"
	ReasonRemoteUnparsable   = "remote_unparsable"
	ReasonLocalPathRemote    = "local_path_remote"
	ReasonNoHandoffFile      = "no_handoff_file"
	ReasonNoReportFile       = "no_report_file"
	ReasonNotRegularFile     = "not_regular_file"
	ReasonTooLarge           = "too_large"
	ReasonUnreadable         = "unreadable"
	ReasonBuildNotStamped    = "build_not_stamped"
	ReasonBuildModified      = "build_has_local_changes"
	ReasonBranchNotPublished = "branch_not_publishable"
)

const (
	WriteEncodeFailed      = "encode_failed"
	WriteFailed            = "write_failed"
	WriteLocalFailed       = "local_write_failed"
	WriteNotRegular        = "not_regular_file"
	WriteBeforeRecords     = "spawned_before_records"
	WritePending           = "pending"
	WriteSpawnFactsMissing = "spawn_facts_unreadable"
	WriteSpawnFactsFailed  = "spawn_facts_not_written"
	WriteFailureNoted      = "failure_noted"
)

var WriteReasonText = map[string]string{
	WriteEncodeFailed:      "the record could not be encoded",
	WriteFailed:            "the record file could not be written",
	WriteLocalFailed:       "the publishable record was written but the local form was not",
	WriteNotRegular:        "a record path is not a regular file",
	WriteBeforeRecords:     "the lane was spawned before lane records",
	WritePending:           "not yet; the next check writes it",
	WriteSpawnFactsMissing: "the facts recorded at spawn could not be read",
	WriteSpawnFactsFailed:  "the facts known at spawn could not be saved",
	WriteFailureNoted:      "a failure note is present that this build does not recognise",
}

var BuildVersion = "dev"

var maxDigestFileBytes int64 = 16 << 20

var recordBudget = 10 * time.Second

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

var hexCommit = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

func RecordsDir(stateDir, id string) string {
	return filepath.Join(Dir(stateDir), RecordsDirName, id)
}

type SpawnFacts struct {
	Format       int    `json:"format"`
	BaseCommit   string `json:"baseCommit,omitempty"`
	BaseReason   string `json:"baseReason,omitempty"`
	GitDir       string `json:"gitDir,omitempty"`
	CommonDir    string `json:"commonDir,omitempty"`
	RemoteURL    string `json:"remoteUrl,omitempty"`
	RemoteSha256 string `json:"remoteSha256,omitempty"`
	RemoteReason string `json:"remoteReason,omitempty"`
}

type RemoteRead func(ctx context.Context, configFile string) (string, int, error)

func HardenedGitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(strings.ToUpper(kv), "GIT_") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_NO_LAZY_FETCH=1",
		"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_PROTOCOL_FROM_USER=0")
}

func ReadOriginURL(ctx context.Context, configFile string) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-c", "protocol.allow=never", "config", "--no-includes", "--file", configFile, "--get", "remote.origin.url")
	cmd.Dir = string(filepath.Separator)
	cmd.Env = HardenedGitEnv()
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

var spawnRemote RemoteRead = ReadOriginURL

func RecordSpawnFacts(ctx context.Context, stateDir string, l Lane) error {
	facts := ReadSpawnFacts(ctx, l, spawnRemote)
	b, err := json.Marshal(facts)
	if err != nil {
		return err
	}
	dir, err := recordsDirFor(stateDir, l.ID)
	if err == nil {
		err = createRecordFile(dir, spawnFactsName, b, 0o400)
	}
	if err != nil {
		noteRecordFailure(stateDir, l.ID, WriteSpawnFactsFailed)
	}
	return err
}

func ReadSpawnFacts(ctx context.Context, l Lane, remote RemoteRead) SpawnFacts {
	f := SpawnFacts{Format: spawnFactsFormat}
	gitDir, err := readGitLink(l.Worktree)
	if err != nil {
		f.BaseReason, f.RemoteReason = ReasonRefUnreadable, ReasonRefUnreadable
		return f
	}
	common := gitDir
	if b, _, err := textfile.ReadRegularNoFollow(filepath.Join(gitDir, "commondir"), maxGitFileBytes); err == nil {
		c := strings.TrimSpace(string(b))
		if !filepath.IsAbs(c) {
			c = filepath.Join(gitDir, c)
		}
		common = filepath.Clean(c)
	}
	f.GitDir, f.CommonDir = gitDir, common
	if head, _, reason := readHead(gitDir, common); reason == "" {
		f.BaseCommit = head
	} else {
		f.BaseReason = reason
	}
	out, code, err := remote(ctx, filepath.Join(common, "config"))
	raw := strings.TrimSpace(out)
	switch {
	case err == nil && raw != "":
		clean, digest, reason := sanitizeRemote(raw)
		f.RemoteURL, f.RemoteSha256, f.RemoteReason = clean, digest, reason
	case code == 1:
		f.RemoteReason = ReasonNoOriginRemote
	default:
		f.RemoteReason = ReasonUnreadable
	}
	return f
}

func readGitLink(worktree string) (string, error) {
	b, _, err := textfile.ReadRegularNoFollow(filepath.Join(worktree, ".git"), maxGitFileBytes)
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(b))
	p, ok := strings.CutPrefix(s, "gitdir: ")
	if !ok || strings.ContainsAny(p, "\n\x00") {
		return "", errors.New("native lanes: not a gitdir link")
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(worktree, p)
	}
	return filepath.Clean(p), nil
}

var publishableBranch = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(\.[A-Za-z0-9_-]+)*(/[A-Za-z0-9][A-Za-z0-9_-]*(\.[A-Za-z0-9_-]+)*)*$`)

func PublishableBranch(name string) bool {
	return len(name) <= 100 && publishableBranch.MatchString(name) && !strings.HasSuffix(name, ".lock")
}

var safeRefComponent = regexp.MustCompile(`^[^.\x00-\x20~^:?*\[\\\x7f][^\x00-\x20~^:?*\[\\\x7f]*$`)

func validBranchRef(ref string) bool {
	name, ok := strings.CutPrefix(ref, "refs/heads/")
	if !ok || name == "" || len(ref) > 1024 || strings.Contains(ref, "..") || strings.Contains(ref, "@{") {
		return false
	}
	for _, c := range strings.Split(name, "/") {
		if !safeRefComponent.MatchString(c) || strings.HasSuffix(c, ".lock") || strings.HasSuffix(c, ".") {
			return false
		}
	}
	return true
}

func readHead(gitDir, common string) (commit, branch, reason string) {
	b, _, err := textfile.ReadRegularNoFollow(filepath.Join(gitDir, "HEAD"), maxGitFileBytes)
	if err != nil {
		return "", "", ReasonRefUnreadable
	}
	s := strings.TrimSpace(string(b))
	if hexCommit.MatchString(s) {
		return s, "", ""
	}
	ref, ok := strings.CutPrefix(s, "ref: ")
	if !ok || !validBranchRef(ref) {
		return "", "", ReasonRefUnreadable
	}
	sha := resolveBranch(common, ref)
	if sha == "" {
		return "", "", ReasonRefUnreadable
	}
	return sha, strings.TrimPrefix(ref, "refs/heads/"), ""
}

func refParentsPlain(common, ref string) bool {
	dir := common
	parts := strings.Split(ref, "/")
	for _, c := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, c)
		fi, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return true
		}
		if err != nil || !fi.IsDir() {
			return false
		}
	}
	return true
}

func resolveBranch(common, ref string) string {
	if !refParentsPlain(common, ref) {
		return ""
	}
	b, _, err := textfile.ReadRegularNoFollow(filepath.Join(common, filepath.FromSlash(ref)), maxGitFileBytes)
	if err == nil {
		if s := strings.TrimSpace(string(b)); hexCommit.MatchString(s) {
			return s
		}
		return ""
	}
	if !errors.Is(err, textfile.ErrNotExist) {
		return ""
	}
	packed, _, err := textfile.ReadRegularNoFollow(filepath.Join(common, "packed-refs"), maxPackedRefs)
	if err != nil {
		return ""
	}
	sc := bufio.NewScanner(bytes.NewReader(packed))
	sc.Buffer(make([]byte, 0, 4096), 4096)
	for sc.Scan() {
		sha, name, ok := strings.Cut(sc.Text(), " ")
		if ok && name == ref && hexCommit.MatchString(sha) {
			return sha
		}
	}
	return ""
}

var scpLike = regexp.MustCompile(`^[^/]*:`)

func sanitizeRemote(remote string) (clean, digest, reason string) {
	if strings.ContainsAny(remote, "\x00\n\r\t ") {
		return "", "", ReasonRemoteUnparsable
	}
	var out string
	switch {
	case strings.Contains(remote, "://"):
		u, err := url.Parse(remote)
		if err == nil && u.Scheme == "file" {
			return u.Path, "", ReasonLocalPathRemote
		}
		if err != nil || u.Scheme == "" || u.Host == "" || u.Opaque != "" {
			return "", "", ReasonRemoteUnparsable
		}
		u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
		out = u.String()
	case filepath.IsAbs(remote) || strings.HasPrefix(remote, ".") || strings.HasPrefix(remote, "~") || !scpLike.MatchString(remote):
		return remote, "", ReasonLocalPathRemote
	default:
		host := remote
		if i := strings.IndexByte(host, '/'); i >= 0 {
			host = host[:i]
		}
		cut := strings.LastIndexByte(host, '@')
		out = remote[cut+1:]
		if i := strings.IndexAny(out, "?#"); i >= 0 {
			out = out[:i]
		}
		if !strings.Contains(out, ":") || strings.HasPrefix(out, ":") {
			return "", "", ReasonRemoteUnparsable
		}
	}
	sum := sha256.Sum256([]byte(out))
	return out, hex.EncodeToString(sum[:]), ""
}

func readSpawnFacts(stateDir, id string) (SpawnFacts, string) {
	b, _, err := textfile.ReadRegularNoFollow(filepath.Join(RecordsDir(stateDir, id), spawnFactsName), maxRecordBytes)
	switch {
	case errors.Is(err, textfile.ErrNotExist):
		return SpawnFacts{}, WriteBeforeRecords
	case err != nil:
		return SpawnFacts{}, WriteSpawnFactsMissing
	}
	var f SpawnFacts
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&f) != nil || f.Format != spawnFactsFormat {
		return SpawnFacts{}, WriteSpawnFactsMissing
	}
	return f, ""
}

type RecordInput struct {
	StateDir   string
	Lane       Lane
	Spawn      SpawnFacts
	Build      Build
	ObservedAt time.Time
}

type Records struct {
	Publishable []byte
	Local       []byte
}

func BuildRecord(in RecordInput) (Records, error) {
	l, sp := in.Lane, in.Spawn
	reasons := map[string]any{}
	null := func(field, reason string) any {
		reasons[field] = reason
		return nil
	}
	head, onBranch, observed := observeHead(l, sp, null)
	base := any(sp.BaseCommit)
	if sp.BaseCommit == "" {
		r := sp.BaseReason
		if r == "" {
			r = ReasonNotRecordedAtSpawn
		}
		base = null("base.commit", r)
	}
	repoDigest := any(sp.RemoteSha256)
	if sp.RemoteSha256 == "" {
		r := sp.RemoteReason
		if r == "" {
			r = ReasonNotRecordedAtSpawn
		}
		repoDigest = null("repository.urlSha256", r)
		reasons["repository.url"] = r
	} else {
		reasons["repository.url"] = ReasonNotAllowListed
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
	branch := any(l.Branch)
	if !PublishableBranch(l.Branch) {
		branch = null("head.branch", ReasonBranchNotPublished)
	}
	pub := map[string]any{
		"recordVersion": RecordVersion,
		"draft":         true,
		"repository":    map[string]any{"url": nil, "urlSha256": repoDigest},
		"base":          map[string]any{"commit": base},
		"head":          map[string]any{"commit": head, "branch": branch, "onSpawnedBranch": onBranch},
		"pullRequest":   null("pullRequest", ReasonNoStructuredSource),
		"loop":          l.Loop,
		"lane":          l.ID,
		"route":         map[string]any{"provider": laneProvider(l.Adapter), "model": null("route.model", ReasonNotRecordedAtSpawn)},
		"startedAt":     started,
		"settledAt":     settled,
		"observedAt":    in.ObservedAt.UTC().Format(time.RFC3339),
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
	local := map[string]any{"routeId": l.Route, "baseRef": l.Base, "worktree": l.Worktree}
	if observed != "" && utf8.ValidString(observed) {
		local["observedBranch"] = observed
	}
	if sp.RemoteURL != "" {
		local["repositoryUrl"] = sp.RemoteURL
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

func observeHead(l Lane, sp SpawnFacts, null func(string, string) any) (head, onBranch any, observed string) {
	fail := func(reason string) (any, any, string) {
		return null("head.commit", reason), null("head.onSpawnedBranch", reason), ""
	}
	if fi, err := os.Lstat(l.Worktree); l.Worktree == "" || err != nil || !fi.IsDir() {
		return fail(ReasonWorktreeMissing)
	}
	if sp.GitDir == "" || sp.CommonDir == "" {
		return fail(ReasonNotRecordedAtSpawn)
	}
	if link, err := readGitLink(l.Worktree); err != nil || link != sp.GitDir {
		return fail(ReasonGitLinkChanged)
	}
	sha, branch, reason := readHead(sp.GitDir, sp.CommonDir)
	if reason != "" {
		return fail(reason)
	}
	if branch == "" {
		return sha, null("head.onSpawnedBranch", ReasonDetachedHead), ""
	}
	return sha, branch == l.Branch, branch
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

func recordsDirFor(stateDir, id string) (string, error) {
	root := filepath.Join(Dir(stateDir), RecordsDirName)
	for _, d := range []string{root, filepath.Join(root, id)} {
		if err := os.Mkdir(d, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		fi, err := os.Lstat(d)
		if err != nil {
			return "", err
		}
		if !fi.IsDir() {
			return "", errors.New("native lanes: the records folder is not a directory")
		}
	}
	return filepath.Join(root, id), nil
}

func createOnce(dir, name string, b []byte, perm os.FileMode) error {
	final := filepath.Join(dir, name)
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

var errLocalWrite = errors.New("native lanes: the local record could not be written")

func WriteRecord(stateDir, id string, r Records) error {
	dir, err := recordsDirFor(stateDir, id)
	if err != nil {
		return err
	}
	if err := createRecordFile(dir, RecordName, r.Publishable, 0o400); err != nil {
		return err
	}
	if err := createRecordFile(dir, LocalRecordName, r.Local, 0o400); err != nil {
		return errLocalWrite
	}
	return nil
}

func recordFinished(ctx context.Context, stateDir string, f File, now time.Time) map[string]Records {
	ctx, cancel := context.WithTimeout(ctx, recordBudget)
	defer cancel()
	var build *Build
	var sign *signer
	written := map[string]Records{}
	for _, l := range f.Lanes {
		if ctx.Err() != nil {
			break
		}
		if !l.Finished() || RecordStatus(stateDir, l.ID).Reason != WritePending {
			continue
		}
		sp, _ := readSpawnFacts(stateDir, l.ID)
		if build == nil {
			b := recordBuild()
			build = &b
		}
		r, err := BuildRecord(RecordInput{StateDir: stateDir, Lane: l, Spawn: sp, Build: *build, ObservedAt: now})
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			noteRecordFailure(stateDir, l.ID, WriteEncodeFailed)
			continue
		}
		switch err := WriteRecord(stateDir, l.ID, r); {
		case err == nil:
			written[l.ID] = r
			if sign == nil {
				sign = &signer{off: !SigningOn(stateDir)}
			}
			if !sign.off {
				sign.sign(ctx, stateDir, l.ID, r.Publishable, *build)
			}
		case errors.Is(err, errLocalWrite):
			noteRecordFailure(stateDir, l.ID, WriteLocalFailed)
		case !errors.Is(err, ErrRecordExists):
			noteRecordFailure(stateDir, l.ID, WriteFailed)
		}
	}
	return written
}

func noteRecordFailure(stateDir, id, reason string) {
	if dir, err := recordsDirFor(stateDir, id); err == nil {
		_ = createRecordFile(dir, recordFailedName, []byte(reason+"\n"), 0o600)
	}
}

var recordBuild = ThisBuild

type RecordState struct {
	Written bool   `json:"written"`
	Reason  string `json:"reason,omitempty"`
	Head    string `json:"headCommit,omitempty"`
}

func regularOrMissing(p string) (exists, regular bool) {
	fi, err := os.Lstat(p)
	if err != nil {
		return false, true
	}
	return true, fi.Mode().IsRegular()
}

func RecordStatus(stateDir, id string) RecordState {
	dir := RecordsDir(stateDir, id)
	pubExists, pubRegular := regularOrMissing(filepath.Join(dir, RecordName))
	localExists, localRegular := regularOrMissing(filepath.Join(dir, LocalRecordName))
	if !pubRegular || !localRegular {
		return RecordState{Reason: WriteNotRegular}
	}
	if _, err := os.Lstat(filepath.Join(dir, recordFailedName)); err == nil {
		b, _, err := textfile.ReadRegularNoFollow(filepath.Join(dir, recordFailedName), 64)
		if code := strings.TrimSpace(string(b)); err == nil && WriteReasonText[code] != "" && code != WritePending {
			return RecordState{Reason: code}
		}
		return RecordState{Reason: WriteFailureNoted}
	}
	if pubExists && localExists {
		s := RecordState{Written: true}
		if b, err := ReadRecord(stateDir, id, true); err == nil {
			var r struct {
				Head struct {
					Commit string `json:"commit"`
				} `json:"head"`
			}
			if json.Unmarshal(b, &r) == nil {
				s.Head = r.Head.Commit
			}
		}
		return s
	}
	if pubExists || localExists {
		return RecordState{Reason: WriteLocalFailed}
	}
	if _, reason := readSpawnFacts(stateDir, id); reason == WriteBeforeRecords {
		return RecordState{Reason: WriteBeforeRecords}
	}
	return RecordState{Reason: WritePending}
}

func ReadRecord(stateDir, id string, publishable bool) ([]byte, error) {
	name := LocalRecordName
	if publishable {
		name = RecordName
	}
	b, _, err := textfile.ReadRegularNoFollow(filepath.Join(RecordsDir(stateDir, id), name), maxRecordBytes)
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
		if !RecordStatus(stateDir, l.ID).Written {
			continue
		}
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
	case s.Reason == WriteBeforeRecords:
		return "record: none; " + WriteReasonText[s.Reason]
	case !finished && s.Reason == WritePending:
		return "record: written when the lane settles"
	}
	return fmt.Sprintf("record: not written (%s)", WriteReasonText[s.Reason])
}
