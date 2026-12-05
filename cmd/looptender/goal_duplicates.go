package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/textfile"
)

const duplicateGoalSourceLimit = 1 << 20

var duplicateGoalID = regexp.MustCompile(`^loop_[0-9a-f]{32}$`)

type duplicateGoalRow struct {
	Loop       string `json:"loop"`
	RegistryID string `json:"registryId,omitempty"`
	State      string `json:"state"`
	Reason     string `json:"reason,omitempty"`
}
type duplicateGoalPair struct {
	Left     string `json:"left"`
	Right    string `json:"right"`
	Evidence string `json:"evidence"`
}
type duplicateGoalReport struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Source        string              `json:"source"`
	Coverage      string              `json:"coverage"`
	Atomic        bool                `json:"atomic"`
	Rows          []duplicateGoalRow  `json:"rows"`
	Pairs         []duplicateGoalPair `json:"pairs"`
	Warnings      []duplicateGoalPair `json:"warnings"`
}

// Seams are per inspection and used only by fictional tests. No executable,
// runtime-control reader, publisher or provider callback exists in this path.
type duplicateGoalIO struct {
	read          func(string, int64) ([]byte, os.FileInfo, error)
	stat          func(string) (os.FileInfo, error)
	capture       func(string, config.CaptureOptions) (config.CapturedConfig, error)
	betweenPasses func()
}

func ordinaryDuplicateGoalIO() duplicateGoalIO {
	return duplicateGoalIO{read: textfile.ReadPrivateRegularNoFollow, stat: os.Lstat, capture: config.LoadCaptured}
}

type duplicateGoalFile struct {
	path   string
	digest [32]byte
	info   os.FileInfo
}
type duplicateGoalCapture struct {
	state, reason string
	entry         registry.Entry
	files         []duplicateGoalFile
	runtime       os.FileInfo
	goalID        string
	revision      control.GoalRevision
}

func goalDuplicatesCommand(e env, args []string) int {
	return goalDuplicatesPlatform(e, args, runtime.GOOS)
}

func goalDuplicatesPlatform(e env, args []string, platform string) int {
	fs := flag.NewFlagSet("goal duplicates", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	directory := fs.String("registry-directory", "", "explicit private registry directory")
	routes := fs.String("standard-routes", "", "explicit standard route source, if required")
	private := fs.Bool("private", false, "include registration IDs; never paths or goal text")
	asJSON := fs.Bool("json", false, "versioned minimized report")
	var selected duplicateGoalSelections
	ids := &selected.ids
	fs.Var(&selected, "loop", "explicit registration ID (repeat 2..16 times)")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 0 || *directory == "" || !validDuplicateGoalSelection(*ids) || (*routes != "" && !filepath.IsAbs(*routes)) {
		e.errf("goal duplicates: select an explicit registry and 2..16 distinct registration IDs; routes must be absolute")
		return exitUsage
	}
	// Before resolving the registry or opening any selected source: POSIX mode
	// checks are not Windows ACL privacy. There is no fallback acquisition there.
	if platform != "darwin" && platform != "linux" {
		e.errf("goal duplicates: private capture unsupported on this platform")
		return exitFailed
	}
	dir, err := registryDirectory(*directory)
	if err != nil {
		e.errf("goal duplicates: registry unavailable")
		return exitFailed
	}
	r := inspectDuplicateGoals(e.ctx, dir, *ids, config.CaptureOptions{PrivateNoFollow: true, StandardRoutesPath: *routes}, *private, ordinaryDuplicateGoalIO())
	if *asJSON {
		b, _ := json.MarshalIndent(r, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
	} else {
		for _, row := range r.Rows {
			fmt.Fprintf(e.stdout, "%s: %s", row.Loop, row.State)
			if row.RegistryID != "" {
				fmt.Fprintf(e.stdout, " (%s)", row.RegistryID)
			}
			if row.Reason != "" {
				fmt.Fprintf(e.stdout, " [%s]", row.Reason)
			}
			fmt.Fprintln(e.stdout)
		}
		for _, pair := range r.Pairs {
			fmt.Fprintf(e.stdout, "%s / %s: %s\n", pair.Left, pair.Right, pair.Evidence)
		}
		fmt.Fprintln(e.stdout, "Exact recorded identity only; empty warnings do not establish different work. Unavailable evidence remains unknown; this is not an atomic snapshot.")
	}
	if r.Coverage == "unavailable" {
		return exitFailed
	}
	return exitOK
}

type duplicateGoalSelections struct{ ids []string }

func (s *duplicateGoalSelections) String() string { return "" }
func (s *duplicateGoalSelections) Set(value string) error {
	if len(s.ids) <= 16 {
		s.ids = append(s.ids, value)
	}
	return nil
}

func validDuplicateGoalSelection(ids []string) bool {
	if len(ids) < 2 || len(ids) > 16 {
		return false
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !duplicateGoalID.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// No read locks: those can create durable lock files. Every selection/source is
// recaptured, not upgraded from a later successful read. This detects observed
// cooperative change, not ancestor replacement fencing or undetectable ABA.
func inspectDuplicateGoals(ctx context.Context, dir string, ids []string, options config.CaptureOptions, private bool, ops duplicateGoalIO) duplicateGoalReport {
	first := make([]duplicateGoalCapture, len(ids))
	for i := range first {
		first[i].state, first[i].reason = "unavailable", "registry_unavailable"
	}
	registryPath := filepath.Join(dir, registry.FileName)
	raw, ri, err := ops.read(registryPath, duplicateGoalSourceLimit)
	var entries registry.File
	if err == nil && duplicateGoalStrictJSON(raw, reflect.TypeOf(entries)) {
		entries, err = registry.Parse(raw)
	} else {
		err = registry.ErrInvalid
	}
	if err == nil {
		for i, id := range ids {
			first[i].reason = "selection_unavailable"
			for _, entry := range entries.Entries {
				if entry.ID == id {
					first[i] = captureDuplicateGoal(ctx, entry, options, ops)
					break
				}
			}
		}
		if ops.betweenPasses != nil {
			ops.betweenPasses()
		}
		closing, ci, ce := ops.read(registryPath, duplicateGoalSourceLimit)
		registryStable := ce == nil && ri != nil && ci != nil && os.SameFile(ri, ci) && bytes.Equal(raw, closing)
		for i, initial := range first {
			if !registryStable {
				first[i].state, first[i].reason = "unavailable", "selection_changed"
				continue
			}
			if initial.entry.ID == "" {
				continue
			}
			later := captureDuplicateGoal(ctx, initial.entry, options, ops)
			if !sameDuplicateGoalCapture(initial, later) {
				first[i].state, first[i].reason = "unavailable", "source_changed"
			}
		}
	}
	if ctx.Err() != nil {
		for i := range first {
			first[i].state, first[i].reason = "unavailable", "cancelled"
		}
	}
	// IDs and names do not prove distinct loops. Detect physical config/runtime
	// aliases before comparing descriptive goals, including aliased parent paths.
	for i := range first {
		for j := 0; j < i; j++ {
			a, b := first[i], first[j]
			if a.runtime != nil && b.runtime != nil && os.SameFile(a.runtime, b.runtime) {
				reason := "binding_conflict"
				if len(a.files) > 0 && len(b.files) > 0 && os.SameFile(a.files[0].info, b.files[0].info) {
					reason = "same_loop_alias"
				}
				first[i].state, first[i].reason = "unavailable", reason
				first[j].state, first[j].reason = "unavailable", reason
			}
		}
	}
	return projectDuplicateGoals(first, ids, private)
}

func captureDuplicateGoal(ctx context.Context, entry registry.Entry, options config.CaptureOptions, ops duplicateGoalIO) duplicateGoalCapture {
	r := duplicateGoalCapture{entry: entry, state: "unavailable", reason: "config_unavailable"}
	if ctx.Err() != nil {
		r.reason = "cancelled"
		return r
	}
	c, err := ops.capture(entry.ConfigPath, options)
	if err != nil || !c.Complete || c.Config == nil {
		return r
	}
	if c.Config.Loop.Name != entry.Loop || filepath.Clean(c.Config.Loop.StateDir) != entry.StateDir {
		r.reason = "binding_conflict"
		return r
	}
	for _, source := range c.Sources {
		raw, info, e := ops.read(source.Path, config.CaptureMaxBytes)
		sum := sha256.Sum256(raw)
		if e != nil || info == nil || source.SHA256 != hex.EncodeToString(sum[:]) || int64(len(raw)) != source.Bytes {
			return r
		}
		r.files = append(r.files, duplicateGoalFile{path: source.Path, digest: sum, info: info})
	}
	if len(r.files) == 0 {
		return r
	}
	info, err := ops.stat(entry.StateDir)
	if os.IsNotExist(err) {
		r.state, r.reason = "not_recorded", "goal_missing"
		return r
	}
	if err != nil || info == nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		r.reason = "runtime_unavailable"
		return r
	}
	r.runtime = info
	raw, gi, err := ops.read(filepath.Join(entry.StateDir, control.GoalName), control.GoalRecordLimit)
	if err != nil {
		r.reason = "goal_unavailable"
		if os.IsNotExist(err) || (err != nil && isDuplicateGoalMissing(err)) {
			r.state, r.reason = "not_recorded", "goal_missing"
		}
		return r
	}
	if gi == nil || !duplicateGoalStrictJSON(raw, reflect.TypeOf(control.Goal{})) {
		r.reason = "goal_invalid"
		return r
	}
	g, err := control.ParseGoalRecord(raw)
	if err != nil {
		r.reason = "goal_invalid"
		return r
	}
	if g.OwningLoop != entry.Loop {
		r.reason = "goal_binding_conflict"
		return r
	}
	r.files = append(r.files, duplicateGoalFile{path: filepath.Join(entry.StateDir, control.GoalName), digest: sha256.Sum256(raw), info: gi})
	r.goalID = g.ID
	r.revision = g.Revisions[len(g.Revisions)-1]
	r.revision.RecordedAt = r.revision.RecordedAt.UTC()
	r.state, r.reason = "observed", ""
	return r
}
func isDuplicateGoalMissing(err error) bool { return errors.Is(err, textfile.ErrNotExist) }
func sameDuplicateGoalCapture(a, b duplicateGoalCapture) bool {
	if a.state != b.state || a.reason != b.reason || a.entry != b.entry || len(a.files) != len(b.files) || (a.runtime == nil) != (b.runtime == nil) {
		return false
	}
	if a.runtime != nil && !os.SameFile(a.runtime, b.runtime) {
		return false
	}
	for i, x := range a.files {
		y := b.files[i]
		if x.path != y.path || x.digest != y.digest || !os.SameFile(x.info, y.info) {
			return false
		}
	}
	return a.goalID == b.goalID && reflect.DeepEqual(a.revision, b.revision)
}
func projectDuplicateGoals(captures []duplicateGoalCapture, ids []string, private bool) duplicateGoalReport {
	r := duplicateGoalReport{SchemaVersion: 1, Source: "selected_local_goal_metadata", Coverage: "complete_for_selection", Rows: []duplicateGoalRow{}, Pairs: []duplicateGoalPair{}, Warnings: []duplicateGoalPair{}}
	observed := 0
	for i, c := range captures {
		row := duplicateGoalRow{Loop: fmt.Sprintf("L%d", i+1), State: c.state, Reason: c.reason}
		if private {
			row.RegistryID = ids[i]
		}
		r.Rows = append(r.Rows, row)
		if c.state == "observed" {
			observed++
		} else {
			r.Coverage = "partial"
		}
	}
	if observed == 0 {
		r.Coverage = "unavailable"
	}
	for i, a := range captures {
		for j := 0; j < i; j++ {
			b := captures[j]
			p := duplicateGoalPair{Left: r.Rows[j].Loop, Right: r.Rows[i].Loop, Evidence: "unavailable"}
			if a.state == "observed" && b.state == "observed" {
				p.Evidence = "different_identity_or_revision"
				if a.goalID == b.goalID && a.revision.Revision == b.revision.Revision {
					p.Evidence = "identity_conflict"
					if reflect.DeepEqual(a.revision, b.revision) {
						p.Evidence = "same_revision"
						r.Warnings = append(r.Warnings, p)
					}
				}
			}
			r.Pairs = append(r.Pairs, p)
		}
	}
	return r
}

// A comparison-only shape check: exact decoded object keys and no duplicates,
// including escapes/aliases, before canonical legacy validation. Array order and
// nil/empty distinctions are preserved by typed comparison. Time is a scalar.
func duplicateGoalStrictJSON(raw []byte, t reflect.Type) bool {
	if !utf8.Valid(raw) || !duplicateGoalUnicode(raw) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value func(reflect.Type, int) bool
	value = func(t reflect.Type, depth int) bool {
		if depth > 16 {
			return false
		}
		tok, err := d.Token()
		if err != nil {
			return false
		}
		if t.Kind() == reflect.Pointer {
			if tok == nil {
				return true
			}
			t = t.Elem()
		}
		if t == reflect.TypeOf(time.Time{}) {
			_, ok := tok.(string)
			return ok
		}
		switch t.Kind() {
		case reflect.Struct:
			if tok != json.Delim('{') {
				return false
			}
			fields := map[string]reflect.Type{}
			for i := 0; i < t.NumField(); i++ {
				f := t.Field(i)
				name := f.Tag.Get("json")
				for k, c := range name {
					if c == ',' {
						name = name[:k]
						break
					}
				}
				fields[name] = f.Type
			}
			seen := map[string]bool{}
			for d.More() {
				k, e := d.Token()
				name, ok := k.(string)
				if e != nil || !ok || seen[name] || fields[name] == nil {
					return false
				}
				seen[name] = true
				if !value(fields[name], depth+1) {
					return false
				}
			}
			end, e := d.Token()
			return e == nil && end == json.Delim('}')
		case reflect.Slice:
			if tok == nil {
				return true
			}
			if tok != json.Delim('[') {
				return false
			}
			for d.More() {
				if !value(t.Elem(), depth+1) {
					return false
				}
			}
			end, e := d.Token()
			return e == nil && end == json.Delim(']')
		case reflect.String:
			_, ok := tok.(string)
			return ok
		case reflect.Uint64, reflect.Int:
			_, ok := tok.(json.Number)
			return ok
		default:
			return false
		}
	}
	if !value(t, 0) {
		return false
	}
	_, err := d.Token()
	return err == io.EOF
}

// encoding/json replaces unpaired escaped surrogates with U+FFFD. A new exact
// comparison must refuse that lossy input instead of equating distinct records.
func duplicateGoalUnicode(raw []byte) bool {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if i >= len(raw) {
			return false
		}
		if raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		v, e := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if e != nil {
			return false
		}
		i += 4
		if v >= 0xdc00 && v <= 0xdfff {
			return false
		}
		if v >= 0xd800 && v <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			low, e := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if e != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}
