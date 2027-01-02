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
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/coordname"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/gitexec"
	"github.com/looptender/looptender/internal/loopmsg"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/telegram"
	"gopkg.in/yaml.v3"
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
	studioCoordinatorLaneSlots     = 4
	studioCoordinatorLaneMaxPerDay = 6
	studioCoordinatorSliceLimit    = 200
	studioCoordinatorBusyText      = "Another coordinator launch is running on this device."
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
	SchemaVersion int                                   `json:"schemaVersion"`
	Projects      []studioCoordinatorProject            `json:"projects"`
	Routes        []studioCoordinatorRoute              `json:"routes"`
	Accounts      []studioCoordinatorAccount            `json:"accounts"`
	Unavailable   []studioCoordinatorUnavailableAccount `json:"unavailableAccounts"`
	Peers         []studioCoordinatorPeer               `json:"peers"`
	Telegram      bool                                  `json:"telegram"`
	Report        string                                `json:"report"`
	Presets       []string                              `json:"presets"`
	Launches      studioCoordinatorCaps                 `json:"launches"`
	Hold          string                                `json:"hold,omitempty"`
}

type studioCoordinatorPrepareRequest struct {
	Project    string   `json:"project"`
	Route      string   `json:"route"`
	Account    string   `json:"account,omitempty"`
	Model      string   `json:"model,omitempty"`
	Effort     string   `json:"effort,omitempty"`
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
	Account      string                `json:"account"`
	Model        string                `json:"model"`
	Effort       string                `json:"effort"`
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
	Account      studioCoordinatorAccountChoice
	RouteAccount string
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
	CLI          string
	StateDir     string
	Deadline     time.Time
	Writable     []string
	Lanes        bool
	LaneSlots    int
	Peers        []studioCoordinatorPeer
	Report       string
	Slice        string
	Task         string
	Prompt       string
	FirstWake    string
	Digest       string
}

type panelStudioCoordinatorReview struct {
	req      studioCoordinatorPrepareRequest
	random4  string
	deadline time.Time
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
	studioCoordinatorGit      = studioRunIsolatedGit
	studioCoordinatorViewGit  = studioRunViewGit
	studioCoordinatorTelegram = studioTelegramReady
	studioCoordinatorRoutes   = func() (*config.Routes, error) { return studioWorkLoadStandardRoutes("") }
	studioCoordinatorInit     = runStudioCoordinatorInit
	studioCoordinatorStart    = runStudioCoordinatorStart
	studioCoordinatorLookPath = exec.LookPath
)

func studioRunIsolatedGit(ctx context.Context, repo string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, studioWorkNewGitTimeout)
	defer cancel()
	cmd := gitexec.Isolated(ctx, envvar.WithoutSupervisorSession(os.Environ()), append([]string{"-C", repo}, args...)...)
	cmd.WaitDelay = time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return out.String(), nil
}

func studioCoordinatorGitText(ctx context.Context, repo string, args ...string) (string, error) {
	out, err := studioCoordinatorGit(ctx, repo, args...)
	return strings.TrimSpace(out), err
}

func studioCoordinatorGitPath(ctx context.Context, repo string, args ...string) (string, error) {
	out, err := studioCoordinatorGit(ctx, repo, args...)
	if err != nil {
		return "", err
	}
	path, terminated := strings.CutSuffix(out, "\n")
	if runtime.GOOS == "windows" {
		path = strings.TrimSuffix(path, "\r")
	}
	path = filepath.FromSlash(path)
	if !terminated || strings.ContainsAny(path, "\x00\r\n") || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", errors.New("invalid Git path")
	}
	return path, nil
}

func studioTelegramReady() bool {
	s := awayTelegramNotices()
	return s.State != telegram.NoticesNotSetUp && !s.Broken()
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
		switch probe := coordinatorLaunchProbe(dir); {
		case errors.Is(probe, errCoordinatorLaunchBusy):
			out.Hold = studioCoordinatorBusyText
		case probe != nil:
			out.Hold = "The record of coordinator launches cannot be used, so none can start."
		case n >= coordinatorLaunchesPerDay:
			out.Hold = fmt.Sprintf("%d coordinators were launched in the last 24 hours, the most a day.", n)
		}
	}
	if routes, err := studioCoordinatorUsableRoutes(); err == nil {
		out.Routes = routes
	}
	out.Accounts, out.Unavailable = c.studioCoordinatorAccounts(c.ctx)
	loops := c.studioCoordinatorLoops()
	for _, l := range loops {
		if l.coordinator && l.live {
			out.Peers = append(out.Peers, studioCoordinatorPeer{Key: l.key, Name: l.label})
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
						p.Coordinators = append(p.Coordinators, l.label)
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
	label             string
	repos             []string
	coordinator, live bool
}

func coordinatorNumber(name string) int {
	p, _ := coordname.Parse(name)
	return p.Number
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
		l.label = l.name
		_, l.coordinator = coordname.Parse(l.name)
		ctrl, cerr := control.Load(e.StateDir)
		arch, aerr := control.LoadArchive(e.StateDir)
		l.live = cerr == nil && aerr == nil && !control.Archived(arch, ctrl) && !ctrl.Completed && !ctrl.Stop && ctrl.SupersededBy == ""
		if cfg, ok := clientConfig(e); ok {
			l.repos = cfg.Loop.Progress.Repositories
			if shown := namingForConfig(cfg).DisplayName; l.coordinator && shown != "" {
				if p, ok := coordname.Parse(shown); ok && p.Number == coordinatorNumber(l.name) {
					l.label = shown
				}
			}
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

func studioCoordinatorAmbiguousPath(path string) bool {
	return path != strings.TrimSpace(path) || strings.ContainsAny(path, "\r\n")
}

func studioCoordinatorRepo(ctx context.Context, p string) (string, error) {
	if studioCoordinatorAmbiguousPath(p) {
		return "", coordinatorProblem("project", "Give the project path without line breaks or surrounding whitespace.")
	}
	if p == "" || !filepath.IsAbs(p) || p != filepath.Clean(p) {
		return "", coordinatorProblem("project", "Give the project folder as a full path.")
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", coordinatorProblem("project", "The project folder cannot be found.")
	}
	if studioCoordinatorAmbiguousPath(resolved) {
		return "", coordinatorProblem("project", "The project path resolves to a folder with line breaks or surrounding whitespace.")
	}
	top, err := studioCoordinatorGitPath(ctx, resolved, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", coordinatorProblem("project", "The project folder is not a Git checkout.")
	}
	if top != resolved {
		return "", coordinatorProblem("project", "Choose the top folder of the checkout, %s.", top)
	}
	if _, err := studioCoordinatorGit(ctx, resolved, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err != nil {
		return "", coordinatorProblem("project", "The project has no commit yet; make one first.")
	}
	names, err := studioCoordinatorGitNames(ctx, resolved)
	if err != nil {
		return "", coordinatorProblem("project", "The project's Git settings cannot be read.")
	}
	for _, name := range names {
		if why := studioCoordinatorRefusedSetting(name); why != "" {
			return "", coordinatorProblem("project", "The project's own Git settings %s. A coordinator launch runs no filter, hook or external driver and never fetches, so it does not start from this repository; start it from a terminal instead.", why)
		}
	}
	common, err := studioCoordinatorGitPath(ctx, resolved, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", coordinatorProblem("project", "The project's Git folder cannot be found.")
	}
	if _, err := os.Lstat(filepath.Join(common, "modules")); !errors.Is(err, os.ErrNotExist) {
		return "", studioCoordinatorSubmoduleProblem()
	}
	for _, f := range []struct{ path, why string }{
		{filepath.Join("objects", "info", "alternates"), "borrows objects from another repository"},
		{filepath.Join("objects", "info", "http-alternates"), "borrows objects from another repository"},
		{filepath.Join("info", "grafts"), "rewrites its history with grafts"},
	} {
		if _, err := os.Lstat(filepath.Join(common, f.path)); !errors.Is(err, os.ErrNotExist) {
			return "", coordinatorProblem("project", "The project %s, so what a launch checks out could differ from what the review shows; start the coordinator from a terminal instead.", f.why)
		}
	}
	index, err := studioCoordinatorGit(ctx, resolved, "ls-files", "--stage", "-z")
	if err != nil {
		return "", coordinatorProblem("project", "The project's Git index cannot be read.")
	}
	if _, err := os.Lstat(filepath.Join(resolved, ".gitmodules")); !errors.Is(err, os.ErrNotExist) || studioCoordinatorHasGitlink(index, 0) {
		return "", studioCoordinatorSubmoduleProblem()
	}
	status, err := studioCoordinatorStatus(ctx, resolved)
	if err != nil {
		return "", coordinatorProblem("project", "The project's Git status cannot be read.")
	}
	if status != "" {
		return "", coordinatorProblem("project", "The project's checkout has uncommitted changes to tracked files. Commit or stash them first.")
	}
	return resolved, nil
}

func studioCoordinatorStatus(ctx context.Context, repo string) (string, error) {
	view, err := gitexec.OpenView(ctx, repo, func(v *gitexec.View, args ...string) (string, error) {
		if v != nil {
			return studioCoordinatorViewGit(ctx, v, repo, args...)
		}
		return studioCoordinatorGit(ctx, repo, args...)
	})
	if err != nil {
		return "", err
	}
	defer view.Close()
	out, err := studioCoordinatorViewGit(ctx, view, repo, "status", "--porcelain=v1", "--untracked-files=no", "--ignore-submodules=all")
	return strings.TrimSpace(out), err
}

func studioRunViewGit(ctx context.Context, view *gitexec.View, repo string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, studioWorkNewGitTimeout)
	defer cancel()
	cmd := view.Command(ctx, envvar.WithoutSupervisorSession(os.Environ()), append([]string{"-C", repo}, args...)...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	return string(out), err
}

func studioCoordinatorSubmoduleProblem() error {
	return coordinatorProblem("project", "The project has submodules. A coordinator launch runs no Git in another repository, so it does not start from this one; start it from a terminal instead.")
}

func studioCoordinatorHasGitlink(listing string, modeField int) bool {
	for _, item := range strings.Split(listing, "\x00") {
		meta, name, ok := strings.Cut(item, "\t")
		if !ok {
			continue
		}
		if f := strings.Fields(meta); len(f) > modeField && f[modeField] == "160000" {
			return true
		}
		if name == ".gitmodules" || strings.HasSuffix(name, "/.gitmodules") {
			return true
		}
	}
	return false
}

func studioCoordinatorBaseGitlinkProblem(ctx context.Context, repo, commit string) error {
	out, err := studioCoordinatorGit(ctx, repo, "ls-tree", "-r", "-z", "--full-tree", commit)
	if err != nil {
		return coordinatorProblem("project", "The files of the project's base cannot be read locally.")
	}
	if studioCoordinatorHasGitlink(out, 0) {
		return studioCoordinatorSubmoduleProblem()
	}
	return nil
}

func studioCoordinatorGitNames(ctx context.Context, repo string) ([]string, error) {
	out, err := studioCoordinatorGit(ctx, repo, "config", "--list", "--name-only", "--show-scope", "-z")
	if err != nil {
		return nil, err
	}
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	if len(fields)%2 != 0 {
		return nil, errors.New("unexpected listing")
	}
	var names []string
	for i := 0; i+1 < len(fields); i += 2 {
		if fields[i] != "command" {
			names = append(names, fields[i+1])
		}
	}
	return names, nil
}

func studioCoordinatorRefusedSetting(name string) string {
	first, last := strings.Index(name, "."), strings.LastIndex(name, ".")
	if first <= 0 || last == len(name)-1 {
		return "contain a setting this build cannot read"
	}
	section, key, hasSub := strings.ToLower(name[:first]), strings.ToLower(name[last+1:]), first != last
	switch {
	case section == "filter":
		return "define a filter driver"
	case section == "include" || section == "includeif":
		return "include another settings file"
	case section == "core" && key == "hookspath":
		return "set a hooks folder"
	case section == "core" && key == "fsmonitor":
		return "set a file-system monitor"
	case section == "diff" && (key == "external" || (hasSub && (key == "command" || key == "textconv"))):
		return "define an external diff or text-conversion driver"
	case section == "merge" && hasSub && key == "driver":
		return "define an external merge driver"
	case section == "extensions" && key == "worktreeconfig":
		return "keep separate settings for each worktree, which this launch cannot check"
	case section == "submodule" && hasSub:
		return "configure a submodule"
	case section == "trace2":
		return "write Git traces to a file"
	case section == "core" && key == "worktree":
		return "move the checkout's work tree elsewhere"
	case section == "extensions" && key == "partialclone", section == "remote" && hasSub && (key == "promisor" || key == "partialclonefilter"):
		return "mark it as a partial clone, so checking out its base could need a fetch"
	}
	return ""
}

func studioCoordinatorWorktreeArgs(plan studioCoordinatorPlan) []string {
	args := []string{"-c", "core.hooksPath=" + filepath.Join(filepath.Dir(plan.Worktree), "no-hooks"), "-c", "submodule.recurse=false"}
	return append(args, "worktree", "add", "--detach", "--", plan.Worktree, plan.BaseCommit)
}

func studioCoordinatorCommitToolchains(ctx context.Context, repo, commit string) ([]string, error) {
	out, err := studioCoordinatorGit(ctx, repo, "ls-tree", "-z", commit)
	if err != nil {
		return nil, coordinatorProblem("project", "The files of the project's base cannot be read locally.")
	}
	files := map[string]bool{}
	for _, item := range strings.Split(out, "\x00") {
		meta, name, ok := strings.Cut(item, "\t")
		if f := strings.Fields(meta); ok && len(f) == 3 && f[1] == "blob" && (f[0] == "100644" || f[0] == "100755") {
			files[name] = true
		}
	}
	var names []string
	for _, t := range initToolchains {
		if files[t.Marker] {
			names = append(names, t.Name)
		}
	}
	return names, nil
}

func studioCoordinatorHomeProblem(root, home, repo string) error {
	if _, err := os.Lstat(home); !errors.Is(err, os.ErrNotExist) {
		return coordinatorProblem("project", "%s already exists, perhaps from an earlier launch; finish or remove it first.", home)
	}
	base := pinnedBase(root)
	existing := root
	for {
		if _, err := os.Lstat(existing); err == nil || existing == base || filepath.Dir(existing) == existing {
			break
		}
		existing = filepath.Dir(existing)
	}
	f, err := openPinnedFolder(base, existing, false, 0)
	if err != nil {
		return studioCoordinatorFolderProblem(root, err)
	}
	f.close()
	real, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return coordinatorProblem("project", "%s cannot be read.", existing)
	}
	if pathWithin(repo, real) || pathWithin(real, repo) {
		return coordinatorProblem("project", "Looptender's coordinator folder %s would overlap the project.", root)
	}
	for dir := real; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return coordinatorProblem("project", "Looptender's coordinator folder %s is inside a Git checkout, %s.", root, dir)
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return nil
}

func studioCoordinatorFolderProblem(root string, err error) error {
	switch {
	case errors.Is(err, errAgreementLinkedFolder):
		return coordinatorProblem("project", "A folder on the way to %s is a link or not a plain folder; Looptender keeps coordinators only in real folders of its own.", root)
	case errors.Is(err, errAgreementCheckout):
		return coordinatorProblem("project", "Looptender's coordinator folder %s is inside a Git checkout.", root)
	default:
		return coordinatorProblem("project", "%s cannot be read: %v.", root, err)
	}
}

func studioCoordinatorMakeHome(home, repo string) error {
	root := filepath.Dir(home)
	if err := studioCoordinatorHomeProblem(root, home, repo); err != nil {
		return err
	}
	f, err := openPinnedFolder(pinnedBase(root), root, true, 0)
	if err != nil {
		return studioCoordinatorFolderProblem(root, err)
	}
	defer f.close()
	return f.mkdir(filepath.Base(home))
}

func studioCoordinatorBase(ctx context.Context, repo string) (string, string, time.Time, error) {
	choice := studioWorkRepoChoice(ctx, studioCoordinatorGit, repo)
	if choice.Unreadable != "" || choice.DefaultBase == "" {
		return "", "", time.Time{}, coordinatorProblem("project", "The project's branches cannot be read locally.")
	}
	base := choice.DefaultBase
	commit, err := studioCoordinatorGitText(ctx, repo, "rev-parse", "--verify", "--quiet", base+"^{commit}")
	if err != nil {
		return "", "", time.Time{}, coordinatorProblem("project", "The project's base %s cannot be read locally.", base)
	}
	stamp, err := studioCoordinatorGitText(ctx, repo, "show", "-s", "--format=%ct", commit)
	if err != nil {
		return "", "", time.Time{}, coordinatorProblem("project", "The date of the project's base %s cannot be read.", base)
	}
	secs, err := strconv.ParseInt(stamp, 10, 64)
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

func (c *panelChanges) planStudioCoordinator(ctx context.Context, req studioCoordinatorPrepareRequest, random4 string, deadline time.Time) (studioCoordinatorPlan, error) {
	p := studioCoordinatorPlan{Deadline: deadline.UTC().Truncate(time.Second)}
	repo, err := studioCoordinatorRepo(ctx, req.Project)
	if err != nil {
		return p, err
	}
	p.Repo = repo
	if err := c.studioCoordinatorFirstRoute(ctx, req, &p); err != nil {
		return p, err
	}
	cli, err := studioCoordinatorLookPath(initCLIName("claude"))
	if err == nil {
		cli, err = filepath.Abs(cli)
	}
	if err != nil {
		return p, coordinatorProblem("route", "Claude Code is not found on this device's PATH.")
	}
	p.CLI = cli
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
			sameProject = append(sameProject, l.label)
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
	proposal := studioCoordinatorProposal(repo, rememberedProjectName(repo), known, random4)
	p.Loop, p.Name, p.Project = proposal.ID, proposal.Name, proposal.Project.Project
	if initNameProblem(p.Loop) != nil {
		return p, coordinatorProblem("project", "No loop name can be made from this folder's name.")
	}
	root, err := studioCoordinatorRoot()
	if err != nil {
		return p, err
	}
	home := filepath.Join(root, p.Loop)
	if err := studioCoordinatorHomeProblem(root, home, repo); err != nil {
		return p, err
	}
	p.SetupDir, p.Worktree = filepath.Join(home, "setup"), filepath.Join(home, "worktree")
	p.ConfigPath = filepath.Join(p.SetupDir, config.FileName)
	p.StateDir = filepath.Join(p.SetupDir, "state")
	if err := studioCoordinatorBaseGitlinkProblem(ctx, repo, p.BaseCommit); err != nil {
		return p, err
	}
	if p.Toolchains, err = studioCoordinatorToolchains(ctx, repo, p.BaseCommit, req.Toolchains); err != nil {
		return p, err
	}
	if p.Commands, p.CommandPaths, err = studioCoordinatorCommands(p.Toolchains); err != nil {
		return p, err
	}
	p.Writable = []string{p.Worktree, p.MemoryDir, filepath.Join(p.SetupDir, "briefs")}
	if err := studioCoordinatorRuleFolders(append([]string{p.StateDir}, p.Writable...)); err != nil {
		return p, err
	}
	if err := studioCoordinatorPathProblem(p); err != nil {
		return p, err
	}
	p.Lanes = req.Lanes
	if p.Lanes {
		p.LaneSlots = min(studioCoordinatorLaneSlots, studioCoordinatorLaneMaxActive)
	}
	if len(req.TalksTo) > studioCoordinatorMaxPeers {
		return p, coordinatorProblem("talksTo", "Choose at most %d coordinators to talk to.", studioCoordinatorMaxPeers)
	}
	for _, key := range req.TalksTo {
		i := slices.IndexFunc(loops, func(l studioCoordinatorLoop) bool { return l.key == key })
		if i < 0 || !loops[i].coordinator || !loops[i].live {
			return p, coordinatorProblem("talksTo", "One of the coordinators to talk to is no longer running here; read the choices again.")
		}
		if !slices.ContainsFunc(p.Peers, func(x studioCoordinatorPeer) bool { return x.Key == key }) {
			p.Peers = append(p.Peers, studioCoordinatorPeer{Key: key, Name: loops[i].label})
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
	p.Prompt = prompt.GeneratedPrompt(initCommandPrefix(), commandQuote(p.ConfigPath), p.Task)
	if p.FirstWake, err = studioCoordinatorFirstWake(p); err != nil {
		return p, err
	}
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

func studioCoordinatorPathProblem(p studioCoordinatorPlan) error {
	claude := studioCoordinatorExpectedClaude(p)
	folders := agentWritableFolders(&config.Config{Loop: config.Loop{StateDir: p.StateDir, Agent: config.Agent{Adapter: "claude", Claude: &claude}, Progress: config.Progress{Repositories: []string{p.Repo}}}})
	folders.programs = append(folders.programs, "claude")
	folders.unwritten = true
	executable, err := launchExecutable()
	if err != nil {
		return err
	}
	if err := launchPathError(folders, executable, "studio"); err != nil {
		return coordinatorProblem("project", "The coordinator's supervisor would run with this Studio's PATH and program. Stop Studio with looptender studio stop, then start it as shown here: %v", err)
	}
	return nil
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
	names, paths := []string{"looptender"}, []string{exe}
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

func studioCoordinatorToolchains(ctx context.Context, repo, commit string, asked []string) ([]string, error) {
	found, err := studioCoordinatorCommitToolchains(ctx, repo, commit)
	if err != nil {
		return nil, err
	}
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

const studioCoordinatorLaneNetwork = "Lane network: Looptender adds no limit. Unless the route's own Claude Code settings do, lanes can reach any network address, and may reach the local services of your user on this computer, including this account's stored logins and Looptender's own router."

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
		lanes = fmt.Sprintf("Lanes: on, on the same route; at most %d running, %d a day. When it is idle with fewer than %d working, it is told once that lane slots are free. A wake says so when none has been working for 30 minutes.", studioCoordinatorLaneMaxActive, studioCoordinatorLaneMaxPerDay, p.LaneSlots)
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
	starts := []dockText{txt(fmt.Sprintf("Starts one headless Claude Code session on route %s%s%s, handed to this device's service manager so it outlives Studio.", p.Route.ID, studioCoordinatorRouteLabel(p.Route), studioCoordinatorRouteAccountLabel(p.RouteAccount)))}
	if p.Account.ID != "" {
		starts = []dockText{
			txt(fmt.Sprintf("Starts one headless Claude Code session on %s (%s, %s), for this coordinator only. The standard routes stay as they are.", p.Account.Name, p.Route.Model, p.Route.Effort)),
			txt("The session is handed to this device's service manager so it outlives Studio."),
		}
	}
	lines := []dockText{
		txt(fmt.Sprintf("Creates %s, %s, and the loop %s (%s): at most %d wakes, deadline %d days.", memory, agreement, p.Name, p.Loop, studioCoordinatorMaxSends, int(studioCoordinatorDeadline.Hours()/24))),
		txt(fmt.Sprintf("Creates one detached worktree of %s at %s (commit %s, %s), with no fetch: %s.", p.Repo, p.Base, shortCommit(p.BaseCommit), p.BaseAt.Format("2006-01-02 15:04 UTC"), p.Worktree)),
	}
	lines = append(lines, starts...)
	lines = append(lines,
		txt(lanes),
	)
	if p.Lanes {
		lines = append(lines, txt(studioCoordinatorLaneNetwork))
	}
	lines = append(lines,
		txt("Can run: "+strings.Join(p.Commands, ", ")+". Permission mode: accept edits. Can write: "+strings.Join(p.Writable, ", ")+", and its lanes' handoff and report files."),
		txt("Cannot: skip permission checks, or edit files outside those folders with its edit tools. The commands above run as you, with your access."),
		txt(talks),
		txt(report),
		txt(fmt.Sprintf("Launches: %d of %d in the last 24 hours, this one included. An unknown outcome holds the loop for you and is never retried.", today+1, coordinatorLaunchesPerDay)),
	)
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

func studioCoordinatorRouteAccountLabel(name string) string {
	if name == "" {
		return ""
	}
	return " on " + name
}

func (c *panelChanges) studioCoordinatorAdmission() (string, int, error) {
	dir, err := coordinatorLaunchesDir()
	if err != nil {
		return "", 0, errors.New("The record of coordinator launches cannot be found.")
	}
	if probe := coordinatorLaunchProbe(dir); errors.Is(probe, errCoordinatorLaunchBusy) {
		return dir, 0, errors.New(studioCoordinatorBusyText)
	} else if probe != nil {
		return dir, 0, errors.New("The record of coordinator launches cannot be used, so no launch is counted or started.")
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
	deadline := c.now().Add(studioCoordinatorDeadline)
	ctx, cancel := context.WithTimeout(c.ctx, panelChangeTimeout)
	defer cancel()
	plan, err := c.planStudioCoordinator(ctx, req, random4, deadline)
	if err != nil {
		return studioCoordinatorRefusal(err)
	}
	value, err := panelRandom(32)
	if err != nil {
		return studioCoordinatorRefused("", "A review could not be prepared. Nothing was started.")
	}
	expires := c.now().Add(panelHoldFormTTL)
	c.keep(value, panelForm{session: session, action: studioCoordinatorAction, loop: plan.Loop, digest: plan.Digest, expires: expires, studioCoordinator: &panelStudioCoordinatorReview{req: req, random4: random4, deadline: deadline, plan: plan, launches: today}})
	peers := make([]string, 0, len(plan.Peers))
	for _, x := range plan.Peers {
		peers = append(peers, x.Name)
	}
	preview := &studioCoordinatorPreview{
		Action:       studioCoordinatorAction,
		Title:        fmt.Sprintf("Start %s?", plan.Name),
		Lines:        studioCoordinatorLines(plan, today),
		FirstMessage: plan.FirstWake,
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
	}
	if plan.Account.ID != "" {
		preview.Account, preview.Model, preview.Effort = plan.Account.ID, plan.Route.Model, plan.Route.Effort
	}
	return studioCoordinatorReply{SchemaVersion: studioSchemaVersion, Preview: preview}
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
	slot, today, err := openCoordinatorLaunchSlot(dir, c.now())
	switch {
	case errors.Is(err, errCoordinatorLaunchBusy):
		return studioCoordinatorRefusal(errors.New(studioCoordinatorBusyText))
	case errors.Is(err, errCoordinatorLaunchUnread):
		return studioCoordinatorRefusal(errors.New("The record of coordinator launches cannot be read, so no launch is counted or started."))
	case errors.Is(err, errCoordinatorLaunchCap):
		return studioCoordinatorRefusal(fmt.Errorf("%d coordinators were launched in the last 24 hours, the most a day.", today))
	case err != nil:
		return studioCoordinatorRefusal(fmt.Errorf("The coordinator launch lock cannot be taken: %v.", err))
	}
	defer slot.Release()
	ctx, cancel := context.WithTimeout(c.ctx, panelChangeTimeout)
	plan, err := c.planStudioCoordinator(ctx, review.req, review.random4, review.deadline)
	cancel()
	if err != nil || plan.Digest != review.plan.Digest {
		return studioCoordinatorReviewAgain("Something shown in the review has changed since it was read. Review the launch again; nothing was started.")
	}
	entry := coordinatorLaunchEntry{
		ID: plan.Loop + "-" + strconv.FormatInt(c.now().UnixNano(), 36), At: c.now().UTC(), Loop: plan.Loop, Project: plan.Repo, Route: plan.Route.ID, Account: plan.Account.ID,
		ConfirmedBy: "person", Via: "studio", Session: studioWorkSessionRef(session), Digest: plan.Digest, Steps: []coordinatorLaunchStep{}, Outcome: coordinatorLaunchStarted,
	}
	if err := slot.begin(entry); err != nil {
		return studioCoordinatorRefusal(fmt.Errorf("The launch could not be recorded, so nothing was started: %v.", err))
	}
	result := c.runStudioCoordinatorLaunch(plan, &entry)
	if err := slot.record(entry); err != nil && result.Outcome == "done" {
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
	ctx := gitexec.WithIsolation(withStudioCoordinatorLaunch(c.ctx))
	if err := studioCoordinatorMemory(plan); !step("cortex", err, plan.MemoryDir) {
		return failed("Preparing the Cortex memory", err)
	}
	home := filepath.Dir(plan.Worktree)
	if err := studioCoordinatorMakeHome(home, plan.Repo); !step("home", err, home) {
		return failed("Creating the coordinator's folder", err)
	}
	gitCtx, cancel := context.WithTimeout(ctx, panelChangeTimeout)
	_, err := studioCoordinatorGit(gitCtx, plan.Repo, studioCoordinatorWorktreeArgs(plan)...)
	cancel()
	if !step("worktree", err, plan.Worktree) {
		return failed("Creating the coordinator's worktree", err)
	}
	rep, err := studioCoordinatorInit(ctx, studioCoordinatorInitArgs(plan))
	if !step("init", err, plan.ConfigPath) {
		return failed("Setting up the loop", err)
	}
	if err := studioCoordinatorAgreementMatches(plan); !step("agreement", err, "") {
		return failed("Checking the working agreement against the review", err)
	}
	var cfg *config.Config
	if rep.ConfigPath != plan.ConfigPath {
		err = fmt.Errorf("setup wrote %s, not the reviewed %s", rep.ConfigPath, plan.ConfigPath)
	} else if cfg, err = config.Load(rep.ConfigPath); err == nil {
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
	if err := holdCoordinatorStart(cfg.Loop.StateDir); err != nil {
		step("start", err, "")
		return failed("Holding the loop until its start is confirmed", err)
	}
	uncertain := func(detail, text string) *studioCoordinatorResult {
		step("start", errors.New(detail), "")
		entry.Outcome, entry.Detail = coordinatorLaunchUncertain, detail
		return &studioCoordinatorResult{Outcome: "uncertain", Loop: plan.Loop, Text: text}
	}
	code, msg := studioCoordinatorStart(ctx, rep.ConfigPath)
	if code != exitOK {
		return uncertain(strings.TrimSpace(clip(msg, 300)), "The start of "+plan.Name+" could not be confirmed. The loop is held for you, nothing is retried, and the launch counts against today's cap.")
	}
	if err := liftCoordinatorStartHold(cfg.Loop.StateDir); err != nil {
		return uncertain("the start was acknowledged, but its hold could not be lifted: "+err.Error(), "The supervisor of "+plan.Name+" acknowledged starting, but its hold could not be lifted. The loop is held for you, nothing is retried, and the launch counts against today's cap.")
	}
	step("start", nil, "service manager acknowledged the supervisor")
	entry.Outcome = coordinatorLaunchDone
	return &studioCoordinatorResult{Outcome: "done", Loop: plan.Loop, Text: "The service manager took " + plan.Name + "'s supervisor and it acknowledged starting. Its first turn is not confirmed yet; the loop's page shows it."}
}

func studioCoordinatorRegister(c *panelChanges, cfg *config.Config, cfgPath string) error {
	dir, err := registryDirectory(c.registry)
	if err != nil {
		return err
	}
	stateDir, err := canonicalFuturePath(cfg.Loop.StateDir)
	if err != nil {
		return err
	}
	_, err = registry.Add(dir, cfg.Loop.Name, cfgPath, stateDir)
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

func studioCoordinatorInitArgs(plan studioCoordinatorPlan) []string {
	args := []string{"--non-interactive", "--json", "--agent", "claude", "--role", "coordinator",
		"--name", plan.Loop, "--display-name", plan.Name, "--project", plan.Worktree, "--repository", plan.Repo, "--directory", plan.SetupDir,
		"--task", plan.Task, "--max-sends", strconv.Itoa(studioCoordinatorMaxSends), "--deadline", plan.Deadline.UTC().Format(time.RFC3339),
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
	if plan.LaneSlots > 0 {
		args = append(args, "--lane-slots", strconv.Itoa(plan.LaneSlots))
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

func studioCoordinatorExpectedClaude(plan studioCoordinatorPlan) config.Claude {
	var rules []string
	var cmds []initProfileCommand
	for i, name := range plan.Commands {
		cmds = append(cmds, initProfileCommand{Name: name, Path: plan.CommandPaths[i]})
		for _, v := range []string{name, plan.CommandPaths[i]} {
			if rule := "Bash(" + v + ":*)"; !slices.Contains(rules, rule) {
				rules = append(rules, rule)
			}
		}
	}
	rules = append(rules, nativelane.ClaudeHandoffRules(nativelane.ClaudeAllLanesOutPattern(plan.StateDir))...)
	args := []string{"--allowedTools", strings.Join(rules, ",")}
	for _, d := range plan.Writable[1:] {
		args = append(args, "--add-dir", d)
	}
	env := map[string]string{"PATH": strings.Join(coordinatorPath(plan.CommandPaths[0], plan.CLI, cmds[1:]), string(os.PathListSeparator))}
	if plan.AccountDir != "" {
		env["CLAUDE_CONFIG_DIR"] = plan.AccountDir
	}
	return config.Claude{CLI: plan.CLI, Workdir: plan.Worktree, Model: plan.Route.Model, Effort: plan.Route.Effort, PermissionMode: coordinatorClaudePermission, ExtraArgs: args, Env: env}
}

var studioCoordinatorLoopKeys = map[string][]string{
	"":         {"adapter", "claude", "daemon", "errors", "group", "lanes_own_folders_only", "limits", "name", "progress", "prompt_file", "provider", "report", "state_dir"},
	"daemon":   {"interval"},
	"errors":   {"backoff", "failover_on", "max_reprompts"},
	"limits":   {"deadline", "max_sends"},
	"progress": {"repositories", "stall_after", "min_wake_interval", "max_nudges", "idle_spacing", "lane_slots"},
}

func studioCoordinatorRawProblem(path, report string) error {
	raw, err := snapshot.ReadRegular(path, config.MaxFileBytes)
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return err
	}
	for k := range doc {
		if k != "version" && k != "loop" {
			return fmt.Errorf("its configuration carries %s, which the review did not show", k)
		}
	}
	loop, _ := doc["loop"].(map[string]any)
	got, has := loop["report"]
	switch {
	case report == initReportTelegram && !reflect.DeepEqual(got, map[string]any{"format": initReportTelegram}):
		return errors.New("its reports differ from the review")
	case report != initReportTelegram && has:
		return errors.New("it has reports the review did not show")
	}
	for section, allowed := range studioCoordinatorLoopKeys {
		m := loop
		if section != "" {
			m, _ = loop[section].(map[string]any)
		}
		for k := range m {
			if !slices.Contains(allowed, k) {
				return fmt.Errorf("its configuration carries %s %s, which the review did not show", section, k)
			}
		}
	}
	return nil
}

func studioCoordinatorProfileMatches(cfg *config.Config, plan studioCoordinatorPlan) error {
	if err := studioCoordinatorRawProblem(plan.ConfigPath, plan.Report); err != nil {
		return err
	}
	l := cfg.Loop
	if l.Agent.Adapter != "claude" || l.Agent.Provider != "claude-code" || l.Claude == nil || l.Codex != nil || l.BB != nil || l.Cursor != nil || l.Antigravity != nil {
		return errors.New("the loop is not one headless Claude Code route")
	}
	if want := studioCoordinatorExpectedClaude(plan); !reflect.DeepEqual(*l.Claude, want) {
		return errors.New("its Claude Code route, arguments, writable folders or environment differ from the review")
	}
	if l.Name != plan.Loop || l.StateDir != plan.StateDir || l.PromptFile != filepath.Join(plan.SetupDir, "prompt.md") || l.Prompt != "" || l.PromptGoal || l.PromptContext {
		return errors.New("its name, state folder or prompt differ from the review")
	}
	if l.Progress.LaneSlots != plan.LaneSlots {
		return errors.New("its lane slots differ from the review")
	}
	if !l.LanesOwnFoldersOnly {
		return errors.New("its lanes would inherit the coordinator's folders")
	}
	deadline, derr := time.Parse(time.RFC3339, l.Limits.Deadline)
	if l.Limits.MaxSends != studioCoordinatorMaxSends || derr != nil || !deadline.Equal(plan.Deadline) {
		return errors.New("its wake cap or deadline is not the reviewed one")
	}
	if len(l.Errors.FailoverOn) != 0 || l.Fallbacks != "" || l.Routes != "" || len(l.RoutesAllow) != 0 || l.RouteProfile != "" || cfg.FallbackSet != nil {
		return errors.New("it has fallback routes the review did not show")
	}
	if !slices.Equal(l.Progress.Repositories, []string{plan.Repo}) {
		return errors.New("its repositories differ from the review")
	}
	raw, err := snapshot.ReadRegular(filepath.Join(plan.SetupDir, "prompt.md"), config.MaxFileBytes)
	if err != nil || string(raw) != plan.Prompt {
		return errors.New("its prompt differs from the review")
	}
	m, err := prompt.ComposeWakeWith(l, studioCoordinatorWakeFacts(plan))
	if err != nil || m.Text != plan.FirstWake {
		return errors.New("its first wake differs from the one the review showed")
	}
	return nil
}

func studioCoordinatorWakeFacts(p studioCoordinatorPlan) prompt.WakeFacts {
	return prompt.WakeFacts{NoChildren: !p.Lanes}
}

func studioCoordinatorFirstWake(p studioCoordinatorPlan) (string, error) {
	text := prompt.CurrentWakeText(p.Prompt, studioCoordinatorWakeFacts(p))
	m, err := prompt.ComposeGoal(config.Loop{Name: p.Loop, StateDir: p.StateDir, PromptFile: "prompt.md", Progress: config.Progress{Repositories: []string{p.Repo}}}, text)
	if err != nil {
		return "", coordinatorProblem("project", "The first wake cannot be composed: %v.", err)
	}
	return m.Text, nil
}

func studioCoordinatorAgreementMatches(plan studioCoordinatorPlan) error {
	show := agreementShow(plan.AgreementDir, plan.Slug)
	if show.Status != agreementStatusConfirmed || show.Agreement == nil {
		return fmt.Errorf("the project's working agreement is %s, not confirmed", show.Status)
	}
	got, want := *show.Agreement, plan.Agreement
	if plan.AgreementNew {
		got.AnsweredAt, want.AnsweredAt = "", ""
	}
	if !reflect.DeepEqual(got, want) {
		return errors.New("the project's working agreement differs from the one the review showed")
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
	loops := c.studioCoordinatorLoops()
	for _, peer := range plan.Peers {
		i := slices.IndexFunc(f.Entries, func(e registry.Entry) bool { return dockKey(e.ID) == peer.Key })
		if i < 0 {
			return fmt.Errorf("%s is no longer registered", peer.Name)
		}
		j := slices.IndexFunc(loops, func(l studioCoordinatorLoop) bool { return l.key == peer.Key })
		if j < 0 || !loops[j].coordinator || !loops[j].live || loops[j].label != peer.Name || loops[j].loop != f.Entries[i].Loop {
			return fmt.Errorf("%s is no longer a running coordinator", peer.Name)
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

func studioCoordinatorProposal(repo, remembered string, known []coordname.KnownLoop, random4 string) coordname.Proposal {
	proposal := coordname.Propose(coordname.Facts{Folder: repo, Remembered: remembered}, studioCoordinatorProvider, known, random4, "")
	folder := coordname.ProposedProject(coordname.Facts{Folder: repo}).Project
	stem := coordname.ProjectSlug(folder, coordname.Facts{Folder: repo}, random4)
	taken := coordname.TakenNumbers(proposal.Project.Project, known)
	for n := range coordname.TakenNumbers(folder, known) {
		taken[n] = true
	}
	ids := map[string]bool{}
	for _, l := range known {
		ids[l.Loop] = true
	}
	n := 1
	for n < 1000 && (taken[n] || ids[coordname.ID(stem, n, nil)]) {
		n++
	}
	proposal.Number = n
	proposal.Name = coordname.Name(proposal.Project.Project, studioCoordinatorProvider, n)
	proposal.ID = coordname.ID(stem, n, ids)
	return proposal
}
