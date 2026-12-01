package main

// New setup only. The invocation owns a finite creation plan, never an existing
// loop or predecessor. Checks are cooperative, not hostile-path fencing.
import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/snapshot"
)

const initCreationMaxBytes = 8 << 20
const initCreationMaxDepth = 128

type initCreated struct {
	info    os.FileInfo
	sum     [32]byte
	size    int64
	written bool
}
type initCreation struct {
	tempCounts    map[string]int
	original, dir string
	anchors       map[string]os.FileInfo
	links         map[string]string
	planned       map[string]bool // true is directory
	initial       map[string][32]byte
	sizes         map[string]int64
	made          map[string]*initCreated
	order         []string
	unknown       bool
	stat          func(string) (os.FileInfo, error)
	remove        func(string) error
	open          func(string) (*os.File, error)
	// Per-invocation test seams; no CLI/global/environment hook.
	before    func(snapshot.CreationStep, []string)
	release   func(*lock.Lock) error
	closeFile func(*os.File) error
}

// Resolve components with explicit traversal/link bounds, preserving every link
// and target ancestor. Existing final leaves are inspected, never followed here.
func initCreationPath(original string) (string, map[string]os.FileInfo, map[string]string, error) {
	p := original
	if !filepath.IsAbs(p) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", nil, nil, snapshot.ErrCreation
		}
		p = cwd + string(filepath.Separator) + p
	}
	if len(p) > 4096 {
		return "", nil, nil, snapshot.ErrCreation
	}
	pending := strings.Split(strings.TrimPrefix(p, string(filepath.Separator)), string(filepath.Separator))
	if len(pending) > initCreationMaxDepth {
		return "", nil, nil, snapshot.ErrCreation
	}
	anchors := map[string]os.FileInfo{}
	links := map[string]string{}
	current := string(filepath.Separator)
	steps := 0
	hops := 0
	for {
		steps++
		if steps > initCreationMaxDepth*3 {
			return "", nil, nil, snapshot.ErrCreation
		}
		info, e := os.Lstat(current)
		if e != nil {
			if !errors.Is(e, os.ErrNotExist) {
				return "", nil, nil, snapshot.ErrCreation
			}
			for _, part := range pending {
				if part == ".." {
					return "", nil, nil, snapshot.ErrCreation
				}
				current = filepath.Join(current, part)
			}
			return current, anchors, links, nil
		}
		anchors[current] = info
		if info.Mode()&os.ModeSymlink != 0 {
			hops++
			if hops > 40 || len(pending) == 0 {
				return "", nil, nil, snapshot.ErrCreation
			}
			target, e := os.Readlink(current)
			if e != nil || len(target) > 4096 {
				return "", nil, nil, snapshot.ErrCreation
			}
			links[current] = target
			// Resolve target components before interpreting ..; lexical cleaning
			// would change the meaning of a target containing another symlink.
			if filepath.IsAbs(target) {
				current = string(filepath.Separator)
			} else {
				current = filepath.Dir(current)
			}
			pending = append(strings.Split(strings.TrimPrefix(target, string(filepath.Separator)), string(filepath.Separator)), pending...)
			if len(pending) > initCreationMaxDepth {
				return "", nil, nil, snapshot.ErrCreation
			}
			continue
		}
		if !info.IsDir() {
			return "", nil, nil, snapshot.ErrCreation
		}
		if _, e := os.Lstat(filepath.Join(current, ".git")); !errors.Is(e, os.ErrNotExist) {
			return "", nil, nil, snapshot.ErrCreation
		}
		if len(pending) == 0 {
			return current, anchors, links, nil
		}
		current = filepath.Join(current, pending[0])
		pending = pending[1:]
	}
}

func planInitCreation(original string, files map[string][]byte, withGoal bool) (*initCreation, error) {
	if !memoryPlatformSupported(runtime.GOOS) {
		return nil, snapshot.ErrCreation
	}
	dir, anchors, links, err := initCreationPath(original)
	if err != nil || len(dir) > 4096-64 {
		return nil, snapshot.ErrCreation
	}
	if _, err = os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		return nil, snapshot.ErrCreation
	}
	s := &initCreation{tempCounts: map[string]int{}, original: original, dir: dir, anchors: anchors, links: links, planned: map[string]bool{}, initial: map[string][32]byte{}, sizes: map[string]int64{}, made: map[string]*initCreated{}, stat: os.Lstat, remove: os.Remove, open: openUsageEvidence, release: (*lock.Lock).Release, closeFile: (*os.File).Close}
	current, ok := memoryCurrentUID()
	if !ok {
		return nil, snapshot.ErrCreation
	}
	for p, st := range anchors {
		owner, known := memoryUID(st)
		if !known || (owner != 0 && owner != current) {
			return nil, snapshot.ErrCreation
		}
		if st.Mode()&os.ModeSymlink == 0 && st.Mode().Perm()&0022 != 0 && st.Mode()&os.ModeSticky == 0 {
			return nil, snapshot.ErrCreation
		}
		_ = p
	}
	// New parents are individually reserved under an existing private directory.
	for p := dir; ; p = filepath.Dir(p) {
		if st, ok := anchors[p]; ok {
			if !memoryPrivateDirectory(st) {
				return nil, snapshot.ErrCreation
			}
			break
		}
		s.planned[p] = true
		if len(s.planned) > initCreationMaxDepth {
			return nil, snapshot.ErrCreation
		}
	}
	if len(files) == 0 || len(files) > 4 {
		return nil, snapshot.ErrCreation
	}
	total := 0
	for name, b := range files {
		if name != config.FileName && name != "prompt.md" && name != "task.md" && name != "fallbacks.yaml" {
			return nil, snapshot.ErrCreation
		}
		total += len(b)
		if total > initCreationMaxBytes {
			return nil, snapshot.ErrCreation
		}
		p := filepath.Join(dir, name)
		s.planned[p] = false
		s.initial[p] = sha256.Sum256(b)
		s.sizes[p] = int64(len(b))
	}
	if _, ok := files[config.FileName]; !ok {
		return nil, snapshot.ErrCreation
	}
	if b, ok := files["prompt.md"]; ok {
		if prompt.ValidatePolicyOutput(b) != nil {
			return nil, snapshot.ErrCreation
		}
		s.planned[prompt.PolicyRecordPath(filepath.Join(dir, "prompt.md"))] = false
	}
	if withGoal {
		if _, ok := files["task.md"]; !ok {
			return nil, snapshot.ErrCreation
		}
		if _, ok := files["prompt.md"]; !ok {
			return nil, snapshot.ErrCreation
		}
		state := filepath.Join(dir, "state")
		s.planned[state] = true
		for _, name := range []string{"tick.lock", "control.lock", control.GoalName} {
			s.planned[filepath.Join(state, name)] = false
		}
	}
	return s, nil
}
func (s *initCreation) RetainUnknown(...string) { s.unknown = true }
func (s *initCreation) fail() error             { s.unknown = true; return snapshot.ErrCreation }
func sameInitIdentity(a, b os.FileInfo) bool {
	if a == nil || b == nil || !os.SameFile(a, b) || a.Mode() != b.Mode() {
		return false
	}
	au, ak := memoryUID(a)
	bu, bk := memoryUID(b)
	return ak && bk && au == bu
}
func (s *initCreation) tempFamily(p string) string {
	if filepath.Dir(p) == s.dir && strings.HasPrefix(filepath.Base(p), ".wake-policy-") {
		return "policy"
	}
	if filepath.Dir(p) == filepath.Join(s.dir, "state") && strings.HasPrefix(filepath.Base(p), ".goal.json-") {
		return "goal"
	}
	return ""
}
func (s *initCreation) tempAllowed(p string) bool {
	if filepath.Dir(p) == s.dir && strings.HasPrefix(filepath.Base(p), ".wake-policy-") {
		_, ok := s.planned[prompt.PolicyRecordPath(filepath.Join(s.dir, "prompt.md"))]
		return ok
	}
	if filepath.Dir(p) == filepath.Join(s.dir, "state") && strings.HasPrefix(filepath.Base(p), ".goal.json-") {
		_, ok := s.planned[filepath.Join(s.dir, "state", control.GoalName)]
		return ok
	}
	return false
}
func (s *initCreation) verify(skip string) error {
	if s.unknown {
		return snapshot.ErrCreation
	}
	resolved, _, links, err := initCreationPath(s.original)
	if err != nil || resolved != s.dir {
		return s.fail()
	}
	for p, want := range s.anchors {
		got, e := s.stat(p)
		if e != nil || !sameInitIdentity(want, got) {
			return s.fail()
		}
	}
	for p, want := range s.links {
		if links[p] != want {
			return s.fail()
		}
	}
	for p, rec := range s.made {
		got, e := s.stat(p)
		if e != nil || !sameInitIdentity(rec.info, got) {
			return s.fail()
		}
		if !rec.info.IsDir() && rec.written && s.verifyBytes(p, rec) != nil {
			return s.fail()
		}
	}
	for p := range s.planned {
		if p == skip || s.made[p] != nil {
			continue
		}
		if _, e := s.stat(p); !errors.Is(e, os.ErrNotExist) {
			return s.fail()
		}
	}
	// Only recorded directories are enumerated, with one excess entry as refusal.
	for p, rec := range s.made {
		if rec.info.IsDir() && s.members(p, skip) != nil {
			return s.fail()
		}
	}
	return nil
}
func (s *initCreation) verifyBytes(p string, rec *initCreated) error {
	f, err := s.open(p)
	if err != nil {
		return snapshot.ErrCreation
	}
	st, e := f.Stat()
	// Before the first Read: reject a substituted acquired descriptor, even if
	// private and the same length. Never read an appeared file as our evidence.
	if e != nil || !sameInitIdentity(rec.info, st) || st.Size() != rec.size || rec.size < 0 || rec.size > initCreationMaxBytes {
		_ = s.closeFile(f)
		return snapshot.ErrCreation
	}
	b, re := io.ReadAll(io.LimitReader(f, rec.size+1))
	after, se := f.Stat()
	ce := s.closeFile(f)
	now, ne := s.stat(p)
	if re != nil || se != nil || ce != nil || ne != nil || !sameInitIdentity(rec.info, after) || !sameInitIdentity(rec.info, now) || after.Size() != rec.size || now.Size() != rec.size || !st.ModTime().Equal(after.ModTime()) || !st.ModTime().Equal(now.ModTime()) || int64(len(b)) != rec.size || sha256.Sum256(b) != rec.sum {
		return snapshot.ErrCreation
	}
	return nil
}
func (s *initCreation) members(dir, skip string) error {
	want := map[string]bool{}
	for p := range s.made {
		if filepath.Dir(p) == dir {
			want[filepath.Base(p)] = true
		}
	}
	if skip != "" && filepath.Dir(skip) == dir {
		want[filepath.Base(skip)] = true
	}
	f, err := s.open(dir)
	if err != nil {
		return snapshot.ErrCreation
	}
	st, e := f.Stat()
	if e != nil || !sameInitIdentity(s.made[dir].info, st) {
		_ = s.closeFile(f)
		return snapshot.ErrCreation
	}
	rows, re := f.ReadDir(len(want) + 1)
	ce := s.closeFile(f)
	if (re != nil && !errors.Is(re, io.EOF)) || ce != nil || len(rows) != len(want) {
		return snapshot.ErrCreation
	}
	for _, row := range rows {
		if !want[row.Name()] {
			return snapshot.ErrCreation
		}
	}
	return nil
}
func (s *initCreation) Check(step snapshot.CreationStep, paths ...string) error {
	if s.before != nil {
		s.before(step, paths)
	}
	if s.verify("") != nil {
		return snapshot.ErrCreation
	}
	switch step {
	case snapshot.BeforeCreate:
		if len(paths) != 1 {
			return s.fail()
		}
		p := paths[0]
		if _, ok := s.planned[p]; !ok && !s.tempAllowed(p) {
			return s.fail()
		}
		if s.made[p] != nil || (s.tempFamily(p) != "" && s.tempCounts[s.tempFamily(p)] >= 1) {
			return s.fail()
		}
		if _, err := s.stat(p); !errors.Is(err, os.ErrNotExist) {
			return s.fail()
		}
	case snapshot.BeforeWrite:
		if len(paths) != 1 || s.made[paths[0]] == nil || s.made[paths[0]].info.IsDir() {
			return s.fail()
		}
	case snapshot.BeforePublish:
		if len(paths) != 2 {
			return s.fail()
		}
		src, dst := paths[0], paths[1]
		rec := s.made[src]
		kind, ok := s.planned[dst]
		if rec == nil || !rec.written || !ok || kind || s.made[dst] != nil {
			return s.fail()
		}
		if _, err := s.stat(dst); !errors.Is(err, os.ErrNotExist) {
			return s.fail()
		}
	case snapshot.BeforeValidate:
		for _, p := range paths {
			if s.made[p] == nil {
				return s.fail()
			}
		}
	case snapshot.BeforeFinish:
		for p := range s.planned {
			if s.made[p] == nil {
				return s.fail()
			}
		}
		for p, rec := range s.made {
			if _, ok := s.planned[p]; !ok || (!rec.info.IsDir() && !rec.written) {
				return s.fail()
			}
		}
	default:
		return s.fail()
	}
	return nil
}
func (s *initCreation) Created(p string, st os.FileInfo) error {
	if len(s.order) > initCreationMaxDepth+16 || s.made[p] != nil {
		return s.fail()
	}
	kind, planned := s.planned[p]
	if !planned && !s.tempAllowed(p) {
		return s.fail()
	}
	if st == nil || st.Mode()&os.ModeSymlink != 0 || st.IsDir() != kind {
		return s.fail()
	}
	if kind {
		if !memoryPrivateDirectory(st) {
			return s.fail()
		}
	} else {
		uid, known := memoryUID(st)
		current, _ := memoryCurrentUID()
		if !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || !known || uid != current {
			return s.fail()
		}
	}
	got, err := s.stat(p)
	if err != nil || !sameInitIdentity(st, got) || s.verify(p) != nil {
		return s.fail()
	}
	rec := &initCreated{info: st}
	s.made[p] = rec
	if family := s.tempFamily(p); family != "" {
		s.tempCounts[family]++
	}
	s.order = append(s.order, p)
	if filepath.Ext(p) == ".lock" {
		rec.sum = sha256.Sum256(nil)
		rec.written = true
	}
	return nil
}
func (s *initCreation) Written(p string, sum [32]byte, size int64) error {
	rec := s.made[p]
	if rec == nil || rec.info.IsDir() || size < 0 || size > initCreationMaxBytes {
		return s.fail()
	}
	if want, ok := s.initial[p]; ok && (sum != want || size != s.sizes[p]) {
		return s.fail()
	}
	rec.sum, rec.size, rec.written = sum, size, true
	return s.verify("")
}
func (s *initCreation) Published(src, dst string, st os.FileInfo) error {
	rec := s.made[src]
	if rec == nil || !rec.written || !sameInitIdentity(rec.info, st) || s.made[dst] != nil {
		return s.fail()
	}
	if kind, ok := s.planned[dst]; !ok || kind {
		return s.fail()
	}
	got, err := s.stat(dst)
	if err != nil || !sameInitIdentity(st, got) || s.verify(dst) != nil {
		return s.fail()
	}
	copy := *rec
	s.made[dst] = &copy
	s.order = append(s.order, dst)
	return s.verify("")
}
func (s *initCreation) RemoveCreated(p string) error {
	rec := s.made[p]
	if rec == nil {
		return s.fail()
	}
	if s.verify("") != nil {
		return snapshot.ErrCreation
	}
	if s.remove(p) != nil {
		return s.fail()
	}
	delete(s.made, p)
	return nil
}
func (s *initCreation) mkdirPlanned(p string) error {
	if kind, ok := s.planned[p]; !ok || !kind {
		return s.fail()
	}
	if s.Check(snapshot.BeforeCreate, p) != nil {
		return snapshot.ErrCreation
	}
	if os.Mkdir(p, 0700) != nil {
		return s.fail()
	}
	st, err := s.stat(p)
	if err != nil {
		return s.fail()
	}
	return s.Created(p, st)
}
func (s *initCreation) finish() error { return s.Check(snapshot.BeforeFinish) }
func (s *initCreation) cleanup() error {
	for i := len(s.order) - 1; i >= 0; i-- {
		p := s.order[i]
		if s.made[p] == nil {
			continue
		}
		if s.RemoveCreated(p) != nil {
			return snapshot.ErrCreation
		}
	}
	return nil
}

// Default callers retain the original writer. Memory setup passes the plan
// made before publication; it never re-resolves an altered destination.
func writeInitWithCreation(dir string, files map[string][]byte, spec *control.GoalSpec, s *initCreation) (goal *control.Goal, err error) {
	if s == nil {
		return writeInitDefault(dir, files, spec)
	}
	if len(files) != len(s.initial) {
		return nil, snapshot.ErrCreation
	}
	for name, b := range files {
		p := filepath.Join(dir, name)
		want, ok := s.initial[p]
		if !ok || int64(len(b)) != s.sizes[p] || sha256.Sum256(b) != want {
			return nil, snapshot.ErrCreation
		}
	}
	if dir != s.dir {
		return nil, snapshot.ErrCreation
	}
	defer func() {
		if err != nil {
			goal = nil
			if cleanupErr := s.cleanup(); cleanupErr != nil {
				s.RetainUnknown()
			}
			err = snapshot.ErrCreation
		}
	}()
	dirs := []string{}
	for p, kind := range s.planned {
		if kind && p != filepath.Join(dir, "state") {
			dirs = append(dirs, p)
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) < len(dirs[j]) })
	for _, p := range dirs {
		if s.mkdirPlanned(p) != nil {
			return nil, snapshot.ErrCreation
		}
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p := filepath.Join(dir, name)
		b := files[name]
		f, e := snapshot.CreateFileScoped(p, os.O_WRONLY, s)
		if e != nil {
			return nil, snapshot.ErrCreation
		}
		e = s.Check(snapshot.BeforeWrite, p)
		if e == nil {
			if int64(len(b)) != s.sizes[p] || sha256.Sum256(b) != s.initial[p] {
				e = snapshot.ErrCreation
			} else {
				e = snapshot.Write(f, b)
			}
		}
		if s.closeFile(f) != nil {
			s.RetainUnknown(p)
			e = snapshot.ErrCreation
		}
		if e != nil {
			return nil, snapshot.ErrCreation
		}
		if s.Written(p, sha256.Sum256(b), int64(len(b))) != nil {
			return nil, snapshot.ErrCreation
		}
	}
	if b, ok := files["prompt.md"]; ok {
		if prompt.RecordPolicyWithCreation(filepath.Join(dir, "prompt.md"), b, s) != nil {
			return nil, snapshot.ErrCreation
		}
	}
	if spec != nil {
		state := filepath.Join(dir, "state")
		if s.mkdirPlanned(state) != nil {
			return nil, snapshot.ErrCreation
		}
		l, e := lock.AcquireNamedCreated(state, lock.Tick, s)
		if e != nil {
			return nil, snapshot.ErrCreation
		}
		defer func() {
			if s.release(l) != nil {
				s.RetainUnknown(state)
				goal = nil
				err = snapshot.ErrCreation
			}
		}()
		if s.Check(snapshot.BeforeValidate, state) != nil {
			return nil, snapshot.ErrCreation
		}
		cfg, e := config.Load(filepath.Join(dir, config.FileName))
		if e != nil || cfg.Loop.StateDir != state || !cfg.Loop.PromptGoal {
			return nil, snapshot.ErrCreation
		}
		if cfg.CheckSources() != nil || s.Check(snapshot.BeforeValidate, state) != nil {
			return nil, snapshot.ErrCreation
		}
		goal, e = control.WriteGoalWithCreation(state, cfg.Loop.Name, "", *spec, s)
		if e != nil {
			return nil, snapshot.ErrCreation
		}
	}
	if s.finish() != nil {
		return nil, snapshot.ErrCreation
	}
	return goal, nil
}

func initMemoryAdmission(o *initOptions, visited map[string]bool, platform string) error {
	present := visited["memory-work"] || visited["memory-work-id"] || visited["memory-previous"]
	if o.noMemory {
		if o.agent == config.SessionpipeAdapter {
			return errors.New("memory flags cannot be combined with --succeeds or --no-memory on sessionpipe")
		}
		if o.succeeds == "" {
			return errors.New("--no-memory applies only with --succeeds")
		}
		if present {
			return errors.New("--no-memory cannot be combined with --memory-work, --memory-work-id, or --memory-previous")
		}
	}
	if !present {
		return nil
	}
	if o.agent == config.SessionpipeAdapter && (visited["display-name"] || visited["succeeds"] || visited["decisions-record"] || visited["create-decisions-record"] || visited["no-decisions-record"] || visited["memory-dir"] || visited["no-memory-dir"]) {
		return errors.New("memory flags cannot be combined with --display-name, --succeeds, --memory-dir, --no-memory-dir, or decisions flags on sessionpipe")
	}
	if !memoryPlatformSupported(platform) {
		return errors.New("memory setup is unsupported on this platform")
	}
	if !visited["memory-work"] || !visited["memory-work-id"] {
		return errors.New("memory setup requires --memory-work and --memory-work-id")
	}
	m := &config.Memory{Version: 1, WorkFile: o.memoryWork, WorkID: o.memoryID}
	if visited["memory-previous"] {
		p := o.memoryPrevious
		m.PreviousFile = &p
	}
	if m.Validate() != nil || !filepath.IsAbs(m.WorkFile) || (m.PreviousFile != nil && !filepath.IsAbs(*m.PreviousFile)) {
		return errors.New("memory flags require a valid ID and absolute nonempty resource paths")
	}
	// No resource read, home/shell expansion or WORK creation.
	o.memory = m
	return nil
}

// inheritInitMemory carries over the predecessor loop's loop.memory binding
// on init --succeeds unless explicit memory flags were given or --no-memory
// declined it. Paths and WORK IDs are never printed in diagnostics.
func inheritInitMemory(e env, o *initOptions, platform string) {
	if o.memory != nil || o.succeeds == "" || o.noMemory {
		return
	}
	pred, err := config.Load(o.succeeds)
	if err != nil || pred.Loop.Memory == nil {
		return
	}
	if !memoryPlatformSupported(platform) {
		e.errf("init: warning: loop %s's memory binding is not carried over on this platform", pred.Loop.Name)
		return
	}
	m := &config.Memory{
		Version:  pred.Loop.Memory.Version,
		WorkFile: pred.Loop.Memory.WorkFile,
		WorkID:   pred.Loop.Memory.WorkID,
	}
	if pred.Loop.Memory.PreviousFile != nil {
		p := *pred.Loop.Memory.PreviousFile
		m.PreviousFile = &p
	}
	if m.Validate() != nil || !filepath.IsAbs(m.WorkFile) || (m.PreviousFile != nil && !filepath.IsAbs(*m.PreviousFile)) {
		e.errf("init: warning: loop %s's memory binding is invalid and was not carried over", pred.Loop.Name)
		return
	}
	o.memory = m
	o.memoryInheritedFrom = pred.Loop.Name
}
func initMemoryPlan(o *initOptions, files map[string][]byte) error {
	if o.memory == nil {
		return nil
	}
	s, err := planInitCreation(o.memoryOriginal, files, o.withGoal)
	if err != nil || s.dir != o.directory {
		return snapshot.ErrCreation
	}
	o.creation = s
	if o.configureCreation != nil {
		o.configureCreation(s)
	}
	return nil
}
func writeSelectedInit(o initOptions, files map[string][]byte, spec *control.GoalSpec) (*control.Goal, error) {
	if o.memory == nil {
		return writeInit(o.directory, files, spec)
	}
	if o.creation == nil {
		return nil, snapshot.ErrCreation
	}
	return writeInitWithCreation(o.directory, files, spec, o.creation)
}

type initMemoryCommands struct {
	Inspect []string `json:"inspect"`
	Brief   []string `json:"brief"`
}
type initMemoryReport struct {
	Binding   string              `json:"binding"`
	Source    string              `json:"source,omitempty"`
	From      string              `json:"from,omitempty"`
	Coverage  string              `json:"coverage"`
	Execution string              `json:"execution"`
	Commands  *initMemoryCommands `json:"commands,omitempty"`
}

func memoryInitReport(o initOptions, platform string) initMemoryReport {
	r := initMemoryReport{Binding: "missing", Coverage: "incomplete", Execution: "not_checked"}
	if !memoryPlatformSupported(platform) {
		r.Execution = "unsupported"
	}
	if o.memory != nil {
		r.Binding = "declared"
		if o.memoryInheritedFrom != "" {
			r.Source = "inherited"
			r.From = o.memoryInheritedFrom
		}
		cfg := filepath.Join(o.directory, config.FileName)
		r.Commands = &initMemoryCommands{Inspect: []string{keepgoingExecutable(), "memory", "inspect", "-c", cfg}, Brief: []string{keepgoingExecutable(), "memory", "brief", "-c", cfg, "--private"}}
	}
	return r
}

const initMemoryPeriodicNotice = "Periodic memory checks are not installed or owned by this setup; any existing external schedule remains external pending reviewed cutover. Normal all-loop upgrade and recurring coverage remain incomplete."

func printInitMemory(w io.Writer, o initOptions) {
	r := memoryInitReport(o, runtime.GOOS)
	fmt.Fprintf(w, "Memory: binding %s; coverage %s; execution %s.\n", r.Binding, r.Coverage, r.Execution)
	if o.memoryInheritedFrom != "" {
		fmt.Fprintf(w, "Memory binding carried over from loop %s (replace with --memory-work and --memory-work-id, or decline with --no-memory).\n", o.memoryInheritedFrom)
	}
	if r.Commands != nil {
		for _, argv := range [][]string{r.Commands.Inspect, r.Commands.Brief} {
			parts := make([]string, len(argv))
			for i, arg := range argv {
				parts[i] = commandQuote(arg)
			}
			fmt.Fprintf(w, "  %s\n", strings.Join(parts, " "))
		}
	}
	fmt.Fprintln(w, initMemoryPeriodicNotice)
}
