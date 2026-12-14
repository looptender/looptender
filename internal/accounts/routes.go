package accounts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"

	"github.com/looptender/looptender/internal/config"
)

const (
	RouteConsistent         = "consistent"
	RouteNotVerified        = "not_verified"
	RouteNotInCatalog       = "not_in_catalog"
	RouteProviderMismatch   = "provider_mismatch"
	RouteDirectoryMismatch  = "directory_mismatch"
	RouteCatalogUnavailable = "catalog_unavailable"
	RouteBillingMismatch    = "billing_mismatch"
)

type RouteAccount struct {
	Account  string `json:"id,omitempty"`
	Label    string `json:"label,omitempty"`
	Assigned string `json:"assigned"`
	Check    string `json:"check,omitempty"`
	Context  string `json:"context,omitempty"`
	Refused  bool   `json:"-"`
}

func RouteSelection(a config.Agent) (selection, dir string) {
	switch {
	case a.BB != nil:
		return "bb_thread", ""
	case a.Claude != nil:
		if d := a.Claude.Env["CLAUDE_CONFIG_DIR"]; d != "" {
			return "explicit_directory", filepath.Clean(d)
		}
		return "inherited", ""
	case a.Codex != nil:
		if d := a.Codex.Env["CODEX_HOME"]; d != "" {
			return "explicit_directory", filepath.Clean(d)
		}
		return "inherited", ""
	case a.Cursor != nil:
		if d := a.Cursor.Env["GROK_HOME"]; d != "" {
			return "explicit_directory", filepath.Clean(d)
		}
		return "inherited", ""
	}
	return "externally_managed", ""
}

func RouteContext(a config.Agent) string {
	selection, dir := RouteSelection(a)
	b, _ := json.Marshal([]string{a.Provider, selection, dir, a.Group})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func CheckRoute(f *File, a config.Agent) RouteAccount {
	if a.Account == "" {
		return RouteAccount{Assigned: "none", Context: RouteContext(a)}
	}
	out := RouteAccount{Account: a.Account, Assigned: "by_you"}
	if f == nil {
		out.Check = RouteCatalogUnavailable
		return out
	}
	e := Find(f, a.Account)
	if e == nil {
		out.Check, out.Refused = RouteNotInCatalog, a.BB == nil
		return out
	}
	out.Label = e.Label
	if a.BB != nil {
		out.Check = RouteNotVerified
		return out
	}
	if !sameProvider(e.Provider, a.Provider) {
		out.Check, out.Refused = RouteProviderMismatch, true
		return out
	}
	if _, dir := RouteSelection(a); e.Directory != "" && ((dir == "" && a.Cursor != nil) || (dir != "" && !sameDirectory(e.Directory, dir))) {
		out.Check, out.Refused = RouteDirectoryMismatch, true
		return out
	}
	if e.BillingBasis() != a.BillingBasis() {
		out.Check, out.Refused = RouteBillingMismatch, true
		return out
	}
	out.Check = RouteConsistent
	return out
}

func sameDirectory(entry, route string) bool {
	entry, route = filepath.Clean(entry), filepath.Clean(route)
	if entry == route {
		return true
	}
	resolved, err := filepath.EvalSymlinks(route)
	if err != nil {
		return false
	}
	if e, err := filepath.EvalSymlinks(entry); err == nil {
		entry = e
	}
	return filepath.Clean(resolved) == entry
}

func sameProvider(entry, route string) bool {
	if entry == "other" {
		switch route {
		case "claude-code", "codex", "cursor", "bb":
			return false
		}
		return route != ""
	}
	return entry == route
}

func RouteCheckText(check string) string {
	switch check {
	case RouteConsistent:
		return "assigned by you; the entry's provider and directory match this route"
	case RouteNotVerified:
		return "assigned by you; not verified"
	case RouteNotInCatalog:
		return "the accounts catalog has no entry with this ID"
	case RouteProviderMismatch:
		return "the accounts catalog entry is for another provider"
	case RouteDirectoryMismatch:
		return "the accounts catalog entry names another account directory than this route"
	case RouteBillingMismatch:
		return "the accounts catalog entry has another billing basis than this route"
	case RouteCatalogUnavailable:
		return "the accounts catalog could not be read, so the stated account was not compared"
	}
	return ""
}
