package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexusage"
)

const cortexUsageUsage = "usage: looptender cortex usage enable|disable|status [--project DIR] [--slug NAME] [--json]\n" +
	"       looptender cortex usage report [--project DIR] [--slug NAME] [--since 7d|DATE] [--never-days N] [--top N] [--private] [--json]\n" +
	"       looptender cortex usage hook --slug NAME\n" +
	"       looptender cortex usage hook-settings --slug NAME"

var cortexUsageStdin io.Reader = os.Stdin

func cortexUsageCommand(e env, args []string, nowFn func() time.Time) int {
	if len(args) == 0 {
		e.errf("%s", cortexUsageUsage)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "enable":
		return cortexUsageSetCommand(e, rest, true, nowFn)
	case "disable":
		return cortexUsageSetCommand(e, rest, false, nowFn)
	case "status":
		return cortexUsageStatusCommand(e, rest)
	case "report":
		return cortexUsageReportCommand(e, rest, nowFn)
	case "hook":
		return cortexUsageHookCommand(e, rest, cortexUsageStdin, nowFn)
	case "hook-settings":
		return cortexUsageHookSettingsCommand(e, rest)
	case "-h", "--help", "help":
		fmt.Fprintln(e.stdout, cortexUsageUsage)
		return exitOK
	default:
		e.errf("cortex usage: unknown subcommand %q; use enable, disable, status, report, hook or hook-settings", sub)
		return exitUsage
	}
}

type cortexUsageProject struct {
	Slug      string
	MemoryDir string
	UsageDir  string
}

func cortexUsageProjectFlags(fl *flag.FlagSet) (*string, *string) {
	project := fl.String("project", "", "project directory (defaults to working directory)")
	slug := fl.String("slug", "", "registered project slug")
	return project, slug
}

func resolveCortexUsageProject(fl *flag.FlagSet, project, slug string) (cortexUsageProject, error) {
	visited := map[string]bool{}
	fl.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	proj, err := resolveCortexProject(project, visited["project"], slug, visited["slug"])
	if err != nil {
		return cortexUsageProject{}, err
	}
	if !proj.Registered {
		return cortexUsageProject{}, safeErr("project is not registered; run looptender cortex init first")
	}
	return cortexUsageProject{
		Slug:      proj.Slug,
		MemoryDir: proj.MemoryDir,
		UsageDir:  filepath.Join(proj.ProjectsBase, proj.Slug, cortexusage.DirName),
	}, nil
}

func parseCortexUsageFlags(e env, name string, fl *flag.FlagSet, args []string) (bool, int) {
	fl.SetOutput(io.Discard)
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexUsageUsage)
			return false, exitOK
		}
		e.errf("cortex usage %s: %v", name, err)
		return false, exitUsage
	}
	if fl.NArg() != 0 {
		e.errf("cortex usage %s: unexpected arguments", name)
		return false, exitUsage
	}
	return true, exitOK
}

type cortexUsageStatus struct {
	SchemaVersion int        `json:"schemaVersion"`
	Slug          string     `json:"slug"`
	Enabled       bool       `json:"enabled"`
	ChangedAt     *time.Time `json:"changedAt,omitempty"`
	Events        int        `json:"events"`
	Malformed     int        `json:"malformed"`
	LogBytes      int64      `json:"logBytes"`
}

func cortexUsageSetCommand(e env, args []string, enabled bool, nowFn func() time.Time) int {
	name := map[bool]string{true: "enable", false: "disable"}[enabled]
	fl := flag.NewFlagSet("cortex usage "+name, flag.ContinueOnError)
	project, slug := cortexUsageProjectFlags(fl)
	asJSON := fl.Bool("json", false, "machine-readable JSON")
	if ok, code := parseCortexUsageFlags(e, name, fl, args); !ok {
		return code
	}
	p, err := resolveCortexUsageProject(fl, *project, *slug)
	if err != nil {
		e.errf("cortex usage %s: %s", name, formatCortexErr(err, false, "project could not be resolved"))
		return 1
	}
	if err := cortexusage.WriteSettings(p.UsageDir, enabled, nowFn()); err != nil {
		e.errf("cortex usage %s: %s", name, formatCortexErr(err, false, "settings could not be written"))
		return 1
	}
	return writeCortexUsageStatus(e, p, *asJSON)
}

func cortexUsageStatusCommand(e env, args []string) int {
	fl := flag.NewFlagSet("cortex usage status", flag.ContinueOnError)
	project, slug := cortexUsageProjectFlags(fl)
	asJSON := fl.Bool("json", false, "machine-readable JSON")
	if ok, code := parseCortexUsageFlags(e, "status", fl, args); !ok {
		return code
	}
	p, err := resolveCortexUsageProject(fl, *project, *slug)
	if err != nil {
		e.errf("cortex usage status: %s", formatCortexErr(err, false, "project could not be resolved"))
		return 1
	}
	return writeCortexUsageStatus(e, p, *asJSON)
}

func writeCortexUsageStatus(e env, p cortexUsageProject, asJSON bool) int {
	st := cortexUsageStatus{SchemaVersion: cortexusage.FormatVersion, Slug: p.Slug}
	if s, err := cortexusage.ReadSettings(p.UsageDir); err == nil && s.Version != 0 {
		st.Enabled = s.Enabled
		t := s.ChangedAt
		st.ChangedAt = &t
	}
	events, stats, err := cortexusage.Read(p.UsageDir)
	if err != nil {
		e.errf("cortex usage status: usage log is unreadable")
		return 1
	}
	st.Events, st.Malformed = len(events), stats.Malformed
	if fi, err := os.Lstat(filepath.Join(p.UsageDir, cortexusage.LogFileName)); err == nil {
		st.LogBytes = fi.Size()
	}
	if asJSON {
		return writeCortexUsageJSON(e, st)
	}
	state := "off"
	if st.Enabled {
		state = "on"
	}
	fmt.Fprintf(e.stdout, "Cortex usage log for %s: %s\n", st.Slug, state)
	fmt.Fprintf(e.stdout, "Events: %d (%d bytes)\n", st.Events, st.LogBytes)
	if st.Malformed > 0 {
		fmt.Fprintf(e.stdout, "Unreadable lines: %d\n", st.Malformed)
	}
	return exitOK
}

func writeCortexUsageJSON(e env, v any) int {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return 1
	}
	fmt.Fprintln(e.stdout, string(b))
	return exitOK
}

func cortexUsageHookCommand(e env, args []string, in io.Reader, nowFn func() time.Time) int {
	fl := flag.NewFlagSet("cortex usage hook", flag.ContinueOnError)
	slug := fl.String("slug", "", "registered project slug")
	if ok, _ := parseCortexUsageFlags(env{ctx: e.ctx, stdout: io.Discard, stderr: io.Discard}, "hook", fl, args); !ok || *slug == "" {
		return exitOK
	}
	payload, err := io.ReadAll(io.LimitReader(in, cortexusage.MaxHookPayload+1))
	if err != nil || len(payload) > cortexusage.MaxHookPayload {
		return exitOK
	}
	p, err := resolveCortexUsageProject(fl, "", *slug)
	if err != nil || !cortexusage.Enabled(p.UsageDir) {
		return exitOK
	}
	memDir := p.MemoryDir
	if r, err := filepath.EvalSymlinks(memDir); err == nil {
		memDir = r
	}
	events, err := cortexusage.ParseClaudeCodeHook(payload, memDir, resolveForUsage, nowFn())
	if err != nil {
		return exitOK
	}
	for _, ev := range events {
		_ = cortexusage.Append(p.UsageDir, ev, cortexusage.DefaultLimits())
	}
	return exitOK
}

func resolveForUsage(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	dir, base := filepath.Split(p)
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		return filepath.Join(r, base)
	}
	return p
}

func cortexUsageHookSettingsCommand(e env, args []string) int {
	fl := flag.NewFlagSet("cortex usage hook-settings", flag.ContinueOnError)
	slug := fl.String("slug", "", "registered project slug")
	if ok, code := parseCortexUsageFlags(e, "hook-settings", fl, args); !ok {
		return code
	}
	if !control.ValidCortexSlug(*slug) {
		e.errf("cortex usage hook-settings: --slug must match [a-z0-9][a-z0-9-]{0,47}")
		return exitUsage
	}
	return writeCortexUsageJSON(e, cortexUsageHookSettings(*slug))
}

func cortexUsageHookSettings(slug string) map[string]any {
	return map[string]any{
		"hooks": map[string]any{
			"PostToolUse": []any{
				map[string]any{
					"matcher": "Read|Bash|mcp__.*__cortex_recall|mcp__.*__cortex_due",
					"hooks": []any{
						map[string]any{"type": "command", "command": "looptender cortex usage hook --slug " + slug, "timeout": 10},
					},
				},
			},
		},
	}
}

type cortexUsageProjectReport struct {
	Slug   string             `json:"slug"`
	Report cortexusage.Report `json:"report"`
	Skip   string             `json:"skipped,omitempty"`
}

type cortexUsageReportDoc struct {
	SchemaVersion int                        `json:"schemaVersion"`
	GeneratedAt   time.Time                  `json:"generatedAt"`
	Private       bool                       `json:"private"`
	Projects      []cortexUsageProjectReport `json:"projects"`
}

func cortexUsageReportCommand(e env, args []string, nowFn func() time.Time) int {
	fl := flag.NewFlagSet("cortex usage report", flag.ContinueOnError)
	project, slug := cortexUsageProjectFlags(fl)
	since := fl.String("since", "", "only events since a duration ago (7d, 36h) or a date (2026-01-02)")
	neverDays := fl.Int("never-days", cortexusage.DefaultNeverDays, "window for records never retrieved")
	top := fl.Int("top", cortexusage.DefaultTop, "records listed as most and least retrieved")
	private := fl.Bool("private", false, "include recall query text")
	asJSON := fl.Bool("json", false, "machine-readable JSON")
	if ok, code := parseCortexUsageFlags(e, "report", fl, args); !ok {
		return code
	}
	now := nowFn().UTC()
	sinceAt, err := parseUsageSince(*since, now)
	if err != nil || *neverDays < 1 || *top < 1 {
		e.errf("cortex usage report: invalid_arguments")
		return exitUsage
	}
	projects, err := cortexUsageReportProjects(fl, *project, *slug)
	if err != nil {
		e.errf("cortex usage report: %s", formatCortexErr(err, false, "project could not be resolved"))
		return 1
	}
	doc := cortexUsageReportDoc{SchemaVersion: cortexusage.ReportVersion, GeneratedAt: now.Truncate(time.Second), Private: *private, Projects: []cortexUsageProjectReport{}}
	opt := cortexusage.ReportOptions{Since: sinceAt, NeverDays: *neverDays, Top: *top, Private: *private}
	for _, p := range projects {
		doc.Projects = append(doc.Projects, buildCortexUsageProjectReport(p, now, opt))
	}
	if *asJSON {
		return writeCortexUsageJSON(e, doc)
	}
	renderCortexUsageReport(e.stdout, doc)
	return exitOK
}

func cortexUsageReportProjects(fl *flag.FlagSet, project, slug string) ([]cortexUsageProject, error) {
	explicit := false
	fl.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "project" || f.Name == "slug" })
	if explicit {
		p, err := resolveCortexUsageProject(fl, project, slug)
		if err != nil {
			return nil, err
		}
		return []cortexUsageProject{p}, nil
	}
	base, err := cortexProjectsRoot()
	if err != nil {
		return nil, err
	}
	reg, err := loadCortexRegistry(base)
	if err != nil {
		return nil, err
	}
	var out []cortexUsageProject
	for _, ent := range reg.Projects {
		usageDir := filepath.Join(base, ent.Slug, cortexusage.DirName)
		if _, err := os.Lstat(filepath.Join(usageDir, cortexusage.SettingsFileName)); err != nil {
			continue
		}
		out = append(out, cortexUsageProject{Slug: ent.Slug, MemoryDir: filepath.Join(base, ent.Slug, "memory"), UsageDir: usageDir})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out, nil
}

func buildCortexUsageProjectReport(p cortexUsageProject, now time.Time, opt cortexusage.ReportOptions) cortexUsageProjectReport {
	out := cortexUsageProjectReport{Slug: p.Slug}
	events, _, err := cortexusage.Read(p.UsageDir)
	if err != nil {
		out.Skip = "usage_log_unreadable"
		return out
	}
	out.Report = cortexusage.BuildReport(events, listCortexUsageRecords(p.MemoryDir), now, opt)
	return out
}

func listCortexUsageRecords(root string) []string {
	var out []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil
		}
		if p == root {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		if strings.HasPrefix(d.Name(), ".") || d.Type()&fs.ModeSymlink != 0 {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if strings.Count(rel, string(filepath.Separator))+1 >= cortexrecall.MaxDepth {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && strings.ToLower(filepath.Ext(p)) == ".md" && len(out) < cortexrecall.MaxFiles {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out
}

func parseUsageSince(raw string, now time.Time) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	if strings.HasSuffix(raw, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(raw, "d"))
		if err != nil || n < 1 {
			return time.Time{}, errors.New("invalid days")
		}
		return now.Add(-time.Duration(n) * 24 * time.Hour), nil
	}
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		return now.Add(-d), nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC(), nil
	}
	return time.Parse("2006-01-02", raw)
}

func renderCortexUsageReport(w io.Writer, doc cortexUsageReportDoc) {
	if len(doc.Projects) == 0 {
		fmt.Fprintln(w, "No project has a Cortex usage log. Turn one on with: looptender cortex usage enable --slug NAME")
		return
	}
	for i, pr := range doc.Projects {
		if i > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintf(w, "Project %s\n", pr.Slug)
		if pr.Skip != "" {
			fmt.Fprintf(w, "  skipped: %s\n", pr.Skip)
			continue
		}
		renderCortexUsageProject(w, pr.Report, doc.Private)
	}
}

func renderCortexUsageProject(w io.Writer, r cortexusage.Report, private bool) {
	span := "no events"
	if r.FirstEvent != nil {
		span = r.FirstEvent.Format(time.RFC3339) + " to " + r.LastEvent.Format(time.RFC3339)
	}
	fmt.Fprintf(w, "  events        %d (%s)\n", r.Events, span)
	s := r.Sessions
	fmt.Fprintf(w, "  sessions      %d: Cortex first %d · history first %d · not observed %d\n", s.Total, s.CortexFirst, s.HistoryFirst, s.NotObserved)
	fmt.Fprintf(w, "  reads         index %d · records opened %d · history %d\n", r.IndexReads, r.Opens, r.HistoryReads)
	fmt.Fprintf(w, "  recall        %d queries · %d with no hits", r.Recall.Queries, r.Recall.ZeroHit)
	if r.Recall.Unparsed > 0 {
		fmt.Fprintf(w, " · %d unreadable results", r.Recall.Unparsed)
	}
	fmt.Fprintln(w)
	if private {
		for _, q := range r.Recall.ZeroHitQueries {
			fmt.Fprintf(w, "    no hits ×%d  %q\n", q.Count, q.Query)
		}
	} else if r.Recall.ZeroHit > 0 {
		fmt.Fprintln(w, "    query text hidden; add --private to show it")
	}
	renderRecordCounts(w, "most retrieved", r.MostRetrieved)
	renderRecordCounts(w, "least retrieved", r.LeastRetrieved)
	nr := r.NeverRetrieved
	note := ""
	if !nr.WindowCovered {
		note = ", log is shorter than the window"
	}
	fmt.Fprintf(w, "  never retrieved in %d days: %d%s\n", nr.Days, len(nr.Records), note)
	for _, id := range nr.Records {
		fmt.Fprintf(w, "    %s\n", id)
	}
	o := r.Obligations
	fmt.Fprintf(w, "  obligations   due calls %d · surfaced %d · resolved %d · still listed %d", o.DueCalls, o.Surfaced, o.Resolved, o.StillOpen)
	if o.Unparsed > 0 {
		fmt.Fprintf(w, " · %d unreadable results", o.Unparsed)
	}
	fmt.Fprintln(w)
}

func renderRecordCounts(w io.Writer, label string, rows []cortexusage.RecordCount) {
	fmt.Fprintf(w, "  %s\n", label)
	if len(rows) == 0 {
		fmt.Fprintln(w, "    none")
	}
	for _, c := range rows {
		fmt.Fprintf(w, "    %-40s returned %d · opened %d\n", c.ID, c.Returned, c.Opened)
	}
}
