package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
)

// looptender timing: the owner's device-wide timing switch (U13) and a
// loop's timing reserve (U10).
//
// on and off change the switch: off stops every loop's timing on this device
// from each loop's next check, keeping every loop's own loop.timing setting as
// written; on lets those settings act again. Timing acts only at a turn
// boundary, so neither moves a loop in the middle of a turn. Each change is
// recorded in the switch file with who made it and when. Off is allowed for
// any caller, as a pause is; on, which lets timing spend allowances again,
// only from an ordinary terminal outside BB.
//
// set --reserve changes one loop's loop.timing.reserve: the share of each
// named window timing leaves for the person. It edits that one key of the
// configuration file, under the loop's check lock and the same ownership
// guards as a change to its routes, and previews it with --dry-run. Lowering
// it, which lets timing spend more, is a person's, as turning timing on is.
const timingUsage = "usage: looptender timing preview [-c looptender.yaml] [--since 168h] [--json]\n" +
	"       looptender timing show [-c looptender.yaml | --loop NAME] [--json]\n" +
	"       looptender timing on|off [--dry-run] [--json]\n" +
	"       looptender timing set (-c looptender.yaml | --loop NAME) --reserve PERCENT [--dry-run] [--json]"

// timingPersonOnly is why on is refused from an agent or a supervised process.
const timingPersonOnly = "only a person from an ordinary terminal outside BB can turn timing back on; off is allowed for any caller"

func timingCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("%s", timingUsage)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "preview":
		return timingPreviewCommand(e, args)
	case "-h", "--help", "help":
		fmt.Fprintln(e.stdout, timingUsage)
		fmt.Fprint(e.stdout, timingHelp)
		return exitOK
	}
	fs := flag.NewFlagSet("timing "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "machine-readable result")
	var cfgPath, loopName, reserve *string
	var dryRun *bool
	switch sub {
	case "show":
		cfgPath = fs.String("c", "", "a loop's configuration, to show its own timing setting too")
		loopName = fs.String("loop", "", "a registered loop, by name")
	case "on", "off":
		dryRun = fs.Bool("dry-run", false, "preview only; write nothing")
	case "set":
		cfgPath = fs.String("c", "", "the loop's configuration file")
		loopName = fs.String("loop", "", "a registered loop, by name")
		reserve = fs.String("reserve", "", "share of each named window timing leaves for you, for example 15% (0% keeps none)")
		dryRun = fs.Bool("dry-run", false, "preview only; write nothing")
	default:
		e.errf("timing: unknown subcommand; use preview, show, on, off or set\n%s", timingUsage)
		return exitUsage
	}
	if err := fs.Parse(rest); err != nil || fs.NArg() != 0 {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("%s", timingUsage)
		return exitUsage
	}
	switch sub {
	case "show":
		return timingShow(e, *cfgPath, *loopName, *asJSON)
	case "on", "off":
		return timingSwitchCommand(e, sub == "off", *dryRun, *asJSON, os.LookupEnv, time.Now())
	}
	return timingSetReserve(e, *cfgPath, *loopName, *reserve, *dryRun, *asJSON)
}

// timingSwitchOut is the result of show, on and off.
type timingSwitchOut struct {
	SchemaVersion int       `json:"schemaVersion"`
	Switch        string    `json:"switch"` // on, off or unreadable
	By            string    `json:"by,omitempty"`
	At            time.Time `json:"at,omitzero"`
	Outcome       string    `json:"outcome,omitempty"` // changed, unchanged, preview
	Loop          *struct {
		Name    string  `json:"name"`
		Own     string  `json:"own"`    // the loop's own loop.timing setting: on or off
		Active  bool    `json:"active"` // timing acts for it now
		Reserve float64 `json:"reserve"`
	} `json:"loop,omitempty"`
	// Changes are the recent recorded changes, newest first: the switch's,
	// and with a loop, its reserve's. Show only.
	Changes []timingChangeView `json:"changes,omitempty"`
}

// timingChangeView is one recorded change of the switch or a reserve: from
// what to what, the kind of caller, how and when. It never names a thread.
type timingChangeView struct {
	Setting string    `json:"setting"` // switch or reserve
	From    string    `json:"from"`    // on, off, unreadable or unknown; a reserve as a percentage
	To      string    `json:"to"`
	Caller  string    `json:"caller"` // person, bb_thread, supervised_session, unverified_session or unknown
	Via     string    `json:"via"`    // command, panel or unknown
	At      time.Time `json:"at"`
}

// timingChangeLimit is how many recent changes show, the panel and status give.
const timingChangeLimit = 5

// timingChangesOf merges the switch's and a reserve's recorded changes,
// newest first, at most limit.
func timingChangesOf(sw []config.TimingSwitchChange, reserve []config.TimingReserveChange, limit int) []timingChangeView {
	or := func(s string) string {
		if s == "" {
			return "unknown"
		}
		return s
	}
	var out []timingChangeView
	for _, c := range sw {
		out = append(out, timingChangeView{Setting: "switch", From: or(c.From), To: map[bool]string{true: "off", false: "on"}[c.Off], Caller: or(c.Caller), Via: or(c.Via), At: c.At})
	}
	for _, c := range reserve {
		out = append(out, timingChangeView{Setting: "reserve", From: config.ReservePercent(c.From), To: config.ReservePercent(c.To), Caller: or(c.Caller), Via: or(c.Via), At: c.At})
	}
	slices.SortStableFunc(out, func(a, b timingChangeView) int { return b.At.Compare(a.At) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// recentTimingChanges are the switch's and the loop's reserve's recent
// changes, from whichever of the two records can be read.
func recentTimingChanges(stateDir string) []timingChangeView {
	var sw []config.TimingSwitchChange
	if path, err := config.TimingSwitchPath(); err == nil {
		if s, err := config.LoadTimingSwitch(path); err == nil {
			sw = s.History
		}
	}
	r, _ := config.LoadTimingReserveChanges(stateDir)
	return timingChangesOf(sw, r.Changes, timingChangeLimit)
}

// timingCallerWords are the kinds of caller in words.
var timingCallerWords = map[string]string{"person": "a person", "bb_thread": "a BB thread", "supervised_session": "a supervised session", "unverified_session": "a panel session not shown to be a person's", "unknown": "a caller not recorded"}

func (c timingChangeView) line() string {
	what := "timing switch"
	if c.Setting == "reserve" {
		what = "reserve"
	}
	via := ""
	if c.Via == "panel" {
		via = " from the panel"
	}
	return fmt.Sprintf("%s %s %s → %s by %s%s", c.At.UTC().Format(time.RFC3339), what, c.From, c.To, timingCallerWords[c.Caller], via)
}

// timingCaller is who changes the switch or a reserve, for its record, and
// whether that is a person at an ordinary terminal: no BB thread identity and
// no loop supervisor marker, the rule completion renewal and a person's
// override use.
func timingCaller(lookup func(string) (string, bool)) (who config.TimingChanger, person bool) {
	if id, ok := lookup("BB_THREAD_ID"); ok && id != "" {
		return config.TimingChanger{By: "thread " + id, Caller: "bb_thread", Via: "command"}, false
	}
	for _, v := range completionMarkers {
		if m, ok := lookup(v); ok && m != "" {
			return config.TimingChanger{By: "supervised session", Caller: "supervised_session", Via: "command"}, false
		}
	}
	return config.TimingChanger{By: "person", Caller: "person", Via: "command"}, true
}

func timingSwitchState(s config.TimingSwitch, err error) string {
	switch {
	case err != nil:
		return "unreadable"
	case s.Off:
		return "off"
	}
	return "on"
}

// timingRefusal is why a timing change was not made: the exit code and the
// words, which name no private path.
type timingRefusal struct {
	code int
	text string
}

// timingSwitchReview is the switch as read for a change to off or on, and
// what that change would do. The command and the panel both make it.
type timingSwitchReview struct {
	path    string
	current config.TimingSwitch
	off     bool
	out     timingSwitchOut // outcome unchanged or preview
	text    string          // the words for out
}

// reviewTimingSwitch reads the switch and reviews turning it off or on.
// Turning it on is a person's: person says the caller is one.
func reviewTimingSwitch(off bool, who config.TimingChanger, person bool) (*timingSwitchReview, *timingRefusal) {
	want := map[bool]string{true: "off", false: "on"}[off]
	path, err := config.TimingSwitchPath()
	if err != nil {
		return nil, &timingRefusal{exitFailed, "timing: the user configuration directory is unavailable; nothing changed"}
	}
	if !off && !person {
		return nil, &timingRefusal{exitUsage, "timing on: refused, nothing changed: " + timingPersonOnly}
	}
	cur, curErr := config.LoadTimingSwitch(path)
	if !off && curErr != nil {
		return nil, &timingRefusal{exitFailed, "timing on: the switch file cannot be read, so it is left as it is; looptender timing off replaces it"}
	}
	r := &timingSwitchReview{path: path, current: cur, off: off,
		out: timingSwitchOut{SchemaVersion: 1, Switch: timingSwitchState(cur, curErr), By: cur.By, At: cur.At}}
	if curErr == nil && cur.Off == off {
		r.out.Outcome, r.text = "unchanged", fmt.Sprintf("Timing is already %s on this device; nothing changed.", want)
		return r, nil
	}
	r.out.Outcome = "preview"
	r.text = fmt.Sprintf("Turn timing %s for every loop on this device, as %s. Each loop's own loop.timing setting is kept as written.", want, who.By)
	if off {
		r.text += " From each loop's next check timing makes no probe and no step; a loop timing left on a step returns to primary at its next turn boundary, never during a turn."
	} else {
		r.text += " From each loop's next check, loops with loop.timing.enabled: true probe and step again as configured."
	}
	return r, nil
}

// apply saves the reviewed change, recording who made it and how. still,
// when set, refuses unless the switch reads exactly as reviewed.
func (r *timingSwitchReview) apply(who config.TimingChanger, now time.Time, still bool) (timingSwitchOut, *timingRefusal) {
	want := map[bool]string{true: "off", false: "on"}[r.off]
	if still {
		cur, err := config.LoadTimingSwitch(r.path)
		if timingSwitchState(cur, err) != r.out.Switch || !cur.At.Equal(r.current.At) || len(cur.History) != len(r.current.History) {
			return timingSwitchOut{}, &timingRefusal{exitSkipped, "timing " + want + ": the switch changed since it was reviewed; nothing changed"}
		}
	}
	saved, err := config.SetTimingSwitch(r.path, r.off, who, now)
	if err != nil {
		return timingSwitchOut{}, &timingRefusal{exitFailed, "timing " + want + ": the switch could not be saved; nothing changed"}
	}
	return timingSwitchOut{SchemaVersion: 1, Switch: timingSwitchState(saved, nil), By: saved.By, At: saved.At, Outcome: "changed"}, nil
}

func timingSwitchCommand(e env, off, dryRun, asJSON bool, lookup func(string) (string, bool), now time.Time) int {
	who, person := timingCaller(lookup)
	r, ref := reviewTimingSwitch(off, who, person)
	if ref != nil {
		e.errf("%s", ref.text)
		return ref.code
	}
	if r.out.Outcome == "unchanged" {
		return timingPrintSwitch(e, r.out, asJSON, r.text)
	}
	if dryRun {
		return timingPrintSwitch(e, r.out, asJSON, r.text+"\nDry run: nothing written.")
	}
	out, ref := r.apply(who, now, false)
	if ref != nil {
		e.errf("%s", ref.text)
		return ref.code
	}
	return timingPrintSwitch(e, out, asJSON, r.text+"\nDone. A running daemon applies it at its next check.")
}

func timingPrintSwitch(e env, out timingSwitchOut, asJSON bool, text string) int {
	if asJSON {
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
		return exitOK
	}
	fmt.Fprintln(e.stdout, text)
	return exitOK
}

func timingShow(e env, cfgPath, loopName string, asJSON bool) int {
	path, err := config.TimingSwitchPath()
	if err != nil {
		e.errf("timing: the user configuration directory is unavailable")
		return exitFailed
	}
	s, sErr := config.LoadTimingSwitch(path)
	out := timingSwitchOut{SchemaVersion: 1, Switch: timingSwitchState(s, sErr), By: s.By, At: s.At}
	var reserveChanges []config.TimingReserveChange
	reserveUnreadable := false
	if cfgPath != "" && loopName != "" {
		e.errf("timing show: use -c or --loop, not both")
		return exitUsage
	}
	if cfgPath != "" || loopName != "" {
		cfg, code := timingLoadLoop(e, "show", cfgPath, loopName)
		if cfg == nil {
			return code
		}
		l := cfg.Loop
		out.Loop = &struct {
			Name    string  `json:"name"`
			Own     string  `json:"own"`
			Active  bool    `json:"active"`
			Reserve float64 `json:"reserve"`
		}{Name: l.Name, Own: "off", Active: l.TimingActive()}
		if l.TimingOn() {
			out.Loop.Own = "on"
		}
		if l.Timing != nil {
			out.Loop.Reserve = l.Timing.Reserve
		}
		r, err := config.LoadTimingReserveChanges(l.StateDir)
		reserveChanges, reserveUnreadable = r.Changes, err != nil
	}
	out.Changes = timingChangesOf(s.History, reserveChanges, timingChangeLimit)
	if asJSON {
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
		return exitOK
	}
	switch out.Switch {
	case "unreadable":
		fmt.Fprintln(e.stdout, "Timing on this device: treated as off, because the switch file cannot be read. looptender timing off replaces it.")
	case "off":
		fmt.Fprintf(e.stdout, "Timing on this device: off, turned off by %s %s. Each loop's own setting is kept.\n", s.By, s.At.Format(time.RFC3339))
	default:
		line := "Timing on this device: on; each loop's own loop.timing setting decides."
		if !s.At.IsZero() {
			line = fmt.Sprintf("Timing on this device: on, turned on by %s %s; each loop's own loop.timing setting decides.", s.By, s.At.Format(time.RFC3339))
		}
		fmt.Fprintln(e.stdout, line)
	}
	if lp := out.Loop; lp != nil {
		state := "acts"
		if !lp.Active {
			state = "does not act"
		}
		fmt.Fprintf(e.stdout, "Loop %s: own setting %s, so timing %s for it; reserve %s.\n", lp.Name, lp.Own, state, config.ReservePercent(lp.Reserve))
	}
	if len(out.Changes) > 0 {
		fmt.Fprintln(e.stdout, "Recent changes, newest first:")
		for _, c := range out.Changes {
			fmt.Fprintln(e.stdout, "  "+c.line())
		}
	}
	if reserveUnreadable {
		fmt.Fprintf(e.stdout, "The loop's %s cannot be read; its reserve changes are not shown.\n", config.TimingReserveChangesName)
	}
	return exitOK
}

func timingLoadLoop(e env, sub, cfgPath, loopName string) (*config.Config, int) {
	if loopName != "" {
		cfg, ref := registeredLoop(loopName, "")
		if ref != nil {
			e.errf("timing %s: %s", sub, ref.Text)
			return nil, exitUsage
		}
		return cfg, exitOK
	}
	if info, err := os.Lstat(cfgPath); err == nil && info.Mode()&os.ModeSymlink != 0 {
		e.errf("timing %s: refused, nothing written. The config path is a symbolic link; pass the real configuration file instead.", sub)
		return nil, exitUsage
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		e.errf("timing %s: the configuration cannot be loaded; inspect it with looptender validate", sub)
		return nil, exitUsage
	}
	return cfg, exitOK
}

// parseReserve reads a reserve as a percentage (15%) or a share (0.15).
func parseReserve(s string) (float64, error) {
	s = strings.TrimSpace(s)
	pct := strings.HasSuffix(s, "%")
	v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
	switch {
	case s == "" || err != nil:
		return 0, errors.New("give the reserve as a percentage, for example 15%, or a share, for example 0.15")
	case pct:
		v = math.Round(v*1e4) / 1e6 // 14.3% is 0.143, not 0.14300000000000002
	case v >= 1:
		return 0, errors.New("a share must be below 1; for a percentage add %, for example 15%")
	}
	if err := config.ValidTimingReserve(v); err != nil {
		return 0, fmt.Errorf("the reserve %s", err)
	}
	return v, nil
}

// setTimingReserveYAML sets loop.timing.reserve in raw, or removes it for 0,
// keeping the rest of the document, including comments.
func setTimingReserveYAML(raw []byte, v float64) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, errors.New("the configuration is not valid YAML")
	}
	tm := yamlMapValue(yamlMapValue(yamlRoot(&doc), "loop"), "timing")
	if tm == nil || tm.Kind != yaml.MappingNode {
		return nil, errors.New("the configuration has no editable loop.timing section; edit it by hand")
	}
	if v == 0 {
		for i := 0; i+1 < len(tm.Content); i += 2 {
			if tm.Content[i].Value == "reserve" {
				tm.Content = append(tm.Content[:i], tm.Content[i+2:]...)
				break
			}
		}
	} else {
		n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: strconv.FormatFloat(v, 'f', -1, 64)}
		if old := yamlMapValue(tm, "reserve"); old != nil {
			n.HeadComment, n.LineComment, n.FootComment = old.HeadComment, old.LineComment, old.FootComment
		}
		yamlMapSet(tm, "reserve", n)
	}
	return yaml.Marshal(&doc)
}

// timingReserveOut is the result of set --reserve.
type timingReserveOut struct {
	SchemaVersion int     `json:"schemaVersion"`
	Loop          string  `json:"loop"`
	Before        float64 `json:"before"`
	After         float64 `json:"after"`
	Outcome       string  `json:"outcome"` // changed, unchanged, preview
}

// timingReserveReview is a loop's reserve change as reviewed: the
// configuration file as read and as it would be after the edit.
type timingReserveReview struct {
	cfg             *config.Config
	out             timingReserveOut // outcome unchanged or preview
	text            string
	planned, edited []byte
}

// reviewTimingReserve reviews setting cfg's reserve to v. Lowering it is a
// person's: person says the caller is one.
func reviewTimingReserve(cfg *config.Config, v float64, person bool) (*timingReserveReview, *timingRefusal) {
	if cfg.Loop.Timing == nil {
		return nil, &timingRefusal{exitUsage, "timing set: loop " + cfg.Loop.Name + " has no loop.timing section; a reserve applies only to timing. Nothing written"}
	}
	r := &timingReserveReview{cfg: cfg, out: timingReserveOut{SchemaVersion: 1, Loop: cfg.Loop.Name, Before: cfg.Loop.Timing.Reserve, After: v}}
	if r.out.Before == v {
		r.out.Outcome = "unchanged"
		r.text = fmt.Sprintf("Loop %s: the timing reserve is already %s; nothing changed.", r.out.Loop, config.ReservePercent(v))
		return r, nil
	}
	// A lower reserve lets timing spend more of what the person keeps, so
	// only a person lowers it; anyone allowed to change the loop may raise it.
	if v < r.out.Before && !person {
		return nil, &timingRefusal{exitUsage, "timing set: refused, nothing written: only a person from an ordinary terminal outside BB can lower a timing reserve; raising it works from the loop's owner thread too"}
	}
	planned, edited, err := timingReservePlan(cfg, v)
	if errors.Is(err, errTimingReserveChanged) {
		return nil, &timingRefusal{exitSkipped, "timing set: the configuration changed since it was read; nothing written. Run the command again"}
	}
	if err != nil {
		return nil, &timingRefusal{exitUsage, fmt.Sprintf("timing set: %v; nothing written", err)}
	}
	r.planned, r.edited, r.out.Outcome = planned, edited, "preview"
	r.text = fmt.Sprintf("Loop %s: timing reserve %s → %s. Timing steps up only while more than this share of each named window would remain, and steps back or down as soon as the readings project it reaching into it.", r.out.Loop, config.ReservePercent(r.out.Before), config.ReservePercent(v))
	return r, nil
}

// apply writes the reviewed edit under the loop's check lock and the same
// ownership guards as a change to its routes, refusing if the file changed
// since the review, then records the change. thread is the caller's BB
// thread, empty for none. recorded is false when the edit was saved and
// its record could not be.
func (r *timingReserveReview) apply(who config.TimingChanger, thread string, now time.Time) (out timingReserveOut, recorded bool, ref *timingRefusal) {
	cfg := r.cfg
	l, err := lock.Acquire(cfg.Loop.StateDir)
	if errors.Is(err, lock.ErrHeld) {
		return out, false, &timingRefusal{exitSkipped, "timing set: a check is running; nothing written. Try again in a moment"}
	}
	if err != nil {
		return out, false, &timingRefusal{exitFailed, "timing set: the loop's lock is unavailable; nothing written"}
	}
	defer l.Release()
	if ref := ownListAuthority(cfg.Loop.StateDir, thread); ref != nil {
		return out, false, &timingRefusal{exitUsage, "timing set: " + ref.Text + " Nothing written"}
	}
	if code, err := fallbackAddAllowed(cfg); err != nil {
		return out, false, &timingRefusal{code, fmt.Sprintf("timing set: %v; nothing written", err)}
	}
	if now, err := os.ReadFile(cfg.Path()); err != nil || string(now) != string(r.planned) {
		return out, false, &timingRefusal{exitSkipped, "timing set: the configuration changed since it was read; nothing written. Run the command again"}
	}
	if err := fallbackAddReplace(cfg.Path(), r.edited); err != nil {
		return out, false, &timingRefusal{exitFailed, "timing set: the configuration file could not be updated; nothing written"}
	}
	out = r.out
	out.Outcome = "changed"
	recorded = config.RecordTimingReserveChange(cfg.Loop.StateDir, r.out.Before, r.out.After, who, now) == nil
	return out, recorded, nil
}

func timingSetReserve(e env, cfgPath, loopName, reserve string, dryRun, asJSON bool) int {
	if (cfgPath == "") == (loopName == "") || reserve == "" {
		e.errf("usage: looptender timing set (-c looptender.yaml | --loop NAME) --reserve PERCENT [--dry-run]")
		return exitUsage
	}
	v, err := parseReserve(reserve)
	if err != nil {
		e.errf("timing set: %v; nothing written", err)
		return exitUsage
	}
	cfg, code := timingLoadLoop(e, "set", cfgPath, loopName)
	if cfg == nil {
		return code
	}
	who, person := timingCaller(os.LookupEnv)
	r, ref := reviewTimingReserve(cfg, v, person)
	if ref != nil {
		e.errf("%s", ref.text)
		return ref.code
	}
	print := func(out timingReserveOut, text string) int {
		if asJSON {
			b, _ := json.MarshalIndent(out, "", "  ")
			fmt.Fprintln(e.stdout, string(b))
		} else {
			fmt.Fprintln(e.stdout, text)
		}
		return exitOK
	}
	if r.out.Outcome == "unchanged" {
		return print(r.out, r.text)
	}
	if dryRun {
		return print(r.out, r.text+"\nDry run: nothing written.")
	}
	out, recorded, ref := r.apply(who, os.Getenv("BB_THREAD_ID"), time.Now())
	if ref != nil {
		e.errf("%s", ref.text)
		return ref.code
	}
	done := "\nDone. A running daemon uses it after its next configuration reload."
	if !recorded {
		done += " The change could not be added to " + config.TimingReserveChangesName + ", so its record is incomplete."
	}
	return print(out, r.text+done)
}

// errTimingReserveChanged: the file's reserve is no longer the one the
// change was judged against.
var errTimingReserveChanged = errors.New("the configuration changed since it was read")

// timingReservePlan reads the configuration file as it is now and returns it
// with the edit, refusing an edit that would change anything else. The bytes
// it returns are the ones apply checks under the lock, so their reserve must
// be the one cfg holds: whether the change raises or lowers the reserve, and
// so who may make it, was judged against cfg.
func timingReservePlan(cfg *config.Config, v float64) (raw, edited []byte, err error) {
	raw, err = os.ReadFile(cfg.Path())
	if err != nil {
		return nil, nil, errors.New("the configuration file cannot be read")
	}
	if now, err := config.Parse(raw); err != nil || now.Loop.Timing == nil || now.Loop.Timing.Reserve != cfg.Loop.Timing.Reserve {
		return nil, nil, errTimingReserveChanged
	}
	edited, err = setTimingReserveYAML(raw, v)
	if err != nil {
		return nil, nil, err
	}
	if !sameLoopAfterEdit(raw, edited, func(l *config.Loop) {
		if l.Timing != nil {
			l.Timing.Reserve = v
		}
	}) {
		return nil, nil, errors.New("the edit would change more than loop.timing.reserve, or the result does not validate; edit it by hand")
	}
	return raw, edited, nil
}
