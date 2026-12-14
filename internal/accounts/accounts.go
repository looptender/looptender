package accounts

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const MaxEntries = 64
const MaxBytes = 1 << 20
const FileName = "accounts.json"

var ErrInvalid = errors.New("accounts storage unavailable or invalid")
var ErrChanged = errors.New("accounts selection changed; review again")
var ErrDefaultLoginMarked = errors.New("another Claude Code account is marked as this computer's default login")

type Observation struct {
	PlanReason string     `json:"planReason,omitempty"`
	PlanAt     *time.Time `json:"planObservedAt,omitempty"`
	Revision   string     `json:"revision"`
	Context    string     `json:"context"`
	At         time.Time  `json:"observedAt"`
	Auth       string     `json:"auth"`
	Reason     string     `json:"reason"`
	Version    string     `json:"cliVersion"`
	Plan       string     `json:"plan"`
	Caller     string     `json:"caller"`
}
type Entry struct {
	ID           string       `json:"id"`
	Label        string       `json:"label"`
	Provider     string       `json:"provider"`
	Mode         string       `json:"selection"`
	CLI          string       `json:"executable"`
	Directory    string       `json:"accountDirectory"`
	Workdir      string       `json:"workdir"`
	Revision     string       `json:"revision"`
	Context      string       `json:"context"`
	UpdatedAt    time.Time    `json:"updatedAt"`
	UpdatedBy    string       `json:"updatedBy"`
	Last         *Observation `json:"lastObservation"`
	Attempt      *Observation `json:"lastAttempt"`
	DefaultLogin bool         `json:"defaultLogin,omitempty"`
	Billing      string       `json:"billing,omitempty"`
	KeySource    string       `json:"keySource,omitempty"`
}
type File struct {
	SchemaVersion int     `json:"schemaVersion"`
	Salt          string  `json:"salt"`
	Entries       []Entry `json:"entries"`
}

const GrokHomeSchema = 3

func needsGrokHomeSchema(f File) bool {
	for _, e := range f.Entries {
		if e.Provider == "cursor" && e.Mode == "explicit_directory" {
			return true
		}
	}
	return false
}

const DefaultLoginSchema = 4

func needsDefaultLoginSchema(f File) bool {
	for _, e := range f.Entries {
		if e.DefaultLogin {
			return true
		}
	}
	return false
}

const BillingSchema = 5

const (
	KeySourceToolStore      = "tool_store"
	KeySourceKeychainHelper = "keychain_helper"
)

func needsBillingSchema(f File) bool {
	for _, e := range f.Entries {
		if e.Billing != "" || e.KeySource != "" {
			return true
		}
	}
	return false
}

func knownSchema(v int) bool { return v >= 1 && v <= BillingSchema }

func validBilling(e Entry) bool {
	switch e.Billing {
	case "":
		return e.KeySource == ""
	case string(billing.Metered), string(billing.Local):
	default:
		return false
	}
	if e.Provider != "claude-code" || e.Mode != "explicit_directory" {
		return false
	}
	switch e.KeySource {
	case KeySourceToolStore, KeySourceKeychainHelper:
		return true
	case "":
		return e.Billing == string(billing.Local)
	}
	return false
}

func (e Entry) BillingBasis() billing.Basis { return billing.Of(e.Billing) }

func (e Entry) Subscription() bool { return e.BillingBasis() == billing.Subscription }

func BillingProblem(e Entry) string {
	switch {
	case e.Billing != "" && e.Billing != string(billing.Metered) && e.Billing != string(billing.Local):
		return "--billing must be subscription, metered or local"
	case e.Billing == "" && e.KeySource != "":
		return "--key-source applies only to a metered or local account"
	case e.Billing == "":
		return ""
	case e.Provider != "claude-code" || e.Mode != "explicit_directory":
		return "a metered or local account is a Claude Code account directory (--provider claude-code --selection explicit_directory) in this version"
	case e.DefaultLogin:
		return "this computer's default Claude Code login is never a metered or local account"
	case e.KeySource != "" && e.KeySource != KeySourceToolStore && e.KeySource != KeySourceKeychainHelper:
		return "--key-source must be tool_store or keychain_helper: the name of where the agent program finds the key, never a command or the key itself"
	case e.Billing == string(billing.Metered) && e.KeySource == "":
		return "a metered account needs --key-source tool_store or keychain_helper: where the agent program finds the key"
	}
	return ""
}

func DefaultLoginEntry(f File) *Entry {
	for i := range f.Entries {
		if f.Entries[i].DefaultLogin {
			return &f.Entries[i]
		}
	}
	return nil
}

func LowestSchema(f File) int {
	switch {
	case needsBillingSchema(f):
		return BillingSchema
	case needsDefaultLoginSchema(f):
		return DefaultLoginSchema
	case needsGrokHomeSchema(f):
		return GrokHomeSchema
	case needsPlanSchema(f):
		return 2
	}
	return 1
}

var markHome = os.UserHomeDir

func defaultFolderBesideMark(f File) error {
	if DefaultLoginEntry(f) == nil {
		return nil
	}
	home, err := markHome()
	if err != nil || !filepath.IsAbs(home) {
		return nil
	}
	def := sameDirKey(filepath.Join(home, ".claude"))
	for _, e := range f.Entries {
		if e.Provider == "claude-code" && e.Mode == "explicit_directory" && sameDirKey(e.Directory) == def {
			return ErrDefaultLoginMarked
		}
	}
	return nil
}

func sameDirKey(dir string) string {
	dir = filepath.Clean(dir)
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
}

func validDefaultLogin(f File) error {
	marked := 0
	for _, e := range f.Entries {
		if e.DefaultLogin {
			marked++
		}
	}
	if marked == 0 {
		return nil
	}
	if marked > 1 {
		return ErrInvalid
	}
	for _, e := range f.Entries {
		if e.Provider == "claude-code" && e.Mode == "inherited" {
			return ErrDefaultLoginMarked
		}
	}
	return nil
}

func needsPlanSchema(f File) bool {
	for _, e := range f.Entries {
		for _, o := range []*Observation{e.Last, e.Attempt} {
			if o == nil {
				continue
			}
			if o.PlanAt != nil || o.PlanReason != "" {
				return true
			}
			switch o.Plan {
			case "", "max", "pro", "team", "enterprise", "free":
			default:
				return true
			}
		}
	}
	return false
}

func token() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("random source unavailable")
	}
	return hex.EncodeToString(b[:])
}
func Text(s string, max int) bool {
	if !utf8.ValidString(s) || strings.TrimSpace(s) == "" || len(s) > max {
		return false
	}
	for _, c := range s {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
			return false
		}
	}
	return true
}
func supported(p string) bool {
	return p == "claude-code" || p == "codex" || p == "antigravity"
}
func explicitDirectorySupported(p string) bool {
	return p == "claude-code" || p == "codex" || p == "cursor"
}

func SignInCheckedExternally(p string) bool { return p == "cursor" }
func validToken(s string) bool              { b, e := hex.DecodeString(s); return e == nil && len(b) == 16 }
func validDigest(s string) bool             { b, e := hex.DecodeString(s); return e == nil && len(b) == 32 }
func validEntry(e Entry) bool {
	if !validToken(e.ID) || !validToken(e.Revision) || !validDigest(e.Context) || !Text(e.Label, 120) || e.UpdatedAt.IsZero() || len(e.UpdatedBy) > 160 {
		return false
	}
	switch e.Provider {
	case "claude-code", "codex", "antigravity", "cursor", "bb", "other":
	default:
		return false
	}
	switch e.Mode {
	case "inherited", "explicit_directory", "externally_managed":
	default:
		return false
	}
	if e.Mode == "explicit_directory" && (!explicitDirectorySupported(e.Provider) || !filepath.IsAbs(e.Directory) || !Text(e.Directory, 4096)) {
		return false
	}
	if e.Mode != "explicit_directory" && e.Directory != "" {
		return false
	}
	if e.DefaultLogin && (e.Provider != "claude-code" || e.Mode != "explicit_directory") {
		return false
	}
	if !validBilling(e) || (e.DefaultLogin && e.Billing != "") {
		return false
	}
	if supported(e.Provider) {
		if !filepath.IsAbs(e.CLI) || !Text(e.CLI, 4096) || !filepath.IsAbs(e.Workdir) || !Text(e.Workdir, 4096) || e.Mode == "externally_managed" {
			return false
		}
	} else if e.Provider == "cursor" && e.Mode == "explicit_directory" {
		if e.CLI != "" || e.Workdir != "" {
			return false
		}
	} else if e.Mode != "externally_managed" || e.CLI != "" || e.Workdir != "" {
		return false
	}
	for _, o := range []*Observation{e.Last, e.Attempt} {
		if o == nil {
			continue
		}
		if o.Revision != e.Revision || o.Context != e.Context || o.At.IsZero() || len(o.Caller) > 160 || !validAuth(o.Auth) || !validReason(o.Reason) || (o.Version != "" && !versionPattern.MatchString(o.Version)) || !validPlan(o.Plan) || !validPlanReason(o.PlanReason) || (o.PlanAt != nil && (o.PlanAt.IsZero() || o.Plan == "" || o.PlanAt.After(o.At))) {
			return false
		}
	}
	if e.Last != nil && e.Last.Auth != "reported_present" && e.Last.Auth != "reported_absent" {
		return false
	}
	return true
}

var versionPattern = regexp.MustCompile(`^[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}$`)

func validAuth(s string) bool {
	return s == "reported_present" || s == "reported_absent" || s == "unavailable"
}
func validReason(s string) bool {
	switch s {
	case "", "not_checked", "unsupported", "context_changed", "version_unavailable", "command_unavailable", "timeout", "cancelled", "status_unavailable", "schema_unavailable":
		return true
	}
	return false
}
func validPlan(s string) bool {
	switch s {
	case "", "max", "free", "go", "plus", "pro", "prolite", "promax", "team", "self_serve_business_prolite", "self_serve_business_usage_based", "business", "ent26", "enterprise_cbp_automation", "enterprise_cbp_usage_based", "enterprise", "edu", "edu_plus", "edu_pro":
		return true
	}
	return false
}

func validPlanReason(s string) bool {
	switch s {
	case "", "timeout", "cancelled", "status_unavailable", "schema_unavailable", "unsupported", "no_account", "api_key", "account_type", "not_recognized":
		return true
	}
	return false
}
func planEvidence(provider string, o *Observation, now time.Time) Evidence {
	at := o.At
	source := observationSource(provider, o.Version)
	if provider == "codex" {
		source = "codex account/read"
		if o.PlanAt != nil {
			at = *o.PlanAt
		}
	}
	p := evidence("reported", o.Plan, source, at, now)
	p.Text = planText(o.Plan)
	if provider == "codex" && o.PlanReason != "" {
		p.Freshness = "stale"
		p.Reason = o.PlanReason
	}
	return p
}

func Context(f File, e Entry, env []string) string {
	return contextForOS(f, e, env, runtime.GOOS == "windows")
}
func contextForOS(f File, e Entry, env []string, windows bool) string {
	return contextDigest(f, e, contextInputs(e, env, windows), contextDefinition, windows)
}

var contextSessionNames = []string{
	"CLAUDE_AGENT_SDK_VERSION", "CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_SESSION_ATTENDED",
	"CLAUDE_CODE_REMOTE_SESSION_ID", "CLAUDE_CODE_BRIDGE_SESSION_ID", "CLAUDE_CODE_DISABLE_NESTED_SESSION_ID",
	"CLAUDE_CODE_EXECPATH", "CLAUDE_CODE_TMPDIR", "CLAUDE_TMPDIR",
	"CLAUDE_EFFORT", "CLAUDE_CODE_EFFORT_LEVEL", "CLAUDE_CODE_DISABLE_1M_CONTEXT",
	"CODEX_TOOL_CALL_ID", "CODEX_THREAD_ID", "CODEX_SANDBOX", "CODEX_SANDBOX_NETWORK_DISABLED",
}

var contextLocations = []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_STATE_HOME"}

var contextCloudPrefixes = []string{"AWS_", "GOOGLE_", "AZURE_", "CLOUDSDK_", "GCLOUD_", "GCE_METADATA_"}
var contextCloudNames = []string{"CLOUD_ML_REGION", "CLOUD_CODE_URL"}

const contextUserKey = " effective user"

var contextUserName = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

var osUserName = func() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	name := u.Username
	if i := strings.LastIndex(name, `\`); i >= 0 {
		name = name[i+1:]
	}
	return name, nil
}

func effectiveUser(env []string, windows bool) string {
	name := ""
	for _, pair := range env {
		k, v, ok := strings.Cut(pair, "=")
		if ok && environmentKey(k, windows) == environmentKey("USER", windows) {
			name = v
		}
	}
	if name == "" {
		if n, err := osUserName(); err == nil {
			name = n
		}
	}
	if !contextUserName.MatchString(name) {
		return "claude-code-user"
	}
	return name
}

func contextFamilies(provider string) (credential, tool []string) {
	cloud := contextCloudPrefixes
	switch provider {
	case "claude-code":
		return append([]string{"ANTHROPIC_"}, cloud...), []string{"CLAUDE_"}
	case "codex":
		return append([]string{"OPENAI_"}, cloud...), []string{"CODEX_"}
	case "antigravity":
		return append([]string{"GEMINI_"}, cloud...), []string{"AGY_", "ANTIGRAVITY_"}
	case "cursor":
		return cloud, []string{"CURSOR_"}
	}
	return append([]string{"ANTHROPIC_", "OPENAI_", "GEMINI_"}, cloud...), []string{"CLAUDE_", "CODEX_", "AGY_", "ANTIGRAVITY_"}
}

func contextInputs(e Entry, env []string, windows bool) map[string]string {
	credential, tool := contextFamilies(e.Provider)
	has := func(k string, prefixes []string) bool {
		for _, p := range prefixes {
			if strings.HasPrefix(k, environmentKey(p, windows)) {
				return true
			}
		}
		return false
	}
	named := func(k string, names []string) bool {
		for _, n := range names {
			if k == environmentKey(n, windows) {
				return true
			}
		}
		return false
	}
	m := map[string]string{contextUserKey: effectiveUser(env, windows)}
	for _, pair := range env {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || envvar.IsSupervisorSession(k) {
			continue
		}
		k = environmentKey(k, windows)
		relevant := has(k, credential) || named(k, contextCloudNames) || named(k, contextLocations) || (has(k, tool) && !named(k, contextSessionNames))
		if relevant {
			m[k] = v
		}
	}
	return m
}

func contextInputsDefinition3(e Entry, env []string, windows bool) map[string]string {
	m := map[string]string{}
	for _, pair := range env {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || envvar.IsSupervisorSession(k) {
			continue
		}
		k = environmentKey(k, windows)
		if k == environmentKey("CODEX_TOOL_CALL_ID", windows) || k == environmentKey("CODEX_SANDBOX", windows) {
			continue
		}
		relevant := false
		for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS"} {
			relevant = relevant || k == environmentKey(name, windows)
		}
		if !windows {
			for _, name := range []string{"http_proxy", "https_proxy", "all_proxy", "no_proxy"} {
				relevant = relevant || k == name
			}
		}
		for _, prefix := range []string{"ANTHROPIC_", "CLAUDE_", "CODEX_", "OPENAI_", "AWS_", "GOOGLE_", "AZURE_"} {
			relevant = relevant || strings.HasPrefix(k, environmentKey(prefix, windows))
		}
		if e.Provider == "antigravity" {
			for _, prefix := range []string{"AGY_", "ANTIGRAVITY_"} {
				relevant = relevant || strings.HasPrefix(k, environmentKey(prefix, windows))
			}
		}
		if relevant {
			m[k] = v
		}
	}
	return m
}

func contextDigest(f File, e Entry, m map[string]string, definition string, windows bool) string {
	if e.Mode == "explicit_directory" {
		switch e.Provider {
		case "claude-code":
			m[environmentKey("CLAUDE_CONFIG_DIR", windows)] = e.Directory
		case "codex":
			m[environmentKey("CODEX_HOME", windows)] = e.Directory
		case "cursor":
			m[environmentKey("GROK_HOME", windows)] = e.Directory
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	key, _ := hex.DecodeString(f.Salt)
	h := hmac.New(sha256.New, key)
	_, _ = h.Write([]byte(definition + "\n"))
	enc := json.NewEncoder(h)
	_ = enc.Encode([]string{e.Provider, e.Mode, e.CLI, e.Directory, e.Workdir})
	for _, k := range keys {
		_ = enc.Encode([]string{k, m[k]})
	}
	sum := h.Sum(nil)[:24]
	return hex.EncodeToString(append(sum, contextTag(key, sum)...))
}

const contextDefinition = "looptender accounts context 4"

const contextDefinition3 = "looptender accounts context 3"

const contextTagDefinition = "looptender accounts context 2"

func contextTag(key, sum []byte) []byte {
	return contextTagForDefinition(key, sum, contextTagDefinition)
}

func contextTagForDefinition(key, sum []byte, definition string) []byte {
	h := hmac.New(sha256.New, key)
	_, _ = h.Write([]byte(definition + " tag\n"))
	_, _ = h.Write(sum)
	return h.Sum(nil)[:8]
}

func protectedDefinition(f File, digest string) bool {
	return taggedDefinition(f, digest, contextTagDefinition)
}

func taggedDefinition(f File, digest, definition string) bool {
	b, err := hex.DecodeString(digest)
	if err != nil || len(b) != 32 {
		return false
	}
	key, _ := hex.DecodeString(f.Salt)
	return hmac.Equal(b[24:], contextTagForDefinition(key, b[:24], definition))
}

func Bound(f File, e Entry, env []string) (string, bool) {
	return boundForOS(f, e, env, runtime.GOOS == "windows")
}
func boundForOS(f File, e Entry, env []string, windows bool) (string, bool) {
	current := contextForOS(f, e, env, windows)
	if current == e.Context || !protectedDefinition(f, e.Context) {
		return current, true
	}
	return current, contextDigest(f, e, contextInputsDefinition3(e, env, windows), contextDefinition3, windows) == e.Context
}
func checkDir(dir string) error {
	st, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !st.IsDir() || !config.OwnedByUser(st) || (runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0) {
		return ErrInvalid
	}
	return nil
}
func checkFile(path string) error {
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !config.PrivateFile(st) {
		return ErrInvalid
	}
	return nil
}
func Load(dir string) (File, error) {
	if checkDir(dir) != nil {
		return File{}, ErrInvalid
	}
	p := filepath.Join(dir, FileName)
	st, err := snapshot.LstatRecord(p)
	if errors.Is(err, os.ErrNotExist) {
		return File{SchemaVersion: 1, Entries: []Entry{}}, nil
	}
	if err != nil || !config.PrivateFile(st) || st.Size() > MaxBytes {
		return File{}, ErrInvalid
	}
	opened, err := snapshot.OpenRecord(p)
	if err != nil {
		return File{}, ErrInvalid
	}
	defer opened.Close()
	info, err := opened.Stat()
	if err != nil || !config.PrivateFile(info) || info.Mode()&os.ModeSymlink != 0 || info.Size() > MaxBytes {
		return File{}, ErrInvalid
	}
	pathInfo, err := snapshot.LstatRecord(p)
	if err != nil || !config.PrivateFile(pathInfo) || pathInfo.Mode()&os.ModeSymlink != 0 {
		return File{}, ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(opened, MaxBytes+1))
	if err != nil || len(raw) > MaxBytes {
		return File{}, ErrInvalid
	}
	var f File
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || !knownSchema(f.SchemaVersion) || (f.SchemaVersion == 1 && needsPlanSchema(f)) || (f.SchemaVersion < GrokHomeSchema && needsGrokHomeSchema(f)) || (f.SchemaVersion < DefaultLoginSchema && needsDefaultLoginSchema(f)) || (f.SchemaVersion < BillingSchema && needsBillingSchema(f)) || !validToken(f.Salt) || f.Entries == nil || len(f.Entries) > MaxEntries {
		return File{}, ErrInvalid
	}
	ids := map[string]bool{}
	for _, e := range f.Entries {
		if !validEntry(e) || ids[e.ID] {
			return File{}, ErrInvalid
		}
		ids[e.ID] = true
	}
	if validDefaultLogin(f) != nil {
		return File{}, ErrInvalid
	}
	return f, nil
}

func Update(dir string, fn func(*File) error) error {
	if checkDir(dir) != nil {
		return ErrInvalid
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return ErrInvalid
	}
	if checkFile(filepath.Join(dir, "accounts.lock")) != nil {
		return ErrInvalid
	}
	held, err := lock.AcquireNamed(dir, "accounts")
	if err != nil {
		return err
	}
	defer held.Release()
	f, err := Load(dir)
	if err != nil {
		return err
	}
	loadedSchema := f.SchemaVersion
	if f.Salt == "" {
		f.Salt = token()
	}
	if err = fn(&f); err != nil {
		return err
	}
	if !knownSchema(f.SchemaVersion) || len(f.Entries) > MaxEntries {
		return ErrInvalid
	}
	ids := map[string]bool{}
	for _, e := range f.Entries {
		if !validEntry(e) || ids[e.ID] {
			return ErrInvalid
		}
		ids[e.ID] = true
	}
	if err := validDefaultLogin(f); err != nil {
		return err
	}
	if err := defaultFolderBesideMark(f); err != nil {
		return err
	}
	switch {
	case needsBillingSchema(f):
		f.SchemaVersion = BillingSchema
	case needsDefaultLoginSchema(f):
		f.SchemaVersion = DefaultLoginSchema
	case loadedSchema >= DefaultLoginSchema:
		f.SchemaVersion = LowestSchema(f)
	default:
		if loadedSchema >= 2 || needsPlanSchema(f) {
			f.SchemaVersion = max(f.SchemaVersion, 2)
		}
		if loadedSchema >= GrokHomeSchema || needsGrokHomeSchema(f) {
			f.SchemaVersion = GrokHomeSchema
		}
	}
	raw, err := json.Marshal(f)
	if err != nil || len(raw) > MaxBytes {
		return ErrInvalid
	}
	return control.WritePrivateFile(filepath.Join(dir, FileName), append(raw, '\n'))
}
func Find(f *File, id string) *Entry {
	for i := range f.Entries {
		if f.Entries[i].ID == id {
			return &f.Entries[i]
		}
	}
	return nil
}

func Remove(dir, id, expectedRevision string) (Entry, error) {
	if !validToken(id) {
		return Entry{}, ErrInvalid
	}
	if expectedRevision != "" && !validToken(expectedRevision) {
		return Entry{}, ErrChanged
	}
	var removed Entry
	err := Update(dir, func(f *File) error {
		at := -1
		for i := range f.Entries {
			if f.Entries[i].ID == id {
				at = i
				break
			}
		}
		if at < 0 {
			return ErrChanged
		}
		if expectedRevision != "" && f.Entries[at].Revision != expectedRevision {
			return ErrChanged
		}
		removed = f.Entries[at]
		f.Entries = append(f.Entries[:at:at], f.Entries[at+1:]...)
		return nil
	})
	if err != nil {
		return Entry{}, err
	}
	return removed, nil
}
func NewEntry(f File, e Entry, caller string, now time.Time, env []string) Entry {
	e.ID = token()
	e.Revision = token()
	e.UpdatedAt = now
	e.UpdatedBy = caller
	e.Last = nil
	e.Attempt = nil
	e.Context = Context(f, e, env)
	return e
}
func Revise(f File, old Entry, e Entry, caller string, now time.Time, env []string) Entry {
	e = NewEntry(f, e, caller, now, env)
	e.ID = old.ID
	e.DefaultLogin = old.DefaultLogin && e.Provider == "claude-code" && e.Mode == "explicit_directory"
	if e.Billing == "" && e.KeySource == "" && !e.DefaultLogin {
		e.Billing, e.KeySource = old.Billing, old.KeySource
		if !validBilling(e) {
			e.Billing, e.KeySource = "", ""
		}
	}
	return e
}

type Evidence struct {
	Text       string     `json:"text"`
	State      string     `json:"state"`
	Value      string     `json:"value,omitempty"`
	Source     string     `json:"source,omitempty"`
	ObservedAt *time.Time `json:"observedAt,omitempty"`
	Freshness  string     `json:"freshness"`
	AgeSeconds *int64     `json:"ageSeconds,omitempty"`
	CheckAgain bool       `json:"checkAgain,omitempty"`
	Missing    string     `json:"missing,omitempty"`
	Reason     string     `json:"reason,omitempty"`
}

const (
	MissingNotReported   = "not_reported"
	MissingNotRecognized = "not_recognized"
	MissingNoLogin       = "no_login"
	MissingNotChecked    = "not_checked"
	MissingNotRecorded   = "not_recorded"
)

const (
	RoutesNamed   = "named"
	RoutesNone    = "none"
	RoutesUnknown = "unknown"
)

type Card struct {
	UsageUpdating   *UsageUpdating `json:"usageUpdating,omitempty"`
	Quota           *QuotaView     `json:"quota,omitempty"`
	ID              string         `json:"id"`
	Handle          string         `json:"-"`
	Label           string         `json:"label"`
	Provider        string         `json:"provider"`
	Selection       string         `json:"selection"`
	Auth            Evidence       `json:"auth"`
	Plan            Evidence       `json:"plan"`
	ConfiguredModel Evidence       `json:"configuredModel"`
	ObservedModel   Evidence       `json:"observedModel"`
	Reason          string         `json:"reason,omitempty"`
	FailedCheckAt   *time.Time     `json:"failedCheckAt,omitempty"`
	Uses            string         `json:"uses"`
	Identity        string         `json:"identity"`
	Login           *LoginView     `json:"login,omitempty"`
	LocalAuth       string         `json:"localAuth,omitempty"`
	ContextMissing  bool           `json:"contextMissing,omitempty"`
	ProgramMissing  bool           `json:"programMissing,omitempty"`
	NeedsPerson     bool           `json:"needsPerson"`
	Attention       string         `json:"attention,omitempty"`
	Routes          string         `json:"routes,omitempty"`
	Billing         string         `json:"billing"`
	KeySource       string         `json:"keySource,omitempty"`
	Status          Status         `json:"status"`
	unbound         *bool
}
type View struct {
	State    string `json:"state"`
	Complete bool   `json:"complete"`
	Cards    []Card `json:"cards"`
}

const ConfirmAfter = 24 * time.Hour

func evidence(state, value, source string, at time.Time, now time.Time) Evidence {
	fresh := "fresh"
	if at.After(now) || now.Sub(at) >= 5*time.Minute {
		fresh = "stale"
	}
	e := Evidence{Text: authText(state), State: state, Value: value, Source: source, ObservedAt: &at, Freshness: fresh}
	if !at.After(now) {
		age := int64(now.Sub(at) / time.Second)
		e.AgeSeconds = &age
		e.CheckAgain = now.Sub(at) > ConfirmAfter
	}
	return e
}

func attention(e Entry, c Card) string {
	switch {
	case c.Reason == "context_changed":
		return "context_changed"
	case e.Attempt != nil && e.Attempt.Auth == "unavailable" && c.Reason != "unsupported":
		return "check_failed"
	case c.Auth.State == "reported_absent":
		return "no_login"
	}
	return ""
}
func Project(f File, now time.Time) View {
	v := View{State: "available", Complete: true, Cards: []Card{}}
	unavailable := Evidence{Text: "Unavailable", State: "unavailable", Freshness: "unavailable"}
	notRecorded := Evidence{Text: "Not recorded", State: "unavailable", Freshness: "unavailable", Missing: MissingNotRecorded}
	for _, e := range f.Entries {
		c := Card{ID: e.ID, Handle: f.Handle(e.ID), Label: e.Label, Provider: e.Provider, Selection: e.Mode, Billing: string(e.BillingBasis()), KeySource: e.KeySource, Auth: Evidence{Text: "Not checked", State: "unchecked", Freshness: "unavailable"}, Plan: unavailable, ConfiguredModel: notRecorded, ObservedModel: notRecorded, Uses: "unavailable", Identity: "selected_context_only"}
		if !supported(e.Provider) && !SignInCheckedExternally(e.Provider) {
			c.Auth.State = "unavailable"
			c.Auth.Text = "Externally managed or unsupported"
			c.Reason = "unsupported"
			c.Identity = "unavailable"
		}
		if o := e.Attempt; o != nil {
			c.Auth = evidence(o.Auth, "", observationSource(e.Provider, o.Version), o.At, now)
			c.Reason = o.Reason
			if o.Auth == "unavailable" {
				c.Auth.Freshness = "unavailable"
			}
			if o.Plan != "" {
				c.Plan = planEvidence(e.Provider, o, now)
				c.Plan.Text = planText(o.Plan)
			}
		}
		if e.Last != nil && (e.Attempt == nil || e.Attempt.Auth == "unavailable") {
			c.Auth = evidence(e.Last.Auth, "", observationSource(e.Provider, e.Last.Version), e.Last.At, now)
			c.Auth.Freshness = "stale"
			if e.Attempt != nil {
				at := e.Attempt.At
				c.FailedCheckAt = &at
			}
			if e.Last.Plan != "" {
				c.Plan = planEvidence(e.Provider, e.Last, now)
				c.Plan.Text = planText(e.Last.Plan)
				c.Plan.Freshness = "stale"
			}
		}
		c.Plan = missingPlan(e.Provider, c.Auth.State, c.Plan)
		if e.Provider == "codex" && c.Plan.Value == "" && e.Attempt != nil && e.Attempt.PlanReason != "" {
			c.Plan.Missing = e.Attempt.PlanReason
			c.Plan.Text = codexPlanMissing[e.Attempt.PlanReason]
		}
		c.Attention = attention(e, c)
		c.NeedsPerson = c.Attention != ""
		c.Status = cardStatus(c)
		v.Cards = append(v.Cards, c)
	}
	return v
}

func missingPlan(provider, auth string, p Evidence) Evidence {
	if p.Value != "" {
		return p
	}
	why := ""
	switch {
	case provider == "codex" && auth == "reported_present":
		return Evidence{Text: "Codex plan has not been read; check again.", State: "unavailable", Freshness: "unavailable", Missing: MissingNotChecked}
	case provider != "claude-code" && provider != "codex":
	case auth == "unchecked":
		why = MissingNotChecked
	case auth == "reported_present":
		why = MissingNotRecognized
	case auth == "reported_absent":
		why = MissingNoLogin
	}
	if why == "" {
		return p
	}
	return Evidence{Text: missingText[why], State: "unavailable", Freshness: "unavailable", Missing: why}
}

var codexPlanMissing = map[string]string{
	"timeout": "Codex plan read timed out.", "cancelled": "Codex plan read was cancelled.",
	"status_unavailable": "Codex plan read failed.", "schema_unavailable": "Codex plan response was not recognized.",
	"unsupported": "This Codex CLI does not support the plan read.", "no_account": "Codex reported no account for the plan read.",
	"api_key": "API key accounts have no ChatGPT subscription plan.", "account_type": "This Codex account type has no recognized ChatGPT plan.",
	"not_recognized": "Codex reported no recognized plan.",
}
var missingText = map[string]string{
	MissingNotReported:   "The status command does not report this value.",
	MissingNotRecognized: "Claude Code's status reported no recognized plan.",
	MissingNoLogin:       "No plan is read without a login.",
	MissingNotChecked:    "Not checked",
}

func LinkRoutes(v *View, named map[string]bool, complete bool) {
	for i := range v.Cards {
		c := &v.Cards[i]
		switch {
		case named[c.ID]:
			c.Routes = RoutesNamed
		case complete:
			c.Routes = RoutesNone
		default:
			c.Routes = RoutesUnknown
		}
	}
}

const handleDefinition = "looptender account handle v1"

func (f File) Handle(id string) string {
	key, err := hex.DecodeString(f.Salt)
	if err != nil || len(key) == 0 || id == "" {
		return ""
	}
	h := hmac.New(sha256.New, key)
	_, _ = h.Write([]byte(handleDefinition + "\n" + id))
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func (f File) ByHandle(handle string) (string, bool) {
	for _, e := range f.Entries {
		if h := f.Handle(e.ID); h != "" && hmac.Equal([]byte(h), []byte(handle)) {
			return e.ID, true
		}
	}
	return "", false
}

func ReadView(dir string, now time.Time) View {
	f, err := Load(dir)
	if err != nil {
		return View{State: "unavailable", Complete: false, Cards: []Card{}}
	}
	v := Project(f, now)
	AttachQuota(&v, QuotaViews(dir, f, os.Environ(), now))
	AttachProgramPresence(&v, f)
	if logins, err := LoadLogins(dir); err == nil {
		AttachLogins(&v, logins)
	}
	if order, err := LoadOrder(dir); err == nil {
		SortCards(&v, Ordered(f, order))
	}
	return v
}

func CheckGuard(dir, id string) (*lock.Lock, error) {
	if !validToken(id) || checkDir(dir) != nil {
		return nil, ErrInvalid
	}
	if checkFile(filepath.Join(dir, "check-"+id+".lock")) != nil {
		return nil, ErrInvalid
	}
	return lock.AcquireNamed(dir, "check-"+id)
}

func authText(state string) string {
	switch state {
	case "reported_present":
		return "Selected CLI reports login"
	case "reported_absent":
		return "Selected CLI reports no login"
	case "unchecked":
		return "Not checked"
	default:
		return "Unavailable"
	}
}
func planText(plan string) string {
	if plan == "" {
		return "Unavailable"
	}
	return strings.ToUpper(plan[:1]) + plan[1:]
}

func observationSource(provider, version string) string {
	if version == "" {
		return provider + " status"
	}
	return provider + " CLI " + version + " status"
}

func ExecutionEnvironment(e Entry, env []string) []string {
	return executionEnvironmentForOS(e, env, runtime.GOOS == "windows")
}
func executionEnvironmentForOS(e Entry, env []string, windows bool) []string {
	env = envvar.WithoutSupervisorSession(env)
	if e.Mode != "explicit_directory" {
		return env
	}
	key := ""
	switch e.Provider {
	case "claude-code":
		key = "CLAUDE_CONFIG_DIR"
	case "codex":
		key = "CODEX_HOME"
	case "cursor":
		key = "GROK_HOME"
	default:
		return env
	}
	out := make([]string, 0, len(env)+1)
	for _, pair := range env {
		name, _, _ := strings.Cut(pair, "=")
		same := name == key
		if windows {
			same = environmentKey(name, true) == environmentKey(key, true)
		}
		if !same {
			out = append(out, pair)
		}
	}
	return append(out, key+"="+e.Directory)
}

func environmentKey(name string, windows bool) string {
	if windows {
		return strings.ToLower(name)
	}
	return name
}

func ObservedDirectory(e Entry, home string) string {
	switch e.Mode {
	case "explicit_directory":
		return e.Directory
	case "inherited":
		return DefaultDirectory(e.Provider, home)
	}
	return ""
}

func DefaultDirectory(provider, home string) string {
	if !filepath.IsAbs(home) {
		return ""
	}
	switch provider {
	case "claude-code":
		return filepath.Join(home, ".claude")
	case "codex":
		return filepath.Join(home, ".codex")
	}
	return ""
}

func ClaudeDefaultDirectory(home string) string {
	return DefaultDirectory("claude-code", home)
}

var loginDirectoryVariable = map[string]string{
	"claude-code": "CLAUDE_CONFIG_DIR",
	"codex":       "CODEX_HOME",
}

func LoginDirectoryVariable(provider string) string {
	return loginDirectoryVariable[provider]
}
