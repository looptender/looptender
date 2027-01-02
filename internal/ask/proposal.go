package ask

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
)

var proposalTokenPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

type Proposal struct {
	Kind                 string         `json:"kind"`
	Action               string         `json:"action"`
	Key                  string         `json:"key,omitempty"`
	ID                   string         `json:"id,omitempty"`
	Loops                []ProposalLoop `json:"loops,omitempty"`
	Account              string         `json:"account,omitempty"`
	ReservePercent       *int           `json:"reservePercent,omitempty"`
	Allowance            *int64         `json:"allowance,omitempty"`
	Enabled              *bool          `json:"enabled,omitempty"`
	Target               string         `json:"target"`
	Title                string         `json:"title"`
	Summary              string         `json:"summary"`
	PreparePath          string         `json:"preparePath"`
	ConfirmPath          string         `json:"confirmPath"`
	PrepareBody          map[string]any `json:"prepareBody"`
	ConfirmBody          map[string]any `json:"confirmBody"`
	RequiresAllowChanges bool           `json:"requiresAllowChanges,omitempty"`
}

type ProposalLoop struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

const MaxProposalLoops = 16

type CatalogLoop struct {
	Key      string
	Name     string
	Can      []string
	RouteCan []string
	Archived bool
}

type CatalogAccount struct {
	ID             string
	Label          string
	Provider       string
	ReservePercent int
}

type CatalogSchedule struct {
	ID      string
	Name    string
	Enabled bool
}

type CatalogStep struct {
	Rank     int
	Model    string
	Label    string
	Names    []string
	Disabled bool
}

const (
	maxCatalogSteps = 65
	maxStepModel    = 128
)

type Records struct {
	Schedules      []CatalogSchedule
	StartAtLogin   bool
	SendAllowances map[string]int64
	Steps          map[string][]CatalogStep
}

type Catalog struct {
	Loops             map[string]CatalogLoop
	AccountsAvailable bool
	Accounts          map[string]CatalogAccount
	AwayActive        bool
	Schedules         []CatalogSchedule
	StartAtLogin      bool
	SendAllowances    map[string]int64
	Steps             map[string][]CatalogStep
	Typed             [][]string
	anyName           bool
}

func (c Catalog) WithRecords(r Records) Catalog {
	c.Schedules = nil
	for _, s := range r.Schedules {
		if proposalTokenPattern.MatchString(s.ID) {
			c.Schedules = append(c.Schedules, CatalogSchedule{ID: s.ID, Name: strings.TrimSpace(s.Name), Enabled: s.Enabled})
		}
	}
	c.StartAtLogin = r.StartAtLogin
	c.Steps = make(map[string][]CatalogStep, len(r.Steps))
	for key, steps := range r.Steps {
		if _, ok := c.Loops[key]; !ok || len(steps) > maxCatalogSteps {
			continue
		}
		kept := make([]CatalogStep, 0, len(steps))
		for _, s := range steps {
			if label := strings.TrimSpace(s.Label); s.Rank >= 2 && s.Rank <= maxCatalogSteps && s.Model != "" && len(s.Model) <= maxStepModel && label != "" {
				kept = append(kept, CatalogStep{Rank: s.Rank, Model: s.Model, Label: label, Names: slices.Clone(s.Names), Disabled: s.Disabled})
			}
		}
		c.Steps[key] = kept
	}
	c.SendAllowances = make(map[string]int64, len(r.SendAllowances))
	for key, current := range r.SendAllowances {
		if _, ok := c.Loops[key]; ok && current >= 0 {
			c.SendAllowances[key] = current
		}
	}
	return c
}

func ParseCatalog(snapshot json.RawMessage) Catalog {
	var snap struct {
		Loops []struct {
			Key      string   `json:"key"`
			Name     string   `json:"name"`
			Can      []string `json:"can"`
			RouteCan []string `json:"routeCan"`
			Archived bool     `json:"archived"`
		} `json:"loops"`
		Accounts struct {
			State string `json:"state"`
			Items []struct {
				ID             string `json:"id"`
				Label          string `json:"label"`
				Provider       string `json:"provider"`
				ReservePercent int    `json:"reservePercent"`
			} `json:"items"`
		} `json:"accounts"`
		Away *struct {
			Active     bool `json:"active"`
			Unreadable bool `json:"unreadable"`
		} `json:"away"`
	}
	if len(snapshot) == 0 || json.Unmarshal(snapshot, &snap) != nil {
		return Catalog{}
	}
	cat := Catalog{
		Loops:             make(map[string]CatalogLoop, len(snap.Loops)),
		AccountsAvailable: snap.Accounts.State == "available",
		Accounts:          make(map[string]CatalogAccount, len(snap.Accounts.Items)),
		AwayActive:        snap.Away != nil && snap.Away.Active && !snap.Away.Unreadable,
	}
	for _, l := range snap.Loops {
		if !proposalTokenPattern.MatchString(l.Key) {
			continue
		}
		cat.Loops[l.Key] = CatalogLoop{
			Key:      l.Key,
			Name:     strings.TrimSpace(l.Name),
			Can:      append([]string(nil), l.Can...),
			RouteCan: append([]string(nil), l.RouteCan...),
			Archived: l.Archived,
		}
	}
	if cat.AccountsAvailable {
		for _, a := range snap.Accounts.Items {
			if !proposalTokenPattern.MatchString(a.ID) {
				continue
			}
			cat.Accounts[a.ID] = CatalogAccount{
				ID:             a.ID,
				Label:          strings.TrimSpace(a.Label),
				Provider:       strings.TrimSpace(a.Provider),
				ReservePercent: a.ReservePercent,
			}
		}
	}
	return cat
}

type rawProposal struct {
	Kind           string   `json:"kind"`
	Action         string   `json:"action"`
	Key            string   `json:"key"`
	Mode           string   `json:"mode"`
	Name           string   `json:"name"`
	Account        string   `json:"account"`
	ReservePercent *int     `json:"reservePercent"`
	Enabled        *bool    `json:"enabled"`
	Allowance      *int64   `json:"allowance"`
	Keys           []string `json:"keys"`
}

func isNullJSON(raw json.RawMessage) bool {
	s := bytes.TrimSpace(raw)
	return len(s) == 0 || bytes.Equal(s, []byte("null"))
}

func validReservePercent(pct int) bool {
	return pct >= 0 && pct <= 50 && pct%5 == 0
}

var proposalActions = []string{
	"loop/pause", "loop/stop", "loop/resume", "loop/follow_standard", "loop/own", "loop/set_route_pin",
	"account/set_account_reserve", "account/set_reserve", "account/set_default_route_order",
	"away/end", "schedule/disable", "settings/set_menu_start_at_login",
	"loop/set_send_allowance", "loops/pause",
	"loop/step_off", "loop/step_on",
}

func ProposalActions() []string { return slices.Clone(proposalActions) }

func ValidateProposal(raw json.RawMessage, catalog Catalog) *Proposal {
	if isNullJSON(raw) {
		return nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil
	}
	var in rawProposal
	d := json.NewDecoder(bytes.NewReader(trimmed))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF {
		return nil
	}
	if !slices.Contains(proposalActions, in.Kind+"/"+in.Action) {
		return nil
	}
	if in.Keys != nil && in.Kind != "loops" {
		return nil
	}
	switch in.Kind {
	case "loops":
		return validateLoopsProposal(in, catalog)
	case "loop":
		return validateLoopProposal(in, catalog)
	case "account":
		return validateAccountProposal(in, catalog)
	case "away":
		return validateAwayProposal(in, catalog)
	case "schedule":
		return validateScheduleProposal(in, catalog)
	case "settings":
		return validateSettingsProposal(in, catalog)
	default:
		return nil
	}
}

const maxSendAllowance = 1_000_000

const notChangedYet = "Not changed yet · review and confirm on this device."

func validateLoopsProposal(in rawProposal, catalog Catalog) *Proposal {
	if in.Action != "pause" || in.Key != "" || in.Mode != "" || in.Name != "" || in.Account != "" || in.ReservePercent != nil || in.Enabled != nil || in.Allowance != nil {
		return nil
	}
	if len(in.Keys) < 2 || len(in.Keys) > MaxProposalLoops {
		return nil
	}
	loops := make([]ProposalLoop, 0, len(in.Keys))
	only := make([]any, 0, len(in.Keys))
	seen := map[string]bool{}
	for _, key := range in.Keys {
		loop, ok := catalog.Loops[key]
		if !ok || loop.Archived || seen[key] || !proposalTokenPattern.MatchString(key) || !slices.Contains(loop.Can, "pause") {
			return nil
		}
		seen[key] = true
		name := loop.Name
		if name == "" {
			name = loop.Key
		}
		loops = append(loops, ProposalLoop{Key: loop.Key, Name: name})
		only = append(only, loop.Key)
	}
	if !catalog.namesLoops(seen) {
		return nil
	}
	target := fmt.Sprintf("%d loops", len(loops))
	return &Proposal{
		Kind:        "loops",
		Action:      "pause",
		Loops:       loops,
		Target:      target,
		Title:       "Pause " + target,
		Summary:     "Not paused yet · review and confirm on this device.",
		PreparePath: "api/v2/loops/all/prepare",
		ConfirmPath: "api/v2/loops/all/confirm",
		PrepareBody: map[string]any{"action": "pause", "only": only},
		ConfirmBody: map[string]any{"action": "pause"},
	}
}

func validateAwayProposal(in rawProposal, catalog Catalog) *Proposal {
	if in.Keys != nil || in.Allowance != nil || in.ReservePercent != nil || in.Enabled != nil {
		return nil
	}
	if in.Key != "" || in.Mode != "" || in.Name != "" || in.Account != "" || in.Kind != "away" || in.Action != "end" || !catalog.AwayActive {
		return nil
	}
	return &Proposal{
		Kind:        "away",
		Action:      "end",
		Target:      "Away mode",
		Title:       "End away mode",
		Summary:     "Not ended yet · review and confirm on this device.",
		PreparePath: "api/v2/away/prepare",
		ConfirmPath: "api/v2/away/confirm",
		PrepareBody: map[string]any{"action": "end"},
		ConfirmBody: map[string]any{"action": "end"},
	}
}

func scheduleNamed(words string, schedules []CatalogSchedule) (CatalogSchedule, bool) {
	words = strings.TrimSpace(words)
	if words == "" || len(words) > 120 {
		return CatalogSchedule{}, false
	}
	var found []CatalogSchedule
	for _, s := range schedules {
		if strings.EqualFold(words, s.ID) || (s.Name != "" && strings.EqualFold(words, s.Name)) {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		return CatalogSchedule{}, false
	}
	return found[0], true
}

func validateScheduleProposal(in rawProposal, catalog Catalog) *Proposal {
	if in.Action != "disable" || in.Key != "" || in.Mode != "" || in.Account != "" || in.ReservePercent != nil || in.Enabled != nil || in.Allowance != nil {
		return nil
	}
	s, ok := scheduleNamed(in.Name, catalog.Schedules)
	if !ok || !s.Enabled || !catalog.namesSchedule(s.ID) {
		return nil
	}
	target := s.Name
	if target == "" {
		target = s.ID
	}
	return &Proposal{
		Kind:        "schedule",
		Action:      "disable",
		ID:          s.ID,
		Target:      target,
		Title:       "Disable the schedule " + target,
		Summary:     "Not disabled yet · review and confirm on this device.",
		PreparePath: "api/v2/schedules/prepare",
		ConfirmPath: "api/v2/schedules/confirm",
		PrepareBody: map[string]any{"action": "disable", "id": s.ID},
		ConfirmBody: map[string]any{"action": "disable", "id": s.ID},
	}
}

func validateSettingsProposal(in rawProposal, catalog Catalog) *Proposal {
	if in.Enabled == nil || *in.Enabled || !catalog.StartAtLogin {
		return nil
	}
	if in.Action != "set_menu_start_at_login" || in.Key != "" || in.Mode != "" || in.Name != "" || in.Account != "" || in.ReservePercent != nil || in.Allowance != nil {
		return nil
	}
	off := false
	return &Proposal{
		Kind:        "settings",
		Action:      "set_menu_start_at_login",
		Enabled:     &off,
		Target:      "Start at login",
		Title:       "Stop starting the menu at login",
		Summary:     notChangedYet,
		PreparePath: "api/v2/settings/prepare",
		ConfirmPath: "api/v2/settings/confirm",
		PrepareBody: map[string]any{"action": "set_menu_start_at_login", "enabled": false},
		ConfirmBody: map[string]any{"action": "set_menu_start_at_login"},
	}
}

func validateLoopProposal(in rawProposal, catalog Catalog) *Proposal {
	stepAction := in.Action == "step_off" || in.Action == "step_on"
	if in.Account != "" || in.ReservePercent != nil || in.Enabled != nil || (in.Name != "") != stepAction {
		return nil
	}
	if !proposalTokenPattern.MatchString(in.Key) {
		return nil
	}
	loop, ok := catalog.Loops[in.Key]
	if !ok || loop.Archived || !catalog.namesLoop(loop.Key) {
		return nil
	}
	target := loop.Name
	if target == "" {
		target = loop.Key
	}
	preparePath := "api/v2/loops/" + loop.Key + "/prepare"
	confirmPath := "api/v2/loops/" + loop.Key + "/confirm"

	if in.Action == "set_send_allowance" {
		current, known := catalog.SendAllowances[loop.Key]
		if in.Mode != "" || in.Allowance == nil || !known {
			return nil
		}
		lower := *in.Allowance
		if lower <= 0 || lower > maxSendAllowance || (current != 0 && lower >= current) || !catalog.typedNumber(lower) {
			return nil
		}
		return &Proposal{
			Kind:                 "loop",
			Action:               "set_send_allowance",
			Key:                  loop.Key,
			Allowance:            &lower,
			Target:               target,
			Title:                fmt.Sprintf("Lower the send allowance for %s to %d", target, lower),
			Summary:              notChangedYet,
			PreparePath:          "api/v2/routes/prepare",
			ConfirmPath:          "api/v2/routes/confirm",
			PrepareBody:          map[string]any{"action": "set_send_allowance", "loop": loop.Key, "allowance": lower, "lowerOnly": true},
			ConfirmBody:          map[string]any{"action": "set_send_allowance", "loop": loop.Key},
			RequiresAllowChanges: true,
		}
	}
	if in.Allowance != nil {
		return nil
	}
	if stepAction {
		step, ok := catalog.stepNamed(loop.Key, in.Name)
		if in.Mode != "" || !ok || step.Disabled != (in.Action == "step_on") {
			return nil
		}
		action, title := "off", "Turn off the step "+step.Label+" for "+target
		if in.Action == "step_on" {
			action, title = "on", "Turn on the step "+step.Label+" for "+target
		}
		return &Proposal{
			Kind:                 "loop",
			Action:               in.Action,
			Key:                  loop.Key,
			Target:               target,
			Title:                title,
			Summary:              notChangedYet,
			PreparePath:          "api/v2/routes/prepare",
			ConfirmPath:          "api/v2/routes/confirm",
			PrepareBody:          map[string]any{"action": action, "loop": loop.Key, "rank": step.Rank, "model": step.Model},
			ConfirmBody:          map[string]any{"action": action, "loop": loop.Key},
			RequiresAllowChanges: true,
		}
	}
	switch in.Action {
	case "pause", "stop", "resume":
		if in.Mode != "" || !slices.Contains(loop.Can, in.Action) {
			return nil
		}
		var title, summary string
		switch in.Action {
		case "pause":
			title = "Pause " + target
			summary = "Not paused yet · review and confirm on this device."
		case "stop":
			title = "Stop " + target
			summary = "Not stopped yet · review and confirm on this device."
		case "resume":
			title = "Resume " + target
			summary = "Not resumed yet · review and confirm on this device."
		}
		return &Proposal{
			Kind:        "loop",
			Action:      in.Action,
			Key:         loop.Key,
			Target:      target,
			Title:       title,
			Summary:     summary,
			PreparePath: preparePath,
			ConfirmPath: confirmPath,
			PrepareBody: map[string]any{"action": in.Action},
			ConfirmBody: map[string]any{"action": in.Action},
		}
	case "follow_standard", "own", "set_route_pin":
		action := in.Action
		if action == "set_route_pin" {
			switch in.Mode {
			case "standard":
				action = "follow_standard"
			case "own":
				action = "own"
			default:
				return nil
			}
		} else if in.Mode != "" {
			return nil
		}
		if !slices.Contains(loop.RouteCan, action) {
			return nil
		}
		title := "Follow standard route order for " + target
		if action == "own" {
			title = "Pin " + target + " to its own routes"
		}
		return &Proposal{
			Kind:                 "loop",
			Action:               action,
			Key:                  loop.Key,
			Target:               target,
			Title:                title,
			Summary:              "Not changed yet · review and confirm on this device.",
			PreparePath:          preparePath,
			ConfirmPath:          confirmPath,
			PrepareBody:          map[string]any{"action": action},
			ConfirmBody:          map[string]any{"action": action},
			RequiresAllowChanges: true,
		}
	default:
		return nil
	}
}

func validateAccountProposal(in rawProposal, catalog Catalog) *Proposal {
	if !catalog.AccountsAvailable || in.Key != "" || in.Mode != "" || in.Name != "" || in.Allowance != nil {
		return nil
	}
	switch in.Action {
	case "set_account_reserve", "set_reserve":
		if in.Enabled != nil || in.ReservePercent == nil || !validReservePercent(*in.ReservePercent) {
			return nil
		}
		if !proposalTokenPattern.MatchString(in.Account) {
			return nil
		}
		acct, ok := catalog.Accounts[in.Account]
		if !ok || !catalog.namesAccount(acct.ID) {
			return nil
		}
		pct := *in.ReservePercent
		target := acct.Label
		if target == "" {
			target = acct.ID
		}
		return &Proposal{
			Kind:                 "account",
			Action:               "set_account_reserve",
			Account:              acct.ID,
			ReservePercent:       &pct,
			Target:               target,
			Title:                fmt.Sprintf("Set personal reserve on %s to %d%%", target, pct),
			Summary:              "Not changed yet · review and confirm on this device.",
			PreparePath:          "api/v2/accounts/prepare",
			ConfirmPath:          "api/v2/accounts/confirm",
			PrepareBody:          map[string]any{"action": "set_account_reserve", "account": acct.ID, "reservePercent": pct},
			ConfirmBody:          map[string]any{"action": "set_account_reserve"},
			RequiresAllowChanges: true,
		}
	case "set_default_route_order":
		if in.Account != "" || in.ReservePercent != nil || in.Enabled == nil {
			return nil
		}
		enabled := *in.Enabled
		title := "Stop linking Accounts order to the default route order"
		if enabled {
			title = "Use Accounts order as the default route order"
		}
		return &Proposal{
			Kind:                 "account",
			Action:               "set_default_route_order",
			Enabled:              &enabled,
			Target:               "Accounts default route order",
			Title:                title,
			Summary:              "Not changed yet · review and confirm on this device.",
			PreparePath:          "api/v2/accounts/prepare",
			ConfirmPath:          "api/v2/accounts/confirm",
			PrepareBody:          map[string]any{"action": "set_default_route_order", "enabled": enabled},
			ConfirmBody:          map[string]any{"action": "set_default_route_order"},
			RequiresAllowChanges: true,
		}
	default:
		return nil
	}
}
