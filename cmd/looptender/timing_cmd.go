package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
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
}

// timingCaller is who changes the switch, for its record, and whether that
// is a person at an ordinary terminal: no BB thread identity and no loop
// supervisor marker, the rule completion renewal and a person's override use.
func timingCaller(lookup func(string) (string, bool)) (by string, person bool) {
	if id, ok := lookup("BB_THREAD_ID"); ok && id != "" {
		return "thread " + id, false
	}
	for _, v := range completionMarkers {
		if m, ok := lookup(v); ok && m != "" {
			return "supervised session", false
		}
	}
	return "person", true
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

func timingSwitchCommand(e env, off, dryRun, asJSON bool, lookup func(string) (string, bool), now time.Time) int {
	path, err := config.TimingSwitchPath()
	if err != nil {
		e.errf("timing: the user configuration directory is unavailable; nothing changed")
		return exitFailed
	}
	cur, curErr := config.LoadTimingSwitch(path)
	by, person := timingCaller(lookup)
	want := map[bool]string{true: "off", false: "on"}[off]
	if !off && !person {
		e.errf("timing on: refused, nothing changed: %s", timingPersonOnly)
		return exitUsage
	}
	if !off && curErr != nil {
		e.errf("timing on: the switch file cannot be read, so it is left as it is; looptender timing off replaces it")
		return exitFailed
	}
	out := timingSwitchOut{SchemaVersion: 1, Switch: timingSwitchState(cur, curErr), By: cur.By, At: cur.At}
	if curErr == nil && cur.Off == off {
		out.Outcome = "unchanged"
		return timingPrintSwitch(e, out, asJSON, fmt.Sprintf("Timing is already %s on this device; nothing changed.", want))
	}
	preview := fmt.Sprintf("Turn timing %s for every loop on this device, as %s. Each loop's own loop.timing setting is kept as written.", want, by)
	if off {
		preview += " From each loop's next check timing makes no probe and no step; a loop timing left on a step returns to primary at its next turn boundary, never during a turn."
	} else {
		preview += " From each loop's next check, loops with loop.timing.enabled: true probe and step again as configured."
	}
	if dryRun {
		out.Outcome = "preview"
		return timingPrintSwitch(e, out, asJSON, preview+"\nDry run: nothing written.")
	}
	saved, err := config.SetTimingSwitch(path, off, by, now)
	if err != nil {
		e.errf("timing %s: the switch could not be saved; nothing changed", want)
		return exitFailed
	}
	out = timingSwitchOut{SchemaVersion: 1, Switch: timingSwitchState(saved, nil), By: saved.By, At: saved.At, Outcome: "changed"}
	return timingPrintSwitch(e, out, asJSON, preview+"\nDone. A running daemon applies it at its next check.")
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
	}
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
	if cfg.Loop.Timing == nil {
		e.errf("timing set: loop %s has no loop.timing section; a reserve applies only to timing. Nothing written", cfg.Loop.Name)
		return exitUsage
	}
	out := timingReserveOut{SchemaVersion: 1, Loop: cfg.Loop.Name, Before: cfg.Loop.Timing.Reserve, After: v}
	print := func(text string) int {
		if asJSON {
			b, _ := json.MarshalIndent(out, "", "  ")
			fmt.Fprintln(e.stdout, string(b))
		} else {
			fmt.Fprintln(e.stdout, text)
		}
		return exitOK
	}
	change := fmt.Sprintf("Loop %s: timing reserve %s → %s. Timing steps up only while more than this share of each named window would remain, and steps back or down as soon as the readings project it reaching into it.", out.Loop, config.ReservePercent(out.Before), config.ReservePercent(out.After))
	if out.Before == v {
		out.Outcome = "unchanged"
		return print(fmt.Sprintf("Loop %s: the timing reserve is already %s; nothing changed.", out.Loop, config.ReservePercent(v)))
	}
	// A lower reserve lets timing spend more of what the person keeps, so
	// only a person lowers it; anyone allowed to change the loop may raise it.
	if _, person := timingCaller(os.LookupEnv); v < out.Before && !person {
		e.errf("timing set: refused, nothing written: only a person from an ordinary terminal outside BB can lower a timing reserve; raising it works from the loop's owner thread too")
		return exitUsage
	}
	planned, edited, err := timingReservePlan(cfg, v)
	if err != nil {
		e.errf("timing set: %v; nothing written", err)
		return exitUsage
	}
	if dryRun {
		out.Outcome = "preview"
		return print(change + "\nDry run: nothing written.")
	}
	l, err := lock.Acquire(cfg.Loop.StateDir)
	if errors.Is(err, lock.ErrHeld) {
		e.errf("timing set: a check is running; nothing written. Try again in a moment")
		return exitSkipped
	}
	if err != nil {
		e.errf("timing set: lock: %v", err)
		return exitFailed
	}
	defer l.Release()
	if ref := ownListAuthority(cfg.Loop.StateDir, os.Getenv("BB_THREAD_ID")); ref != nil {
		e.errf("timing set: %s Nothing written", ref.Text)
		return exitUsage
	}
	if code, err := fallbackAddAllowed(cfg); err != nil {
		e.errf("timing set: %v; nothing written", err)
		return code
	}
	if now, err := os.ReadFile(cfg.Path()); err != nil || string(now) != string(planned) {
		e.errf("timing set: the configuration changed since it was read; nothing written. Run the command again")
		return exitSkipped
	}
	if err := fallbackAddReplace(cfg.Path(), edited); err != nil {
		e.errf("timing set: the configuration file could not be updated; nothing written")
		return exitFailed
	}
	out.Outcome = "changed"
	return print(change + "\nDone. A running daemon uses it after its next configuration reload.")
}

// timingReservePlan reads the configuration file as it is now and returns it
// with the edit, refusing an edit that would change anything else.
func timingReservePlan(cfg *config.Config, v float64) (raw, edited []byte, err error) {
	raw, err = os.ReadFile(cfg.Path())
	if err != nil {
		return nil, nil, errors.New("the configuration file cannot be read")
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
