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
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

const (
	studioWorkNewPrefix     = "api/v2/work/new/"
	studioWorkNewPrepare    = "api/v2/work/new/prepare"
	studioWorkNewConfirm    = "api/v2/work/new/confirm"
	studioWorkNewMaxBody    = 72 << 10
	studioWorkNewMaxBrief   = 64 << 10
	studioWorkNewAction     = "launch_lane"
	studioWorkNewRefusal    = "refused: starting work requires a person's own local Studio session on this device"
	studioWorkAuditFileName = "work-launches.json"
	studioWorkAuditLock     = "work-launches"
	studioWorkAuditVersion  = 1
	studioWorkAuditMax      = 200
)

type studioWorkNewPrepareRequest struct {
	Kind   string `json:"kind,omitempty"`
	Parent string `json:"parent"`
	ID     string `json:"id,omitempty"`
	Repo   string `json:"repo"`
	Base   string `json:"base,omitempty"`
	Branch string `json:"branch"`
	Route  string `json:"route,omitempty"`
	Brief  string `json:"brief"`
}

type studioWorkNewConfirmRequest struct {
	Action               string `json:"action,omitempty"`
	ConfirmStrongerRoute bool   `json:"confirmStrongerRoute,omitempty"`
}

const (
	studioWorkStrongerUnconfirmed = "This lane uses a stronger route than its parent loop, or one Looptender cannot compare with it, and requires explicit confirmation (confirmStrongerRoute: true). Review again; nothing was started."
	studioWorkStrongerSinceReview = "The parent loop's route changed since this review so the lane route is now stronger or cannot be compared. Review again; nothing was started."
)

type studioWorkCaps struct {
	Running   int `json:"running"`
	MaxActive int `json:"maxActive"`
	Today     int `json:"today"`
	MaxPerDay int `json:"maxPerDay"`
}

type studioWorkNewPreview struct {
	Action               string         `json:"action"`
	Key                  string         `json:"key"`
	Title                string         `json:"title"`
	Lines                []dockText     `json:"lines"`
	Confirm              string         `json:"confirm"`
	Form                 string         `json:"form"`
	ExpiresAt            time.Time      `json:"expiresAt"`
	Kind                 string         `json:"kind"`
	Parent               string         `json:"parent"`
	ParentName           string         `json:"parentName"`
	ID                   string         `json:"id"`
	Route                string         `json:"route"`
	RouteModel           string         `json:"routeModel,omitempty"`
	RouteEffort          string         `json:"routeEffort,omitempty"`
	RouteSource          string         `json:"routeSource"`
	Branch               string         `json:"branch"`
	Base                 string         `json:"base"`
	BriefDigest          string         `json:"briefDigest"`
	Caps                 studioWorkCaps `json:"caps"`
	StrongerRoute        bool           `json:"strongerRoute"`
	StrongerRouteWarning string         `json:"strongerRouteWarning,omitempty"`
	Warnings             []string       `json:"warnings,omitempty"`
}

type studioWorkNewResult struct {
	Outcome string          `json:"outcome"`
	Text    string          `json:"text"`
	Field   string          `json:"field,omitempty"`
	Retry   bool            `json:"retry,omitempty"`
	Lane    *studioWorkLane `json:"lane,omitempty"`
}

type studioWorkNewReply struct {
	SchemaVersion int                   `json:"schemaVersion"`
	Preview       *studioWorkNewPreview `json:"preview,omitempty"`
	Result        *studioWorkNewResult  `json:"result,omitempty"`
}

type panelStudioWorkNewReview struct {
	entry         registry.Entry
	stateDir      string
	loopName      string
	id            string
	repo          string
	base          string
	branch        string
	route         string
	routeSource   string
	routeDigest   string
	agent         config.Agent
	brief         string
	briefDigest   string
	controlDigest string
	maxActive     int
	maxPerDay     int
	strongerRoute bool
}

type studioWorkAuditEntry struct {
	At                     time.Time `json:"at"`
	Kind                   string    `json:"kind"`
	Loop                   string    `json:"loop"`
	LaneID                 string    `json:"laneId"`
	Route                  string    `json:"route"`
	StrongerRouteConfirmed bool      `json:"strongerRouteConfirmed,omitempty"`
	ConfirmedBy            string    `json:"confirmedBy"`
	Via                    string    `json:"via"`
	Session                string    `json:"session"`
	BriefDigest            string    `json:"briefDigest"`
	Outcome                string    `json:"outcome"`
}

type studioWorkAuditFile struct {
	Version int                    `json:"version"`
	Entries []studioWorkAuditEntry `json:"entries"`
}

type studioRouteSpec struct {
	Provider string
	Model    string
	Effort   string
	Unread   string
}

func isStudioWorkNewPath(rest string) bool {
	return rest == studioWorkNewPrepare || rest == studioWorkNewConfirm || isStudioCoordinatorPath(rest) || isStudioNamesChangePath(rest)
}

func isStudioWorkNewRequestPath(urlPath string) bool {
	for _, p := range []string{studioWorkNewPrepare, studioWorkNewConfirm, studioCoordinatorPrepare, studioCoordinatorConfirm} {
		if strings.HasSuffix(urlPath, "/"+p) {
			return true
		}
	}
	return false
}

func (c *panelChanges) isStrictPersonSession(session string) bool {
	return c != nil && c.isPersonCaller() && c.personSession != nil && c.personSession(session)
}

func studioWorkRefused(text string) studioWorkNewReply {
	return studioWorkNewReply{
		SchemaVersion: studioSchemaVersion,
		Result:        &studioWorkNewResult{Outcome: "refused", Text: text},
	}
}

func studioWorkRefusedAt(field, text string) studioWorkNewReply {
	reply := studioWorkRefused(text)
	reply.Result.Field = field
	return reply
}

func studioWorkReviewAgain(text string) studioWorkNewReply {
	return studioWorkNewReply{
		SchemaVersion: studioSchemaVersion,
		Result:        &studioWorkNewResult{Outcome: "review_again", Text: text, Retry: true},
	}
}

func decodeStudioWorkPrepareRequest(body io.Reader) (studioWorkNewPrepareRequest, bool) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return studioWorkNewPrepareRequest{}, false
	}
	var req studioWorkNewPrepareRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return studioWorkNewPrepareRequest{}, false
	}
	return req, true
}

func decodeStudioWorkConfirmRequest(body io.Reader) (studioWorkNewConfirmRequest, bool) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return studioWorkNewConfirmRequest{}, false
	}
	var req studioWorkNewConfirmRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return studioWorkNewConfirmRequest{}, false
	}
	if req.Action != "" && req.Action != studioWorkNewAction {
		return studioWorkNewConfirmRequest{}, false
	}
	return req, true
}

func (c *panelChanges) serveStudioWorkNew(w http.ResponseWriter, r *http.Request, rest, session string) {
	if !c.isStrictPersonSession(session) {
		http.Error(w, studioWorkNewRefusal, http.StatusForbidden)
		return
	}
	step := strings.TrimPrefix(rest, studioWorkNewPrefix)
	if (step != "prepare" && step != "confirm") || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	var reply studioWorkNewReply
	if step == "prepare" {
		value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		req, ok := decodeStudioWorkPrepareRequest(http.MaxBytesReader(w, r.Body, studioWorkNewMaxBody))
		if !ok {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		reply = c.prepareStudioWorkNew(session, req)
	} else {
		req, ok := decodeStudioWorkConfirmRequest(http.MaxBytesReader(w, r.Body, panelMaxBody))
		if !ok {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		reply = c.confirmStudioWorkNew(session, r.Header.Get(panelFormHeader), req)
	}
	reply.SchemaVersion = studioSchemaVersion
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

func studioWorkValidRef(ref string) bool {
	if ref == "" || len(ref) > 200 || !utf8.ValidString(ref) || strings.HasPrefix(ref, "-") || strings.Contains(ref, "..") {
		return false
	}
	for _, r := range ref {
		if r <= 0x20 || r == 0x7f || strings.ContainsRune("~^:?*[\\", r) {
			return false
		}
	}
	return true
}

func studioLaneBranchOK(branch string) bool {
	return studioWorkValidRef(branch) && nativelane.PublishableBranch(branch)
}

func studioWorkDeriveID(branch string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(branch) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if b.Len() > 0 && !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 40 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

func studioWorkDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func studioWorkControlDigest(ctrl control.File) string {
	b, _ := json.Marshal(ctrl)
	return studioWorkDigest(b)
}

func studioWorkRouteDigest(route string, agent config.Agent) string {
	b, _ := json.Marshal(struct {
		Route string       `json:"route"`
		Agent config.Agent `json:"agent"`
	}{Route: route, Agent: agent})
	return studioWorkDigest(b)
}

func studioWorkParentRepos(cfg *config.Config) []string { return nativelane.LoopRepos(cfg) }

func studioWorkRepoAllowed(cfg *config.Config, repo string) bool {
	return nativelane.RepoAllowed(nativelane.LoopRepos(cfg), repo)
}

func studioWorkParentHoldReason(cfg *config.Config, now time.Time) (control.File, string) {
	if record, changed := configChanged(cfg); changed {
		return control.File{}, record.note()
	}
	ctrl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return control.File{}, "The parent loop's control record could not be read. Nothing was started."
	}
	if arch, aerr := control.LoadArchive(cfg.Loop.StateDir); aerr != nil || (arch != nil && control.Archived(arch, ctrl)) {
		return ctrl, "The parent loop is archived. Nothing was started."
	}
	switch {
	case ctrl.SupersededBy != "":
		return ctrl, "The parent loop has been superseded. Nothing was started."
	case ctrl.Stop:
		return ctrl, "The parent loop has a stop requested. Nothing was started."
	case ctrl.Paused:
		return ctrl, "The parent loop is paused. Resume it first; nothing was started."
	case ctrl.AwaitingUser:
		return ctrl, "The parent loop is waiting for a person. Resolve its hold first; nothing was started."
	case ctrl.Completed:
		return ctrl, "The parent loop is completed. Nothing was started."
	case !ctrl.Enabled:
		return ctrl, "The parent loop is disabled. Nothing was started."
	}
	if st, err := state.Load(cfg.Loop.StateDir); err == nil {
		if !st.LimitResetsAt.IsZero() && st.LimitResetsAt.After(now) {
			return ctrl, "The parent loop is waiting on a rate limit. Nothing was started."
		}
	}
	return ctrl, ""
}

func studioWorkAgentFromStandardRoute(cfg *config.Config, rt config.Route, repo string) (config.Agent, error) {
	if rt.Disabled {
		return config.Agent{}, fmt.Errorf("route %q is disabled in the standard route list", rt.ID)
	}
	if rt.Provider != "claude-code" {
		return config.Agent{}, fmt.Errorf("route %q uses provider %q; this build runs headless Claude Code lanes only", rt.ID, rt.Provider)
	}
	if rt.Enter != config.EnterHeadless {
		return config.Agent{}, fmt.Errorf("route %q uses enter %q; Looptender lanes require enter: headless", rt.ID, rt.Enter)
	}
	if billing.Of(rt.Billing) == billing.Metered {
		return config.Agent{}, nativelane.ErrMetered
	}
	env := map[string]string{}
	if rt.AccountDir != "" {
		env["CLAUDE_CONFIG_DIR"] = rt.AccountDir
	}
	if len(env) == 0 {
		env = nil
	}
	cli := "claude"
	var permMode string
	var maxBudget float64
	var extraArgs []string
	if cfg != nil && cfg.Loop.Claude != nil {
		if cfg.Loop.Claude.CLI != "" {
			cli = cfg.Loop.Claude.CLI
		}
		permMode = cfg.Loop.Claude.PermissionMode
		maxBudget = cfg.Loop.Claude.MaxBudgetUSD
		extraArgs = append([]string(nil), cfg.Loop.Claude.ExtraArgs...)
	}
	agent := config.Agent{
		Adapter:  "claude",
		Provider: "claude-code",
		Group:    rt.Group,
		Account:  rt.Account,
		Billing:  rt.Billing,
		Claude: &config.Claude{
			CLI:            cli,
			Workdir:        repo,
			Model:          rt.Model,
			Effort:         rt.Effort,
			PermissionMode: permMode,
			MaxBudgetUSD:   maxBudget,
			ExtraArgs:      extraArgs,
			Env:            env,
		},
	}
	return agent, nil
}

func studioWorkLoadStandardRoutes(accountsDir string) (*config.Routes, error) {
	path, err := config.StandardRoutesPath()
	if err != nil {
		return nil, err
	}
	std, err := config.LoadRoutes(path)
	if err != nil {
		return nil, err
	}
	if std == nil || len(std.Routes) == 0 {
		return std, nil
	}
	if dir, err := accountsDirectory(accountsDir); err == nil {
		if routing, err := accounts.LoadRouting(dir); err == nil && routing.DefaultRouteOrder {
			if cat, err := accounts.Load(dir); err == nil {
				saved, _ := accounts.LoadOrder(dir)
				order := accounts.Ordered(cat, saved)
				projected := accounts.ProjectRouteOrder(order, std.Routes)
				byID := make(map[string]config.Route, len(std.Routes))
				for _, rt := range std.Routes {
					byID[rt.ID] = rt
				}
				reordered := make([]config.Route, 0, len(projected))
				for _, id := range projected {
					if rt, ok := byID[id]; ok {
						reordered = append(reordered, rt)
					}
				}
				if len(reordered) == len(std.Routes) {
					cp := *std
					cp.Routes = reordered
					return &cp, nil
				}
			}
		}
	}
	return std, nil
}

func studioWorkRoutesFor(cfg *config.Config, accountsDir string) (*config.Routes, error) {
	std, err := studioWorkLoadStandardRoutes(accountsDir)
	if err != nil || std == nil {
		return std, err
	}
	narrowed, ok := std.ForProfile(cfg.Loop.RouteProfile)
	if !ok {
		return nil, errors.New(config.ProfileMissingText(cfg.Loop.RouteProfile))
	}
	return narrowed, nil
}

func (c *panelChanges) resolveStudioWorkRoute(cfg *config.Config, lanes nativelane.File, requested, repo string) (routeID, source string, agent config.Agent, err error) {
	req := strings.TrimSpace(requested)
	accountsDir := ""
	if c.reader != nil {
		accountsDir = c.reader.accountsDir
	}
	if req == "" || req == "default" || req == "standard" {
		var refusal error
		std, serr := studioWorkRoutesFor(cfg, accountsDir)
		if serr == nil && std != nil {
			for _, rt := range std.Routes {
				if rt.Disabled || rt.Provider != "claude-code" || rt.Enter != config.EnterHeadless {
					continue
				}
				a, aerr := studioWorkAgentFromStandardRoute(cfg, rt, repo)
				if aerr == nil {
					aerr = studioLaneSettingsRefusal(cfg, lanes, a, rt.ID)
				}
				if aerr == nil {
					return rt.ID, "standard", a, nil
				}
				refusal = aerr
			}
		}
		if a, ok := nativelane.RouteResolver(cfg)("primary"); ok {
			aerr := studioLaneSettingsRefusal(cfg, lanes, a, "primary")
			if aerr == nil {
				return "primary", "loop", a, nil
			}
			refusal = aerr
		}
		if refusal != nil {
			return "", "", config.Agent{}, studioPlainRefusal("Neither the standard route list nor this loop's first route can run a lane here. " + studioPlainLaneRefusal(refusal, "The first route").Error())
		}
		return "", "", config.Agent{}, errors.New("no supported enabled headless Claude Code or Codex route is available in the standard route list or on the parent loop")
	}
	if a, ok := nativelane.RouteResolver(cfg)(req); ok {
		if aerr := studioLaneSettingsRefusal(cfg, lanes, a, req); aerr != nil {
			return "", "", config.Agent{}, aerr
		}
		return req, "loop", a, nil
	}
	std, serr := studioWorkRoutesFor(cfg, accountsDir)
	if serr == nil && std != nil {
		if rt, ok := std.Find(req); ok {
			a, aerr := studioWorkAgentFromStandardRoute(cfg, rt, repo)
			if aerr == nil {
				aerr = studioLaneSettingsRefusal(cfg, lanes, a, rt.ID)
			}
			if aerr != nil {
				return "", "", config.Agent{}, aerr
			}
			return rt.ID, "standard", a, nil
		}
	}
	if profile := cfg.Loop.RouteProfile; profile != "" {
		return "", "", config.Agent{}, fmt.Errorf("route %q is not in route profile %s, which the parent loop keeps to, or an enabled route on this loop", req, profile)
	}
	return "", "", config.Agent{}, fmt.Errorf("route %q is not in the standard route list or an enabled route on this loop", req)
}

func (c *panelChanges) resolveStudioWorkRouteFromSource(cfg *config.Config, source, routeID, repo string) (config.Agent, error) {
	switch source {
	case "loop":
		a, ok := nativelane.RouteResolver(cfg)(routeID)
		if !ok {
			return config.Agent{}, fmt.Errorf("route %q is no longer an enabled route on this loop", routeID)
		}
		if err := studioLaneRouteRefusal(&a, routeID); err != nil {
			return config.Agent{}, err
		}
		return a, nil
	case "standard":
		accountsDir := ""
		if c.reader != nil {
			accountsDir = c.reader.accountsDir
		}
		std, err := studioWorkRoutesFor(cfg, accountsDir)
		if err != nil || std == nil {
			return config.Agent{}, errors.New("standard route list unavailable")
		}
		rt, ok := std.Find(routeID)
		if !ok {
			return config.Agent{}, fmt.Errorf("route %q is no longer in the routes this loop may use", routeID)
		}
		return studioWorkAgentFromStandardRoute(cfg, rt, repo)
	default:
		return config.Agent{}, fmt.Errorf("unknown route source %q", source)
	}
}

func studioWorkAgentSpec(a config.Agent) studioRouteSpec {
	spec := studioRouteSpec{Provider: a.Provider, Effort: a.Effort()}
	if !a.EffortReadable() {
		spec.Unread = fmt.Sprintf("%q", a.Codex.ExtraArgs)
	}
	switch {
	case a.Claude != nil:
		if spec.Provider == "" {
			spec.Provider = "claude-code"
		}
		spec.Model = a.Claude.Model
	case a.Codex != nil:
		if spec.Provider == "" {
			spec.Provider = "codex"
		}
		spec.Model = a.Codex.Model
	case a.BB != nil:
		spec.Model = a.BB.Model
	case a.Cursor != nil:
		if spec.Provider == "" {
			spec.Provider = "cursor"
		}
		spec.Model = a.Cursor.Model
	}
	return spec
}

func studioWorkModelTier(model string) (family string, tier int, ok bool) {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" {
		return "", 0, false
	}
	switch {
	case strings.Contains(m, "fable"):
		return "claude", 4, true
	case strings.Contains(m, "opus"):
		return "claude", 3, true
	case strings.Contains(m, "sonnet"):
		return "claude", 2, true
	case strings.Contains(m, "haiku"):
		return "claude", 1, true
	case strings.Contains(m, "claude"):
		return "", 0, false
	case strings.Contains(m, "carbon"):
		return "gemini", 4, true
	case strings.Contains(m, "neon"), strings.Contains(m, "argon"):
		return "gemini", 3, true
	case strings.Contains(m, "hydrogen"):
		return "gemini", 2, true
	case strings.Contains(m, "flash-lite"):
		return "gemini", 1, true
	case strings.Contains(m, "flash"):
		return "gemini", 2, true
	case strings.Contains(m, "gemini") && strings.Contains(m, "pro"):
		return "gemini", 3, true
	case strings.Contains(m, "mini"), strings.Contains(m, "nano"):
		return "openai", 1, true
	case strings.Contains(m, "codex"), strings.Contains(m, "gpt-"):
		if strings.Contains(m, "pro") {
			return "openai", 3, true
		}
		return "openai", 2, true
	}
	return "", 0, false
}

func studioWorkClaudeModel(spec studioRouteSpec) (named, recognised bool) {
	family, _, _ := studioWorkModelTier(spec.Model)
	recognised = family == "claude"
	named = strings.TrimSpace(spec.Model) != "" && (recognised || spec.Provider == "claude-code" || strings.Contains(strings.ToLower(spec.Model), "claude"))
	return named, recognised
}

func studioRouteStrongerThan(lane, parent studioRouteSpec) (bool, string) {
	lf, lt, lok := studioWorkModelTier(lane.Model)
	pf, pt, pok := studioWorkModelTier(parent.Model)
	if lok && pok && lf == pf {
		if lt > pt {
			return true, fmt.Sprintf("Selected lane route (%s) uses a stronger model than the parent loop (%s). Explicit confirmation is required.", studioWorkSpecLabel(lane), studioWorkSpecLabel(parent))
		}
		if lt < pt {
			return false, ""
		}
	}
	sameModel := lane.Model != "" && parent.Model != "" && strings.EqualFold(lane.Model, parent.Model)
	sameTier := lok && pok && lf == pf && lt == pt
	sameProvider := lane.Provider != "" && lane.Provider == parent.Provider
	laneUnnamed, parentUnnamed := strings.TrimSpace(lane.Model) == "", strings.TrimSpace(parent.Model) == ""
	if sameProvider && laneUnnamed != parentUnnamed {
		unnamed := "the parent loop"
		if laneUnnamed {
			unnamed = "the lane route"
		}
		return true, fmt.Sprintf("Looptender cannot compare the selected lane route (%s) with the parent loop (%s) because %s names no model. Explicit confirmation is required.", studioWorkSpecLabel(lane), studioWorkSpecLabel(parent), unnamed)
	}
	if sameModel || sameTier || (sameProvider && laneUnnamed && parentUnnamed) {
		le, pe := strings.ToLower(strings.TrimSpace(lane.Effort)), strings.ToLower(strings.TrimSpace(parent.Effort))
		if le == pe && lane.Unread == parent.Unread {
			return false, ""
		}
		lr, pr := config.EffortRank(le), config.EffortRank(pe)
		unranked := lane.Unread != "" || parent.Unread != "" || lr < 0 || pr < 0
		if unranked && (lane.Provider == "codex" || parent.Provider == "codex") {
			unknown := "the parent loop's"
			if lane.Unread != "" || lr < 0 {
				unknown = "the lane route's"
			}
			return true, fmt.Sprintf("Looptender cannot compare the effort of the selected lane route (%s) with the parent loop (%s) because %s effort is not stated or cannot be ranked. Explicit confirmation is required.", studioWorkSpecLabel(lane), studioWorkSpecLabel(parent), unknown)
		}
		if !unranked && lr > pr {
			return true, fmt.Sprintf("Selected lane route (%s) uses higher effort than the parent loop (%s). Explicit confirmation is required.", studioWorkSpecLabel(lane), studioWorkSpecLabel(parent))
		}
		return false, ""
	}
	laneNamed, laneRecognised := studioWorkClaudeModel(lane)
	parentNamed, parentRecognised := studioWorkClaudeModel(parent)
	if laneNamed && parentNamed && (!laneRecognised || !parentRecognised) {
		unknown := lane.Model
		if laneRecognised {
			unknown = parent.Model
		}
		return true, fmt.Sprintf("Looptender does not recognise %s, so it cannot tell whether the selected lane route (%s) is stronger than the parent loop (%s). Explicit confirmation is required.", unknown, studioWorkSpecLabel(lane), studioWorkSpecLabel(parent))
	}
	return false, ""
}

func studioWorkSpecLabel(s studioRouteSpec) string {
	switch {
	case s.Model != "" && s.Effort != "":
		return s.Model + " (" + s.Effort + ")"
	case s.Model != "":
		return s.Model
	case s.Effort != "":
		return s.Effort
	default:
		return "default route"
	}
}

func (c *panelChanges) prepareStudioWorkNew(session string, req studioWorkNewPrepareRequest) studioWorkNewReply {
	kind := strings.TrimSpace(req.Kind)
	if kind == "" {
		kind = "lane"
	}
	if kind == "coordinator" {
		return studioWorkRefused("Starting a new top-level coordinator from Studio is not available in this build. Run `looptender init` from a terminal or start a lane under an existing coordinator.")
	}
	if kind != "lane" {
		return studioWorkRefused("Unsupported work kind. Choose \"lane\".")
	}
	if !panelKeyPattern.MatchString(req.Parent) {
		return studioWorkRefusedAt("parent", "Choose the coordinator this lane belongs to.")
	}
	entry, _, _, ok := panelEntry(c.registry, req.Parent)
	if !ok {
		return studioWorkRefusedAt("parent", "This coordinator is not registered on this device. Choose another. Nothing was started.")
	}
	cfg, ok := clientConfig(entry)
	if !ok {
		return studioWorkRefused("The parent loop's configuration could not be read. Nothing was started.")
	}
	now := c.now().UTC()
	ctrl, holdReason := studioWorkParentHoldReason(cfg, now)
	if holdReason != "" {
		return studioWorkRefusedAt("parent", holdReason)
	}
	if !studioWorkRepoAllowed(cfg, req.Repo) {
		return studioWorkRefusedAt("repo", "Choose one of this coordinator's own repositories. A lane cannot work in another project's repository. Nothing was started.")
	}
	repo := filepath.Clean(req.Repo)
	base := req.Base
	if base == "" {
		base = studioWorkRepoChoice(context.Background(), studioRunGit, repo).DefaultBase
	}
	if !studioWorkValidRef(base) {
		return studioWorkRefusedAt("base", "Choose the branch to start from, such as origin/main. Nothing was started.")
	}
	branch := strings.TrimSpace(req.Branch)
	if !studioLaneBranchOK(branch) {
		return studioWorkRefusedAt("branch", "Name the new branch with letters, digits, '-', '_', '.' and '/' only, such as lane/fix-docs-links. It is published in the lane's record. Nothing was started.")
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = studioWorkDeriveID(branch)
	}
	if !nativelane.ValidID(id) {
		return studioWorkRefusedAt("id", "A lane ID is 1 to 40 lowercase letters, digits or dashes, such as fix-docs-links.")
	}
	if len(req.Brief) > studioWorkNewMaxBrief || strings.TrimSpace(req.Brief) == "" {
		return studioWorkRefusedAt("brief", fmt.Sprintf("Describe the task for the lane, in at most %d KiB.", studioWorkNewMaxBrief>>10))
	}
	lf, _, err := nativelane.Load(cfg.Loop.StateDir)
	if err != nil {
		return studioWorkRefused("The parent loop's lanes record could not be read. Nothing was started.")
	}
	if !lf.Enabled {
		return studioWorkRefusedAt("parent", "Lanes are not turned on for this coordinator. A person turns them on from a terminal with `looptender lanes enable`. Nothing was started.")
	}
	running := nativelane.ActiveOrUnknown(lf)
	today := nativelane.SpawnedSince(lf, now.Add(-24*time.Hour))
	switch {
	case len(lf.Lanes) >= nativelane.MaxLanes:
		return studioWorkRefused(fmt.Sprintf("The lanes record holds %d lanes, its limit. Nothing was started.", nativelane.MaxLanes))
	case running >= lf.MaxActive:
		return studioWorkRefused(fmt.Sprintf("Cap reached: %d of %d lanes running or unknown. Wait for a lane to finish before starting another.", running, lf.MaxActive))
	case today >= lf.MaxPerDay:
		return studioWorkRefused(fmt.Sprintf("Daily cap reached: %d of %d lanes started in the last 24 hours. Nothing was started.", today, lf.MaxPerDay))
	}
	if _, dup := lf.Find(id); dup {
		return studioWorkRefusedAt("id", fmt.Sprintf("This coordinator already has a lane called %q. Choose another lane ID or branch name.", id))
	}
	if admitted, reason := lanesAdmitted(); !admitted {
		return studioWorkRefused("Deferred by machine load admission: " + strings.TrimPrefix(reason, "deferred: ") + ". Nothing was started.")
	}
	routeID, routeSource, agent, err := c.resolveStudioWorkRoute(cfg, lf, req.Route, repo)
	if err != nil {
		return studioWorkRefusedAt("route", studioRouteUnavailable(err))
	}
	if err := studioRouteLimitRefusal(cfg.Loop.StateDir, routeID, now); err != nil {
		return studioWorkRefusedAt("route", err.Error())
	}
	laneSpec := studioWorkAgentSpec(agent)
	parentSpec := studioWorkAgentSpec(cfg.Loop.Agent)
	stronger, strongerWarning := studioRouteStrongerThan(laneSpec, parentSpec)
	briefDigest := studioWorkDigest([]byte(req.Brief))
	routeDigest := studioWorkRouteDigest(routeID, agent)
	controlDigest := studioWorkControlDigest(ctrl)

	lines := []dockText{
		txt(fmt.Sprintf("Creates a git worktree on new branch %s from %s and starts one bounded headless %s lane (%s) under %s.", branch, base, studioProviderName(nativelane.RouteProvider(agent)), id, entry.Loop)),
		txt(fmt.Sprintf("Route: %s (%s, from %s). Caps: %d of %d running · %d of %d today.", routeID, studioWorkSpecLabel(laneSpec), routeSource, running, lf.MaxActive, today, lf.MaxPerDay)),
		txt("Brief digest: " + briefDigest + ". The lane receives no Looptender authority and cannot spawn lanes or widen permissions."),
	}
	var warnings []string
	if stronger {
		lines = append(lines, txt("Warning: "+strongerWarning))
		warnings = append(warnings, strongerWarning)
	}
	value, err := panelRandom(32)
	if err != nil {
		return studioWorkRefused("A review could not be prepared. Nothing was started.")
	}
	expires := c.now().Add(panelHoldFormTTL)
	review := &panelStudioWorkNewReview{
		entry:         entry,
		stateDir:      cfg.Loop.StateDir,
		loopName:      cfg.Loop.Name,
		id:            id,
		repo:          repo,
		base:          base,
		branch:        branch,
		route:         routeID,
		routeSource:   routeSource,
		routeDigest:   routeDigest,
		agent:         agent,
		brief:         req.Brief,
		briefDigest:   briefDigest,
		controlDigest: controlDigest,
		maxActive:     lf.MaxActive,
		maxPerDay:     lf.MaxPerDay,
		strongerRoute: stronger,
	}
	c.keep(value, panelForm{
		session:       session,
		key:           req.Parent,
		action:        studioWorkNewAction,
		id:            entry.ID,
		loop:          entry.Loop,
		digest:        controlDigest,
		expires:       expires,
		studioWorkNew: review,
	})
	confirmLabel := "Confirm on this device"
	if stronger {
		confirmLabel = "Confirm stronger route on this device"
	}
	return studioWorkNewReply{
		SchemaVersion: studioSchemaVersion,
		Preview: &studioWorkNewPreview{
			Action:               studioWorkNewAction,
			Key:                  req.Parent,
			Title:                fmt.Sprintf("Start lane %s under %s?", id, entry.Loop),
			Lines:                lines,
			Confirm:              confirmLabel,
			Form:                 value,
			ExpiresAt:            expires,
			Kind:                 "lane",
			Parent:               req.Parent,
			ParentName:           entry.Loop,
			ID:                   id,
			Route:                routeID,
			RouteModel:           laneSpec.Model,
			RouteEffort:          laneSpec.Effort,
			RouteSource:          routeSource,
			Branch:               branch,
			Base:                 base,
			BriefDigest:          briefDigest,
			Caps:                 studioWorkCaps{Running: running, MaxActive: lf.MaxActive, Today: today, MaxPerDay: lf.MaxPerDay},
			StrongerRoute:        stronger,
			StrongerRouteWarning: strongerWarning,
			Warnings:             warnings,
		},
	}
}

func (c *panelChanges) confirmStudioWorkNew(session, value string, req studioWorkNewConfirmRequest) studioWorkNewReply {
	f, ok := c.take(value)
	if !ok || f.session != session || f.action != studioWorkNewAction || f.studioWorkNew == nil || !c.now().Before(f.expires) {
		return studioWorkReviewAgain("This review expired, was already used, or belongs to another page. Review again; nothing was started.")
	}
	rv := f.studioWorkNew
	if rv.strongerRoute && !req.ConfirmStrongerRoute {
		return studioWorkNewReply{
			SchemaVersion: studioSchemaVersion,
			Result: &studioWorkNewResult{
				Outcome: "refused",
				Text:    studioWorkStrongerUnconfirmed,
				Retry:   true,
			},
		}
	}
	current, _, _, ok := panelEntry(c.registry, f.key)
	if !ok || current.ID != rv.entry.ID || current.ConfigPath != rv.entry.ConfigPath {
		return studioWorkReviewAgain("The parent loop registration changed since this review. Review again; nothing was started.")
	}
	cfg, ok := clientConfig(current)
	if !ok || cfg.Loop.StateDir != rv.stateDir {
		return studioWorkReviewAgain("The parent loop configuration changed since this review. Review again; nothing was started.")
	}
	now := c.now().UTC()
	ctrl, holdReason := studioWorkParentHoldReason(cfg, now)
	if holdReason != "" {
		return studioWorkRefused(holdReason)
	}
	if studioWorkControlDigest(ctrl) != rv.controlDigest {
		return studioWorkReviewAgain("The parent loop's control record changed since this review. Review again; nothing was started.")
	}
	if !studioWorkRepoAllowed(cfg, rv.repo) {
		return studioWorkReviewAgain("The parent loop's repositories changed since this review. Review again; nothing was started.")
	}
	lf, _, err := nativelane.Load(cfg.Loop.StateDir)
	if err != nil || !lf.Enabled {
		return studioWorkReviewAgain("Native lane settings changed since this review. Review again; nothing was started.")
	}
	if lf.MaxActive != rv.maxActive || lf.MaxPerDay != rv.maxPerDay {
		return studioWorkReviewAgain("Native lane caps changed since this review. Review again; nothing was started.")
	}
	resolvedAgent, err := c.resolveStudioWorkRouteFromSource(cfg, rv.routeSource, rv.route, rv.repo)
	if err != nil || studioWorkRouteDigest(rv.route, resolvedAgent) != rv.routeDigest {
		return studioWorkReviewAgain("The chosen route changed since this review. Review again; nothing was started.")
	}
	if err := lf.CheckLaneRoute(cfg.Loop.StateDir, rv.agent); err != nil {
		return studioWorkReviewAgain("The loop's lane settings no longer allow the chosen route. Review again; nothing was started.")
	}
	if strongerNow, _ := studioRouteStrongerThan(studioWorkAgentSpec(resolvedAgent), studioWorkAgentSpec(cfg.Loop.Agent)); strongerNow && !rv.strongerRoute {
		return studioWorkReviewAgain(studioWorkStrongerSinceReview)
	}
	if admitted, reason := lanesAdmitted(); !admitted {
		return studioWorkRefused("Deferred by machine load admission: " + strings.TrimPrefix(reason, "deferred: ") + ". Nothing was started.")
	}
	ctx, cancel := context.WithTimeout(c.ctx, panelChangeTimeout)
	defer cancel()
	deps := lanesNativeDeps
	deps.Now = c.now
	if err := studioRouteLimitRefusal(rv.stateDir, rv.route, c.now()); err != nil {
		return studioWorkRefused(err.Error())
	}
	lane, err := nativelane.Spawn(ctx, nativelane.Request{
		MoveRoutes: cfg.FallbackSet,
		StateDir:   rv.stateDir,
		Loop:       rv.loopName,
		ID:         rv.id,
		Route:      rv.route,
		Agent:      rv.agent,
		Repo:       rv.repo,
		Base:       rv.base,
		Branch:     rv.branch,
		PromptText: rv.brief,
		OwnFolders: cfg.Loop.LanesOwnFoldersOnly,
		LoopAgents: codexreach.Routes(cfg),
		Agreement:  prompt.WorkingAgreementObserver(cfg.Loop.StateDir),
	}, deps)
	sessHash := studioWorkSessionRef(session)
	if err != nil {
		if lane.ID != "" && lane.State == nativelane.Unknown {
			_ = recordStudioWorkLaunch(rv.stateDir, studioWorkAuditEntry{
				At:                     now,
				Kind:                   "lane",
				Loop:                   rv.loopName,
				LaneID:                 lane.ID,
				Route:                  rv.route,
				StrongerRouteConfirmed: rv.strongerRoute && req.ConfirmStrongerRoute,
				ConfirmedBy:            "person",
				Via:                    "studio_local",
				Session:                sessHash,
				BriefDigest:            rv.briefDigest,
				Outcome:                nativelane.Unknown,
			})
			if c.reader != nil {
				c.reader.forget()
			}
			view := studioNativeLane(lane, true)
			return studioWorkNewReply{
				SchemaVersion: studioSchemaVersion,
				Result: &studioWorkNewResult{
					Outcome: "uncertain",
					Text:    fmt.Sprintf("Lane %s was recorded as unknown because its turn was not confirmed started. It holds its slot and will not be retried.", lane.ID),
					Lane:    &view,
				},
			}
		}
		if errors.Is(err, nativelane.ErrCap) || errors.Is(err, nativelane.ErrDisabled) {
			return studioWorkRefused(err.Error())
		}
		return studioWorkNewReply{
			SchemaVersion: studioSchemaVersion,
			Result:        &studioWorkNewResult{Outcome: "failed", Text: studioLaneStartFailure("The lane could not be started", err)},
		}
	}
	_ = recordStudioWorkLaunch(rv.stateDir, studioWorkAuditEntry{
		At:                     now,
		Kind:                   "lane",
		Loop:                   rv.loopName,
		LaneID:                 lane.ID,
		Route:                  rv.route,
		StrongerRouteConfirmed: rv.strongerRoute && req.ConfirmStrongerRoute,
		ConfirmedBy:            "person",
		Via:                    "studio_local",
		Session:                sessHash,
		BriefDigest:            rv.briefDigest,
		Outcome:                "started",
	})
	if c.reader != nil {
		c.reader.forget()
	}
	view := studioNativeLane(lane, true)
	return studioWorkNewReply{
		SchemaVersion: studioSchemaVersion,
		Result: &studioWorkNewResult{
			Outcome: "done",
			Text:    fmt.Sprintf("Started lane %s on route %s (branch %s).", lane.ID, lane.Route, lane.Branch),
			Lane:    &view,
		},
	}
}

func studioWorkSessionRef(session string) string {
	sum := sha256.Sum256([]byte(session))
	return "sha256:" + hex.EncodeToString(sum[:6])
}

func recordStudioWorkLaunch(stateDir string, entry studioWorkAuditEntry) error {
	dir := nativelane.Dir(stateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var held *lock.Lock
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		l, err := lock.AcquireNamed(dir, studioWorkAuditLock)
		if err == nil {
			held = l
			break
		}
		if !errors.Is(err, lock.ErrHeld) || time.Now().After(deadline) {
			return err
		}
	}
	defer held.Release()
	p := filepath.Join(dir, studioWorkAuditFileName)
	var af studioWorkAuditFile
	if b, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(b, &af)
	}
	af.Version = studioWorkAuditVersion
	af.Entries = append(af.Entries, entry)
	if len(af.Entries) > studioWorkAuditMax {
		af.Entries = append([]studioWorkAuditEntry(nil), af.Entries[len(af.Entries)-studioWorkAuditMax:]...)
	}
	out, err := json.MarshalIndent(af, "", "  ")
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(p, append(out, '\n'), 0o600, true)
}
