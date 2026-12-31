package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
)

const panelRoutesPrefix = "api/v1/routes/"

type panelRouteInput struct {
	Op               string `json:"op"`
	Loop             string `json:"loop,omitempty"`
	At               int    `json:"at,omitempty"`
	supplied         map[string]bool
	ID               string             `json:"id,omitempty"`
	To               int                `json:"to,omitempty"`
	Account          string             `json:"account,omitempty"`
	Model            string             `json:"model,omitempty"`
	Effort           string             `json:"effort,omitempty"`
	Limit            string             `json:"limit,omitempty"`
	Behavior         string             `json:"behavior,omitempty"`
	NewConversation  bool               `json:"newConversation,omitempty"`
	Loops            []string           `json:"loops,omitempty"`
	Provider         string             `json:"provider,omitempty"`
	Order            []string           `json:"order,omitempty"`
	Disabled         []string           `json:"disabled,omitempty"`
	SwitchAt         map[string]float64 `json:"switchAt,omitempty"`
	ExpectedRevision string             `json:"expectedRevision,omitempty"`
}
type panelRouteAccount struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Provider  string `json:"provider"`
	Selection string `json:"selection"`
}
type panelRouteLoop struct {
	Key  string         `json:"key"`
	View loopRoutesView `json:"view"`
}
type panelRouteEditor struct {
	AccountLabels map[string]string   `json:"accountLabels"`
	Standard      standardListView    `json:"standard"`
	Accounts      []panelRouteAccount `json:"accounts"`
	Loops         []panelRouteLoop    `json:"loops"`
	Reason        string              `json:"reason,omitempty"`
}
type panelRouteReview struct {
	lines            []string
	requests         []routeChangeRequest
	keys             []string
	account          *accounts.Entry
	loopKey          string
	entry            *registry.Entry
	add              *fallbackAddReview
	expectedRevision string
}
type panelRouteReply struct {
	AccountLabels   map[string]string `json:"accountLabels,omitempty"`
	Lines           []string          `json:"lines,omitempty"`
	SchemaVersion   int               `json:"schemaVersion"`
	Editor          *panelRouteEditor `json:"editor,omitempty"`
	Changes         []routeChangeOut  `json:"changes,omitempty"`
	Models          []bbModel         `json:"models,omitempty"`
	Form            string            `json:"form,omitempty"`
	Text            string            `json:"text,omitempty"`
	Outcome         string            `json:"outcome,omitempty"`
	Stage           string            `json:"stage,omitempty"`
	Revision        string            `json:"revision,omitempty"`
	CurrentRevision string            `json:"currentRevision,omitempty"`
}

func (c *panelChanges) routeAccountDirectory() (string, error) {
	return accountsDirectory(c.routeCatalog)
}

func (c *panelChanges) routeAccounts() ([]accounts.Entry, error) {
	dir, err := c.routeAccountDirectory()
	if err != nil {
		return nil, err
	}
	f, err := accounts.Load(dir)
	return f.Entries, err
}
func (c *panelChanges) routeEditor() panelRouteEditor {
	out := panelRouteEditor{AccountLabels: map[string]string{}, Standard: standardList(), Accounts: []panelRouteAccount{}, Loops: []panelRouteLoop{}}
	if c.caller != "" {
		out.Standard.Can = []string{}
		out.Reason = "This panel was started by a BB thread. Only a person can change the standard route list. Open an owner panel outside BB; reopening this window does not change its caller."
	}
	if all, err := c.routeAccounts(); err == nil {
		for _, a := range all {
			if a.Provider == "codex" || a.Provider == "claude-code" {
				out.Accounts = append(out.Accounts, panelRouteAccount{a.ID, a.Label, a.Provider, a.Mode})
			}
		}
	}

	if path, err := config.StandardRoutesPath(); err == nil {
		if routes, err := config.LoadRoutes(path); err == nil {
			for _, rt := range routes.Routes {
				for _, a := range out.Accounts {
					if rt.Account == a.ID && rt.Provider == a.Provider {
						out.AccountLabels[rt.ID] = a.Label
					}
				}
			}
		}
	}
	dir, err := registryDirectory(c.registry)
	if err != nil {
		out.Reason = "The loop registry cannot be read. Nothing can be edited here."
		out.Standard.Can = []string{}
		return out
	}
	f, err := registry.Load(dir)
	if err != nil {
		out.Reason = "The loop registry cannot be read. Nothing can be edited here."
		out.Standard.Can = []string{}
		return out
	}
	for _, e := range f.Entries {
		out.Loops = append(out.Loops, panelRouteLoop{dockKey(e.ID), loopRoutes(routeLoopRef{e.ConfigPath, e.Loop}, c.now())})
	}
	return out
}

func panelReadRoute(body io.Reader) (panelRouteInput, bool) {
	var in panelRouteInput
	raw, err := io.ReadAll(body)
	if err != nil {
		return in, false
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return in, false
	}
	allowed := []string{"op", "id", "to", "account", "model", "effort", "limit", "behavior", "newConversation", "loops", "provider", "loop", "at", "order", "disabled", "switchAt", "expectedRevision"}
	seen := map[string]bool{}
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok || seen[key] || !slices.Contains(allowed, key) {
			return in, false
		}
		seen[key] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return in, false
		}
		if key == "switchAt" && !strictJSONNumberObject(bytes.TrimSpace(value)) {
			return in, false
		}
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return in, false
	}
	if _, err := d.Token(); err != io.EOF {
		return in, false
	}
	if json.Unmarshal(raw, &in) != nil || !seen["op"] || (seen["loop"] && !panelKeyPattern.MatchString(in.Loop)) {
		return in, false
	}
	if len(in.Order) > config.MaxStandardRoutes+1 || len(in.Disabled) > config.MaxStandardRoutes+1 || len(in.SwitchAt) > config.MaxStandardRoutes+1 || len(in.ExpectedRevision) > 64 {
		return in, false
	}
	in.supplied = seen
	return in, true
}

func panelProviderModels(ctx context.Context, provider string) ([]bbModel, error) {
	models, err := bbModels(ctx, runBBLookup, "bb", provider)
	if err != nil {
		return nil, err
	}
	if len(models) > 128 {
		models = models[:128]
	}
	for i := range models {
		models[i].DisplayName = bbLabel(models[i].DisplayName, 100)
		levels := models[i].Efforts[:0]
		for _, e := range models[i].Efforts {
			if len(levels) < 16 && len(e.Level) <= 64 && fallbackAddModelName("effort", e.Level) == nil {
				levels = append(levels, e)
			}
		}
		models[i].Efforts = levels
	}
	return models, nil
}

func (c *panelChanges) serveRoutes(w http.ResponseWriter, r *http.Request, rest, session string) {
	step := strings.TrimPrefix(rest, panelRoutesPrefix)
	if !slices.Contains([]string{"read", "models", "prepare", "confirm"}, step) {
		http.NotFound(w, r)
		return
	}
	in, ok := panelReadRoute(http.MaxBytesReader(w, r.Body, panelMaxBody))
	if !ok {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	if step == "confirm" && in.Loop != "" && in.Op == "add" {
		for field := range in.supplied {
			if field != "op" && field != "loop" {
				http.Error(w, "refused", http.StatusBadRequest)
				return
			}
		}
	}
	value := r.Header.Get(panelFormHeader)
	if step != "confirm" {
		want := c.prepareValue(session)
		if subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
	}
	reply := panelRouteReply{SchemaVersion: 1}
	switch step {
	case "read":
		if in.Op != "read" {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		v := c.routeEditor()
		if in.Loop != "" {
			if _, ok := panelRouteEntry(c.registry, in.Loop); !ok {
				reply = panelRouteFailure("The selected registration is unavailable or ambiguous. Read the list again.")
				break
			}
			v.Loops = slices.DeleteFunc(v.Loops, func(l panelRouteLoop) bool { return l.Key != in.Loop })
			if len(v.Loops) != 1 {
				reply = panelRouteFailure("The selected registration is unavailable. Read the list again.")
				break
			}
		}
		if rev, ok := c.currentRouteRevision(in.Loop); ok {
			reply.Revision = rev
		}
		reply.Editor = &v
	case "models":
		if in.Op != "models" || (in.Provider != "codex" && in.Provider != "claude-code") {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		models, err := panelProviderModels(c.ctx, in.Provider)
		if err != nil {
			reply.Text = "The model list is unavailable. Enter a model and effort from your provider's supported settings; access has not been checked."
		} else {
			reply.Models = models
			reply.Text = "Models reported by BB. This does not check this account's model access or quota."
		}
	case "prepare":
		reply = c.prepareRoutes(session, in)
	case "confirm":
		reply = c.confirmRoutes(session, value, in.Op, in.Loop)
	}
	reply.SchemaVersion = 1
	w.Header().Set("Content-Type", "application/json")
	if reply.Outcome == "conflict" {
		w.WriteHeader(http.StatusConflict)
	}
	_ = json.NewEncoder(w).Encode(reply)
}

func panelRouteFailure(text string) panelRouteReply {
	return panelRouteReply{Outcome: "refused", Text: text}
}

func panelRouteConflict(currentRevision string) panelRouteReply {
	return panelRouteReply{
		Outcome:         "conflict",
		CurrentRevision: currentRevision,
		Text:            "Routes changed elsewhere. Reload draft to continue.",
	}
}

func (c *panelChanges) currentRouteRevision(loopKey string) (string, bool) {
	if loopKey == "" {
		path, err := config.StandardRoutesPath()
		if err != nil {
			return "", false
		}
		loaded, err := config.LoadRoutes(path)
		if err != nil {
			if os.IsNotExist(err) {
				return "", true
			}
			return "", false
		}
		return standardRoutesRevision(loaded), true
	}
	entry, ok := panelRouteEntry(c.registry, loopKey)
	if !ok {
		return "", false
	}
	cfg, ok := clientConfig(entry)
	if !ok {
		return "", false
	}
	if cfg.Loop.FollowsStandard() {
		return c.currentRouteRevision("")
	}
	fb := currentRoutes(cfg)
	if fb == nil {
		return "", false
	}
	return loopRoutesRevision(fb), true
}

func panelRouteEntry(registryDir, key string) (registry.Entry, bool) {
	entry, entries, _, ok := panelEntry(registryDir, key)
	if !ok {
		return registry.Entry{}, false
	}
	for _, other := range entries {
		if other.Loop == entry.Loop && other.ID != entry.ID {
			return registry.Entry{}, false
		}
	}
	if _, ok := clientConfig(entry); !ok {
		return registry.Entry{}, false
	}
	return entry, true
}

func (c *panelChanges) prepareRoutes(session string, in panelRouteInput) panelRouteReply {
	review := &panelRouteReview{}
	if in.At != 0 && (in.Loop == "" || in.Op != "add") {
		return panelRouteFailure("Insertion position applies only to selected-loop add.")
	}
	if in.Op != "ladder" && (len(in.Order) > 0 || len(in.Disabled) > 0 || len(in.SwitchAt) > 0 || in.ExpectedRevision != "" || in.supplied["order"] || in.supplied["disabled"] || in.supplied["switchAt"] || in.supplied["expectedRevision"]) {
		return panelRouteFailure("Batch ladder fields apply only to ladder edits.")
	}
	base := routeChangeRequest{op: in.Op, id: in.ID, to: in.To, caller: c.caller, source: "panel", registry: c.registry, now: c.now().UTC()}
	if in.Loop != "" {
		if !slices.Contains([]string{"add", "move", "remove", "off", "on", "own", "ladder"}, in.Op) || len(in.Loops) != 0 {
			return panelRouteFailure("This action is not supported for a selected loop.")
		}
		entry, ok := panelRouteEntry(c.registry, in.Loop)
		if !ok {
			return panelRouteFailure("The selected registration is unavailable. Read the list again.")
		}
		review.loopKey, review.entry = in.Loop, &entry
		base.loop = entry.Loop
	}
	switch in.Op {
	case "add":
		if review.entry != nil {
			return c.prepareLoopRouteAdd(session, in, review)
		}
		req, account, lines, failure := c.standardRouteAdd(routeAddFields{Account: in.Account, Model: in.Model, Effort: in.Effort, Limit: in.Limit, Behavior: in.Behavior, NewConversation: in.NewConversation}, base, false)
		if failure != "" {
			return panelRouteFailure(failure)
		}
		review.account, review.lines = account, lines
		review.requests = []routeChangeRequest{req}
	case "own":
		if review.entry == nil || in.ID != "" || in.To != 0 {
			return panelRouteFailure("Choose a registered loop to give it its own route list.")
		}
		review.requests = []routeChangeRequest{base}
	case "move", "remove", "off", "on":
		review.requests = []routeChangeRequest{base}
	case "ladder":
		if in.Loop == "" && c.caller != "" {
			return panelRouteFailure(agentIdentityRefusal().Text)
		}
		if !in.supplied["order"] {
			return panelRouteFailure("Include the route order to prepare ladder edits.")
		}
		for field := range in.supplied {
			if !slices.Contains([]string{"op", "loop", "order", "disabled", "switchAt", "expectedRevision"}, field) {
				return panelRouteFailure("Unexpected fields in ladder edit request.")
			}
		}
		orderSet := make(map[string]bool, len(in.Order))
		for _, id := range in.Order {
			if !validRoutePlanID(id) {
				return panelRouteFailure("Invalid route ID in ladder order.")
			}
			orderSet[id] = true
		}
		for _, id := range in.Disabled {
			if !validRoutePlanID(id) {
				return panelRouteFailure("Invalid route ID in disabled list.")
			}
		}
		if in.supplied["switchAt"] {
			sw := make(map[string]float64, len(in.SwitchAt))
			for id, v := range in.SwitchAt {
				if !validRoutePlanID(id) || !orderSet[id] {
					return panelRouteFailure("Invalid route ID in switchAt map.")
				}
				if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
					return panelRouteFailure("Invalid switchAt threshold; must be between 0 and 1.")
				}
				sw[id] = v
			}
			base.switchAt = sw
		}
		if in.ExpectedRevision != "" {
			curRev, revOK := c.currentRouteRevision(in.Loop)
			if !revOK || curRev != in.ExpectedRevision {
				return panelRouteConflict(curRev)
			}
			review.expectedRevision = in.ExpectedRevision
		}
		base.order = append([]string{}, in.Order...)
		base.disabled = append([]string{}, in.Disabled...)
		review.requests = []routeChangeRequest{base}
	case "follow_standard":
		if len(in.Loops) == 0 || len(in.Loops) > 64 {
			return panelRouteFailure("Select between one and 64 loops per review.")
		}
		seen := map[string]bool{}
		for _, key := range in.Loops {
			if seen[key] {
				return panelRouteFailure("A loop was selected twice.")
			}
			seen[key] = true
			e, _, _, ok := panelEntry(c.registry, key)
			if !ok {
				return panelRouteFailure("A selected loop is no longer registered. Read the list again.")
			}
			req := base
			req.loop = e.Loop
			review.requests = append(review.requests, req)
			review.keys = append(review.keys, key)
		}
	default:
		return panelRouteFailure("This route action is not supported.")
	}
	reply := panelRouteReply{Outcome: "preview", Changes: []routeChangeOut{}}
	for i, req := range review.requests {
		out, _ := panelRouteChange(req, false)
		if out.Outcome != "preview" && out.Outcome != "unchanged" {
			return panelRouteReply{Outcome: out.Outcome, Changes: []routeChangeOut{panelSafeRouteOut(out)}, Text: "The change could not be prepared. Nothing was changed."}
		}
		review.requests[i].expect = out.Expect
		reply.Changes = append(reply.Changes, panelSafeRouteOut(out))
	}
	value, err := panelRandom(32)
	if err != nil {
		return panelRouteFailure("A review could not be created. Nothing was changed.")
	}
	c.keep(value, panelForm{session: session, key: "routes", action: in.Op, expires: c.now().Add(panelHoldFormTTL), route: review})
	reply.Lines = review.lines
	if review.account != nil {
		reply.AccountLabels = map[string]string{review.requests[0].id: review.account.Label}
	}
	if rev, ok := c.currentRouteRevision(in.Loop); ok {
		reply.Revision = rev
	}
	reply.Form = value
	reply.Text = "Review before saving. Holds, budgets, ownership and conversation-creation limits stay in place. This does not run a model or check account access."
	if in.Op == "follow_standard" {
		reply.Text += " Each loop saves separately. A refusal stops the remaining saves; earlier successful saves remain. Handoff settings and permission to create conversations do not change."
	}
	return reply
}

type routeAddFields struct {
	Account         string
	Model           string
	Effort          string
	Limit           string
	Behavior        string
	NewConversation bool
	At              int
}

func (c *panelChanges) standardRouteAdd(f routeAddFields, base routeChangeRequest, byHandle bool) (routeChangeRequest, *accounts.Entry, []string, string) {
	if c.caller != "" {
		return base, nil, nil, agentIdentityRefusal().Text
	}
	dir, err := c.routeAccountDirectory()
	if err != nil {
		return base, nil, nil, "The selected account catalog cannot be read. Nothing was changed."
	}
	catalog, err := accounts.Load(dir)
	if err != nil {
		return base, nil, nil, "The selected account catalog cannot be read. Nothing was changed."
	}
	want := f.Account
	if byHandle {
		id, ok := catalog.ByHandle(f.Account)
		if !ok {
			return base, nil, nil, "Choose an existing Claude Code or Codex account selection."
		}
		want = id
	}
	var a *accounts.Entry
	for _, e := range catalog.Entries {
		if e.ID == want {
			copy := e
			a = &copy
			break
		}
	}
	if a == nil || (a.Provider != "claude-code" && a.Provider != "codex") {
		return base, nil, nil, "Choose an existing Claude Code or Codex account selection."
	}
	if a.Billing != "" {
		return base, nil, nil, studioAddRefusalBilling
	}
	if f.Model == "" || len(f.Model) > 128 || fallbackAddModelName("model", f.Model) != nil || (f.Effort != "" && fallbackAddModelName("effort", f.Effort) != nil) {
		return base, nil, nil, "Enter a plain model name and, if used, a plain effort name."
	}
	if f.Limit == "" || len(f.Limit) > 128 || fallbackAddGroup(&config.Config{}, f.Limit) != nil {
		return base, nil, nil, "Choose a limit relationship and a label using letters, digits, dots, underscores or hyphens."
	}
	if f.Behavior != config.EnterHeadless {
		return base, nil, nil, studioAddRefusalConversation
	}
	if !byHandle && a.Provider == "codex" && f.Effort != "" {
		return base, nil, nil, "This form does not set an effort for a Codex CLI route. Leave effort empty, or add the route with looptender routes add --effort."
	}
	if f.NewConversation {
		return base, nil, nil, studioAddRefusalConversation
	}
	id, err := panelRandom(12)
	if err != nil {
		return base, nil, nil, "A route could not be prepared. Nothing was changed."
	}
	base.op = "add"
	base.at = f.At
	base.id = "route-" + strings.ToLower(id)
	base.route = config.Route{ID: base.id, Provider: a.Provider, Model: f.Model, Effort: f.Effort, Group: f.Limit, Account: a.ID, Enter: f.Behavior}
	if a.Mode == "explicit_directory" {
		base.route.AccountDir = a.Directory
	}
	lines := []string{"Account selection you state: " + a.Label + " (" + a.Provider + "). This does not verify a live thread's login.", "Model: " + f.Model + ". Effort: " + routeAddEffortText(f.Effort) + ".", studioAddBillingLine, "Recorded limit label: " + f.Limit + ". Sharing or independence is your configuration statement, not verified quota.", "Runs headless: the loop's CLI with the inherited login or the selected existing directory."}
	return base, a, lines, ""
}

func (c *panelChanges) routeAccountReviewed(a *accounts.Entry) (bool, func(), string) {
	dir, err := c.routeAccountDirectory()
	if err != nil {
		return false, nil, "The catalog is unavailable; nothing was changed."
	}
	held, err := lock.AcquireNamed(dir, "accounts")
	if err != nil {
		return false, nil, "The catalog is changing; review again. Nothing was changed."
	}
	all, err := c.routeAccounts()
	if err == nil {
		for _, current := range all {
			if current.ID == a.ID && current.Revision == a.Revision && current.Context == a.Context {
				return true, func() { _ = held.Release() }, ""
			}
		}
	}
	_ = held.Release()
	return false, nil, ""
}

func panelRouteChange(req routeChangeRequest, apply bool) (routeChangeOut, int) {
	if req.op == "own" {
		return routeSourceChange(req, "", "fallbacks.yaml", apply)
	}
	if req.op == "follow_standard" {
		return routeSourceChange(req, "", "", apply)
	}
	return routeChange(req, apply)
}

func panelSafeRouteOut(out routeChangeOut) routeChangeOut {
	if out.Refusal != nil {
		out.Refusal = &routeRefusal{Code: out.Refusal.Code, Text: "The route change was refused (" + out.Refusal.Code + "). Review the current list and account selection before trying again."}
	}
	return out
}
func (c *panelChanges) confirmRoutes(session, value, op, loopKey string) panelRouteReply {
	f, ok := c.take(value)
	if !ok || f.session != session || f.key != "routes" || f.action != op || f.route == nil || f.route.loopKey != loopKey || !c.now().Before(f.expires) {
		return panelRouteReply{Outcome: "review_again", Text: "This review expired, was already used, or belongs to another page. Review again; nothing was changed."}
	}
	review := f.route
	if reviewed := review.entry; reviewed != nil {
		dir, err := registryDirectory(c.registry)
		if err != nil {
			return panelRouteFailure("The registry is unavailable; nothing was changed.")
		}
		held, err := lock.AcquireNamed(dir, registry.LockName)
		if err != nil {
			return panelRouteFailure("The registry is changing; nothing was changed. Review again.")
		}
		defer held.Release()
		current, exists := panelRouteEntry(c.registry, review.loopKey)
		if !exists || current != *reviewed {
			return panelRouteReply{Outcome: "review_again", Text: "The selected registration changed. Nothing was changed. Review again."}
		}
	}
	if a := review.account; a != nil {
		ok, release, failure := c.routeAccountReviewed(a)
		if failure != "" {
			return panelRouteFailure(failure)
		}
		if !ok {
			return panelRouteReply{Outcome: "review_again", Text: "The selected account changed since review. Nothing was changed. Review again."}
		}
		defer release()
	}
	if review.add != nil {
		return c.applyLoopRouteAdd(review)
	}
	if op == "ladder" && review.expectedRevision != "" {
		if curRev, revOK := c.currentRouteRevision(loopKey); !revOK || curRev != review.expectedRevision {
			return panelRouteConflict(curRev)
		}
	}
	for i, req := range review.requests {
		if req.op == "follow_standard" {
			e, _, _, exists := panelEntry(c.registry, review.keys[i])
			if !exists || e.Loop != req.loop {
				return panelRouteReply{Outcome: "review_again", Text: "A selected registration changed. Nothing was changed. Review again."}
			}
		}
		out, _ := panelRouteChange(req, false)
		if (out.Outcome != "preview" && out.Outcome != "unchanged") || out.Expect != req.expect {
			if op == "ladder" && review.expectedRevision != "" {
				curRev, _ := c.currentRouteRevision(loopKey)
				return panelRouteConflict(curRev)
			}
			return panelRouteReply{Outcome: "review_again", Text: "The route list or a selected loop changed. Nothing was changed. Review again."}
		}
	}
	reply := panelApplyReviewedRoutes(review.requests, func(i int, req routeChangeRequest) routeChangeOut {
		req.now = c.now().UTC()
		if req.op == "follow_standard" {
			e, _, _, exists := panelEntry(c.registry, review.keys[i])
			if !exists || e.Loop != req.loop {
				out := newRouteChangeOut(req)
				out.Outcome = "review_again"
				return out
			}
		}
		out, _ := panelRouteChange(req, true)
		return out
	})
	if op == "ladder" && review.expectedRevision != "" && reply.Outcome == "review_again" {
		if curRev, revOK := c.currentRouteRevision(loopKey); !revOK || curRev != review.expectedRevision {
			c.reader.forget()
			return panelRouteConflict(curRev)
		}
	}
	reply.Lines = review.lines
	if review.account != nil {
		reply.AccountLabels = map[string]string{review.requests[0].id: review.account.Label}
	}
	if rev, ok := c.currentRouteRevision(loopKey); ok {
		reply.Revision = rev
	}
	c.reader.forget()
	return reply
}

func panelApplyReviewedRoutes(requests []routeChangeRequest, apply func(int, routeChangeRequest) routeChangeOut) panelRouteReply {
	reply := panelRouteReply{Outcome: "changed", Text: "Saved the reviewed change.", Changes: []routeChangeOut{}}
	for i, req := range requests {
		out := apply(i, req)
		reply.Changes = append(reply.Changes, panelSafeRouteOut(out))
		if out.Outcome != "changed" && out.Outcome != "unchanged" {
			reply.Outcome = out.Outcome
			if i > 0 {
				reply.Outcome = "partial"
			}
			reply.Text = "Saving stopped. Earlier successful saves remain; remaining loops were not changed. Review again."
			break
		}
	}
	for _, req := range requests[len(reply.Changes):] {
		out := newRouteChangeOut(req)
		out.Outcome = "not_attempted"
		reply.Changes = append(reply.Changes, out)
	}
	return reply
}

func (c *panelChanges) loopRouteAccountCurrent(a *accounts.Entry) bool {
	if a == nil {
		return false
	}
	dir, err := c.routeAccountDirectory()
	if err != nil {
		return false
	}
	f, err := accounts.Load(dir)
	if err != nil {
		return false
	}
	current := accounts.Find(&f, a.ID)
	return current != nil && current.Revision == a.Revision && current.Context == a.Context && current.Provider == a.Provider && current.Mode == a.Mode && current.CLI == a.CLI && current.Workdir == a.Workdir && current.Directory == a.Directory && accounts.Context(f, *current, os.Environ()) == a.Context
}
func panelLoopAddContext(p *fallbackAddPlan, a accounts.Entry) bool {
	var cli, workdir string
	switch {
	case p.candidate.Claude != nil:
		cli, workdir = p.candidate.Claude.CLI, p.candidate.Claude.Workdir
	case p.candidate.Codex != nil:
		cli, workdir = p.candidate.Codex.CLI, p.candidate.Codex.Workdir
	default:
		return false
	}
	image, err := os.Stat(cli)
	if err != nil || !image.Mode().IsRegular() {
		return false
	}
	left, e1 := canonicalFuturePath(cli)
	right, e2 := canonicalFuturePath(accounts.ProgramPath(a))
	project, e3 := canonicalFuturePath(workdir)
	selected, e4 := canonicalFuturePath(a.Workdir)
	return e1 == nil && e2 == nil && e3 == nil && e4 == nil && left == right && project == selected
}
func panelLoopAddOut(p *fallbackAddPlan) routeChangeOut {
	before := []string{}
	if p.cfg.FallbackSet != nil {
		for _, candidate := range p.cfg.FallbackSet.Candidates {
			before = append(before, candidate.ID)
		}
	}
	after := []string{}
	rows := []standardRouteRow{}
	for _, candidate := range p.order {
		after = append(after, candidate.ID)
		rows = append(rows, standardRouteRow{ID: candidate.ID, Provider: candidate.Provider, Model: candidate.Model(), Effort: candidate.Agent.Effort(), Group: candidate.Group, Enter: routeEnter(p.cfg.Loop, candidate), ProbeModel: candidate.Probe.Model, Disabled: candidate.Disabled})
	}
	return routeChangeOut{SchemaVersion: 1, Kind: "route_change", Outcome: "preview", Op: "add", List: "own", Loop: p.cfg.Loop.Name, Route: p.candidate.ID, To: p.position, Before: before, After: after, Routes: rows, Warnings: []string{}}
}

func (c *panelChanges) prepareLoopRouteAdd(session string, in panelRouteInput, review *panelRouteReview) panelRouteReply {
	refuse := panelRouteFailure(loopRouteAddRefusal)
	for field := range in.supplied {
		if !slices.Contains([]string{"op", "loop", "account", "model", "limit", "behavior", "at", "effort"}, field) {
			return refuse
		}
	}
	if in.ID != "" || in.To != 0 || in.Provider != "" || in.Effort != "" || in.NewConversation || len(in.Loops) != 0 {
		return refuse
	}
	lines, p, failure := c.planLoopRouteAdd(routeAddFields{Account: in.Account, Model: in.Model, Effort: in.Effort, Limit: in.Limit, Behavior: in.Behavior, At: in.At}, review, false)
	if failure != "" {
		return refuse
	}
	value, err := panelRandom(32)
	if err != nil {
		return refuse
	}
	c.keep(value, panelForm{session: session, key: "routes", action: "add", expires: c.now().Add(panelHoldFormTTL), route: review})
	return panelRouteReply{Outcome: "preview", Form: value, Lines: lines, Changes: []routeChangeOut{panelLoopAddOut(p)}}
}

const loopRouteAddRefusal = "Choose a supported headless account context, model, limit and position. This context is unavailable or needs review; nothing was changed."

func (c *panelChanges) planLoopRouteAdd(f routeAddFields, review *panelRouteReview, byHandle bool) ([]string, *fallbackAddPlan, string) {
	if f.Behavior != config.EnterHeadless || f.NewConversation {
		return nil, nil, studioAddRefusalLoopHeadless
	}
	if f.At < 0 || f.Model == "" || len(f.Model) > 128 || fallbackAddModelName("model", f.Model) != nil || f.Limit == "" || len(f.Limit) > 128 || fallbackAddGroup(&config.Config{}, f.Limit) != nil {
		return nil, nil, loopRouteAddRefusal
	}
	cfg, ok := clientConfig(*review.entry)
	if !ok {
		return nil, nil, studioAddRefusalUnreadable
	}
	if cfg.Loop.FollowsStandard() {
		return nil, nil, studioAddRefusalFollows
	}
	if ownListAuthority(cfg.Loop.StateDir, c.caller) != nil {
		return nil, nil, studioAddRefusalOwner
	}
	if _, err := fallbackAddAllowed(cfg); err != nil {
		return nil, nil, studioAddRefusalOwnership
	}
	dir, err := c.routeAccountDirectory()
	if err != nil {
		return nil, nil, loopRouteAddRefusal
	}
	catalog, err := accounts.Load(dir)
	if err != nil {
		return nil, nil, loopRouteAddRefusal
	}
	want := f.Account
	if byHandle {
		if want, ok = catalog.ByHandle(f.Account); !ok {
			return nil, nil, loopRouteAddRefusal
		}
	}
	for _, a := range catalog.Entries {
		if a.ID == want {
			copy := a
			copy.Last = nil
			copy.Attempt = nil
			review.account = &copy
			break
		}
	}
	a := review.account
	if a == nil || !slices.Contains([]string{"claude-code", "codex"}, a.Provider) || !slices.Contains([]string{"inherited", "explicit_directory"}, a.Mode) {
		return nil, nil, studioAddRefusalHeadlessAccount
	}
	if a.Billing != "" {
		return nil, nil, studioAddRefusalBilling
	}
	if !c.loopRouteAccountCurrent(a) {
		return nil, nil, studioAddRefusalAccountChanged
	}
	if err := routeEffortRefusal(a.Provider, f.Effort); err != nil {
		return nil, nil, err.Error() + " Nothing was changed."
	}
	if err := modelPolicyRefusalFor(cfg.Loop.ModelPolicy, newRouteName, config.PolicyRoleLoop, a.Provider, f.Model, f.Effort); err != nil {
		return nil, nil, strings.Join(strings.Fields(err.Error()), " ")
	}
	id, err := panelRandom(12)
	if err != nil {
		return nil, nil, loopRouteAddRefusal
	}
	kind := "codex"
	if a.Provider == "claude-code" {
		kind = "claude"
	}
	o := fallbackAddOptions{cfgPath: cfg.Path(), agent: kind, accountID: a.ID, accountEntry: a, model: f.Model, effort: f.Effort, group: f.Limit, id: "route-" + strings.ToLower(id), position: f.At, probeCap: 2, set: map[string]bool{}, panelReviewed: true, panelScheduledDisabled: true}
	p, digest, err := planReviewedFallbackAdd(cfg, o, exec.LookPath)
	if err != nil || !panelLoopAddContext(p, *a) {
		return nil, nil, studioAddRefusalContext
	}
	o.position = p.position
	p, digest, err = planReviewedFallbackAdd(cfg, o, exec.LookPath)
	if err != nil || !panelLoopAddContext(p, *a) || !c.loopRouteAccountCurrent(a) {
		return nil, nil, loopRouteAddRefusal
	}
	stateDir, err := canonicalFuturePath(cfg.Loop.StateDir)
	if err != nil {
		return nil, nil, loopRouteAddRefusal
	}
	review.add = &fallbackAddReview{options: o, configPath: cfg.Path(), stateDir: stateDir, name: cfg.Loop.Name, expect: digest}
	effort := "Effort uses the CLI default."
	if set := p.candidate.Effort(); set != "" {
		effort = "Effort: " + set + "."
	}
	lines := []string{"Account selection: " + a.Label + " (" + a.Provider + "). Model: " + f.Model + ". Recorded limit label: " + f.Limit + ".", studioAddBillingLine, "Headless route uses the selected account context as configured; login, model access and quota are not verified. " + effort, "Saving runs no model or probe and does not enable handoff or clear holds and allowances."}
	if len(p.warnings) > 0 {
		lines = append(lines, "This context may share limits with an existing route. A different model does not establish an independent account-wide allowance.")
	}
	if p.createFile {
		lines = append(lines, "New list: scheduled probes are disabled; automatic handoff stays off.")
	} else {
		lines = append(lines, "Existing scheduled-check policy and handoff settings are unchanged; later ordinary checks may test or select this route.")
	}
	return lines, p, ""
}

func (c *panelChanges) applyLoopRouteAdd(review *panelRouteReview) panelRouteReply {
	if !c.loopRouteAccountCurrent(review.account) {
		return panelRouteReply{Outcome: "review_again", Text: "The selected account context changed. Review again; nothing was changed."}
	}
	p, result := writeReviewedFallbackAdd(*review.add, c.caller, exec.LookPath, func(p *fallbackAddPlan) bool {
		return c.loopRouteAccountCurrent(review.account) && panelLoopAddContext(p, *review.account)
	})
	reply := panelRouteReply{Outcome: result.Outcome, Stage: result.Stage, Text: "The reviewed add could not be saved. Inspect the current list before reviewing again."}
	if result.Outcome == "partial" {
		reply.Text = "A fallback file may remain without the configuration update; no rollback is claimed. Inspect both files before reviewing again. Nothing is retried automatically."
	}
	if p != nil && p.written {
		change := panelLoopAddOut(p)
		change.Outcome = result.Outcome
		reply.Changes = []routeChangeOut{change}
		if result.Outcome == "changed" {
			reply.Text = "Saved the reviewed route. No model or probe was run."
			if p.historyFailed {
				reply.Text += " History could not be recorded; diagnostic evidence is incomplete."
			}
		}
	}
	c.reader.forget()
	return reply
}
