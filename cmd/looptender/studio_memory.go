package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender-studio/studio"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
	"github.com/looptender/looptender/internal/registry"
)

const (
	studioMemoryPrefix     = "api/v2/memory/"
	studioMemoryIndexFile  = "MEMORY.md"
	studioMemoryMaxQuery   = 200
	studioMemoryMaxIndex   = 200
	studioMemoryMaxResults = 20
	studioMemoryMaxDue     = 32
	studioMemoryMaxDecided = 20
	studioMemoryMaxTitle   = 80
	studioMemoryMaxClaim   = 4096
	studioMemoryKindNote   = "note"
)

var (
	studioMemoryRecordID         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	studioMemoryIndexLine        = regexp.MustCompile(`^\s*[-*]\s+\[([^\]]+)\]\(([^)\s]+)\)\s*(?:[—–-]+\s*)?(.*)$`)
	errStudioMemoryNone    error = studioMemoryError("No memory store is named.")
	errStudioMemoryMany    error = studioMemoryError("Loops name different memory stores.")
	errStudioMemoryUnread  error = studioMemoryError("The memory store cannot be read.")
	errStudioMemoryNoEntry error = studioMemoryError("No such record.")
)

type studioMemoryError string

func (e studioMemoryError) Error() string { return string(e) }

type studioMemoryNote struct {
	id, path, title, kind, summary, body string
	at                                   time.Time
}

type studioMemoryStore struct {
	name      string
	readAt    time.Time
	files     []cortexrecall.File
	notes     []studioMemoryNote
	notePaths map[string]int
	noteIDs   map[string]int
	records   []cortexrecords.EvaluatedRecord
	recordIDs map[string]int
	evalErr   error
	recFiles  []cortexrecords.MarkdownFile
	digests   map[string]string
}

type studioMemory struct {
	directory string
	now       func() time.Time
	mu        sync.Mutex
	at        time.Time
	store     *studioMemoryStore
	err       error
}

func newStudioMemory(directory string, now func() time.Time) *studioMemory {
	if now == nil {
		now = time.Now
	}
	return &studioMemory{directory: directory, now: now}
}

func (m *studioMemory) load() (*studioMemoryStore, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.at.IsZero() && time.Since(m.at) < studioCacheFor {
		return m.store, m.err
	}
	m.store, m.err = readStudioMemory(m.directory, m.now().UTC())
	m.at = time.Now()
	return m.store, m.err
}

func studioMemoryDir(directory string) (string, error) {
	dir, err := registryDirectory(directory)
	if err != nil {
		return "", errStudioMemoryUnread
	}
	f, err := registry.Load(dir)
	if err != nil {
		return "", errStudioMemoryUnread
	}
	named := map[string][]string{}
	for _, e := range f.Entries {
		cfg, ok := clientConfig(e)
		if !ok {
			continue
		}
		ref, err := control.LoadMemoryDir(cfg.Loop.StateDir)
		if err != nil || ref == nil {
			continue
		}
		named[filepath.Clean(ref.Path)] = memoryDirForbiddenRoots(cfg)
	}
	switch len(named) {
	case 0:
		return "", errStudioMemoryNone
	case 1:
	default:
		return "", errStudioMemoryMany
	}
	for p, roots := range named {
		if observeMemoryDir(p, roots).State != control.MemoryDirPresent {
			return "", errStudioMemoryUnread
		}
		return p, nil
	}
	return "", errStudioMemoryNone
}

func studioMemoryName(dir string) string {
	base := filepath.Base(dir)
	if strings.EqualFold(base, "memory") {
		if parent := filepath.Base(filepath.Dir(dir)); parent != "" && parent != "." && parent != string(filepath.Separator) {
			return parent
		}
	}
	return base
}

func studioNoteID(rel string) string {
	id := strings.ReplaceAll(strings.TrimSuffix(rel, path.Ext(rel)), "/", ".")
	if !studioMemoryRecordID.MatchString(id) {
		return ""
	}
	return id
}

func readStudioMemory(directory string, now time.Time) (*studioMemoryStore, error) {
	dir, err := studioMemoryDir(directory)
	if err != nil {
		return nil, err
	}
	files, _, err := acquireCortexRecall(dir)
	if err != nil {
		return nil, errStudioMemoryUnread
	}
	return buildStudioMemoryStore(dir, files, now), nil
}

func buildStudioMemoryStore(dir string, files []cortexrecall.File, now time.Time) *studioMemoryStore {
	s := &studioMemoryStore{name: studioMemoryName(dir), readAt: now, files: files,
		notePaths: map[string]int{}, noteIDs: map[string]int{}, recordIDs: map[string]int{}, digests: map[string]string{}}
	var naturalIDs []string
	for _, f := range files {
		sum := sha256.Sum256(f.Content)
		s.digests[f.Path] = "sha256:" + hex.EncodeToString(sum[:])
		if cortexrecords.HasRecordFence(f.Content) {
			if len(s.recFiles) < cortexrecords.MaxFiles {
				s.recFiles = append(s.recFiles, cortexrecords.MarkdownFile{RelativePath: f.Path, Content: f.Content})
			}
			continue
		}
		if f.Path == studioMemoryIndexFile {
			continue
		}
		id := studioNoteID(f.Path)
		if id == "" {
			continue
		}
		s.notes = append(s.notes, readStudioNote(dir, f, id))
		naturalIDs = append(naturalIDs, id)
	}
	if len(s.recFiles) > 0 {
		result, err := cortexrecords.Evaluate(s.recFiles)
		if err != nil {
			s.evalErr = err
		} else {
			s.records = result.Records
			for i, r := range s.records {
				s.recordIDs[r.ID] = i
			}
		}
	}
	s.assignNoteIDs(naturalIDs)
	return s
}

func readStudioNote(dir string, f cortexrecall.File, id string) studioMemoryNote {
	fm, body := cortexrecall.ParseFrontMatter(f.Content)
	n := studioMemoryNote{id: id, path: f.Path, title: fm.Name, kind: fm.Type, summary: fm.Description, body: strings.TrimSpace(body)}
	if n.title == "" {
		n.title = strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path))
	}
	if n.kind == "" {
		n.kind = studioMemoryKindNote
	}
	if n.summary == "" {
		n.summary = studioFirstLine(n.body)
	}
	if info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(f.Path))); err == nil {
		n.at = info.ModTime().UTC().Truncate(time.Second)
	}
	return n
}

func (s *studioMemoryStore) assignNoteIDs(naturalIDs []string) {
	taken := func(id string) bool {
		_, record := s.recordIDs[id]
		_, note := s.noteIDs[id]
		return record || note
	}
	pending := []int{}
	for i, id := range naturalIDs {
		if taken(id) {
			pending = append(pending, i)
			continue
		}
		s.noteIDs[id] = i
	}
	for _, i := range pending {
		s.notes[i].id = ""
		for n := 2; n <= len(naturalIDs)+len(s.records)+1; n++ {
			id := fmt.Sprintf("%s-%d", naturalIDs[i], n)
			if studioMemoryRecordID.MatchString(id) && !taken(id) {
				s.notes[i].id = id
				s.noteIDs[id] = i
				break
			}
		}
	}
	kept := s.notes[:0]
	s.noteIDs = map[string]int{}
	for _, n := range s.notes {
		if n.id == "" {
			continue
		}
		s.noteIDs[n.id] = len(kept)
		s.notePaths[n.path] = len(kept)
		kept = append(kept, n)
	}
	s.notes = kept
}

func studioFirstLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(line, "#>*- "))
		if line != "" {
			return studioClip(line, studioMemoryMaxClaim)
		}
	}
	return ""
}

func studioClip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func studioRecordTitle(claim string) string {
	claim = strings.TrimSpace(claim)
	if utf8.RuneCountInString(claim) <= studioMemoryMaxTitle {
		return claim
	}
	runes := []rune(claim)
	return strings.TrimSpace(string(runes[:studioMemoryMaxTitle-1])) + "…"
}

func studioRecordKind(k cortexrecords.RecordKind) string {
	if k == cortexrecords.KindPersonDecision {
		return "decision"
	}
	return string(k)
}

func studioRecordStatus(r cortexrecords.EvaluatedRecord) string {
	if r.Status == cortexrecords.StatusSuperseded || r.PresentationState == cortexrecords.PresentAssertedSuperseded {
		return "superseded"
	}
	return "current"
}

func (s *studioMemoryStore) ref(id string) (studio.RecordRef, bool) {
	if i, ok := s.recordIDs[id]; ok {
		return studio.RecordRef{ID: id, Title: studioRecordTitle(s.records[i].Claim)}, true
	}
	if i, ok := s.noteIDs[id]; ok {
		return studio.RecordRef{ID: id, Title: s.notes[i].title, Summary: s.notes[i].summary}, true
	}
	return studio.RecordRef{}, false
}

func (s *studioMemoryStore) refs(ids []string) []studio.RecordRef {
	out := []studio.RecordRef{}
	for _, id := range ids {
		if r, ok := s.ref(id); ok {
			out = append(out, r)
		}
	}
	return out
}

func (s *studioMemoryStore) recordCount() int {
	return len(s.notes) + len(s.records)
}

func (s *studioMemoryStore) index() studio.MemoryIndex {
	out := studio.MemoryIndex{SchemaVersion: studioSchemaVersion, ReadAt: s.readAt, File: studioMemoryIndexFile, Entries: []studio.IndexEntry{},
		Store: studio.MemoryStore{Name: s.name, Records: s.recordCount(), Reach: "loopback"}}
	var content []byte
	for _, f := range s.files {
		if f.Path == studioMemoryIndexFile {
			content = f.Content
		}
	}
	for _, line := range strings.Split(strings.ToValidUTF8(string(content), ""), "\n") {
		m := studioMemoryIndexLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		target, _, _ := strings.Cut(m[2], "#")
		if target == "" || path.IsAbs(target) || strings.Contains(target, "\\") {
			continue
		}
		target = path.Clean(target)
		i, ok := s.notePaths[target]
		if !ok {
			continue
		}
		if len(out.Entries) == studioMemoryMaxIndex {
			out.Omitted++
			continue
		}
		out.Entries = append(out.Entries, studio.IndexEntry{ID: s.notes[i].id, Title: strings.TrimSpace(m[1]), Line: strings.TrimSpace(m[3])})
	}
	return out
}

func studioMemoryQuery(q string) string {
	return studioClip(strings.TrimSpace(strings.ToValidUTF8(q, "")), studioMemoryMaxQuery)
}

func (s *studioMemoryStore) recall(q string) studio.MemoryRecall {
	q = studioMemoryQuery(q)
	out := studio.MemoryRecall{SchemaVersion: studioSchemaVersion, Query: q, Results: []studio.RecallResult{}}
	if q == "" {
		return out
	}
	byFile := map[string][]int{}
	for i, r := range s.records {
		byFile[r.RelativePath] = append(byFile[r.RelativePath], i)
	}
	add := func(r studio.RecallResult) {
		if len(out.Results) == studioMemoryMaxResults {
			out.Omitted++
			return
		}
		out.Results = append(out.Results, r)
	}
	for _, p := range cortexrecall.Rank(s.files, q) {
		for _, i := range byFile[p] {
			r := s.records[i]
			add(studio.RecallResult{ID: r.ID, Title: studioRecordTitle(r.Claim), Kind: studioRecordKind(r.Kind), Status: studioRecordStatus(r),
				Summary: studioClip(r.Claim, studioMemoryMaxClaim), File: r.RelativePath, RecordedAt: r.ObservedAt.UTC()})
		}
		if i, ok := s.notePaths[p]; ok {
			n := s.notes[i]
			add(studio.RecallResult{ID: n.id, Title: n.title, Kind: n.kind, Status: "current", Summary: n.summary, File: n.path, RecordedAt: n.at})
		}
	}
	return out
}

func studioDueTrigger(f *cortexrecords.FireOn) string {
	switch {
	case f == nil:
		return ""
	case f.Wake:
		return "at the next wake"
	case len(f.Paths) > 0:
		return "when " + f.Paths[0] + " changes"
	case len(f.Commands) > 0:
		return "when " + f.Commands[0] + " runs"
	}
	return ""
}

func (s *studioMemoryStore) due() (studio.MemoryDue, error) {
	out := studio.MemoryDue{SchemaVersion: studioSchemaVersion, ReadAt: s.readAt, Items: []studio.DueItem{}}
	if s.evalErr != nil {
		return out, errStudioMemoryUnread
	}
	if len(s.recFiles) == 0 {
		return out, nil
	}
	due, err := cortexrecords.Due(s.recFiles, cortexrecords.DueRequest{Wake: true, Now: s.readAt})
	if err != nil {
		return out, errStudioMemoryUnread
	}
	add := func(r cortexrecords.EvaluatedRecord, state string) {
		if len(out.Items) == studioMemoryMaxDue {
			out.Omitted++
			return
		}
		out.Items = append(out.Items, studio.DueItem{ID: r.ID, Title: studioRecordTitle(r.Claim), State: state,
			Label: strings.ReplaceAll(string(r.Kind), "_", " "), Trigger: studioDueTrigger(r.FireOn), Actions: []string{"resolve", "defer"}})
	}
	fired := map[string]bool{}
	for _, it := range due.Items {
		fired[it.ID] = true
		if i, ok := s.recordIDs[it.ID]; ok {
			add(s.records[i], "due")
		}
	}
	for _, r := range s.records {
		if r.FireOn != nil && !fired[r.ID] && cortexrecords.IsOpenObligation(r) {
			add(r, "upcoming")
		}
	}
	return out, nil
}

func (s *studioMemoryStore) decisions() studio.MemoryDecisions {
	out := studio.MemoryDecisions{SchemaVersion: studioSchemaVersion, Items: []studio.DecisionItem{}}
	var picked []cortexrecords.EvaluatedRecord
	for _, r := range s.records {
		if r.Kind == cortexrecords.KindPersonDecision && studioRecordStatus(r) == "current" {
			picked = append(picked, r)
		}
	}
	sort.SliceStable(picked, func(i, j int) bool { return picked[i].ObservedAt.After(picked[j].ObservedAt) })
	for _, r := range picked {
		if len(out.Items) == studioMemoryMaxDecided {
			out.Omitted++
			continue
		}
		out.Items = append(out.Items, studio.DecisionItem{ID: r.ID, Title: studioRecordTitle(r.Claim), DecidedAt: r.ObservedAt.UTC()})
	}
	return out
}

func (s *studioMemoryStore) record(id string) (studio.MemoryRecord, error) {
	if i, ok := s.recordIDs[id]; ok {
		r := s.records[i]
		source := r.Provenance.SourceRef
		if source == "" {
			source = string(r.Provenance.Kind)
		}
		return studio.MemoryRecord{SchemaVersion: studioSchemaVersion, ID: r.ID, Kind: studioRecordKind(r.Kind), Status: studioRecordStatus(r),
			Title: studioRecordTitle(r.Claim), Claim: studioClip(r.Claim, studioMemoryMaxClaim), Words: r.Provenance.VerbatimStatement,
			Provenance: studio.Provenance{Source: source, RecordedAt: r.ObservedAt.UTC(), By: r.Provenance.RecordedBy, File: r.RelativePath, Digest: s.digests[r.RelativePath]},
			Supersedes: s.refs(r.Supersedes), SupersededBy: s.refs(r.AssertedSupersededBy), Related: s.refs(r.ConflictPeers)}, nil
	}
	if i, ok := s.noteIDs[id]; ok {
		n := s.notes[i]
		claim := n.body
		if claim == "" {
			claim = n.summary
		}
		return studio.MemoryRecord{SchemaVersion: studioSchemaVersion, ID: n.id, Kind: n.kind, Status: "current", Title: n.title,
			Claim:      studioClip(claim, studioMemoryMaxClaim),
			Provenance: studio.Provenance{Source: "memory note", RecordedAt: n.at, File: n.path, Digest: s.digests[n.path]},
			Supersedes: []studio.RecordRef{}, SupersededBy: []studio.RecordRef{}, Related: []studio.RecordRef{}}, nil
	}
	return studio.MemoryRecord{}, errStudioMemoryNoEntry
}

func studioMemoryJSON(doc any, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}

func (m *studioMemory) MemoryIndex(context.Context) (json.RawMessage, error) {
	s, err := m.load()
	if err != nil {
		return nil, err
	}
	return studioMemoryJSON(s.index(), nil)
}

func (m *studioMemory) MemoryRecall(_ context.Context, q string) (json.RawMessage, error) {
	s, err := m.load()
	if err != nil {
		return nil, err
	}
	return studioMemoryJSON(s.recall(q), nil)
}

func (m *studioMemory) MemoryDue(context.Context) (json.RawMessage, error) {
	s, err := m.load()
	if err != nil {
		return nil, err
	}
	return studioMemoryJSON(s.due())
}

func (m *studioMemory) MemoryDecisions(context.Context) (json.RawMessage, error) {
	s, err := m.load()
	if err != nil {
		return nil, err
	}
	return studioMemoryJSON(s.decisions(), nil)
}

func (m *studioMemory) MemoryRecord(_ context.Context, id string) (json.RawMessage, error) {
	if !studioMemoryRecordID.MatchString(id) {
		return nil, errStudioMemoryNoEntry
	}
	s, err := m.load()
	if err != nil {
		return nil, err
	}
	return studioMemoryJSON(s.record(id))
}

func (m *studioMemory) serve(ctx context.Context, rest string, query url.Values) (json.RawMessage, bool, error) {
	tail, ok := strings.CutPrefix(rest, studioMemoryPrefix)
	if !ok {
		return nil, false, nil
	}
	var body json.RawMessage
	var err error
	switch {
	case tail == "index":
		body, err = m.MemoryIndex(ctx)
	case tail == "recall":
		body, err = m.MemoryRecall(ctx, query.Get("q"))
	case tail == "due":
		body, err = m.MemoryDue(ctx)
	case tail == "decisions":
		body, err = m.MemoryDecisions(ctx)
	case strings.HasPrefix(tail, "record/"):
		body, err = m.MemoryRecord(ctx, strings.TrimPrefix(tail, "record/"))
	default:
		return nil, true, errStudioMemoryNoEntry
	}
	return body, true, err
}
