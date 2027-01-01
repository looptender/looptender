package acpregistry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/billing"
)

const MaxFileBytes = 2 << 20

type Catalog struct {
	Schema     string          `json:"$schema,omitempty"`
	Version    string          `json:"version,omitempty"`
	Agents     []Entry         `json:"agents"`
	Extensions json.RawMessage `json:"extensions,omitempty"`
}

type Entry struct {
	Schema       string          `json:"$schema,omitempty"`
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Version      string          `json:"version"`
	Description  string          `json:"description,omitempty"`
	Repository   string          `json:"repository,omitempty"`
	Website      string          `json:"website,omitempty"`
	Authors      []string        `json:"authors,omitempty"`
	License      string          `json:"license,omitempty"`
	LicenseURL   string          `json:"license_url,omitempty"`
	Icon         string          `json:"icon,omitempty"`
	Distribution Distribution    `json:"distribution"`
	Preview      *PreviewChannel `json:"preview,omitempty"`
}

type PreviewChannel struct {
	Version      string       `json:"version"`
	Distribution Distribution `json:"distribution"`
}

type Distribution struct {
	Binary map[string]BinaryTarget `json:"binary,omitempty"`
	Npx    *PackageTarget          `json:"npx,omitempty"`
	Uvx    *PackageTarget          `json:"uvx,omitempty"`
}

type BinaryTarget struct {
	Archive string            `json:"archive,omitempty"`
	Cmd     string            `json:"cmd"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	SHA256  string            `json:"sha256,omitempty"`
	Size    int64             `json:"size,omitempty"`
}

type PackageTarget struct {
	Package string            `json:"package"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

type ResolvedLaunch struct {
	AgentID string
	Name    string
	Version string
	Target  string
	Command []string
	Env     map[string]string
}

var ErrNotFound = errors.New("agent not found in ACP registry")

var ErrNotInstalled = errors.New("ACP agent is not installed locally")

var shellWrappers = map[string]bool{
	"sh":         true,
	"bash":       true,
	"zsh":        true,
	"dash":       true,
	"ksh":        true,
	"fish":       true,
	"csh":        true,
	"tcsh":       true,
	"cmd":        true,
	"powershell": true,
	"pwsh":       true,
	"npx":        true,
	"uvx":        true,
	"pipx":       true,
	"curl":       true,
	"wget":       true,
	"env":        true,
}

func LoadFile(path string) (Catalog, error) {
	if strings.TrimSpace(path) == "" {
		return Catalog{}, errors.New("ACP registry file path is required")
	}
	info, err := os.Stat(path)
	if err != nil {
		return Catalog{}, fmt.Errorf("read ACP registry file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return Catalog{}, fmt.Errorf("ACP registry path %q must be a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return Catalog{}, fmt.Errorf("open ACP registry file: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return Catalog{}, fmt.Errorf("read ACP registry file: %w", err)
	}
	if len(data) > MaxFileBytes {
		return Catalog{}, fmt.Errorf("ACP registry file exceeds %d bytes", MaxFileBytes)
	}
	return Parse(data)
}

func Parse(data []byte) (Catalog, error) {
	if len(data) > MaxFileBytes {
		return Catalog{}, fmt.Errorf("ACP registry data exceeds %d bytes", MaxFileBytes)
	}
	if !utf8.Valid(data) {
		return Catalog{}, errors.New("ACP registry manifest must be valid UTF-8")
	}
	var top map[string]json.RawMessage
	if err := decodeStrictSingle(data, &top); err != nil {
		return Catalog{}, fmt.Errorf("parse ACP registry manifest: %w", err)
	}
	if top == nil {
		return Catalog{}, errors.New("ACP registry manifest must be a JSON object")
	}
	if _, hasAgents := top["agents"]; hasAgents {
		var cat Catalog
		if err := decodeStrictSingle(data, &cat); err != nil {
			return Catalog{}, fmt.Errorf("parse ACP registry catalog: %w", err)
		}
		if err := validateCatalog(cat); err != nil {
			return Catalog{}, err
		}
		return cat, nil
	}
	var entry Entry
	if err := decodeStrictSingle(data, &entry); err != nil {
		return Catalog{}, fmt.Errorf("parse ACP agent manifest: %w", err)
	}
	cat := Catalog{Agents: []Entry{entry}}
	if err := validateCatalog(cat); err != nil {
		return Catalog{}, err
	}
	return cat, nil
}

func decodeStrictSingle(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("unexpected trailing JSON content")
		}
		return err
	}
	return nil
}

func validateCatalog(cat Catalog) error {
	if len(cat.Agents) == 0 {
		return errors.New("ACP registry manifest contains no agents")
	}
	seen := make(map[string]bool, len(cat.Agents))
	for i, a := range cat.Agents {
		if err := validateEntry(a); err != nil {
			return fmt.Errorf("agent[%d]: %w", i, err)
		}
		if seen[a.ID] {
			return fmt.Errorf("duplicate agent id %q in ACP registry", a.ID)
		}
		seen[a.ID] = true
	}
	return nil
}

var validBinaryTargets = map[string]bool{
	"darwin-aarch64":     true,
	"darwin-x86_64":      true,
	"linux-x86_64":       true,
	"linux-aarch64":      true,
	"linux-x86_64-musl":  true,
	"linux-aarch64-musl": true,
	"windows-x86_64":     true,
	"windows-aarch64":    true,
}

func validateEntry(a Entry) error {
	if strings.TrimSpace(a.ID) == "" || hasControl(a.ID) {
		return errors.New("id must be a non-empty string with no control characters")
	}
	if strings.TrimSpace(a.Name) == "" || hasControl(a.Name) {
		return fmt.Errorf("agent %q: name must be a non-empty string with no control characters", a.ID)
	}
	if strings.TrimSpace(a.Version) == "" || hasControl(a.Version) {
		return fmt.Errorf("agent %q: version must be a non-empty string with no control characters", a.ID)
	}
	if err := validateDistributionTargets(a.ID, "distribution", a.Distribution); err != nil {
		return err
	}
	if a.Preview != nil {
		if strings.TrimSpace(a.Preview.Version) == "" || hasControl(a.Preview.Version) {
			return fmt.Errorf("agent %q: preview.version must be a non-empty string with no control characters", a.ID)
		}
		if err := validateDistributionTargets(a.ID, "preview.distribution", a.Preview.Distribution); err != nil {
			return err
		}
	}
	return nil
}

func validateDistributionTargets(agentID, field string, d Distribution) error {
	for target := range d.Binary {
		if !validBinaryTargets[target] {
			return fmt.Errorf("agent %q: %s.binary contains unsupported platform key %q", agentID, field, target)
		}
	}
	return nil
}

func (c Catalog) Find(id string) (Entry, bool) {
	for _, a := range c.Agents {
		if a.ID == id {
			return a, true
		}
	}
	return Entry{}, false
}

func PlatformTarget(goos, goarch string) (string, error) {
	switch goos + "/" + goarch {
	case "darwin/arm64":
		return "darwin-aarch64", nil
	case "darwin/amd64":
		return "darwin-x86_64", nil
	case "linux/amd64":
		return "linux-x86_64", nil
	case "linux/arm64":
		return "linux-aarch64", nil
	case "windows/amd64":
		return "windows-x86_64", nil
	case "windows/arm64":
		return "windows-aarch64", nil
	default:
		return "", fmt.Errorf("unsupported ACP registry platform %s/%s", goos, goarch)
	}
}

func ResolveInstalled(entry Entry, goos, goarch string, lookPath func(string) (string, error)) (ResolvedLaunch, error) {
	if err := validateEntry(entry); err != nil {
		return ResolvedLaunch{}, err
	}
	target, err := PlatformTarget(goos, goarch)
	if err != nil {
		return ResolvedLaunch{}, err
	}
	if lookPath == nil {
		return ResolvedLaunch{}, errors.New("executable lookup function is required")
	}
	bin, ok := entry.Distribution.Binary[target]
	if !ok {
		return ResolvedLaunch{}, refuseAutoInstall(entry, target, availableDistributions(entry.Distribution))
	}
	lookupCmd, err := validateBinaryCommand(entry.ID, bin.Cmd)
	if err != nil {
		return ResolvedLaunch{}, err
	}
	args, err := validateArgs(entry.ID, bin.Args)
	if err != nil {
		return ResolvedLaunch{}, err
	}
	env, err := validateEnv(entry.ID, bin.Env)
	if err != nil {
		return ResolvedLaunch{}, err
	}
	resolved, err := lookPath(lookupCmd)
	if err != nil {
		distDesc := "binary (" + target + ")"
		if strings.TrimSpace(bin.Archive) != "" {
			distDesc = "binary archive (" + target + ")"
		}
		return ResolvedLaunch{}, fmt.Errorf("%w: agent %q (version %s, distribution: %s) executable %q was not found locally; Looptender never downloads or auto-installs agent binaries or packages. Install it yourself and run: looptender init --agent acp --acp-command <executable> (plus optional --acp-arg)", ErrNotInstalled, entry.ID, entry.Version, distDesc, lookupCmd)
	}
	cmd := make([]string, 0, 1+len(args))
	cmd = append(cmd, resolved)
	cmd = append(cmd, args...)
	return ResolvedLaunch{
		AgentID: entry.ID,
		Name:    entry.Name,
		Version: entry.Version,
		Target:  target,
		Command: cmd,
		Env:     env,
	}, nil
}

func refuseAutoInstall(entry Entry, target string, kinds []string) error {
	dist := "none"
	if len(kinds) > 0 {
		dist = strings.Join(kinds, ", ")
	}
	return fmt.Errorf("%w: agent %q (version %s, distribution: %s) has no locally installed binary entry for %s; Looptender never downloads or auto-installs agent binaries or packages (including npx or uvx). Install it yourself and run: looptender init --agent acp --acp-command <executable> (plus optional --acp-arg)", ErrNotInstalled, entry.ID, entry.Version, dist, target)
}

func availableDistributions(d Distribution) []string {
	var kinds []string
	if len(d.Binary) > 0 {
		targets := make([]string, 0, len(d.Binary))
		for k := range d.Binary {
			targets = append(targets, k)
		}
		sort.Strings(targets)
		kinds = append(kinds, "binary["+strings.Join(targets, ",")+"]")
	}
	if d.Npx != nil {
		kinds = append(kinds, "npx")
	}
	if d.Uvx != nil {
		kinds = append(kinds, "uvx")
	}
	return kinds
}

func validateBinaryCommand(agentID, raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("agent %q: binary cmd must be non-empty", agentID)
	}
	if !utf8.ValidString(raw) || hasControl(raw) {
		return "", fmt.Errorf("agent %q: binary cmd must be valid UTF-8 with no control characters", agentID)
	}
	if strings.ContainsAny(raw, ";|&`$><") {
		return "", fmt.Errorf("agent %q: binary cmd %q contains shell metacharacters", agentID, raw)
	}
	if strings.Contains(raw, "..") {
		return "", fmt.Errorf("agent %q: binary cmd %q must not contain parent directory traversal", agentID, raw)
	}
	lookup := raw
	if strings.HasPrefix(lookup, "./") {
		lookup = strings.TrimPrefix(lookup, "./")
		if lookup == "" || strings.ContainsAny(lookup, `/\`) {
			return "", fmt.Errorf("agent %q: binary cmd %q must be a direct executable name or absolute path", agentID, raw)
		}
	} else if strings.HasPrefix(lookup, `.\`) {
		lookup = strings.TrimPrefix(lookup, `.\`)
		if lookup == "" || strings.ContainsAny(lookup, `/\`) {
			return "", fmt.Errorf("agent %q: binary cmd %q must be a direct executable name or absolute path", agentID, raw)
		}
	} else if !filepath.IsAbs(lookup) && strings.ContainsAny(lookup, `/\`) {
		return "", fmt.Errorf("agent %q: binary cmd %q must be a bare executable name, ./<name>, or absolute path", agentID, raw)
	}
	base := strings.ToLower(filepath.Base(lookup))
	switch ext := filepath.Ext(base); ext {
	case ".exe", ".cmd", ".bat", ".com":
		base = strings.TrimSuffix(base, ext)
	}
	if shellWrappers[base] {
		return "", fmt.Errorf("agent %q: binary cmd %q uses a refused shell or package runner wrapper", agentID, raw)
	}
	return lookup, nil
}

func validateArgs(agentID string, raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]string, len(raw))
	for i, arg := range raw {
		if arg == "" {
			return nil, fmt.Errorf("agent %q: binary args[%d] must be non-empty", agentID, i)
		}
		if !utf8.ValidString(arg) || hasControl(arg) {
			return nil, fmt.Errorf("agent %q: binary args[%d] must be valid UTF-8 with no control characters", agentID, i)
		}
		out[i] = arg
	}
	return out, nil
}

func validateEnv(agentID string, raw map[string]string) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(raw))
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := raw[k]
		if strings.TrimSpace(k) == "" || strings.Contains(k, "=") || !utf8.ValidString(k) || hasControl(k) {
			return nil, fmt.Errorf("agent %q: invalid environment variable name %q", agentID, k)
		}
		if billing.KeyShaped(k) {
			return nil, fmt.Errorf("agent %q: environment variable %q is key-shaped and refused in ACP registry manifests", agentID, k)
		}
		if !utf8.ValidString(v) || hasControl(v) {
			return nil, fmt.Errorf("agent %q: environment variable %q value must be valid UTF-8 with no control characters", agentID, k)
		}
		out[k] = v
	}
	return out, nil
}

func hasControl(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}
