package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

// registry current answers "which loop, on which thread, carries this work
// now" for a project or a named loop, from structured records only: each
// registered loop's succession (continued-from.json, archive.json's
// continuedIn), a supersession's successor thread
// (control.json supersededBy) and a successor-thread declaration. It
// follows them to the end of the chain. Anything it cannot settle (two live
// ends, a successor that is not registered, a cycle, a thread named as the
// successor with no loop on it yet) is reported as such; titles, notes and
// prompts are never read, and nothing is guessed or changed.

// currentNode is one registered loop as the resolver sees it.
type currentNode struct {
	Key  string // canonical state directory
	ID   string // registry ID
	Loop string // slug
	// Thread is the BB thread the loop's recorded target runs on now (its
	// primary, or the route it handed off to); Configured the primary
	// thread its configuration names. Route is "primary" or the route id.
	Thread       string
	Configured   string
	Route        string
	Projects     []string // canonical progress repositories
	ControlState string
	// Supervising is the control package's rule: enabled and not held.
	// Archived is its rule too (control.Archived): an archive record on a
	// loop that supervises again has lapsed and does not count.
	Supervising bool
	Archived    bool
	// Successors are state directories of loops recorded as continuing this
	// one: a successor's continued-from.json that is not cancelled, or this
	// loop's archive's continuedIn. (succeeded-by.json alone is not used: a
	// cancelled succession can leave it behind.)
	Successors []string
	// SupersededBy is control.json's successor thread; Declared the
	// successor-thread.json thread.
	SupersededBy string
	Declared     string
	Unreadable   string // why the loop's records could not be read
	// SuccessionUnknown: this loop's continued-from.json exists and could
	// not be read, so it may continue any loop. No chain is settled then.
	SuccessionUnknown bool
	// ThreadUnknown: the loop's target is a route whose BB thread is not
	// recorded yet. NoProjects: it lists no progress repositories, so
	// --project cannot see it.
	ThreadUnknown bool
	NoProjects    bool
}

// How a loop's work moved on.
const (
	viaSuccession = "succession"
	viaSupersede  = "supersede"
	viaDeclared   = "declared"
)

// Outcomes of registry current.
const (
	currentFound     = "current"
	currentAmbiguous = "ambiguous"
	currentPending   = "pending" // a thread is named as the successor; no loop there yet
	currentBroken    = "broken"  // a recorded successor is not registered, or unreadable
	currentCycle     = "cycle"
	currentArchived  = "archived" // the line of work ends in an archived loop
	currentNone      = "none"     // no registered loop matches
)

type currentLoopRef struct {
	Loop string `json:"loop"`
	ID   string `json:"id,omitempty"`
	// Thread is where the loop's recorded target runs now; Route says
	// which (primary, or a route id), and ConfiguredThread is the primary
	// thread its configuration names when that differs.
	Thread           string `json:"thread,omitempty"`
	Route            string `json:"route,omitempty"`
	ConfiguredThread string `json:"configuredThread,omitempty"`
	ControlState     string `json:"controlState,omitempty"`
}

// currentStep is a superseded loop and where its work went.
type currentStep struct {
	currentLoopRef
	Via      string          `json:"via"`
	To       *currentLoopRef `json:"to,omitempty"`
	ToThread string          `json:"toThread,omitempty"` // a successor thread with no loop yet
}

type currentAnswer struct {
	Outcome    string           `json:"outcome"`
	Current    []currentLoopRef `json:"current"`
	Superseded []currentStep    `json:"superseded"`
	Pending    []currentStep    `json:"pending,omitempty"`
	Problems   []string         `json:"problems,omitempty"`
	// Unavailable is registered loops whose configuration could not be
	// loaded: their project is unknown, so a --project query cannot tell
	// whether they belong to it.
	Unavailable []string `json:"unavailable,omitempty"`
	// Unscoped is registered loops with no progress repositories, which a
	// --project query cannot see.
	Unscoped []string `json:"unscoped,omitempty"`
}

// walkEnd is where one chain ends.
type walkEnd struct {
	kind    string // currentFound, currentArchived, currentPending, currentBroken, currentCycle, currentAmbiguous
	node    *currentNode
	step    *currentStep
	problem string
	live    []currentLoopRef // loops that may both be supervising
}

// resolveCurrent is the pure decision: from the start loops (a project's
// loops, or one named loop), follow each chain to its end and combine them.
func resolveCurrent(nodes []currentNode, starts []string) currentAnswer {
	ans := currentAnswer{Current: []currentLoopRef{}, Superseded: []currentStep{}}
	byKey := map[string]*currentNode{}
	for i := range nodes {
		byKey[nodes[i].Key] = &nodes[i]
	}
	onThread := func(thread, except string) []*currentNode {
		var out []*currentNode
		for i := range nodes {
			if (nodes[i].Thread == thread || nodes[i].Configured == thread) && nodes[i].Key != except {
				out = append(out, &nodes[i])
			}
		}
		return out
	}
	seenStep := map[string]bool{}
	addStep := func(s currentStep, key string) {
		if !seenStep[key] {
			seenStep[key] = true
			ans.Superseded = append(ans.Superseded, s)
		}
	}
	walk := func(start string) walkEnd {
		visited := map[string]bool{}
		cur := byKey[start]
		for cur != nil {
			if visited[cur.Key] {
				return walkEnd{kind: currentCycle, node: cur, problem: fmt.Sprintf("the chain of loops returns to loop %s", cur.Loop)}
			}
			visited[cur.Key] = true
			if cur.Unreadable != "" {
				return walkEnd{kind: currentBroken, node: cur, problem: fmt.Sprintf("loop %s could not be read: %s", cur.Loop, cur.Unreadable)}
			}
			ref := cur.ref()
			var next []*currentNode
			via := ""
			switch {
			case len(cur.Successors) > 0:
				via = viaSuccession
				for _, k := range cur.Successors {
					n := byKey[k]
					if n == nil {
						return walkEnd{kind: currentBroken, node: cur, problem: fmt.Sprintf("loop %s is recorded as continued in a loop that is not registered", cur.Loop)}
					}
					next = append(next, n)
				}
			case cur.SupersededBy != "" || (cur.Declared != "" && cur.Declared != cur.Thread && cur.Declared != cur.Configured):
				thread := cur.SupersededBy
				via = viaSupersede
				if thread == "" {
					via, thread = viaDeclared, cur.Declared
				}
				next = onThread(thread, cur.Key)
				if len(next) == 0 {
					step := currentStep{currentLoopRef: ref, Via: via, ToThread: thread}
					return walkEnd{kind: currentPending, node: cur, step: &step}
				}
			default:
				if cur.Archived {
					return walkEnd{kind: currentArchived, node: cur}
				}
				return walkEnd{kind: currentFound, node: cur}
			}
			if len(next) > 1 {
				names := make([]string, 0, len(next))
				for _, n := range next {
					names = append(names, n.Loop)
				}
				sort.Strings(names)
				return walkEnd{kind: currentAmbiguous, node: cur, problem: fmt.Sprintf("loop %s is continued by more than one loop: %s", cur.Loop, strings.Join(names, ", "))}
			}
			to := next[0].ref()
			// A link is settled only once the earlier loop cannot supervise:
			// held or archived. A succession archives it only at the
			// successor's first completed check, and only if it is held then;
			// a declaration holds nothing. While it still supervises, both may.
			if cur.Supervising {
				return walkEnd{kind: currentAmbiguous, node: cur, live: []currentLoopRef{ref, to}, problem: fmt.Sprintf("loop %s is continued by loop %s (%s), and %s still supervises, so both may be supervising", cur.Loop, next[0].Loop, via, cur.Loop)}
			}
			addStep(currentStep{currentLoopRef: ref, Via: via, To: &to}, cur.Key)
			cur = next[0]
		}
		return walkEnd{kind: currentBroken, problem: "a start loop is not registered"}
	}

	ends := map[string]walkEnd{}
	for _, s := range starts {
		e := walk(s)
		key := e.kind + "\x00" + e.problem
		if e.node != nil {
			key += "\x00" + e.node.Key
		}
		ends[key] = e
	}
	keys := make([]string, 0, len(ends))
	for k := range ends {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var live, archived, other []walkEnd
	for _, k := range keys {
		switch e := ends[k]; e.kind {
		case currentFound, currentPending:
			live = append(live, e)
		case currentArchived:
			archived = append(archived, e)
		default:
			other = append(other, e)
		}
	}
	for _, e := range other {
		ans.Problems = append(ans.Problems, e.problem)
		ans.Current = append(ans.Current, e.live...)
	}
	for _, e := range live {
		if e.kind == currentFound {
			ans.Current = append(ans.Current, e.node.ref())
		} else {
			ans.Pending = append(ans.Pending, *e.step)
		}
	}
	switch {
	case len(starts) == 0:
		ans.Outcome = currentNone
	case len(other) == 1 && len(live) == 0:
		ans.Outcome = other[0].kind
	case len(other) > 0:
		ans.Outcome = currentAmbiguous
	case len(live) > 1:
		ans.Outcome = currentAmbiguous
		ans.Problems = append(ans.Problems, fmt.Sprintf("%d lines of work on these loops are live; looptender does not choose between them", len(live)))
	case len(live) == 1:
		ans.Outcome = live[0].kind
	default:
		ans.Outcome = currentArchived
		for _, e := range archived {
			ans.Current = append(ans.Current, e.node.ref())
		}
	}
	// A loop reached by two walks is named once.
	seenLoop := map[currentLoopRef]bool{}
	uniq := ans.Current[:0]
	for _, c := range ans.Current {
		if !seenLoop[c] {
			seenLoop[c] = true
			uniq = append(uniq, c)
		}
	}
	ans.Current = uniq
	for _, c := range ans.Current {
		for i := range nodes {
			if nodes[i].ThreadUnknown && nodes[i].Loop == c.Loop && nodes[i].ID == c.ID {
				ans.Problems = append(ans.Problems, fmt.Sprintf("loop %s's target is route %s, whose BB thread is not recorded yet", c.Loop, c.Route))
			}
		}
	}
	for i := range nodes {
		if nodes[i].NoProjects {
			ans.Unscoped = append(ans.Unscoped, nodes[i].Loop)
		}
	}
	sort.Strings(ans.Unscoped)
	// A record that could not be read may redirect any chain: never answer
	// "current" (or "pending") past it.
	for i := range nodes {
		if nodes[i].SuccessionUnknown {
			ans.Problems = append(ans.Problems, fmt.Sprintf("loop %s's continued-from.json could not be read, so it may continue one of these loops", nodes[i].Loop))
			if ans.Outcome == currentFound || ans.Outcome == currentPending || ans.Outcome == currentArchived || ans.Outcome == currentNone {
				ans.Outcome = currentBroken
			}
		}
	}
	started := map[string]bool{}
	for _, k := range starts {
		started[k] = true
	}
	for i := range nodes {
		if nodes[i].Unreadable != "" && len(nodes[i].Projects) == 0 && !started[nodes[i].Key] {
			ans.Unavailable = append(ans.Unavailable, nodes[i].Loop)
		}
	}
	if len(ans.Unavailable) > 0 {
		sort.Strings(ans.Unavailable)
		ans.Problems = append(ans.Problems, fmt.Sprintf("%d registered loop(s) could not be read and were not considered: %s", len(ans.Unavailable), strings.Join(ans.Unavailable, ", ")))
		if ans.Outcome == currentNone {
			ans.Outcome = currentBroken
		}
	}
	return ans
}

func (n *currentNode) ref() currentLoopRef {
	r := currentLoopRef{Loop: n.Loop, ID: n.ID, Thread: n.Thread, Route: n.Route, ControlState: n.ControlState}
	if n.Configured != n.Thread {
		r.ConfiguredThread = n.Configured
	}
	return r
}

// currentTargetThread is the BB thread the loop's recorded target runs on,
// as status reports it: the primary, or the route it handed off to once that
// route's thread exists. The third result says what is missing: "unresolved"
// when the recorded target route cannot be found (current-route.json missing
// or unreadable, or the route gone or switched off), "unrecorded" when the
// route is found and its thread does not exist yet.
func currentTargetThread(cfg *config.Config, st state.File) (string, string, string) {
	if st.Target() == state.Primary {
		return bbThreadOf(cfg), "primary", ""
	}
	c, ok := effectiveRoutes(cfg, st).Find(st.Target())
	if !ok || c.Disabled {
		return "", st.Target(), "unresolved"
	}
	a, known := st.CandidateAgent(c)
	if !known {
		return "", st.Target(), "unrecorded"
	}
	if a.Adapter == "bb" && a.BB != nil {
		return a.BB.Thread, st.Target(), ""
	}
	return "", st.Target(), ""
}

// canonDir compares state directories as the registry stores them.
func canonDir(p string) string {
	if c, err := canonicalFuturePath(p); err == nil {
		return c
	}
	return filepath.Clean(p)
}

// currentNodes reads every registered loop's records. It reads; it never
// writes, locks or starts anything.
func currentNodes(entries []registry.Entry) []currentNode {
	nodes := make([]currentNode, 0, len(entries))
	for _, e := range entries {
		n := currentNode{Key: canonDir(e.StateDir), ID: e.ID, Loop: e.Loop}
		cfg, err := config.Load(e.ConfigPath)
		if err != nil {
			n.Unreadable = "its configuration could not be loaded"
			nodes = append(nodes, n)
			continue
		}
		n.Configured = bbThreadOf(cfg)
		st, err := state.Load(e.StateDir)
		if err != nil {
			n.Thread, n.Unreadable = n.Configured, "its state record (state.json) could not be read"
			nodes = append(nodes, n)
			continue
		}
		var missing string
		n.Thread, n.Route, missing = currentTargetThread(cfg, st)
		switch missing {
		case "unresolved":
			n.Unreadable = fmt.Sprintf("its current target, route %s, cannot be resolved from its records (current-route.json or the route list)", n.Route)
		case "unrecorded":
			n.ThreadUnknown = true
		}
		n.NoProjects = len(cfg.Loop.Progress.Repositories) == 0
		for _, r := range cfg.Loop.Progress.Repositories {
			if p, err := canonicalFuturePath(r); err == nil {
				n.Projects = append(n.Projects, p)
			}
		}
		ctl, err := control.Load(e.StateDir)
		if err != nil {
			n.Unreadable = "its control record could not be read"
			nodes = append(nodes, n)
			continue
		}
		n.ControlState, n.SupersededBy, n.Supervising = ctl.Summary(), ctl.SupersededBy, ctl.Supervising()
		a, err := control.LoadArchive(e.StateDir)
		if err != nil {
			n.Unreadable = "its archive record (archive.json) could not be read"
		} else if a != nil {
			n.Archived = control.Archived(a, ctl)
			if a.ContinuedIn != nil && a.ContinuedIn.StateDir != "" {
				n.Successors = append(n.Successors, canonDir(a.ContinuedIn.StateDir))
			}
		}
		if d, err := control.LoadSuccessorThread(e.StateDir); err != nil {
			n.Unreadable = "its successor-thread declaration (successor-thread.json) could not be read"
		} else if d != nil {
			n.Declared = d.Thread
		}
		nodes = append(nodes, n)
	}
	// A successor's own record names the loop it continues.
	for i := range nodes {
		s, err := control.LoadSuccession(nodes[i].Key)
		if err != nil {
			nodes[i].SuccessionUnknown = true
			continue
		}
		if s == nil || s.CancelledAt != nil {
			continue
		}
		from := canonDir(s.From.StateDir)
		for j := range nodes {
			if nodes[j].Key == from {
				nodes[j].Successors = append(nodes[j].Successors, nodes[i].Key)
			}
		}
	}
	for i := range nodes {
		nodes[i].Successors = uniqueStrings(nodes[i].Successors)
	}
	return nodes
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := in[:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// currentStarts is the loops a query starts from.
func currentStarts(nodes []currentNode, project, loop string) []string {
	var out []string
	for _, n := range nodes {
		switch {
		case loop != "" && n.Loop == loop:
			out = append(out, n.Key)
		case project != "":
			for _, p := range n.Projects {
				if p == project {
					out = append(out, n.Key)
					break
				}
			}
		}
	}
	return out
}

type currentOutput struct {
	SchemaVersion int    `json:"schemaVersion"`
	Project       string `json:"project,omitempty"`
	Loop          string `json:"loop,omitempty"`
	currentAnswer
	Text string `json:"text"`
}

func registryCurrent(e env, args []string) int {
	fs := flag.NewFlagSet("registry current", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	directory := fs.String("directory", "", "private registry directory (default: the registry in the user configuration directory)")
	project := fs.String("project", "", "a project directory: the loops whose progress repositories include it")
	loop := fs.String("loop", "", "a registered loop's name")
	asJSON := fs.Bool("json", false, "print versioned JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("usage: looptender registry current --project DIR | --loop NAME [--json]")
		return exitUsage
	}
	if fs.NArg() != 0 || (*project == "") == (*loop == "") {
		e.errf("usage: looptender registry current --project DIR | --loop NAME [--json]")
		return exitUsage
	}
	out := currentOutput{SchemaVersion: 1, Loop: *loop}
	if *project != "" {
		p, err := canonicalFuturePath(*project)
		if err != nil {
			e.errf("registry current: project path unavailable")
			return exitUsage
		}
		out.Project = p
	}
	dir, err := registryDirectory(*directory)
	if err != nil {
		e.errf("registry current: %v", err)
		return exitFailed
	}
	f, err := registry.Load(dir)
	if err != nil {
		e.errf("registry current: %v", err)
		return exitFailed
	}
	nodes := currentNodes(f.Entries)
	out.currentAnswer = resolveCurrent(nodes, currentStarts(nodes, out.Project, *loop))
	out.Text = currentText(out.currentAnswer)
	if out.Project != "" && out.Outcome == currentNone {
		out.Text += "  --project matches only loops that list this directory among their progress repositories; a loop without one is found with --loop NAME.\n"
	} else if out.Project != "" && len(out.Unscoped) > 0 {
		out.Text += fmt.Sprintf("  %d registered loop(s) list no progress repositories, so --project cannot see them, and one may be supervising this project too: %s. Check them with --loop NAME.\n", len(out.Unscoped), strings.Join(out.Unscoped, ", "))
	}
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
	} else {
		fmt.Fprint(e.stdout, out.Text)
	}
	if out.Outcome != currentFound {
		return exitFailed
	}
	return exitOK
}

func refText(r currentLoopRef) string {
	s := "loop " + r.Loop
	switch {
	case r.Thread != "" && r.Route != "" && r.Route != "primary":
		s += " (BB thread " + r.Thread + ", its current target on route " + r.Route
		if r.ConfiguredThread != "" {
			s += "; configured thread " + r.ConfiguredThread
		}
		s += ")"
	case r.Thread != "":
		s += " (BB thread " + r.Thread + ")"
	case r.Route != "" && r.Route != "primary":
		s += " (route " + r.Route + ", BB thread not known)"
	}
	return s
}

// currentText is the answer in sentences. It names records only.
func currentText(a currentAnswer) string {
	var b strings.Builder
	switch a.Outcome {
	case currentFound:
		fmt.Fprintf(&b, "Current: %s, %s.\n", refText(a.Current[0]), a.Current[0].ControlState)
	case currentPending:
		p := a.Pending[0]
		fmt.Fprintf(&b, "Not settled: %s names BB thread %s as its successor, and no registered loop is on that thread yet.\n", refText(p.currentLoopRef), p.ToThread)
	case currentArchived:
		fmt.Fprintln(&b, "No live loop: this line of work ends in an archived loop.")
		for _, c := range a.Current {
			fmt.Fprintf(&b, "  archived: %s\n", refText(c))
		}
	case currentNone:
		fmt.Fprintln(&b, "No registered loop matches.")
	default:
		fmt.Fprintf(&b, "Not settled (%s): looptender does not choose.\n", a.Outcome)
		for _, c := range a.Current {
			fmt.Fprintf(&b, "  live: %s, %s\n", refText(c), c.ControlState)
		}
		for _, p := range a.Pending {
			fmt.Fprintf(&b, "  named as successor, no loop yet: BB thread %s (from %s)\n", p.ToThread, refText(p.currentLoopRef))
		}
	}
	for _, p := range a.Problems {
		fmt.Fprintf(&b, "  problem: %s\n", p)
	}
	for _, s := range a.Superseded {
		fmt.Fprintf(&b, "  superseded: %s, continued in %s (%s)\n", refText(s.currentLoopRef), refText(*s.To), s.Via)
	}
	return b.String()
}
