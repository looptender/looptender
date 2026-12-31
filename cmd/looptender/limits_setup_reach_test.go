package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func limitsTestCodexWith(settings string) string { return limitsTestCodexHeadless + settings }

const limitsTestOpen = "    network_access: true\n    writable_roots: [/example/notes, /example/briefs]\n"

func limitsTestCodexSteps(settings ...string) string {
	out := "version: 1\ncandidates:\n"
	for i, set := range settings {
		id := string(rune('a' + i))
		out += "  - id: " + id + "\n    provider: codex\n    adapter: codex\n    group: codex-" + id + "\n    codex: {cli: CLI, workdir: WORKDIR, model: gpt-5." + string(rune('0'+i)) + "-codex, " + set + "}\n"
	}
	return out
}

func limitsTestReach(t *testing.T, a config.Agent, network bool, folders ...string) {
	t.Helper()
	if got := limitsReachOf(a); got.network != network || !slices.Equal(got.folders, folders) {
		t.Errorf("reach = %+v, want network %t and %q", got, network, folders)
	}
}

func TestLimitsSetupNeverGivesAStepMoreNetworkOrFoldersThanItsList(t *testing.T) {
	yes, no := true, false
	added := limitsSetupStep{Provider: "codex", Model: "gpt-6.3-astra", Effort: "medium"}
	pick := func(network *bool, folders string) limitsSetupStep {
		step := added
		step.Network, step.Folders = network, folders
		return step
	}
	const ww = "sandbox: workspace-write"
	for name, tt := range map[string]struct {
		agent, own string
		step       limitsSetupStep
		network    bool
		folders    []string
		says       []string
		never      string
	}{
		"no list takes what the coordinator has": {limitsTestCodexWith(limitsTestOpen), "", added, true, []string{"/example/notes", "/example/briefs"}, nil, "extra folders"},
		"a list without them": {limitsTestCodexWith(limitsTestOpen), limitsTestCodexSteps(ww), added, false, nil,
			[]string{"Step 1 gets no network access, as in the list it had. The coordinator has it now.", "Step 1 gets none of the coordinator's extra folders, as in the list it had."}, ""},
		"the lowest of the list": {limitsTestCodexWith(limitsTestOpen), limitsTestCodexSteps(ww+", network_access: true, writable_roots: [/example/notes, /example/briefs]", ww+", network_access: true, writable_roots: [/example/notes/today]"), added, true, []string{"/example/notes/today"},
			[]string{"Step 1 gets none of the coordinator's extra folders"}, "network"},
		"never more than the coordinator": {limitsTestCodexHeadless, limitsTestCodexSteps(ww + ", network_access: true, writable_roots: [/example/notes]"), added, false, nil, nil, "network"},
		"chosen by a person": {limitsTestCodexWith(limitsTestOpen), limitsTestCodexSteps(ww), pick(&yes, limitsFoldersCoordinator), true, []string{"/example/notes", "/example/briefs"},
			[]string{"Step 1 gets network access, more than the list it had allowed.", "Step 1 gets the coordinator's extra folders, more than the list it had allowed."}, ""},
		"network the coordinator lacks": {limitsTestCodexHeadless, "", pick(&yes, ""), true, nil, []string{"Step 1 gets network access, more than the coordinator has now."}, ""},
		"less by choice": {limitsTestCodexWith(limitsTestOpen), "", pick(&no, limitsFoldersNone), false, nil,
			[]string{"Step 1 gets no network access. The coordinator has it now.", "Step 1 gets none of the coordinator's extra folders."}, "as in the list"},
		"written as arguments": {limitsTestCodexWith("    extra_args: [-c, example.enabled=true, --add-dir, /example/notes, -c, sandbox_workspace_write.network_access=true]\n"), limitsTestCodexSteps(ww), added, false, nil,
			[]string{"Step 1 gets no network access", "none of the coordinator's extra folders"}, ""},
		"some of the folders": {limitsTestCodexWith(limitsTestOpen), limitsTestCodexSteps(ww + ", writable_roots: [/example/notes]"), added, false, []string{"/example/notes"},
			[]string{"Step 1 gets 1 of the coordinator's 2 extra folders, as in the list it had."}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			w := newLimitsTestWorld(t, limitsTestDefault)
			w.add(t, limitsTestLoop{name: "example-cedar", agent: tt.agent, own: tt.own, control: limitsOn()})
			if name == "written as arguments" {
				tt.step.Effort = ""
			}
			r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{tt.step}}, "claude", "codex"))
			text := r.preview().Loops[0].Text
			for _, want := range tt.says {
				if !strings.Contains(text, want) {
					t.Errorf("text = %q, want %q", text, want)
				}
			}
			if tt.never != "" && strings.Contains(text, tt.never) {
				t.Errorf("text = %q", text)
			}
			limitsTestSaved(t, r)
			x := w.reload(t, "example-cedar").FallbackSet.Candidates[0]
			limitsTestReach(t, x.Agent, tt.network, tt.folders...)
			if name == "written as arguments" && !slices.Contains(x.Codex.ExtraArgs, "example.enabled=true") {
				t.Errorf("arguments = %q", x.Codex.ExtraArgs)
			}
		})
	}
}

func TestLimitsSetupClaudeFoldersFollowTheSameRule(t *testing.T) {
	agent := limitsTestClaudeHeadless + "    extra_args: [--verbose, --add-dir, /example/notes, /example/briefs, --add-dir=/example/plans]\n"
	old := func(args string) string {
		return strings.Replace(limitsTestHeadlessSteps[:strings.Index(limitsTestHeadlessSteps, "  - id: codex-headless")], "permission_mode: acceptEdits}", "permission_mode: acceptEdits"+args+"}", 1)
	}
	haiku := limitsSetupStep{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low"}
	codex := limitsSetupStep{Provider: "codex", Model: "gpt-5.3-codex", Effort: "medium"}
	for name, tt := range map[string]struct {
		own     string
		step    limitsSetupStep
		folders []string
		says    string
	}{
		"no list":           {"", haiku, []string{"/example/notes", "/example/briefs", "/example/plans"}, ""},
		"a list with none":  {old(""), haiku, nil, "Step 1 gets none of the coordinator's extra folders, as in the list it had."},
		"a list with one":   {old(", extra_args: [--add-dir, /example/briefs]"), haiku, []string{"/example/briefs"}, "Step 1 gets 1 of the coordinator's 3 extra folders, as in the list it had."},
		"on another one":    {"", codex, []string{"/example/notes", "/example/briefs", "/example/plans"}, "Step 1 gets no network access, unless you choose it for that step."},
		"another, with one": {old(", extra_args: [--add-dir, /example/briefs]"), codex, []string{"/example/briefs"}, "Step 1 gets 1 of the coordinator's 3 extra folders"},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-cedar", agent: agent, own: tt.own, control: limitsOn()})
		r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{tt.step}}, "claude", "codex"))
		p := r.preview()
		if said := p.Loops[0].Text + strings.Join(p.Notes, " "); !strings.Contains(said, tt.says) {
			t.Errorf("%s: %q", name, said)
		}
		limitsTestSaved(t, r)
		x := w.reload(t, "example-cedar").FallbackSet.Candidates[0]
		if got := limitsReachOf(x.Agent); got.network || !slices.Equal(got.folders, tt.folders) {
			t.Errorf("%s: %+v", name, got)
		}
		if x.Claude != nil && x.Claude.ExtraArgs[0] != "--verbose" {
			t.Errorf("%s: arguments = %q", name, x.Claude.ExtraArgs)
		}
	}
}

func TestLimitsSetupAStepItHadKeepsItsNetworkAndFolders(t *testing.T) {
	yes := true
	own := limitsTestCodexSteps("sandbox: workspace-write, writable_roots: [/example/own]")
	known := limitsSetupStep{Provider: "codex", Model: "gpt-5.0-codex", Effort: "high"}
	full, open := known, known
	full.Permission, open.Network = limitsPermissionFull, &yes
	for name, tt := range map[string]struct {
		step    limitsSetupStep
		network bool
		folders []string
		change  string
	}{
		"another effort": {known, false, []string{"/example/own"}, ""},
		"full":           {full, true, nil, "Step 1 gets another permission: full."},
		"network":        {open, true, []string{"/example/own"}, "Step 1 now has network access. It did not before."},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestCodexWith(limitsTestOpen), own: own, control: limitsOn()})
		r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{tt.step}}, "codex"))
		if said := strings.Join(r.preview().Loops[0].Changes, " "); !strings.Contains(said, tt.change) {
			t.Errorf("%s: %q", name, said)
		}
		limitsTestSaved(t, r)
		limitsTestReach(t, w.reload(t, "example-cedar").FallbackSet.Candidates[0].Agent, tt.network, tt.folders...)
	}
}

func TestLimitsChangeAndCommandCapNetworkAndFolders(t *testing.T) {
	own := limitsTestCodexSteps("sandbox: workspace-write")
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestCodexWith(limitsTestOpen), own: own, control: limitsOn()})
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Change: &limitsSetupChange{Op: limitsAddLast, Steps: []limitsSetupStep{{Provider: "codex", Model: "gpt-6.3-astra"}}}}, "codex"))
	if c := r.preview().Loops[0]; !strings.Contains(c.Text, "Step 2 gets no network access, as in the list it had.") {
		t.Fatalf("text = %q", c.Text)
	}
	limitsTestSaved(t, r)
	limitsTestReach(t, w.reload(t, "example-cedar").FallbackSet.Candidates[1].Agent, false)

	for option, network := range map[string]bool{"": false, ",network=on,folders=coordinator": true} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestCodexWith(limitsTestOpen), own: own, control: limitsOn()})
		t.Setenv("PATH", filepath.Dir(w.cli))
		if err := os.Symlink(w.cli, filepath.Join(filepath.Dir(w.cli), "codex")); err != nil && !os.IsExist(err) {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		if code := limitsSetCommand(env{ctx: context.Background(), stdout: &out, stderr: &errOut}, []string{"--directory", w.registry, "--loop", "example-cedar", "--step", "codex:gpt-6.3-astra:medium" + option, "--yes"}, strings.NewReader("")); code != exitOK {
			t.Fatalf("%q: %d %s %s", option, code, out.String(), errOut.String())
		}
		if got := limitsReachOf(w.reload(t, "example-cedar").FallbackSet.Candidates[0].Agent); got.network != network || len(got.folders) != map[bool]int{true: 2}[network] {
			t.Fatalf("%q: %+v", option, got)
		}
	}
}

func TestLimitsSetupAnAgentCannotChooseMoreNetworkOrFolders(t *testing.T) {
	yes := true
	for name, step := range map[string]limitsSetupStep{
		"network": {Provider: "codex", Model: "gpt-6.3-astra", Network: &yes},
		"folders": {Provider: "codex", Model: "gpt-6.3-astra", Folders: limitsFoldersCoordinator},
		"neither": {Provider: "codex", Model: "gpt-6.3-astra"},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestCodexWith(limitsTestOpen), own: limitsTestCodexSteps("sandbox: workspace-write"), control: limitsOn()})
		s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{step}}, "codex")
		s.within = w.stateDir("example-cedar")
		c := limitsMustReview(t, s).preview().Loops[0]
		if refused := c.Change == limitsRefused; refused != (name != "neither") || refused && !strings.Contains(c.Text, "only a person can allow") {
			t.Errorf("%s: %s %q", name, c.Change, c.Text)
		}
	}
}

func TestLimitsSetupGoingBackToTheDefaultNeverOpensMore(t *testing.T) {
	list := strings.NewReplacer("enter: new_conversation", "enter: headless", "    permission_mode: accept-edits\n", "", "gpt-5.3-codex", "gpt-6.3-astra").Replace(limitsTestDefault)
	for own, want := range map[string]string{
		"sandbox: workspace-write":                                                   "would get network access, which its own list did not allow",
		"sandbox: workspace-write, network_access: true":                             "would get extra folders, which its own list did not allow",
		"sandbox: workspace-write, network_access: true, writable_roots: [/example]": "",
	} {
		w := newLimitsTestWorld(t, list)
		w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestCodexWith(limitsTestOpen), own: limitsTestCodexSteps(own), control: limitsOn()})
		c := limitsMustReview(t, w.setup(limitsSetupRequest{UseDefault: true, Loops: []string{w.key("example-cedar")}}, "codex")).preview().Loops[0]
		if (c.Change == limitsRefused) != (want != "") || !strings.Contains(c.Text, want) {
			t.Errorf("%s: %s %q", own, c.Change, c.Text)
		}
	}
}

func TestLimitsSetupRefusesChoicesThatDoNotFit(t *testing.T) {
	yes, no := true, false
	claude := limitsSetupStep{Provider: "claude-code", Model: "claude-haiku-5-5"}
	codex := limitsSetupStep{Provider: "codex", Model: "gpt-6.3-astra"}
	with := func(step limitsSetupStep, network *bool, folders, permission string) limitsSetupStep {
		step.Network, step.Folders, step.Permission = network, folders, permission
		return step
	}
	settings := limitsTestClaudeHeadless + "    extra_args: [--settings, example.json]\n"
	for name, tt := range map[string]struct {
		loop limitsTestLoop
		step limitsSetupStep
		want string
	}{
		"network on claude":   {limitsTestLoop{agent: limitsTestClaudeHeadless}, with(claude, &yes, "", ""), "Leave the network out for this step"},
		"full without it":     {limitsTestLoop{agent: limitsTestCodexHeadless}, with(codex, &no, "", limitsPermissionFull), "or leave the network out"},
		"full without":        {limitsTestLoop{agent: limitsTestCodexHeadless}, with(codex, nil, limitsFoldersNone, limitsPermissionFull), "or leave the folders out"},
		"a conversation":      {limitsTestLoop{}, with(codex, &yes, "", ""), "Leave them out for this step"},
		"everywhere now":      {limitsTestLoop{agent: strings.Replace(limitsTestCodexHeadless, "workspace-write", "danger-full-access", 1)}, with(codex, nil, limitsFoldersCoordinator, limitsPermissionEdit), "Choose full permission for this step"},
		"settings of its own": {limitsTestLoop{agent: settings, own: limitsTestHeadlessSteps}, claude, "extra_args have --settings, which may open folders or the network"},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		tt.loop.name, tt.loop.control = "example-one", limitsOn()
		w.add(t, tt.loop)
		c := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: []limitsSetupStep{tt.step}}, "claude", "codex")).preview().Loops[0]
		if c.Change != limitsRefused || !strings.Contains(c.Text, tt.want) {
			t.Errorf("%s: %s %q", name, c.Change, c.Text)
		}
	}
	w := newLimitsTestWorld(t, limitsTestDefault)
	if _, err := w.setup(limitsSetupRequest{Default: true, Steps: []limitsSetupStep{with(codex, &yes, "", "")}}, "codex").review("test"); err == nil || !strings.Contains(err.Error(), "the default list cannot hold network access") {
		t.Errorf("default: %v", err)
	}
}

func TestLimitsReachReadsArguments(t *testing.T) {
	for name, tt := range map[string]struct {
		args    []string
		network bool
		folders []string
		unread  int
		word    string
	}{
		"short joined":    {[]string{"-csandbox_workspace_write.network_access=true"}, true, []string{"/example/notes"}, 0, limitsPermissionEdit},
		"long joined":     {[]string{"--config=sandbox_workspace_write.writable_roots=[\"/example/a\"]", "--add-dir=/example/b"}, false, []string{"/example/a", "/example/b"}, 0, limitsPermissionEdit},
		"a profile":       {[]string{"-p", "example"}, false, []string{"/example/notes"}, 1, limitsPermissionEdit},
		"a whole table":   {[]string{"-c", "sandbox_workspace_write={network_access=true}"}, false, []string{"/example/notes"}, 1, limitsPermissionEdit},
		"another sandbox": {[]string{"-s", "danger-full-access"}, true, []string{"/example/notes"}, 0, limitsPermissionFull},
		"as a setting":    {[]string{"-c", "sandbox_mode=\"read-only\""}, false, nil, 0, ""},
	} {
		a := config.Agent{Adapter: "codex", Codex: &config.Codex{Sandbox: config.CodexWorkspaceWrite, WritableRoots: []string{"/example/notes"}, ExtraArgs: tt.args}}
		if got := limitsReachOf(a); got.network != tt.network || !slices.Equal(got.folders, tt.folders) || len(got.unread) != tt.unread || limitsPermissionWord(a) != tt.word {
			t.Errorf("%s: %+v, %q", name, got, limitsPermissionWord(a))
		}
	}
}

func TestLimitsSetupAPickedPermissionCoversLanesAndNeverMore(t *testing.T) {
	step := limitsSetupStep{Provider: "codex", Model: "gpt-5.3-codex", Effort: "high"}
	for name, tt := range map[string]struct {
		own, pick, lanes, says string
	}{
		"more":           {limitsTestOwn, limitsPermissionFull, limitsPermissionFull, "The permission chosen for step 1 also covers its lanes: at most full."},
		"lanes had more": {limitsTestOwnWith("accept-edits", "full"), limitsPermissionEdit, limitsPermissionEdit, "The permission chosen for step 1 also covers its lanes: at most editing files only."},
		"lanes had less": {limitsTestOwnWith("full", "accept-edits"), limitsPermissionFull, limitsPermissionEdit, "Step 1 gives lanes at most editing files only, as in the list it had."},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.permission = limitsPermissionFull
		w.add(t, limitsTestLoop{name: "example-one", own: tt.own, control: limitsOn()})
		picked := step
		picked.Permission = tt.pick
		r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: []limitsSetupStep{picked}}, "codex"))
		if c := r.preview().Loops[0]; !strings.Contains(c.Text, tt.says) {
			t.Errorf("%s: %q", name, c.Text)
		}
		limitsTestSaved(t, r)
		if x := w.reload(t, "example-one").FallbackSet.Candidates[0].BB; x.NewThreadPermission() != tt.pick || x.SuccessorPermission() != tt.lanes {
			t.Errorf("%s: %+v", name, x)
		}
	}
}

func TestLimitsReviewSaysOnEachRowWhatIsNotTrueForAll(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.permission = limitsPermissionFull
	w.add(t, limitsTestLoop{name: "example-atlas", control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-api", routes: limitsTestFollowsNew, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-site", routes: limitsTestFollowsNew, control: limitsOn()})
	steps := []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "low"}, {Provider: "codex", Model: "gpt-5.3-codex", Effort: "high", Kind: limitsKindNew}}
	p := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-atlas")}, Default: true, Steps: steps}, "codex")).preview()
	if slices.ContainsFunc(p.Notes, func(n string) bool { return strings.Contains(n, "this permission at most") }) {
		t.Errorf("notes = %q", p.Notes)
	}
	if !slices.Contains(p.Notes, "Step 1: lanes stay where they are, each on its own model and permission.") {
		t.Errorf("notes = %q", p.Notes)
	}
	if len(p.Loops) != 1 || !strings.Contains(p.Loops[0].Text, "with this permission at most: full") {
		t.Errorf("loops = %+v", p.Loops)
	}
	if len(p.Default.Loops) != 2 {
		t.Fatalf("followers = %+v", p.Default.Loops)
	}
	for _, c := range p.Default.Loops {
		if !strings.Contains(c.Text, "with this permission at most: editing files only") {
			t.Errorf("%s: %q", c.Title, c.Text)
		}
	}
}

func TestLimitsReviewSaysWhichStepIsNotUsedAndWhy(t *testing.T) {
	steps := []limitsSetupStep{
		{Provider: "codex", Model: "gpt-5.3-codex", Effort: "high", Kind: limitsKindHeadless},
		{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "medium", Kind: limitsKindSame},
		{Provider: "codex", Model: "gpt-5.3-codex", Effort: "high", Kind: limitsKindNew, Permission: limitsPermissionFull},
	}
	const own = "Step 1, Codex GPT-5.3-Codex high, is not used here, because it works in a session of its own, and this coordinator works in a BB conversation."
	const bb = "is not used here, because it needs a BB conversation, and this coordinator runs headless."
	for _, chosen := range [][]string{nil, {"example-atlas"}} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-atlas", control: limitsOn()})
		w.add(t, limitsTestLoop{name: "example-api", routes: limitsTestFollowsNew, control: limitsOn()})
		w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, routes: "  routes: standard\n", control: limitsOn()})
		keys := []string{}
		for _, name := range chosen {
			keys = append(keys, w.key(name))
		}
		p := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: keys, Default: true, Steps: steps}, "claude", "codex")).preview()
		if len(p.Default.Loops) != 2 {
			t.Fatalf("followers = %+v", p.Default.Loops)
		}
		for _, c := range slices.Concat(p.Loops, p.Default.Loops) {
			headless := strings.Contains(c.Title, "example-cedar")
			if got := strings.Contains(c.Text, own); got == headless {
				t.Errorf("%s: %q", c.Title, c.Text)
			}
			if headless && strings.Count(c.Text, bb) != 2 {
				t.Errorf("%s: %q", c.Title, c.Text)
			}
			if c.Title == "example-atlas" && !strings.Contains(c.Text, "The permission chosen for step 3 also covers its lanes") {
				t.Errorf("a number that is not the one in the review: %q", c.Text)
			}
		}
	}
}
