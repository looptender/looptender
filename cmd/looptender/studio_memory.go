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
	"slices"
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
	studioMemoryRecordID  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	studioMemoryIndexLine = regexp.MustCompile(`^\s*[-*]\s+\[([^\]]+)\]\(([^)\s]+)\)\s*(?:[—–-]+\s*)?(.*)$`)
)

type studioMemoryError string

func (e studioMemoryError) Error() string { return string(e) }

type studioMemoryNote struct {
	id, path, title, kind, summary, body string
	at                                   time.Time
}

type studioMemoryProject struct {
	slug, name, dir string
	unread          bool
}

type studioMemoryLinks struct {
	projects               []studioMemoryProject
	linkUnread, loopUnread bool
}

type studioMemoryStoreOption struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type studioMemoryStoreDoc struct {
	Slug    string `json:"slug,omitempty"`
	Name    string `json:"name"`
	Records int    `json:"records"`
	Reach   string `json:"reach"`
}

type studioMemoryIndexDoc struct {
	SchemaVersion int                       `json:"schemaVersion"`
	ReadAt        time.Time                 `json:"readAt"`
	Store         studioMemoryStoreDoc      `json:"store"`
	Stores        []studioMemoryStoreOption `json:"stores,omitempty"`
	File          string                    `json:"file"`
	Entries       []studio.IndexEntry       `json:"entries"`
	Omitted       int                       `json:"omitted"`
	SharedRules   *studio.SharedRulesLink   `json:"sharedRules,omitempty"`
	Unread        []studioMemoryUnread      `json:"unread,omitempty"`
}

type studioMemoryStore struct {
	slug      string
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

	largeNotes, largeRecords, unreadFiles int
	fileLimit                             bool
}

type studioMemory struct {
	directory string
	now       func() time.Time
	mu        sync.Mutex
	at        time.Time
	studioMemoryLinks
	stores map[string]*studioMemoryStore
	err    error
}

func newStudioMemory(directory string, now func() time.Time) *studioMemory {
	if now == nil {
		now = time.Now
	}
	return &studioMemory{directory: directory, now: now, stores: map[string]*studioMemoryStore{}}
}

func (m *studioMemory) refresh() {
	if m.at.IsZero() || time.Since(m.at) >= studioCacheFor {
		m.studioMemoryLinks, m.err = readStudioMemoryLinks(m.directory)
		m.stores = map[string]*studioMemoryStore{}
		m.at = time.Now()
	}
}

func (m *studioMemory) links() (studioMemoryLinks, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refresh()
	return m.studioMemoryLinks, m.err
}

func (m *studioMemory) loadFor(project string) (*studioMemoryStore, []studioMemoryProject, error) {
	if project != "" && !studioMemoryRecordID.MatchString(project) {
		return nil, nil, errStudioMemoryNoStore
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refresh()
	if m.err != nil {
		return nil, nil, m.err
	}
	picked, err := m.pick(project)
	if err != nil {
		return nil, nil, err
	}
	if s, ok := m.stores[picked.slug]; ok {
		return s, m.projects, nil
	}
	s, err := readStudioMemoryDir(picked, m.now().UTC())
	if err != nil {
		return nil, nil, err
	}
	m.stores[picked.slug] = s
	return s, m.projects, nil
}

func studioMemorySlug(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	s := strings.TrimLeft(b.String(), "._-")
	if len(s) > 120 {
		s = s[:120]
	}
	if s == "" || !studioMemoryRecordID.MatchString(s) {
		return "project"
	}
	return s
}

func readStudioMemoryLinks(directory string) (studioMemoryLinks, error) {
	var links studioMemoryLinks
	dir, err := registryDirectory(directory)
	if err != nil {
		return links, errStudioMemoryUnread
	}
	f, err := registry.Load(dir)
	if err != nil {
		return links, errStudioMemoryUnread
	}
	named := map[string][]string{}
	for _, e := range f.Entries {
		ref, err := control.LoadMemoryDir(e.StateDir)
		if err != nil {
			links.linkUnread = true
			continue
		}
		if ref == nil {
			if _, ok := clientConfig(e); !ok {
				links.loopUnread = true
			}
			continue
		}
		named[filepath.Clean(ref.Path)] = memoryDirForbiddenRootsFor(e.StateDir, filepath.Dir(e.ConfigPath))
	}
	for p, roots := range named {
		name := studioMemoryName(p)
		present := observeMemoryDir(p, roots).State == control.MemoryDirPresent
		links.projects = append(links.projects, studioMemoryProject{slug: studioMemorySlug(name), name: name, dir: p, unread: !present})
	}
	sort.Slice(links.projects, func(i, j int) bool {
		a, b := links.projects[i], links.projects[j]
		if a.slug != b.slug {
			return a.slug < b.slug
		}
		return a.dir < b.dir
	})
	used := map[string]int{}
	for i := range links.projects {
		p := &links.projects[i]
		used[p.slug]++
		if n := used[p.slug]; n > 1 {
			suffix := "-" + studioMemoryItoa(n)
			p.slug += suffix
			p.name += suffix
		}
	}
	return links, nil
}

func (l studioMemoryLinks) pick(slug string) (studioMemoryProject, error) {
	i := 0
	if slug != "" {
		i = slices.IndexFunc(l.projects, func(p studioMemoryProject) bool { return p.slug == slug })
	}
	found := i >= 0 && i < len(l.projects)
	switch {
	case found && l.projects[i].unread, slug == "" && l.linkUnread, !found && (l.linkUnread || l.loopUnread):
		return studioMemoryProject{}, errStudioMemoryUnread
	case len(l.projects) == 0:
		return studioMemoryProject{}, errStudioMemoryNone
	case !found:
		return studioMemoryProject{}, errStudioMemoryNoStore
	}
	return l.projects[i], nil
}

func studioLoopMemoryProjectName(stateDir string) (string, bool) {
	ref, err := control.LoadMemoryDir(stateDir)
	if err != nil || ref == nil || strings.TrimSpace(ref.Path) == "" {
		return "", false
	}
	return studioMemoryName(filepath.Clean(ref.Path)), true
}

func studioMemoryItoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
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

func readStudioMemoryDir(p studioMemoryProject, now time.Time) (*studioMemoryStore, error) {
	files, err := acquireStudioMemory(p.dir)
	if err != nil {
		return nil, errStudioMemoryUnread
	}
	s := buildStudioMemory(p.dir, files, now)
	s.slug = p.slug
	s.name = p.name
	return s, nil
}

func buildStudioMemoryStore(dir string, files []cortexrecall.File, now time.Time) *studioMemoryStore {
	return buildStudioMemory(dir, studioMemoryFiles{searched: files}, now)
}

func buildStudioMemory(dir string, read studioMemoryFiles, now time.Time) *studioMemoryStore {
	s := &studioMemoryStore{slug: studioMemorySlug(studioMemoryName(dir)), name: studioMemoryName(dir), readAt: now, files: read.searched,
		largeNotes: read.largeNotes, largeRecords: len(read.largeRecords), unreadFiles: read.unread, fileLimit: read.fileLimit,
		notePaths: map[string]int{}, noteIDs: map[string]int{}, recordIDs: map[string]int{}, digests: map[string]string{}}
	var naturalIDs []string
	for _, f := range append(append([]cortexrecall.File(nil), read.searched...), read.largeRecords...) {
		sum := sha256.Sum256(f.Content)
		s.digests[f.Path] = "sha256:" + hex.EncodeToString(sum[:])
		if cortexrecords.HasRecordFence(f.Content) {
			s.recFiles = append(s.recFiles, cortexrecords.MarkdownFile{RelativePath: f.Path, Content: f.Content})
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
		} else if s.unreadFiles == 0 && !s.fileLimit {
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

func (s *studioMemoryStore) index(projects []studioMemoryProject) studioMemoryIndexDoc {
	stores := make([]studioMemoryStoreOption, 0, len(projects))
	for _, p := range projects {
		stores = append(stores, studioMemoryStoreOption{Slug: p.slug, Name: p.name})
	}
	out := studioMemoryIndexDoc{SchemaVersion: studioSchemaVersion, ReadAt: s.readAt, File: studioMemoryIndexFile, Entries: []studio.IndexEntry{},
		Store: studioMemoryStoreDoc{Slug: s.slug, Name: s.name, Records: s.recordCount(), Reach: "loopback"}, Stores: stores, Unread: s.unreadForIndex()}
	var content []byte
	for _, f := range s.files {
		if f.Path == studioMemoryIndexFile {
			content = f.Content
		}
	}
	shared, sharedOK := studioSharedRulesPaths()
	for _, line := range strings.Split(strings.ToValidUTF8(string(content), ""), "\n") {
		m := studioMemoryIndexLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		target, _, _ := strings.Cut(m[2], "#")
		if sharedOK && out.SharedRules == nil && shared.isRules(target) {
			text, _ := shared.mark(strings.TrimSpace(m[3]))
			out.SharedRules = &studio.SharedRulesLink{Title: strings.TrimSpace(m[1]), Line: text}
			continue
		}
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

func (s *studioMemoryStore) recall(q string) studioMemoryRecallDoc {
	q = studioMemoryQuery(q)
	out := studioMemoryRecallDoc{MemoryRecall: studio.MemoryRecall{SchemaVersion: studioSchemaVersion, Query: q, Results: []studio.RecallResult{}}, Unread: s.unreadForSearch()}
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
	if err := s.unreadError(nil); err != nil {
		return out, err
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

func (s *studioMemoryStore) decisions() studioMemoryDecisionsDoc {
	out := studioMemoryDecisionsDoc{MemoryDecisions: studio.MemoryDecisions{SchemaVersion: studioSchemaVersion, Items: []studio.DecisionItem{}}, Unread: s.unread()}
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
	r, err := s.recordDoc(id)
	if err != nil {
		return r, err
	}
	if shared, ok := studioSharedRulesPaths(); ok {
		var inClaim, inWords bool
		r.Claim, inClaim = shared.mark(r.Claim)
		r.Words, inWords = shared.mark(r.Words)
		r.SharedRules = inClaim || inWords
	}
	return r, nil
}

func (s *studioMemoryStore) recordDoc(id string) (studio.MemoryRecord, error) {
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
	return studio.MemoryRecord{}, s.unreadError(errStudioMemoryNoEntry)
}

func studioMemoryJSON(doc any, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}

func (m *studioMemory) MemoryIndex(ctx context.Context) (json.RawMessage, error) {
	return m.MemoryIndexFor(ctx, "")
}

func (m *studioMemory) MemoryIndexFor(_ context.Context, project string) (json.RawMessage, error) {
	s, projects, err := m.loadFor(project)
	if err != nil {
		return nil, err
	}
	return studioMemoryJSON(s.index(projects), nil)
}

func (m *studioMemory) MemoryRecall(ctx context.Context, q string) (json.RawMessage, error) {
	return m.MemoryRecallFor(ctx, "", q)
}

func (m *studioMemory) MemoryRecallFor(_ context.Context, project, q string) (json.RawMessage, error) {
	s, _, err := m.loadFor(project)
	if err != nil {
		return nil, err
	}
	return studioMemoryJSON(s.recall(q), nil)
}

func (m *studioMemory) MemoryDue(ctx context.Context) (json.RawMessage, error) {
	return m.MemoryDueFor(ctx, "")
}

func (m *studioMemory) MemoryDueFor(_ context.Context, project string) (json.RawMessage, error) {
	s, _, err := m.loadFor(project)
	if err != nil {
		return nil, err
	}
	return studioMemoryJSON(s.due())
}

func (m *studioMemory) MemoryDecisions(ctx context.Context) (json.RawMessage, error) {
	return m.MemoryDecisionsFor(ctx, "")
}

func (m *studioMemory) MemoryDecisionsFor(_ context.Context, project string) (json.RawMessage, error) {
	s, _, err := m.loadFor(project)
	if err != nil {
		return nil, err
	}
	return studioMemoryJSON(s.decisions(), nil)
}

func (m *studioMemory) MemoryRecord(ctx context.Context, id string) (json.RawMessage, error) {
	return m.MemoryRecordFor(ctx, "", id)
}

func (m *studioMemory) MemoryRecordFor(_ context.Context, project, id string) (json.RawMessage, error) {
	if !studioMemoryRecordID.MatchString(id) {
		return nil, errStudioMemoryNoEntry
	}
	s, _, err := m.loadFor(project)
	if err != nil {
		return nil, err
	}
	return studioMemoryJSON(s.record(id))
}

func studioMemoryProjectParam(query url.Values) string {
	if p := strings.TrimSpace(query.Get("project")); p != "" {
		return p
	}
	return strings.TrimSpace(query.Get("slug"))
}

func (m *studioMemory) serve(ctx context.Context, rest string, query url.Values) (json.RawMessage, bool, error) {
	tail, ok := strings.CutPrefix(rest, studioMemoryPrefix)
	if !ok {
		return nil, false, nil
	}
	project := studioMemoryProjectParam(query)
	var body json.RawMessage
	var err error
	switch {
	case tail == "index":
		body, err = m.MemoryIndexFor(ctx, project)
	case tail == "recall":
		body, err = m.MemoryRecallFor(ctx, project, query.Get("q"))
	case tail == "due":
		body, err = m.MemoryDueFor(ctx, project)
	case tail == "decisions":
		body, err = m.MemoryDecisionsFor(ctx, project)
	case tail == "shared":
		body, err = m.MemoryShared(ctx)
	case tail == "imports":
		body, err = m.MemoryImports(ctx, project)
	case strings.HasPrefix(tail, "record/"):
		body, err = m.MemoryRecordFor(ctx, project, strings.TrimPrefix(tail, "record/"))
	default:
		return nil, true, errStudioMemoryNoEntry
	}
	return body, true, err
}
