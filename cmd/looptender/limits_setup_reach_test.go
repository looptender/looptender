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
		"no list takes what the coordinator has": {limitsTestCodexWith(limitsTestOpen), "", added, true, []string{"/example/notes", "/example/briefs"}, nil, "Step 1 gets"},
		"a list without them": {limitsTestCodexWith(limitsTestOpen), limitsTestCodexSteps(ww), added, false, nil,
			[]string{"Step 1 gets no network access, as in the list it had. The coordinator has it now.", "Step 1 gets none of the coordinator's extra folders, as in the list it had."}, ""},
		"the lowest of the list": {limitsTestCodexWith(limitsTestOpen), limitsTestCodexSteps(ww+", network_access: true, writable_roots: [/example/notes, /example/briefs]", ww+", network_access: true, writable_roots: [/example/notes/today]"), added, true, []string{"/example/notes/today"},
			[]string{"Step 1 gets none of the coordinator's extra folders"}, "gets no network"},
		"never more than the coordinator": {limitsTestCodexHeadless, limitsTestCodexSteps(ww + ", network_access: true, writable_roots: [/example/notes]"), added, false, nil, nil, "network"},
		"chosen by a person": {limitsTestCodexWith(limitsTestOpen), limitsTestCodexSteps(ww), pick(&yes, limitsFoldersCoordinator), true, []string{"/example/notes", "/example/briefs"},
			[]string{"Step 1 gets network access, more than the list it had allowed.", "Step 1 gets the coordinator's extra folders, more than the list it had allowed."}, ""},
		"network the coordinator lacks": {limitsTestCodexHeadless, "", pick(&yes, ""), true, nil, []string{"Step 1 gets network access, more than the coordinator has now."}, ""},
		"less by choice": {limitsTestCodexWith(limitsTestOpen), "", pick(&no, limitsFoldersNone), false, nil,
			[]string{"Step 1 gets no network access. The coordinator has it now.", "Step 1 gets none of the coordinator's extra folders."}, "as in the list"},
		"written as arguments": {limitsTestCodexWith("    extra_args: [-c, model_verbosity=low, --add-dir, /example/notes, -c, sandbox_workspace_write.network_access=true]\n"), limitsTestCodexSteps(ww), added, false, nil,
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
			if name == "written as arguments" && !slices.Contains(x.Codex.ExtraArgs, "model_verbosity=low") {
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
		"on another one":    {"", codex, []string{"/example/notes", "/example/briefs", "/example/plans"}, "Step 1 gets no network access."},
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
	for name, tt := range map[string]struct {
		loop limitsTestLoop
		step limitsSetupStep
		want string
	}{
		"network on claude": {limitsTestLoop{agent: limitsTestClaudeHeadless}, with(claude, &yes, "", ""), "Leave the network out for this step"},
		"full without it":   {limitsTestLoop{agent: limitsTestCodexHeadless}, with(codex, &no, "", limitsPermissionFull), "or leave the network out"},
		"full without":      {limitsTestLoop{agent: limitsTestCodexHeadless}, with(codex, nil, limitsFoldersNone, limitsPermissionFull), "or leave the folders out"},
		"a conversation":    {limitsTestLoop{}, with(codex, &yes, "", ""), "Leave them out for this step"},
		"everywhere now":    {limitsTestLoop{agent: strings.Replace(limitsTestCodexHeadless, "workspace-write", "danger-full-access", 1)}, with(codex, nil, limitsFoldersCoordinator, limitsPermissionEdit), "Choose full permission for this step"},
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
		if got := limitsReachOf(a); got.network != tt.network || !slices.Equal(got.folders, tt.folders) || len(limitsOpenArgs(a)) != tt.unread || limitsPermissionWord(a) != tt.word {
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

func TestLimitsSetupLeavesOutArgumentsThatOpenMore(t *testing.T) {
	haiku := limitsSetupStep{Provider: "claude-code", Model: "claude-haiku-5-5"}
	astra := limitsSetupStep{Provider: "codex", Model: "gpt-6.3-astra"}
	sonnet := func(args string) string {
		return strings.Replace(limitsTestHeadlessSteps[:strings.Index(limitsTestHeadlessSteps, "  - id: codex-headless")], "permission_mode: acceptEdits}", "permission_mode: acceptEdits"+args+"}", 1)
	}
	for name, tt := range map[string]struct {
		args, own string
		step      limitsSetupStep
		want      []string
		says      string
	}{
		"allowed tools":        {"[--verbose, --allowedTools, Bash, Read]", sonnet(""), haiku, []string{"--verbose"}, "Step 1 leaves out --allowedTools from the coordinator's extra_args, because it may allow more than the list it had."},
		"the other spelling":   {"[--allowed-tools=Bash]", sonnet(""), haiku, nil, "Step 1 leaves out --allowed-tools from"},
		"settings and servers": {"[--settings, example.json, --mcp-config, a.json, b.json, --max-turns, \"9\"]", sonnet(""), haiku, []string{"--max-turns", "9"}, "Step 1 leaves out --settings and --mcp-config from"},
		"not known":            {"[--example-new, value, --verbose]", sonnet(""), haiku, []string{"--verbose"}, "Step 1 leaves out --example-new from"},
		"what forbids stays":   {"[--disallowed-tools, Bash, --tools, Read]", sonnet(""), haiku, []string{"--disallowed-tools", "Bash", "--tools", "Read"}, ""},
		"the list had it":      {"[--allowedTools, Bash]", sonnet(", extra_args: [--allowed-tools=Bash]"), haiku, []string{"--allowedTools", "Bash"}, "Step 1 also gets --allowedTools from the coordinator's extra_args, which may allow more."},
		"the list had less":    {"[--allowedTools, Bash]", sonnet(", extra_args: [--allowedTools, Read]"), haiku, nil, "Step 1 leaves out --allowedTools from"},
		"no list":              {"[--allowedTools, Bash]", "", haiku, []string{"--allowedTools", "Bash"}, "Step 1 also gets --allowedTools from the coordinator's extra_args, which may allow more."},
		"a Codex profile":      {"[-p, example, -c, model_verbosity=low]", limitsTestCodexSteps("sandbox: workspace-write"), astra, []string{"-c", "model_verbosity=low"}, "Step 1 leaves out -p from"},
		"Codex settings":       {"[-cmcp_servers.example.command=x, --config=features.example=true]", limitsTestCodexSteps("sandbox: workspace-write"), astra, nil, "Step 1 leaves out mcp_servers.example.command and features.example from"},
	} {
		agent := limitsTestClaudeHeadless
		if tt.step.Provider == "codex" {
			agent = limitsTestCodexHeadless
		}
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-cedar", agent: agent + "    extra_args: " + tt.args + "\n", own: tt.own, control: limitsOn()})
		r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{tt.step}}, "claude", "codex"))
		if c := r.preview().Loops[0]; !strings.Contains(c.Text, tt.says) || tt.says == "" && strings.Contains(c.Text, "extra_args") {
			t.Errorf("%s: %q", name, c.Text)
		}
		limitsTestSaved(t, r)
		x := w.reload(t, "example-cedar").FallbackSet.Candidates[0]
		got := []string{}
		if x.Claude != nil {
			got = x.Claude.ExtraArgs
		} else {
			got = x.Codex.ExtraArgs
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: arguments = %q", name, got)
		}
	}
	w := newLimitsTestWorld(t, strings.NewReplacer("enter: same_conversation", "enter: headless").Replace(limitsTestDefault))
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless + "    extra_args: [--allowedTools, Bash]\n", own: limitsTestHeadlessSteps, control: limitsOn()})
	if c := limitsMustReview(t, w.setup(limitsSetupRequest{UseDefault: true, Loops: []string{w.key("example-cedar")}}, "claude", "codex")).preview().Loops[0]; c.Change != limitsRefused || !strings.Contains(c.Text, "would get --allowedTools from the coordinator's extra_args, which its own list did not allow") {
		t.Errorf("default list: %s %q", c.Change, c.Text)
	}
}

func TestLimitsSetupAsksWhenAStepThatOnlyReadsLeaves(t *testing.T) {
	full := strings.Replace(limitsTestClaudeHeadless, "acceptEdits", "bypassPermissions", 1)
	opus := limitsSetupStep{Provider: "claude-code", Model: "claude-opus-5-6"}
	sonnet := limitsSetupStep{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "high"}
	codex := limitsSetupStep{Provider: "codex", Model: "gpt-5.3-codex"}
	picked := opus
	picked.Permission = limitsPermissionEdit
	readOnly := strings.NewReplacer("model: gpt-5.3-codex, sandbox: workspace-write", "model: gpt-5.3-codex, sandbox: read-only", "permission_mode: plan", "permission_mode: acceptEdits").Replace(limitsTestThree)
	for name, tt := range map[string]struct {
		agent, own string
		steps      []limitsSetupStep
		agentAsks  bool
		want       string
	}{
		"plan leaves":         {full, limitsTestThree, []limitsSetupStep{opus, codex}, false, "a step that leaves the list may only read, so choose a permission for this step"},
		"read-only leaves":    {full, readOnly, []limitsSetupStep{sonnet, {Provider: "codex", Model: "gpt-6.3-astra"}}, false, "a step that leaves the list may only read"},
		"plan stays":          {full, limitsTestThree, []limitsSetupStep{sonnet, codex, opus}, false, ""},
		"a person picked":     {full, limitsTestThree, []limitsSetupStep{picked, codex}, false, ""},
		"an agent picked":     {full, limitsTestThree, []limitsSetupStep{picked, codex}, true, "only a person can allow"},
		"the coordinator too": {strings.Replace(limitsTestClaudeHeadless, "acceptEdits", "plan", 1), limitsTestThree[:strings.Index(limitsTestThree, "  - id: codex\n")], []limitsSetupStep{opus}, false, ""},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-cedar", agent: tt.agent, own: tt.own, control: limitsOn()})
		s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: tt.steps}, "claude", "codex")
		if tt.agentAsks {
			s.within = w.stateDir("example-cedar")
		}
		if c := limitsMustReview(t, s).preview().Loops[0]; (c.Change == limitsRefused) != (tt.want != "") || !strings.Contains(c.Text, tt.want) {
			t.Errorf("%s: %s %q", name, c.Change, c.Text)
		}
	}
}

func TestLimitsSetupAnAgentCannotPickMoreThanTheListAllowed(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.permission = limitsPermissionFull
	w.add(t, limitsTestLoop{name: "example-one", own: limitsTestOwn, control: limitsOn()})
	s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: []limitsSetupStep{{Provider: "codex", Model: "gpt-6.3-astra", Permission: limitsPermissionFull}}}, "codex")
	s.within = w.stateDir("example-one")
	if c := limitsMustReview(t, s).preview().Loops[0]; c.Change != limitsRefused || !strings.Contains(c.Text, "only a person can allow") {
		t.Fatalf("%s %q", c.Change, c.Text)
	}
}

func TestLimitsSetupTheDefaultNeverGivesMoreThanTheCoordinatorHas(t *testing.T) {
	full := strings.Replace(limitsTestDefault, "permission_mode: accept-edits", "permission_mode: full", 1)
	for name, tt := range map[string]struct{ own, now, want string }{
		"no list":                {"", limitsPermissionEdit, "Step 2 of the default list has more permission than the coordinator has now: full. Give it these steps as a list of its own, and choose the permission there."},
		"only same-conversation": {strings.ReplaceAll(limitsTestOwnSame, "example_moved", "example_one"), limitsPermissionAuto, "more permission than the coordinator has now: full"},
		"a list with full":       {limitsTestOwnWith("full", "full"), limitsPermissionEdit, "more permission than the coordinator has now: full"},
		"as much":                {"", limitsPermissionFull, ""},
	} {
		w := newLimitsTestWorld(t, full)
		w.permission = tt.now
		w.add(t, limitsTestLoop{name: "example-one", own: tt.own, control: limitsOn()})
		if c := limitsMustReview(t, w.setup(limitsSetupRequest{UseDefault: true, Loops: []string{w.key("example-one")}}, "codex")).preview().Loops[0]; (c.Change == limitsRefused) != (tt.want != "") || !strings.Contains(c.Text, tt.want) {
			t.Errorf("%s: %s %q", name, c.Change, c.Text)
		}
	}
}

func TestLimitsSetupTheSameStepKeepsItsPermissionEitherWay(t *testing.T) {
	step := limitsSetupStep{Provider: "codex", Model: "gpt-5.3-codex", Effort: "high"}
	for name, req := range map[string]limitsSetupRequest{
		"a whole list": {Steps: []limitsSetupStep{step}},
		"one change":   {Change: &limitsSetupChange{Op: limitsAddLast, Steps: []limitsSetupStep{step}}},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.permission = limitsPermissionEdit
		w.add(t, limitsTestLoop{name: "example-one", own: limitsTestOwnWith("full", "auto"), control: limitsOn()})
		req.Loops = []string{w.key("example-one")}
		r := limitsMustReview(t, w.setup(req, "codex"))
		if p := r.preview(); !slices.ContainsFunc(p.Allows, func(a limitsAllow) bool { return a.Title == "Full permission for example-one:" }) {
			t.Errorf("%s: allows = %+v", name, p.Allows)
		}
		limitsTestSaved(t, r)
		if x := w.reload(t, "example-one").FallbackSet.Candidates[0]; x.BB.NewThreadPermission() != limitsPermissionFull || x.BB.SuccessorPermission() != limitsPermissionAuto || x.Agent.Effort() != "high" {
			t.Errorf("%s: %+v", name, x.BB)
		}
	}
}

func TestLimitsReviewSaysAStepRunsWithTheCoordinatorsPermission(t *testing.T) {
	const says = "Step 1 runs with the coordinator's own permission, full."
	haiku := limitsSetupStep{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low"}
	for own, want := range map[string]bool{limitsTestOwn: true, limitsTestOwnWith("full", "full"): false, strings.ReplaceAll(limitsTestOwnSame, "example_moved", "example_one"): false} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.permission = limitsPermissionFull
		w.add(t, limitsTestLoop{name: "example-one", own: own, control: limitsOn()})
		if c := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: []limitsSetupStep{haiku}}, "claude")).preview().Loops[0]; strings.Contains(c.Text, says) != want {
			t.Errorf("want %t: %q", want, c.Text)
		}
	}
}

func TestLimitsReviewShowsAnEffortOfAHeadlessCodexStep(t *testing.T) {
	step := []limitsSetupStep{{Provider: "codex", Model: "gpt-5.0-codex", Effort: "high"}}
	for name, tt := range map[string]struct {
		agent, set string
		req        limitsSetupRequest
	}{
		"none before":     {limitsTestCodexHeadless, "sandbox: workspace-write", limitsSetupRequest{Steps: step}},
		"another before":  {limitsTestCodexHeadless, "sandbox: workspace-write, extra_args: [-c, model_reasoning_effort=low]", limitsSetupRequest{Steps: step}},
		"one change":      {limitsTestCodexHeadless, "sandbox: workspace-write", limitsSetupRequest{Change: &limitsSetupChange{Op: limitsAddLast, Steps: step}}},
		"other arguments": {limitsTestCodexHeadless, "sandbox: workspace-write, extra_args: [--search]", limitsSetupRequest{Steps: step}},
		"another program": {limitsTestClaudeHeadless, "sandbox: workspace-write", limitsSetupRequest{Steps: step}},
		"no sandbox":      {limitsTestCodexHeadless, "account: \"\"", limitsSetupRequest{Steps: step}},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-cedar", agent: tt.agent, own: strings.Replace(limitsTestCodexSteps(tt.set), ", account: \"\"", "", 1), control: limitsOn()})
		tt.req.Loops = []string{w.key("example-cedar")}
		c := limitsMustReview(t, w.setup(tt.req, "claude", "codex")).preview().Loops[0]
		if c.Change != limitsChanged || c.Before == c.After || !strings.HasSuffix(c.After, " high") {
			t.Errorf("%s: %s, before %q, after %q, changes %q, text %q", name, c.Change, c.Before, c.After, c.Changes, c.Text)
		}
	}
}

func TestLimitsReviewSaysWhatAHeadlessStepReaches(t *testing.T) {
	const command = "looptender limits set"
	open := "sandbox: workspace-write, network_access: true, writable_roots: [/example/notes, /example/briefs]"
	for name, tt := range map[string]struct{ agent, own, want string }{
		"kept as it was":        {limitsTestCodexHeadless, limitsTestCodexSteps(open), "Step 1 has network access and 2 extra folders. Change that with looptender limits set."},
		"the coordinator's own": {limitsTestCodexWith(limitsTestOpen), "", "Step 1 has network access and 2 extra folders. Change that with looptender limits set."},
		"only a folder":         {limitsTestCodexHeadless, limitsTestCodexSteps("sandbox: workspace-write, writable_roots: [/example/notes]"), "Step 1 has 1 extra folder. Change that with looptender limits set."},
		"less than it":          {limitsTestCodexWith(limitsTestOpen), limitsTestCodexSteps("sandbox: workspace-write"), "Change network access and extra folders of step 1 with looptender limits set."},
		"beside Claude Code":    {limitsTestClaudeHeadless, limitsTestCodexSteps("sandbox: workspace-write, network_access: true"), "Step 1 has network access. Change that with looptender limits set."},
		"neither":               {limitsTestCodexHeadless, limitsTestCodexSteps("sandbox: workspace-write"), ""},
		"full permission":       {limitsTestCodexHeadless, limitsTestCodexSteps("sandbox: danger-full-access"), ""},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-cedar", agent: tt.agent, own: tt.own, control: limitsOn()})
		steps := []limitsSetupStep{{Provider: "codex", Model: "gpt-5.0-codex"}, {Provider: "codex", Model: "gpt-6.3-astra", Off: true}}
		if name == "less than it" || name == "beside Claude Code" {
			steps[0].Model = "gpt-5.1-codex"
		}
		c := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: steps[:1]}, "claude", "codex")).preview().Loops[0]
		if c.Change == limitsRefused || strings.Count(c.Text, command) != min(len(tt.want), 1) || !strings.Contains(c.Text, tt.want) {
			t.Errorf("%s: %s %q", name, c.Change, c.Text)
		}
		if name != "the coordinator's own" {
			continue
		}
		c = limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: steps}, "codex")).preview().Loops[0]
		if !strings.Contains(c.Text, "Step 2 has network access and 2 extra folders.") {
			t.Errorf("a step that is off: %q", c.Text)
		}
	}
	w := newLimitsTestWorld(t, "version: 1\nroutes:\n  - {id: codex-new, provider: codex, model: gpt-5.1-codex, group: codex-a, enter: headless}\n")
	w.add(t, limitsTestLoop{name: "example-follows", agent: limitsTestCodexWith(limitsTestOpen), routes: "  routes: standard\n", control: limitsOn()})
	d := limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Steps: []limitsSetupStep{{Provider: "codex", Model: "gpt-5.1-codex", Effort: "high"}}}, "codex")).preview().Default
	if len(d.Loops) != 1 || !strings.Contains(d.Loops[0].Text, "Step 1 has network access and 2 extra folders. Change that with looptender limits set.") {
		t.Fatalf("a follower of the default list = %+v", d.Loops[0])
	}
}

func TestLimitsSetupSavesTheEffortOfAHeadlessClaudeStep(t *testing.T) {
	for name, tt := range map[string]struct{ agent, kind string }{
		"headless Claude Code": {limitsTestClaudeHeadless, ""},
		"headless Codex":       {limitsTestCodexHeadless, ""},
		"BB":                   {"", limitsKindHeadless},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.permission = limitsPermissionEdit
		w.add(t, limitsTestLoop{name: "example-cedar", agent: tt.agent, control: limitsOn(), extra: map[bool]string{true: "  progress:\n    repositories: [" + w.project + "]\n"}[tt.agent == ""]})
		r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low", Kind: tt.kind}}}, "claude", "codex"))
		if p := r.preview(); p.Loops[0].After != "Haiku 5.5 low" || p.Steps[0].Effort != "low" {
			t.Errorf("%s: after %q, row %+v, text %q", name, p.Loops[0].After, p.Steps, p.Loops[0].Text)
			continue
		}
		limitsTestSaved(t, r)
		if x := w.reload(t, "example-cedar").FallbackSet.Candidates[0]; x.Claude == nil || x.Claude.Effort != "low" {
			t.Errorf("%s: saved %+v", name, x.Claude)
		}
	}
}

func TestLimitsSetupAsksWhenAStepWithFewerToolsLeaves(t *testing.T) {
	const why = "a step that leaves the list may not use every tool, so choose a permission for this step"
	full := strings.Replace(limitsTestClaudeHeadless, "acceptEdits", "bypassPermissions", 1)
	sonnet := func(args string) string {
		list := limitsTestHeadlessSteps[:strings.Index(limitsTestHeadlessSteps, "  - id: codex-headless")]
		return strings.Replace(list, "permission_mode: acceptEdits", "permission_mode: bypassPermissions, extra_args: ["+args+"]", 1)
	}
	haiku := limitsSetupStep{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low"}
	kept := limitsSetupStep{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "high"}
	picked := haiku
	picked.Permission = limitsPermissionFull
	for name, tt := range map[string]struct {
		own, list string
		steps     []limitsSetupStep
		agent     bool
		want      string
	}{
		"a ban":                  {"", "--disallowedTools, Bash, WebFetch", []limitsSetupStep{haiku}, false, why},
		"the other spelling":     {"", "\"--disallowed-tools=Bash\"", []limitsSetupStep{haiku}, false, why},
		"only some tools":        {"", "--tools, Read", []limitsSetupStep{haiku}, false, why},
		"some tools, joined":     {"", "\"--tools=Read,Grep\"", []limitsSetupStep{haiku}, false, why},
		"an agent":               {"", "--disallowedTools, Bash", []limitsSetupStep{haiku}, true, why},
		"an agent that picks":    {"", "--disallowedTools, Bash", []limitsSetupStep{picked}, true, "only a person can allow"},
		"a person picks":         {"", "--disallowedTools, Bash", []limitsSetupStep{picked}, false, ""},
		"the step stays":         {"", "--disallowedTools, Bash", []limitsSetupStep{kept, haiku}, false, ""},
		"the coordinator has it": {"[--disallowedTools, \"WebFetch,Bash\"]", "--disallowedTools, Bash, WebFetch", []limitsSetupStep{haiku}, false, ""},
		"it has part of it":      {"[--disallowedTools, Bash]", "--disallowedTools, Bash, WebFetch", []limitsSetupStep{haiku}, false, why},
		"it has fewer tools":     {"[--tools, Read]", "\"--tools=Read,Grep\"", []limitsSetupStep{haiku}, false, ""},
		"it has more tools":      {"[--tools, \"Read,Bash\"]", "--tools, Read", []limitsSetupStep{haiku}, false, why},
	} {
		agent := full
		if tt.own != "" {
			agent += "    extra_args: " + tt.own + "\n"
		}
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-cedar", agent: agent, own: sonnet(tt.list), control: limitsOn()})
		s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: tt.steps}, "claude", "codex")
		if tt.agent {
			s.within = w.stateDir("example-cedar")
		}
		if c := limitsMustReview(t, s).preview().Loops[0]; (c.Change == limitsRefused) != (tt.want != "") || !strings.Contains(c.Text, tt.want) {
			t.Errorf("%s: %s %q", name, c.Change, c.Text)
		}
	}
	w := newLimitsTestWorld(t, "version: 1\nroutes:\n  - {id: haiku-low, provider: claude-code, model: claude-haiku-5-5, effort: low, group: claude-haiku, enter: headless}\n")
	w.add(t, limitsTestLoop{name: "example-cedar", agent: full, own: sonnet("--disallowedTools, Bash"), control: limitsOn()})
	if c := limitsMustReview(t, w.setup(limitsSetupRequest{UseDefault: true, Loops: []string{w.key("example-cedar")}}, "claude", "codex")).preview().Loops[0]; c.Change != limitsRefused || !strings.Contains(c.Text, "may use tools that its own list did not allow") {
		t.Errorf("default list: %s %q", c.Change, c.Text)
	}
}
