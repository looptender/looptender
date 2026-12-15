package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/coordname"
	"github.com/looptender/looptender/internal/loopmsg"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/telegram"
)

const (
	studioCoordinatorPrefix   = studioWorkNewPrefix + "coordinator/"
	studioCoordinatorOptions  = studioCoordinatorPrefix + "options"
	studioCoordinatorPrepare  = studioCoordinatorPrefix + "prepare"
	studioCoordinatorConfirm  = studioCoordinatorPrefix + "confirm"
	studioCoordinatorAction   = "launch_coordinator"
	studioCoordinatorMaxBody  = 16 * 1024
	studioCoordinatorProvider = "Claude Code"

	studioCoordinatorMaxSends      = 120
	studioCoordinatorDeadline      = 7 * 24 * time.Hour
	studioCoordinatorLaneMaxActive = 2
	studioCoordinatorLaneMaxPerDay = 6
	studioCoordinatorSliceLimit    = 200
	studioCoordinatorMaxPeers      = 50
)

type studioCoordinatorRoute struct {
	ID      string `json:"id"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	Account string `json:"account,omitempty"`
}

type studioCoordinatorPeer struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type studioCoordinatorProject struct {
	Path         string   `json:"path"`
	Slug         string   `json:"slug"`
	Agreement    string   `json:"agreement"`
	Preset       string   `json:"preset,omitempty"`
	Coordinators []string `json:"coordinators"`
}

type studioCoordinatorCaps struct {
	Today     int `json:"today"`
	MaxPerDay int `json:"maxPerDay"`
}

type studioCoordinatorOptionsReply struct {
	SchemaVersion int                        `json:"schemaVersion"`
	Projects      []studioCoordinatorProject `json:"projects"`
	Routes        []studioCoordinatorRoute   `json:"routes"`
	Peers         []studioCoordinatorPeer    `json:"peers"`
	Telegram      bool                       `json:"telegram"`
	Report        string                     `json:"report"`
	Presets       []string                   `json:"presets"`
	Launches      studioCoordinatorCaps      `json:"launches"`
	Hold          string                     `json:"hold,omitempty"`
}

type studioCoordinatorPrepareRequest struct {
	Project    string   `json:"project"`
	Route      string   `json:"route"`
	Agreement  string   `json:"agreement"`
	Goal       string   `json:"goal"`
	Lanes      bool     `json:"lanes"`
	TalksTo    []string `json:"talksTo"`
	Report     string   `json:"report"`
	Toolchains []string `json:"toolchains"`
	Slice      string   `json:"slice"`
}

type studioCoordinatorConfirmRequest struct {
	Action string `json:"action"`
}

type studioCoordinatorPreview struct {
	Action       string                `json:"action"`
	Title        string                `json:"title"`
	Lines        []dockText            `json:"lines"`
	FirstMessage string                `json:"firstMessage"`
	Confirm      string                `json:"confirm"`
	Form         string                `json:"form"`
	ExpiresAt    time.Time             `json:"expiresAt"`
	Loop         string                `json:"loop"`
	Name         string                `json:"name"`
	Project      string                `json:"project"`
	Route        string                `json:"route"`
	Base         string                `json:"base"`
	BaseCommit   string                `json:"baseCommit"`
	BaseAt       time.Time             `json:"baseAt"`
	Worktree     string                `json:"worktree"`
	Commands     []string              `json:"commands"`
	CommandPaths []string              `json:"commandPaths"`
	Writable     []string              `json:"writable"`
	Agreement    string                `json:"agreement"`
	Report       string                `json:"report"`
	TalksTo      []string              `json:"talksTo"`
	Lanes        bool                  `json:"lanes"`
	Launches     studioCoordinatorCaps `json:"launches"`
}

type studioCoordinatorResult struct {
	Outcome string `json:"outcome"`
	Text    string `json:"text"`
	Field   string `json:"field,omitempty"`
	Retry   bool   `json:"retry,omitempty"`
	Loop    string `json:"loop,omitempty"`
}

type studioCoordinatorReply struct {
	SchemaVersion int                       `json:"schemaVersion"`
	Preview       *studioCoordinatorPreview `json:"preview,omitempty"`
	Result        *studioCoordinatorResult  `json:"result,omitempty"`
}

type studioCoordinatorPlan struct {
	Repo         string
	Slug         string
	CortexKnown  bool
	MemoryDir    string
	AgreementDir string
	Agreement    agreementRecord
	AgreementNew bool
	Loop         string
	Name         string
	Project      string
	Route        studioCoordinatorRoute
	AccountDir   string
	Base         string
	BaseCommit   string
	BaseAt       time.Time
	Worktree     string
	SetupDir     string
	ConfigPath   string
	Toolchains   []string
	Commands     []string
	CommandPaths []string
	Writable     []string
	Lanes        bool
	Peers        []studioCoordinatorPeer
	Report       string
	Slice        string
	Task         string
	Digest       string
}

type panelStudioCoordinatorReview struct {
	req      studioCoordinatorPrepareRequest
	random4  string
	plan     studioCoordinatorPlan
	launches int
}

type studioCoordinatorProblem struct {
	field, text string
}

func (p *studioCoordinatorProblem) Error() string { return p.text }

func coordinatorProblem(field, format string, args ...any) error {
	return &studioCoordinatorProblem{field: field, text: fmt.Sprintf(format, args...)}
}

var (
	studioCoordinatorRoot     = studioCoordinatorDefaultRoot
	studioCoordinatorGit      = studioRunGit
	studioCoordinatorTelegram = studioTelegramReady
	studioCoordinatorRoutes   = func() (*config.Routes, error) { return studioWorkLoadStandardRoutes("") }
	studioCoordinatorInit     = runStudioCoordinatorInit
	studioCoordinatorStart    = runStudioCoordinatorStart
	studioCoordinatorLookPath = exec.LookPath
)

func studioTelegramReady() bool {
	dir, err := resolveTelegramDir("")
	if err != nil {
		return false
	}
	if _, ok, err := telegram.LoadPairing(dir); err != nil || !ok {
		return false
	}
	return telegram.HasTokenFile(dir) || telegram.TokenFromEnvironment()
}

func isStudioCoordinatorPath(rest string) bool {
	return rest == studioCoordinatorPrepare || rest == studioCoordinatorConfirm
}

func studioCoordinatorRefused(field, text string) studioCoordinatorReply {
	return studioCoordinatorReply{SchemaVersion: studioSchemaVersion, Result: &studioCoordinatorResult{Outcome: "refused", Text: text, Field: field}}
}

func studioCoordinatorReviewAgain(text string) studioCoordinatorReply {
	return studioCoordinatorReply{SchemaVersion: studioSchemaVersion, Result: &studioCoordinatorResult{Outcome: "review_again", Text: text, Retry: true}}
}

func studioCoordinatorRefusal(err error) studioCoordinatorReply {
	var p *studioCoordinatorProblem
	if errors.As(err, &p) {
		return studioCoordinatorRefused(p.field, p.text+" Nothing was started.")
	}
	return studioCoordinatorRefused("", err.Error()+" Nothing was started.")
}

func decodeStrictJSON(body io.Reader, v any) bool {
	raw, err := io.ReadAll(body)
	if err != nil {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}

func (c *panelChanges) serveStudioCoordinator(w http.ResponseWriter, r *http.Request, rest, session string) {
	if !c.isStrictPersonSession(session) {
		http.Error(w, studioWorkNewRefusal, http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	var reply studioCoordinatorReply
	if rest == studioCoordinatorPrepare {
		value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		var req studioCoordinatorPrepareRequest
		if !decodeStrictJSON(http.MaxBytesReader(w, r.Body, studioCoordinatorMaxBody), &req) {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		reply = c.prepareStudioCoordinator(session, req)
	} else {
		var req studioCoordinatorConfirmRequest
		if !decodeStrictJSON(http.MaxBytesReader(w, r.Body, panelMaxBody), &req) || (req.Action != "" && req.Action != studioCoordinatorAction) {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		reply = c.confirmStudioCoordinator(session, r.Header.Get(panelFormHeader))
	}
	reply.SchemaVersion = studioSchemaVersion
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

func (c *panelChanges) serveStudioCoordinatorOptions(w http.ResponseWriter, r *http.Request, session string, remote bool) {
	if remote || !c.isStrictPersonSession(session) {
		http.Error(w, studioWorkNewRefusal, http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(c.studioCoordinatorOptions())
}

func (c *panelChanges) studioCoordinatorOptions() studioCoordinatorOptionsReply {
	out := studioCoordinatorOptionsReply{SchemaVersion: studioSchemaVersion, Projects: []studioCoordinatorProject{}, Routes: []studioCoordinatorRoute{}, Peers: []studioCoordinatorPeer{}, Presets: []string{agreementPresetStandard, agreementPresetLocal}, Report: initReportOff}
	out.Launches.MaxPerDay = coordinatorLaunchesPerDay
	if dir, err := coordinatorLaunchesDir(); err != nil {
		out.Hold = "The record of coordinator launches cannot be found, so none can start."
	} else if n, err := coordinatorLaunchesToday(dir, c.now()); err != nil {
		out.Hold = "The record of coordinator launches cannot be read, so none can start."
	} else {
		out.Launches.Today = n
		switch {
		case coordinatorLaunchBusy(dir):
			out.Hold = "Another coordinator launch is running on this device."
		case n >= coordinatorLaunchesPerDay:
			out.Hold = fmt.Sprintf("%d coordinators were launched in the last 24 hours, the most a day.", n)
		}
	}
	if routes, err := studioCoordinatorUsableRoutes(); err == nil {
		out.Routes = routes
	}
	loops := c.studioCoordinatorLoops()
	for _, l := range loops {
		if l.coordinator && l.live {
			out.Peers = append(out.Peers, studioCoordinatorPeer{Key: l.key, Name: l.name})
		}
	}
	if base, err := cortexProjectsRoot(); err == nil {
		if reg, err := loadCortexRegistry(base); err == nil {
			repos := make([]string, 0, len(reg.Projects))
			for repo := range reg.Projects {
				repos = append(repos, repo)
			}
			slices.Sort(repos)
			for _, repo := range repos {
				ent := reg.Projects[repo]
				p := studioCoordinatorProject{Path: repo, Slug: ent.Slug, Coordinators: []string{}}
				show := agreementShow(filepath.Join(base, ent.Slug), ent.Slug)
				p.Agreement = show.Status
				if show.Agreement != nil {
					p.Preset = show.Agreement.Preset
				}
				for _, l := range loops {
					if l.coordinator && l.live && slices.Contains(l.repos, repo) {
						p.Coordinators = append(p.Coordinators, l.name)
					}
				}
				out.Projects = append(out.Projects, p)
			}
		}
	}
	if studioCoordinatorTelegram() {
		out.Telegram, out.Report = true, initReportTelegram
	}
	return out
}

type studioCoordinatorLoop struct {
	key, loop, name   string
	repos             []string
	coordinator, live bool
}

func (c *panelChanges) studioCoordinatorLoops() []studioCoordinatorLoop {
	dir, err := registryDirectory(c.registry)
	if err != nil {
		return nil
	}
	f, err := registry.Load(dir)
	if err != nil {
		return nil
	}
	var out []studioCoordinatorLoop
	for _, e := range f.Entries {
		l := studioCoordinatorLoop{key: dockKey(e.ID), loop: e.Loop, name: e.Loop}
		if d, err := state.LoadDisplayName(e.StateDir); err == nil && d != nil && d.Name != "" {
			l.name = d.Name
		}
		_, l.coordinator = coordname.Parse(l.name)
		ctrl, cerr := control.Load(e.StateDir)
		arch, aerr := control.LoadArchive(e.StateDir)
		l.live = cerr == nil && aerr == nil && !control.Archived(arch, ctrl) && !ctrl.Completed && ctrl.SupersededBy == ""
		if cfg, ok := clientConfig(e); ok {
			l.repos = cfg.Loop.Progress.Repositories
		}
		out = append(out, l)
	}
	return out
}

func studioCoordinatorUsableRoutes() ([]studioCoordinatorRoute, error) {
	std, err := studioCoordinatorRoutes()
	if err != nil {
		return nil, err
	}
	out := []studioCoordinatorRoute{}
	if std == nil {
		return out, nil
	}
	for _, rt := range std.Routes {
		if rt.Disabled || rt.Provider != "claude-code" || rt.Enter != config.EnterHeadless {
			continue
		}
		out = append(out, studioCoordinatorRoute{ID: rt.ID, Model: rt.Model, Effort: rt.Effort, Account: rt.Account})
	}
	return out, nil
}

func studioCoordinatorRouteNamed(id string) (studioCoordinatorRoute, string, error) {
	std, err := studioCoordinatorRoutes()
	if err != nil {
		return studioCoordinatorRoute{}, "", coordinatorProblem("route", "The standard route list cannot be read: %v.", err)
	}
	if std != nil {
		for _, rt := range std.Routes {
			if (id == "" || rt.ID == id) && !rt.Disabled && rt.Provider == "claude-code" && rt.Enter == config.EnterHeadless {
				return studioCoordinatorRoute{ID: rt.ID, Model: rt.Model, Effort: rt.Effort, Account: rt.Account}, rt.AccountDir, nil
			}
			if rt.ID == id {
				return studioCoordinatorRoute{}, "", coordinatorProblem("route", "Route %s is not an enabled headless Claude Code route; this build starts coordinators on headless Claude Code only.", id)
			}
		}
	}
	if id == "" {
		return studioCoordinatorRoute{}, "", coordinatorProblem("route", "The standard route list has no enabled headless Claude Code route.")
	}
	return studioCoordinatorRoute{}, "", coordinatorProblem("route", "Route %s is not in the standard route list.", id)
}

func studioCoordinatorRepo(ctx context.Context, raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" || !filepath.IsAbs(p) || p != filepath.Clean(p) {
		return "", coordinatorProblem("project", "Give the project folder as a full path.")
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", coordinatorProblem("project", "The project folder cannot be found.")
	}
	top, err := studioCoordinatorGit(ctx, resolved, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", coordinatorProblem("project", "The project folder is not a Git checkout.")
	}
	if top = strings.TrimSpace(top); top != resolved {
		return "", coordinatorProblem("project", "Choose the top folder of the checkout, %s.", top)
	}
	if _, err := studioCoordinatorGit(ctx, resolved, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err != nil {
		return "", coordinatorProblem("project", "The project has no commit yet; make one first.")
	}
	return resolved, nil
}

func studioCoordinatorBase(ctx context.Context, repo string) (string, string, time.Time, error) {
	choice := studioWorkRepoChoice(ctx, studioCoordinatorGit, repo)
	if choice.Unreadable != "" || choice.DefaultBase == "" {
		return "", "", time.Time{}, coordinatorProblem("project", "The project's branches cannot be read locally.")
	}
	base := choice.DefaultBase
	commit, err := studioCoordinatorGit(ctx, repo, "rev-parse", "--verify", "--quiet", base+"^{commit}")
	if err != nil {
		return "", "", time.Time{}, coordinatorProblem("project", "The project's base %s cannot be read locally.", base)
	}
	commit = strings.TrimSpace(commit)
	stamp, err := studioCoordinatorGit(ctx, repo, "show", "-s", "--format=%ct", commit)
	if err != nil {
		return "", "", time.Time{}, coordinatorProblem("project", "The date of the project's base %s cannot be read.", base)
	}
	secs, err := strconv.ParseInt(strings.TrimSpace(stamp), 10, 64)
	if err != nil {
		return "", "", time.Time{}, coordinatorProblem("project", "The date of the project's base %s cannot be read.", base)
	}
	return base, commit, time.Unix(secs, 0).UTC(), nil
}

func studioCoordinatorOneLine(field, label, s string, limit int) (string, error) {
	s = strings.TrimSpace(s)
	if strings.ContainsAny(s, "\r\n") || !utf8.ValidString(s) {
		return "", coordinatorProblem(field, "%s must be one line of text.", label)
	}
	if len(s) > limit {
		return "", coordinatorProblem(field, "%s must be at most %d bytes.", label, limit)
	}
	return s, nil
}

func (c *panelChanges) planStudioCoordinator(ctx context.Context, req studioCoordinatorPrepareRequest, random4 string) (studioCoordinatorPlan, error) {
	var p studioCoordinatorPlan
	repo, err := studioCoordinatorRepo(ctx, req.Project)
	if err != nil {
		return p, err
	}
	p.Repo = repo
	if p.Route, p.AccountDir, err = studioCoordinatorRouteNamed(req.Route); err != nil {
		return p, err
	}
	if p.Base, p.BaseCommit, p.BaseAt, err = studioCoordinatorBase(ctx, repo); err != nil {
		return p, err
	}
	proj, err := resolveCortexProject(repo, true, "", false)
	if err != nil {
		return p, coordinatorProblem("project", "The project's Cortex memory cannot be prepared: %s.", formatCortexErr(err, false, "unavailable"))
	}
	p.Slug, p.CortexKnown, p.MemoryDir = proj.Slug, proj.Registered, proj.MemoryDir
	p.AgreementDir = filepath.Join(proj.ProjectsBase, proj.Slug)
	goal, err := studioCoordinatorOneLine("goal", "The goal", req.Goal, agreementGoalLimit)
	if err != nil {
		return p, err
	}
	st, reason := initAgreementUnset, ""
	if p.CortexKnown {
		st, reason = initAgreementOnDisk(p.AgreementDir, p.Slug)
	}
	switch st {
	case initAgreementUnset:
		preset := req.Agreement
		if preset == "" {
			preset = agreementPresetStandard
		}
		if preset != agreementPresetStandard && preset != agreementPresetLocal {
			return p, coordinatorProblem("agreement", "Choose Standard or Local only. Hands-off is not offered until the presence check exists.")
		}
		answers, err := validAgreementAnswers(agreementAnswers{Preset: preset, Goal: goal})
		if err != nil {
			return p, coordinatorProblem("agreement", "%v.", err)
		}
		p.Agreement, p.AgreementNew = buildAgreement(p.Slug, answers, time.Time{}, agreementFromStudio), true
	case initAgreementExisting:
		show := agreementShow(p.AgreementDir, p.Slug)
		if show.Status != agreementStatusConfirmed || show.Agreement == nil {
			return p, coordinatorProblem("agreement", "The project's working agreement is %s; a person confirms it with looptender project agreement set first.", show.Status)
		}
		if (req.Agreement != "" && req.Agreement != show.Agreement.Preset) || (goal != "" && goal != show.Agreement.Goal) {
			return p, coordinatorProblem("agreement", "The project already has a working agreement; a person changes it with looptender project agreement set.")
		}
		p.Agreement = *show.Agreement
	default:
		return p, coordinatorProblem("agreement", "The project's working agreement is unavailable: %s.", reason)
	}
	loops := c.studioCoordinatorLoops()
	var known []coordname.KnownLoop
	var sameProject []string
	for _, l := range loops {
		same := slices.Contains(l.repos, repo)
		known = append(known, coordname.KnownLoop{Loop: l.loop, DisplayName: l.name, SameProject: same, Live: l.live})
		if same && l.coordinator && l.live {
			sameProject = append(sameProject, l.name)
		}
	}
	slice, err := studioCoordinatorOneLine("slice", "The slice", req.Slice, studioCoordinatorSliceLimit)
	if err != nil {
		return p, err
	}
	if len(sameProject) > 0 && slice == "" {
		return p, coordinatorProblem("slice", "This project already has %s. Say in one line which slice of the work the new coordinator takes.", strings.Join(sameProject, ", "))
	}
	p.Slice = slice
	proposal := coordname.Propose(coordname.Facts{Folder: repo}, studioCoordinatorProvider, known, random4, "")
	p.Loop, p.Name, p.Project = proposal.ID, proposal.Name, proposal.Project.Project
	if initNameProblem(p.Loop) != nil {
		return p, coordinatorProblem("project", "No loop name can be made from this folder's name.")
	}
	root, err := studioCoordinatorRoot()
	if err != nil {
		return p, err
	}
	home := filepath.Join(root, p.Loop)
	p.SetupDir, p.Worktree = filepath.Join(home, "setup"), filepath.Join(home, "worktree")
	p.ConfigPath = filepath.Join(p.SetupDir, config.FileName)
	if _, err := os.Lstat(home); !errors.Is(err, os.ErrNotExist) {
		return p, coordinatorProblem("project", "%s already exists, perhaps from an earlier launch; finish or remove it first.", home)
	}
	if pathWithin(repo, p.Worktree) || pathWithin(repo, p.SetupDir) {
		return p, coordinatorProblem("project", "Looptender's folders for this loop would sit inside the project.")
	}
	if p.Toolchains, err = studioCoordinatorToolchains(repo, req.Toolchains); err != nil {
		return p, err
	}
	if p.Commands, p.CommandPaths, err = studioCoordinatorCommands(p.Toolchains); err != nil {
		return p, err
	}
	p.Writable = []string{p.Worktree, p.MemoryDir, filepath.Join(p.SetupDir, "briefs")}
	if err := studioCoordinatorRuleFolders(append([]string{filepath.Join(p.SetupDir, "state")}, p.Writable...)); err != nil {
		return p, err
	}
	p.Lanes = req.Lanes
	if len(req.TalksTo) > studioCoordinatorMaxPeers {
		return p, coordinatorProblem("talksTo", "Choose at most %d coordinators to talk to.", studioCoordinatorMaxPeers)
	}
	for _, key := range req.TalksTo {
		i := slices.IndexFunc(loops, func(l studioCoordinatorLoop) bool { return l.key == key })
		if i < 0 || !loops[i].coordinator || !loops[i].live {
			return p, coordinatorProblem("talksTo", "One of the coordinators to talk to is no longer running here; read the choices again.")
		}
		if !slices.ContainsFunc(p.Peers, func(x studioCoordinatorPeer) bool { return x.Key == key }) {
			p.Peers = append(p.Peers, studioCoordinatorPeer{Key: key, Name: loops[i].name})
		}
	}
	switch req.Report {
	case "", initReportOff:
		p.Report = initReportOff
	case initReportTelegram:
		if !studioCoordinatorTelegram() {
			return p, coordinatorProblem("report", "Telegram is not set up on this device; choose no reports, or pair Telegram first.")
		}
		p.Report = initReportTelegram
	default:
		return p, coordinatorProblem("report", "Reports go to Telegram or nowhere.")
	}
	peers := make([]string, 0, len(p.Peers))
	for _, x := range p.Peers {
		peers = append(peers, x.Name)
	}
	p.Task = coordinatorTask(coordinatorTaskFacts{Project: p.Project, Loop: p.Loop, Config: p.ConfigPath, MemoryDir: p.MemoryDir, Worktree: p.Worktree, Base: fmt.Sprintf("%s (%s)", p.Base, shortCommit(p.BaseCommit)), Agreement: p.Agreement, Lanes: p.Lanes, TalksTo: peers, Slice: p.Slice})
	p.Digest = studioCoordinatorDigest(p)
	return p, nil
}

func studioCoordinatorDefaultRoot() (string, error) {
	projects, err := cortexCanonicalRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(projects), "coordinators"), nil
}

func studioCoordinatorRuleFolders(folders []string) error {
	for _, dir := range folders {
		if problem := nativelane.ClaudeRulePathProblem(dir, runtime.GOOS); problem != "" {
			return coordinatorProblem("project", "The folder %s %s, so the coordinator's permissions could not name it. Move it, or set LOOPTENDER_CORTEX_ROOT to a path without them.", dir, problem)
		}
	}
	return nil
}

func studioCoordinatorCommands(toolchains []string) ([]string, []string, error) {
	exe, err := filepath.Abs(keepgoingExecutable())
	if err != nil {
		return nil, nil, err
	}
	var names []string
	paths := []string{exe}
	add := func(name string, required bool, why string) error {
		path, err := studioCoordinatorLookPath(name)
		if err != nil {
			if required {
				return coordinatorProblem("toolchains", "%s is not found on this device's PATH%s.", name, why)
			}
			return nil
		}
		names, paths = append(names, name), append(paths, path)
		return nil
	}
	if err := add("git", true, ""); err != nil {
		return nil, nil, err
	}
	_ = add("gh", false, "")
	names = append(names, "looptender")
	for _, name := range toolchains {
		t := initToolchainNamed(name)
		if err := add(t.Required, true, "; untick the "+name+" toolchain or install it"); err != nil {
			return nil, nil, err
		}
		for _, opt := range t.Optional {
			_ = add(opt, false, "")
		}
	}
	for _, path := range paths {
		if problem := nativelane.ClaudeRulePathProblem(path, runtime.GOOS); problem != "" {
			return nil, nil, coordinatorProblem("toolchains", "The command %s %s, so the coordinator's permissions could not name it.", path, problem)
		}
	}
	return names, paths, nil
}

func shortCommit(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}

func studioCoordinatorToolchains(repo string, asked []string) ([]string, error) {
	found := detectInitToolchains(repo)
	if asked == nil {
		return found, nil
	}
	out := []string{}
	for _, name := range asked {
		if initToolchainNamed(name) == nil {
			return nil, coordinatorProblem("toolchains", "%q is not one of go, node, cargo or python.", name)
		}
		if !slices.Contains(found, name) {
			return nil, coordinatorProblem("toolchains", "Only toolchains found in the project's root files are offered. Adding %s would give the coordinator more than its standard permissions, which needs the presence check that does not exist yet.", name)
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out, nil
}

func studioCoordinatorDigest(p studioCoordinatorPlan) string {
	reviewed := p
	reviewed.Digest = ""
	reviewed.Agreement.AnsweredAt = ""
	b, _ := json.Marshal(reviewed)
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func studioCoordinatorLines(p studioCoordinatorPlan, today int) []dockText {
	memory := "Cortex memory for " + p.Slug + " (the files it lacks; none is overwritten)"
	if !p.CortexKnown {
		memory = "Cortex memory for " + p.Slug + " (new, 5 files)"
	}
	agreement := "the working agreement " + agreementPresetLabel(p.Agreement.Preset) + " (existing)"
	if p.AgreementNew {
		agreement = "the working agreement " + agreementPresetLabel(p.Agreement.Preset)
	}
	lanes := "Lanes: off."
	if p.Lanes {
		lanes = fmt.Sprintf("Lanes: on, on the same route; at most %d running, %d a day.", studioCoordinatorLaneMaxActive, studioCoordinatorLaneMaxPerDay)
	}
	talks := "Talks to: no other coordinator."
	if len(p.Peers) > 0 {
		names := make([]string, 0, len(p.Peers))
		for _, x := range p.Peers {
			names = append(names, x.Name)
		}
		talks = "Talks to: " + strings.Join(names, ", ") + " (messages, both ways)."
	}
	report := "Reports: off."
	if p.Report == initReportTelegram {
		report = "Reports: to the Telegram chat paired on this device, from its first turn."
	}
	lines := []dockText{
		txt(fmt.Sprintf("Creates %s, %s, and the loop %s (%s): at most %d wakes, deadline %d days.", memory, agreement, p.Name, p.Loop, studioCoordinatorMaxSends, int(studioCoordinatorDeadline.Hours()/24))),
		txt(fmt.Sprintf("Creates one detached worktree of %s at %s (commit %s, %s), with no fetch: %s.", p.Repo, p.Base, shortCommit(p.BaseCommit), p.BaseAt.Format("2006-01-02 15:04 UTC"), p.Worktree)),
		txt(fmt.Sprintf("Starts one headless Claude Code session on route %s%s, handed to this device's service manager so it outlives Studio.", p.Route.ID, studioCoordinatorRouteLabel(p.Route))),
		txt(lanes),
		txt("Can run: " + strings.Join(p.Commands, ", ") + ". Permission mode: accept edits. Can write: " + strings.Join(p.Writable, ", ") + ", and its lanes' handoff and report files."),
		txt("Cannot: skip permission checks, or write outside those folders."),
		txt(talks),
		txt(report),
		txt(fmt.Sprintf("Launches: %d of %d in the last 24 hours, this one included. An unknown outcome holds the loop for you and is never retried.", today+1, coordinatorLaunchesPerDay)),
	}
	if p.Slice != "" {
		lines = append(lines, txt("Slice: "+p.Slice))
	}
	return lines
}

func studioCoordinatorRouteLabel(r studioCoordinatorRoute) string {
	parts := []string{}
	for _, s := range []string{r.Model, r.Effort} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, " · ") + ")"
}

func (c *panelChanges) studioCoordinatorAdmission() (string, int, error) {
	dir, err := coordinatorLaunchesDir()
	if err != nil {
		return "", 0, errors.New("The record of coordinator launches cannot be found.")
	}
	if coordinatorLaunchBusy(dir) {
		return dir, 0, errCoordinatorLaunchBusy
	}
	n, err := coordinatorLaunchesToday(dir, c.now())
	if err != nil {
		return dir, 0, errors.New("The record of coordinator launches cannot be read, so no launch is counted or started.")
	}
	if n >= coordinatorLaunchesPerDay {
		return dir, n, fmt.Errorf("%d coordinators were launched in the last 24 hours, the most a day.", n)
	}
	return dir, n, nil
}

func (c *panelChanges) prepareStudioCoordinator(session string, req studioCoordinatorPrepareRequest) studioCoordinatorReply {
	_, today, err := c.studioCoordinatorAdmission()
	if err != nil {
		return studioCoordinatorRefusal(err)
	}
	random4 := coordname.Random4()
	ctx, cancel := context.WithTimeout(c.ctx, panelChangeTimeout)
	defer cancel()
	plan, err := c.planStudioCoordinator(ctx, req, random4)
	if err != nil {
		return studioCoordinatorRefusal(err)
	}
	value, err := panelRandom(32)
	if err != nil {
		return studioCoordinatorRefused("", "A review could not be prepared. Nothing was started.")
	}
	expires := c.now().Add(panelHoldFormTTL)
	c.keep(value, panelForm{session: session, action: studioCoordinatorAction, loop: plan.Loop, digest: plan.Digest, expires: expires, studioCoordinator: &panelStudioCoordinatorReview{req: req, random4: random4, plan: plan, launches: today}})
	peers := make([]string, 0, len(plan.Peers))
	for _, x := range plan.Peers {
		peers = append(peers, x.Name)
	}
	return studioCoordinatorReply{SchemaVersion: studioSchemaVersion, Preview: &studioCoordinatorPreview{
		Action:       studioCoordinatorAction,
		Title:        fmt.Sprintf("Start %s?", plan.Name),
		Lines:        studioCoordinatorLines(plan, today),
		FirstMessage: plan.Task,
		Confirm:      "Start on this device",
		Form:         value,
		ExpiresAt:    expires,
		Loop:         plan.Loop,
		Name:         plan.Name,
		Project:      plan.Repo,
		Route:        plan.Route.ID,
		Base:         plan.Base,
		BaseCommit:   plan.BaseCommit,
		BaseAt:       plan.BaseAt,
		Worktree:     plan.Worktree,
		Commands:     plan.Commands,
		CommandPaths: plan.CommandPaths,
		Writable:     plan.Writable,
		Agreement:    plan.Agreement.Preset,
		Report:       plan.Report,
		TalksTo:      peers,
		Lanes:        plan.Lanes,
		Launches:     studioCoordinatorCaps{Today: today, MaxPerDay: coordinatorLaunchesPerDay},
	}}
}

func (c *panelChanges) confirmStudioCoordinator(session, value string) studioCoordinatorReply {
	f, ok := c.take(value)
	if !ok || f.session != session || f.action != studioCoordinatorAction || f.studioCoordinator == nil || !c.now().Before(f.expires) {
		return studioCoordinatorReviewAgain("This review is no longer valid. Review the launch again; nothing was started.")
	}
	review := f.studioCoordinator
	dir, err := coordinatorLaunchesDir()
	if err != nil {
		return studioCoordinatorRefusal(errors.New("The record of coordinator launches cannot be found."))
	}
	held, err := acquireCoordinatorLaunch(dir)
	if err != nil {
		if errors.Is(err, errCoordinatorLaunchBusy) {
			return studioCoordinatorRefusal(errors.New("Another coordinator launch is running on this device."))
		}
		return studioCoordinatorRefusal(fmt.Errorf("The coordinator launch lock cannot be taken: %v.", err))
	}
	defer held.Release()
	today, err := coordinatorLaunchesToday(dir, c.now())
	if err != nil {
		return studioCoordinatorRefusal(errors.New("The record of coordinator launches cannot be read, so no launch is counted or started."))
	}
	if today >= coordinatorLaunchesPerDay {
		return studioCoordinatorRefusal(fmt.Errorf("%d coordinators were launched in the last 24 hours, the most a day.", today))
	}
	ctx, cancel := context.WithTimeout(c.ctx, panelChangeTimeout)
	plan, err := c.planStudioCoordinator(ctx, review.req, review.random4)
	cancel()
	if err != nil || plan.Digest != review.plan.Digest {
		return studioCoordinatorReviewAgain("Something shown in the review has changed since it was read. Review the launch again; nothing was started.")
	}
	entry := coordinatorLaunchEntry{
		ID: plan.Loop + "-" + strconv.FormatInt(c.now().UnixNano(), 36), At: c.now().UTC(), Loop: plan.Loop, Project: plan.Repo, Route: plan.Route.ID,
		ConfirmedBy: "person", Via: "studio", Session: studioWorkSessionRef(session), Digest: plan.Digest, Steps: []coordinatorLaunchStep{}, Outcome: coordinatorLaunchStarted,
	}
	if err := saveCoordinatorLaunch(dir, entry); err != nil {
		return studioCoordinatorRefusal(fmt.Errorf("The launch could not be recorded, so nothing was started: %v.", err))
	}
	result := c.runStudioCoordinatorLaunch(plan, &entry)
	if err := saveCoordinatorLaunch(dir, entry); err != nil && result.Outcome == "done" {
		result.Text += " The launch record could not be updated: " + err.Error() + "."
	}
	if c.reader != nil {
		c.reader.forget()
	}
	return studioCoordinatorReply{SchemaVersion: studioSchemaVersion, Result: result}
}

func (c *panelChanges) runStudioCoordinatorLaunch(plan studioCoordinatorPlan, entry *coordinatorLaunchEntry) *studioCoordinatorResult {
	step := func(name string, err error, detail string) bool {
		s := coordinatorLaunchStep{Step: name, Outcome: coordinatorLaunchDone, Detail: detail}
		if err != nil {
			s.Outcome, s.Detail = coordinatorLaunchFailed, err.Error()
		}
		entry.Steps = append(entry.Steps, s)
		return err == nil
	}
	failed := func(what string, err error) *studioCoordinatorResult {
		entry.Outcome, entry.Detail = coordinatorLaunchFailed, what+": "+err.Error()
		return &studioCoordinatorResult{Outcome: "failed", Loop: plan.Loop, Text: fmt.Sprintf("%s failed (%v). Nothing was started; the steps done so far are kept, and the launch counts against today's cap.", what, err)}
	}
	ctx := withStudioCoordinatorLaunch(c.ctx)
	if err := studioCoordinatorMemory(plan); !step("cortex", err, plan.MemoryDir) {
		return failed("Preparing the Cortex memory", err)
	}
	gitCtx, cancel := context.WithTimeout(ctx, panelChangeTimeout)
	_, err := studioCoordinatorGit(gitCtx, plan.Repo, "worktree", "add", "--detach", "--", plan.Worktree, plan.BaseCommit)
	cancel()
	if !step("worktree", err, plan.Worktree) {
		return failed("Creating the coordinator's worktree", err)
	}
	rep, err := studioCoordinatorInit(ctx, studioCoordinatorInitArgs(plan, c.now()))
	if !step("init", err, plan.ConfigPath) {
		return failed("Setting up the loop", err)
	}
	cfg, err := config.Load(rep.ConfigPath)
	if err == nil {
		err = studioCoordinatorProfileMatches(cfg, plan)
	}
	if !step("profile", err, "") {
		return failed("Checking the loop against the review", err)
	}
	if err := studioCoordinatorRegister(c, cfg, rep.ConfigPath); !step("registry", err, "") {
		return failed("Listing the loop in Studio", err)
	}
	if plan.Lanes {
		err := nativelane.EnableWith(cfg.Loop.StateDir, studioCoordinatorLaneMaxActive, studioCoordinatorLaneMaxPerDay, nativelane.RouteProvider(cfg.Loop.Agent), nativelane.GitOptions{})
		if !step("lanes", err, "") {
			return failed("Turning lanes on", err)
		}
	}
	if len(plan.Peers) > 0 {
		err := studioCoordinatorPairs(c, cfg, plan)
		if !step("messages", err, "") {
			return failed("Allowing messages", err)
		}
	}
	code, msg := studioCoordinatorStart(ctx, rep.ConfigPath)
	if code != exitOK {
		hold := "The coordinator launch from Studio did not confirm its start; check the session before resuming."
		_, herr := control.Update(cfg.Loop.StateDir, func(f *control.File) {
			f.AwaitingUser, f.Note = true, hold
		})
		detail := strings.TrimSpace(clip(msg, 300))
		if herr != nil {
			detail += "; the hold could not be written: " + herr.Error()
		}
		step("start", errors.New(detail), "")
		entry.Outcome, entry.Detail = coordinatorLaunchUncertain, detail
		return &studioCoordinatorResult{Outcome: "uncertain", Loop: plan.Loop, Text: "The start of " + plan.Name + " could not be confirmed. The loop is held for you, nothing is retried, and the launch counts against today's cap."}
	}
	step("start", nil, "")
	entry.Outcome = coordinatorLaunchDone
	return &studioCoordinatorResult{Outcome: "done", Loop: plan.Loop, Text: plan.Name + " started; its first turn is running."}
}

func studioCoordinatorRegister(c *panelChanges, cfg *config.Config, cfgPath string) error {
	dir, err := registryDirectory(c.registry)
	if err != nil {
		return err
	}
	_, err = registry.Add(dir, cfg.Loop.Name, cfgPath, cfg.Loop.StateDir)
	return err
}

func studioCoordinatorMemory(plan studioCoordinatorPlan) error {
	proj, err := resolveCortexProject(plan.Repo, true, "", false)
	if err != nil {
		return errors.New(formatCortexErr(err, false, "unavailable"))
	}
	if proj.Slug != plan.Slug || proj.MemoryDir != plan.MemoryDir {
		return errors.New("the project's Cortex registration changed")
	}
	if !proj.Registered {
		if _, _, err := registerCortexProject(proj, false, "", time.Now()); err != nil {
			return errors.New(formatCortexErr(err, false, "unavailable"))
		}
	}
	_, err = writeCortexCoordinatorFiles(plan.MemoryDir, plan.Slug)
	return err
}

func studioCoordinatorInitArgs(plan studioCoordinatorPlan, now time.Time) []string {
	args := []string{"--non-interactive", "--json", "--agent", "claude", "--role", "coordinator",
		"--name", plan.Loop, "--display-name", plan.Name, "--project", plan.Worktree, "--repository", plan.Repo, "--directory", plan.SetupDir,
		"--task", plan.Task, "--max-sends", strconv.Itoa(studioCoordinatorMaxSends), "--deadline", now.Add(studioCoordinatorDeadline).UTC().Format(time.RFC3339),
		"--report", plan.Report}
	if plan.AccountDir != "" {
		args = append(args, "--account-dir", plan.AccountDir)
	}
	if plan.Route.Model != "" {
		args = append(args, "--model", plan.Route.Model)
	}
	if plan.Route.Effort != "" {
		args = append(args, "--effort", plan.Route.Effort)
	}
	if len(plan.Toolchains) == 0 {
		args = append(args, "--toolchain", "none")
	}
	for _, t := range plan.Toolchains {
		args = append(args, "--toolchain", t)
	}
	if plan.AgreementNew {
		args = append(args, "--agreement-preset", plan.Agreement.Preset)
		if plan.Agreement.Goal != "" {
			args = append(args, "--goal", plan.Agreement.Goal)
		}
	}
	return args
}

func runStudioCoordinatorInit(ctx context.Context, args []string) (initReport, error) {
	var out, errOut bytes.Buffer
	code := setupLoop(env{ctx, &out, &errOut}, args, strings.NewReader(""), studioCoordinatorLookPath)
	var rep initReport
	if code != exitOK {
		return rep, errors.New(strings.TrimSpace(clip(errOut.String(), 400)))
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil || rep.Outcome != "created" || rep.ConfigPath == "" {
		return rep, errors.New("setup did not report a created loop")
	}
	return rep, nil
}

func runStudioCoordinatorStart(ctx context.Context, cfgPath string) (int, string) {
	var out, errOut bytes.Buffer
	code := startResolved(env{ctx, &out, &errOut}, cfgPath, true, false, nil)
	return code, errOut.String()
}

func studioCoordinatorProfileMatches(cfg *config.Config, plan studioCoordinatorPlan) error {
	c := cfg.Loop.Claude
	if c == nil || cfg.Loop.Agent.Adapter != "claude" {
		return errors.New("the loop is not a headless Claude Code loop")
	}
	if c.Workdir != plan.Worktree {
		return fmt.Errorf("its working folder is %s, not the reviewed worktree", c.Workdir)
	}
	if c.PermissionMode != "acceptEdits" {
		return fmt.Errorf("its permission mode is %q, not accept edits", c.PermissionMode)
	}
	if got := extraArgValues(c.ExtraArgs, "--add-dir"); !slices.Equal(got, plan.Writable[1:]) {
		return fmt.Errorf("its writable folders are %v, not the reviewed ones", got)
	}
	allowed := extraArgValues(c.ExtraArgs, "--allowedTools")
	if len(allowed) != 1 {
		return errors.New("its allowed commands are not one reviewed list")
	}
	handoff := nativelane.ClaudeHandoffRules(nativelane.ClaudeAllLanesOutPattern(cfg.Loop.StateDir))
	for _, rule := range strings.Split(allowed[0], ",") {
		name, ok := strings.CutPrefix(rule, "Bash(")
		if !ok {
			if slices.Contains(handoff, rule) {
				continue
			}
			return fmt.Errorf("it allows %s, which the review did not show", rule)
		}
		name, ok = strings.CutSuffix(name, ":*)")
		if !ok || (!slices.Contains(plan.Commands, name) && !slices.Contains(plan.CommandPaths, name)) {
			return fmt.Errorf("it allows %s, which the review did not show", rule)
		}
	}
	for _, a := range c.ExtraArgs {
		for _, bad := range []string{"bypassPermissions", "dangerously", "--permission-mode"} {
			if strings.Contains(a, bad) {
				return fmt.Errorf("it carries %s, which the review did not show", a)
			}
		}
	}
	if cfg.Loop.Limits.MaxSends != studioCoordinatorMaxSends {
		return errors.New("its wake cap is not the reviewed one")
	}
	return nil
}

func extraArgValues(args []string, flag string) []string {
	var values []string
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			values = append(values, args[i+1])
		}
	}
	return values
}

func studioCoordinatorPairs(c *panelChanges, cfg *config.Config, plan studioCoordinatorPlan) error {
	dir, err := loopmsg.Dir()
	if err != nil {
		return err
	}
	regDir, err := registryDirectory(c.registry)
	if err != nil {
		return err
	}
	f, err := registry.Load(regDir)
	if err != nil {
		return err
	}
	self := loopmsg.LoopOf(cfg.Loop.StateDir, cfg.Loop.Name)
	for _, peer := range plan.Peers {
		i := slices.IndexFunc(f.Entries, func(e registry.Entry) bool { return dockKey(e.ID) == peer.Key })
		if i < 0 {
			return fmt.Errorf("%s is no longer registered", peer.Name)
		}
		other := loopmsg.LoopOf(f.Entries[i].StateDir, f.Entries[i].Loop)
		if _, err := loopmsg.Allow(dir, self, other, "person", c.now()); err != nil {
			return err
		}
		if _, err := loopmsg.Allow(dir, other, self, "person", c.now()); err != nil {
			return err
		}
	}
	return nil
}
