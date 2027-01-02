package cortexplacement

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/cortexindex"
	"github.com/looptender/looptender/internal/cortexlesson"
	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
	"github.com/looptender/looptender/internal/cortexusage"
)

const (
	Version         = 1
	DefaultBudget   = 60
	PromoteDays     = 30
	PromoteSessions = 5
	DemoteDays      = 60
	DemoteSessions  = 50

	KindPromote = "promote"
	KindDemote  = "demote"
	KindSwap    = "swap"

	ReasonUsageLogOff     = "usage_log_off"
	ReasonLogEmpty        = "usage_log_empty"
	ReasonLogTooShort     = "log_shorter_than_window"
	ReasonRecordingGap    = "recording_changed_in_window"
	ReasonTooFewSessions  = "too_few_sessions"
	ReasonUnreadLogLines  = "unread_log_lines"
	ReasonScanIncomplete  = "memory_scan_incomplete"
	ReasonOverBudget      = "over_budget_without_demotion"
	ReasonInIndexNote     = "listed_in_an_index_note"
	ReasonIndexNote       = "index_note"
	ReasonOpened          = "opened_in_window"
	ReasonChanged         = "changed_in_window"
	ReasonLineShape       = "line_is_not_one_note"
	ReasonSuperseded      = "superseded"
	ReasonNotFound        = "search_does_not_reach_it"
	ReasonNoDescription   = "no_description"
	ReasonControlRecord   = "control_record"
	ReasonRecordsUnread   = "records_unread"
	ReasonNamedMiss       = "named_in_an_observation"
	ReasonUnmarked        = "not_marked_reference_or_fact"
	ReasonRuleWords       = "rule_hold_or_decision_words"
	ReasonProtectedRecord = "rule_or_decision_record"
	ReasonLeftOut         = "left_out_on_purpose"
	ReasonLeftOutRule     = "left_out_rule"
)

var Limits = []string{
	"The log holds only what the installed hook saw: a note read through another host, a shell command or another copy counts as not opened.",
	"An index line can do its work without its note being opened; the log cannot show that.",
	"An open shows that a session read a note, not that the session was task work or that the note helped.",
	"The log does not say when an index line was added, only the note's own date is checked.",
	"A correction counts as a miss only when an observation record in this memory names the note; other corrections are not seen.",
	"Rules, holds and decisions are recognised by note type, record kind and English words; read a note before removing its line.",
}

type Input struct {
	Index         []byte
	Files         []cortexrecall.File
	Acquisition   cortexrecall.Acquisition
	Modified      map[string]time.Time
	Probes        map[string][]byte
	Records       []cortexrecords.EvaluatedRecord
	RecordsUnread bool
	Supersession  []cortexindex.Supersession
	Recording     bool
	RecordingFrom time.Time
	Events        []cortexusage.Event
	UnreadLines   int
	Now           time.Time
	Budget        int
}

type Change struct {
	Path     string   `json:"path,omitempty"`
	Line     int      `json:"line,omitempty"`
	Text     string   `json:"text,omitempty"`
	Evidence []string `json:"evidence"`
	MarkKey  string   `json:"frontMatterKey,omitempty"`
}

type Proposal struct {
	Kind      string            `json:"kind"`
	Add       *Change           `json:"add,omitempty"`
	Remove    *Change           `json:"remove,omitempty"`
	SizeAfter *cortexindex.Size `json:"indexSizeAfter,omitempty"`
}

type Report struct {
	Version            int               `json:"version"`
	RuntimeAuthority   string            `json:"runtimeAuthority"`
	Recording          bool              `json:"recording"`
	RecordingFrom      *time.Time        `json:"recordingFrom,omitempty"`
	FirstEvent         *time.Time        `json:"firstEvent,omitempty"`
	Sessions           int               `json:"sessions"`
	UnreadLines        int               `json:"unreadLogLines"`
	Size               cortexindex.Size  `json:"indexSize"`
	SizeAfterAdditions *cortexindex.Size `json:"indexSizeAfterAdditions,omitempty"`
	Budget             int               `json:"budget"`
	NoPromotions       []string          `json:"noPromotionsBecause"`
	NoDemotions        []string          `json:"noDemotionsBecause"`
	WindowStart        *time.Time        `json:"demotionWindowStart,omitempty"`
	Kept               map[string]int    `json:"keptLines"`
	NotPromoted        map[string]int    `json:"notPromoted"`
	Proposals          []Proposal        `json:"proposals"`
	Limits             []string          `json:"limits"`
}

type noteUse struct {
	sessions map[string]bool
	opens    int
	returned int
	lastOpen time.Time
}

type demotion struct {
	change Change
	use    noteUse
}

type promotion struct {
	change   Change
	sessions int
}

type planner struct {
	in         Input
	files      map[string]cortexrecall.File
	records    map[string][]cortexrecords.EvaluatedRecord
	superseded map[string]bool
	leftOut    map[string]cortexindex.LeftOut
	events     []cortexusage.Event
	report     Report
}

func Propose(in Input) Report {
	if in.Budget <= 0 {
		in.Budget = DefaultBudget
	}
	p := newPlanner(in)
	shapes := cortexindex.LineShapes(in.Index)
	p.report.Size = cortexindex.MeasureSize(in.Index)
	blocked := p.blocked()
	if len(blocked) > 0 {
		p.report.NoPromotions, p.report.NoDemotions = blocked, blocked
		return p.report
	}
	targets := cortexindex.IndexTargets(in.Index, p.indexFiles())
	promotions := p.promotions(targets)
	var demotions []demotion
	start, short := p.demotionWindow()
	if len(short) > 0 {
		p.report.NoDemotions = short
	} else {
		p.report.WindowStart = &start
		demotions = p.demotions(targets, shapes, start)
	}
	p.assemble(promotions, demotions)
	return p.report
}

func newPlanner(in Input) *planner {
	p := &planner{
		in:      in,
		files:   map[string]cortexrecall.File{},
		records: map[string][]cortexrecords.EvaluatedRecord{},
		leftOut: map[string]cortexindex.LeftOut{},
		report: Report{
			Version: Version, RuntimeAuthority: cortexindex.RuntimeAuthority, Recording: in.Recording, UnreadLines: in.UnreadLines, Budget: in.Budget,
			NoPromotions: []string{}, NoDemotions: []string{}, Kept: map[string]int{}, NotPromoted: map[string]int{}, Proposals: []Proposal{}, Limits: Limits,
		},
	}
	for _, f := range in.Files {
		p.files[f.Path] = f
	}
	for _, r := range in.Records {
		p.records[r.RelativePath] = append(p.records[r.RelativePath], r)
	}
	p.superseded = cortexindex.Superseded(p.indexFiles(), in.Supersession)
	for _, m := range LeftOut(p.indexFiles(), in.Records, in.RecordsUnread, in.Supersession) {
		p.leftOut[m.Path] = m
	}
	for _, ev := range in.Events {
		if !ev.At.After(in.Now) {
			p.events = append(p.events, ev)
		}
	}
	sort.SliceStable(p.events, func(i, j int) bool { return p.events[i].At.Before(p.events[j].At) })
	if in.Recording {
		from := in.RecordingFrom.UTC()
		p.report.RecordingFrom = &from
	}
	if len(p.events) > 0 {
		first := p.events[0].At.UTC()
		p.report.FirstEvent = &first
	}
	p.report.Sessions = len(p.memorySessions())
	return p
}

func (p *planner) indexFiles() []cortexindex.File {
	out := make([]cortexindex.File, 0, len(p.in.Files))
	for _, f := range p.in.Files {
		out = append(out, cortexindex.File{Path: f.Path, Content: f.Content})
	}
	return out
}

func (p *planner) blocked() []string {
	var out []string
	if !p.in.Recording {
		out = append(out, ReasonUsageLogOff)
	} else if len(p.events) == 0 {
		out = append(out, ReasonLogEmpty)
	}
	if p.in.Acquisition.Incomplete != "" || p.in.Acquisition.Skipped > 0 {
		out = append(out, ReasonScanIncomplete)
	}
	return out
}

type sessionSpan struct{ first, last time.Time }

func (p *planner) memorySessions() []sessionSpan {
	spans := map[string]*sessionSpan{}
	for _, ev := range p.events {
		if ev.Session == "" || ev.Kind == cortexusage.KindHistoryRead {
			continue
		}
		s := spans[ev.Session]
		if s == nil {
			s = &sessionSpan{first: ev.At}
			spans[ev.Session] = s
		}
		s.last = ev.At
	}
	out := make([]sessionSpan, 0, len(spans))
	for _, s := range spans {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].last.Equal(out[j].last) {
			return out[i].last.After(out[j].last)
		}
		return out[i].first.After(out[j].first)
	})
	return out
}

func (p *planner) demotionWindow() (time.Time, []string) {
	start := p.in.Now.Add(-DemoteDays * 24 * time.Hour)
	var short []string
	if p.events[0].At.After(start) {
		short = append(short, ReasonLogTooShort)
	}
	sessions := p.memorySessions()
	if len(sessions) < DemoteSessions {
		short = append(short, ReasonTooFewSessions)
	} else {
		for _, s := range sessions[:DemoteSessions] {
			if s.first.Before(start) {
				start = s.first
			}
		}
	}
	if p.in.RecordingFrom.After(start) {
		short = append(short, ReasonRecordingGap)
	}
	if p.in.UnreadLines > 0 {
		short = append(short, ReasonUnreadLogLines)
	}
	if p.in.RecordsUnread {
		short = append(short, ReasonRecordsUnread)
	}
	return start.UTC(), short
}

func (p *planner) useSince(start time.Time) map[string]*noteUse {
	out := map[string]*noteUse{}
	get := func(id string) *noteUse {
		u := out[id]
		if u == nil {
			u = &noteUse{sessions: map[string]bool{}}
			out[id] = u
		}
		return u
	}
	for _, ev := range p.events {
		inWindow := !ev.At.Before(start)
		for _, id := range ev.IDs {
			switch ev.Kind {
			case cortexusage.KindOpen:
				u := get(id)
				u.lastOpen = ev.At
				if inWindow {
					u.opens++
					if ev.Session != "" {
						u.sessions[ev.Session] = true
					}
				}
			case cortexusage.KindRecall:
				if inWindow {
					get(id).returned++
				}
			}
		}
	}
	return out
}

func (p *planner) promotions(targets []cortexindex.Target) []promotion {
	indexed := map[string]bool{cortexindex.IndexName: true}
	for _, t := range targets {
		indexed[t.Path] = true
	}
	listed := cortexindex.ListedInIndexNotes(p.in.Index, p.indexFiles())
	use := p.useSince(p.in.Now.Add(-PromoteDays * 24 * time.Hour))
	var out []promotion
	for _, f := range p.in.Files {
		if indexed[f.Path] {
			continue
		}
		sessions := 0
		var evidence []string
		if u := use[f.Path]; u != nil && len(u.sessions) >= PromoteSessions {
			sessions = len(u.sessions)
			evidence = append(evidence, fmt.Sprintf("opened in %d distinct sessions in the last %d days (%d opens; the rule asks for %d sessions)", sessions, PromoteDays, u.opens, PromoteSessions))
		}
		if p.projectWideDecision(f.Path) {
			evidence = append(evidence, "holds an active person decision whose appliesTo covers the whole project")
		}
		if len(evidence) == 0 {
			continue
		}
		if listed[f.Path] != "" {
			p.report.NotPromoted[ReasonInIndexNote]++
			continue
		}
		line, reason := p.promotable(f)
		if reason == "" {
			var found string
			if found, reason = p.reachable(f, line.words, p.in.Files); reason == "" {
				reason = p.markedOut(f.Path)
			}
			if reason == "" {
				if m := p.leftOut[f.Path]; m.Problem != "" {
					evidence = append(evidence, "its "+cortexindex.LeftOutKey+" value counts as not marked: "+m.Problem)
				}
				out = append(out, promotion{Change{Path: f.Path, Text: line.text, Evidence: append(evidence, found)}, sessions})
				continue
			}
		}
		p.report.NotPromoted[reason]++
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].sessions != out[j].sessions {
			return out[i].sessions > out[j].sessions
		}
		return out[i].change.Path < out[j].change.Path
	})
	return out
}

func (p *planner) markedOut(path string) string {
	m, ok := p.leftOut[path]
	switch {
	case !ok || m.Problem != "":
		return ""
	case m.Rule != "":
		return ReasonLeftOutRule
	}
	return ReasonLeftOut
}

type newLine struct{ text, words string }

func (p *planner) promotable(f cortexrecall.File) (newLine, string) {
	if p.superseded[f.Path] {
		return newLine{}, ReasonSuperseded
	}
	if p.in.RecordsUnread && hasRecordBlock(f) {
		return newLine{}, ReasonRecordsUnread
	}
	for _, r := range p.records[f.Path] {
		if r.Kind == cortexrecords.KindControlNote || r.Kind == cortexrecords.KindCoordinatorIdentity || r.Provenance.Kind == cortexrecords.ProvenanceControlReference {
			return newLine{}, ReasonControlRecord
		}
	}
	text, ok := cortexindex.ProposedLine(cortexindex.File{Path: f.Path, Content: f.Content})
	if !ok {
		return newLine{}, ReasonNoDescription
	}
	fm, _ := cortexrecall.ParseFrontMatter(f.Content)
	return newLine{text: text, words: fm.Description}, ""
}

func (p *planner) projectWideDecision(path string) bool {
	for _, r := range p.records[path] {
		if r.Kind == cortexrecords.KindPersonDecision && r.Status == cortexrecords.StatusActive && len(r.AssertedSupersededBy) == 0 && cortexlesson.ProjectWide(r.AppliesTo) {
			return true
		}
	}
	return false
}

func (p *planner) demotions(targets []cortexindex.Target, shapes map[int]cortexindex.LineShape, start time.Time) []demotion {
	linesOf := map[string]int{}
	for _, t := range targets {
		linesOf[t.Path]++
	}
	use := p.useSince(start)
	listing := cortexindex.ListingIndexNotes(p.in.Index, p.indexFiles())
	var out []demotion
	for _, t := range targets {
		f, ok := p.files[t.Path]
		if !ok || t.Path == cortexindex.IndexName {
			continue
		}
		if listing[t.Path] {
			p.report.Kept[ReasonIndexNote]++
			continue
		}
		shape := shapes[t.Line]
		u := noteUse{}
		if found := use[t.Path]; found != nil {
			u = *found
		}
		reason := p.kept(f, t, shape, linesOf[t.Path], u, start)
		found := ""
		if reason == "" {
			found, reason = p.reachable(f, shape.Words, p.filesWithoutLine(t.Line))
		}
		if reason != "" {
			p.report.Kept[reason]++
			continue
		}
		last := "no open of it is in the log"
		if !u.lastOpen.IsZero() {
			last = "last opened " + u.lastOpen.UTC().Format("2006-01-02")
		}
		evidence := []string{
			fmt.Sprintf("not opened since %s, which covers the last %d days and the last %d sessions; %s", start.Format("2006-01-02"), DemoteDays, DemoteSessions, last),
			fmt.Sprintf("returned by recall %d times in that window", u.returned),
			"no observation record in this memory names it",
			found,
		}
		change := Change{Path: t.Path, Line: t.Line, Text: t.Text, Evidence: evidence}
		if p.markedOut(t.Path) == "" {
			change.MarkKey = cortexindex.LeftOutKey
		} else {
			change.Evidence = append(change.Evidence, "its front matter already has "+cortexindex.LeftOutKey)
		}
		out = append(out, demotion{change, u})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if !a.use.lastOpen.Equal(b.use.lastOpen) {
			return a.use.lastOpen.Before(b.use.lastOpen)
		}
		if a.use.returned != b.use.returned {
			return a.use.returned < b.use.returned
		}
		return a.change.Path < b.change.Path
	})
	return out
}

func (p *planner) kept(f cortexrecall.File, t cortexindex.Target, shape cortexindex.LineShape, lines int, u noteUse, start time.Time) string {
	if reason := p.protected(f, t.Text); reason != "" {
		return reason
	}
	modified := p.in.Modified[f.Path]
	switch {
	case p.superseded[f.Path]:
		return ReasonSuperseded
	case shape.Links != 1 || !shape.SingleItem || lines != 1:
		return ReasonLineShape
	case u.opens > 0:
		return ReasonOpened
	case modified.IsZero() || modified.After(start) || cortexindex.NoteDate(f.Content).After(start):
		return ReasonChanged
	}
	return ""
}

func (p *planner) filesWithoutLine(line int) []cortexrecall.File {
	index := editIndex(p.in.Index, []Proposal{{Remove: &Change{Line: line}}})
	out := make([]cortexrecall.File, 0, len(p.in.Files))
	for _, f := range p.in.Files {
		if f.Path == cortexindex.IndexName {
			f.Content = index
		}
		out = append(out, f)
	}
	return out
}

func (p *planner) reachable(f cortexrecall.File, words string, files []cortexrecall.File) (string, string) {
	if raw, ok := p.in.Probes[f.Path]; ok {
		if !p.savedProbePasses(f, raw, files) {
			return "", ReasonNotFound
		}
		return "its saved search probe still passes", ""
	}
	for i, path := range cortexrecall.Rank(files, words) {
		if i == cortexlesson.DefaultTopK {
			break
		}
		if path == f.Path {
			return fmt.Sprintf("no saved probe; a search for the index line's own words ranks it %d", i+1), ""
		}
	}
	return "", ReasonNotFound
}

func (p *planner) savedProbePasses(f cortexrecall.File, raw []byte, files []cortexrecall.File) bool {
	probes, err := cortexlesson.ParseProbes(raw)
	if err != nil {
		return false
	}
	others := make([]cortexrecall.File, 0, len(files))
	for _, o := range files {
		if o.Path != f.Path {
			others = append(others, o)
		}
	}
	res, err := cortexlesson.Probe(others, p.in.Acquisition, cortexlesson.Candidate{Name: strings.TrimSuffix(f.Path, ".md"), Content: f.Content}, probes)
	if err != nil {
		return false
	}
	for _, code := range res.Failed {
		if code != cortexlesson.CodeAppliesTooBroad {
			return false
		}
	}
	return true
}

func (p *planner) assemble(promotions []promotion, demotions []demotion) {
	room := p.in.Budget - p.report.Size.Lines
	next := 0
	for i := range promotions {
		add := &promotions[i].change
		switch {
		case room > 0:
			room--
			p.report.Proposals = append(p.report.Proposals, Proposal{Kind: KindPromote, Add: add})
		case next < len(demotions):
			p.report.Proposals = append(p.report.Proposals, Proposal{Kind: KindSwap, Add: add, Remove: &demotions[next].change})
			next++
		default:
			p.report.NotPromoted[ReasonOverBudget]++
		}
	}
	for ; next < len(demotions); next++ {
		p.report.Proposals = append(p.report.Proposals, Proposal{Kind: KindDemote, Remove: &demotions[next].change})
	}
	p.measureProposals()
}

func (p *planner) measureProposals() {
	var growing []Proposal
	additions := 0
	for i := range p.report.Proposals {
		pr := &p.report.Proposals[i]
		after := cortexindex.MeasureSize(editIndex(p.in.Index, []Proposal{*pr}))
		pr.SizeAfter = &after
		if pr.Add == nil {
			continue
		}
		additions++
		if after.Lines > p.report.Size.Lines || after.Bytes > p.report.Size.Bytes {
			growing = append(growing, *pr)
		}
	}
	if additions > 0 {
		all := cortexindex.MeasureSize(editIndex(p.in.Index, growing))
		p.report.SizeAfterAdditions = &all
	}
}

func editIndex(index []byte, proposals []Proposal) []byte {
	removed := map[int]bool{}
	for _, pr := range proposals {
		if pr.Remove != nil {
			removed[pr.Remove.Line] = true
		}
	}
	var out []byte
	number := 0
	for raw := range bytes.Lines(index) {
		number++
		if !removed[number] {
			out = append(out, raw...)
		}
	}
	for _, pr := range proposals {
		if pr.Add == nil {
			continue
		}
		if len(out) > 0 && out[len(out)-1] != '\n' {
			out = append(out, '\n')
		}
		out = append(append(out, pr.Add.Text...), '\n')
	}
	return out
}
