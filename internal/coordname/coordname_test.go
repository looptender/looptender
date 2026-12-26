package coordname

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"
)

type fixture struct {
	Projects []struct {
		Facts   Facts  `json:"facts"`
		Project string `json:"project"`
		Source  string `json:"source"`
	} `json:"projects"`
	Coordinators []struct {
		Facts    Facts       `json:"facts"`
		Provider string      `json:"provider"`
		Loops    []KnownLoop `json:"loops"`
		Name     string      `json:"name"`
		ID       string      `json:"id"`
	} `json:"coordinators"`
	Successors []struct {
		Predecessor struct {
			Loop        string `json:"loop"`
			DisplayName string `json:"displayName"`
		} `json:"predecessor"`
		Provider string                  `json:"provider"`
		Loops    []struct{ Loop string } `json:"loops"`
		Name     *string                 `json:"name"`
		ID       *string                 `json:"id"`
	} `json:"successors"`
	Issues []struct {
		Typed     string   `json:"typed"`
		Kinds     []string `json:"kinds"`
		Taken     []int    `json:"taken"`
		BBProject string   `json:"bbProject"`
		Provider  string   `json:"provider"`
	} `json:"issues"`
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "integrations", "bb-plugin-keepgoing", "coordinator-names.fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Projects) == 0 || len(f.Coordinators) == 0 || len(f.Successors) == 0 || len(f.Issues) == 0 {
		t.Fatal("shared fixture is missing a table")
	}
	return f
}

func TestProjectMatchesSharedFixture(t *testing.T) {
	for _, row := range loadFixture(t).Projects {
		got := ProposedProject(row.Facts)
		if got.Project != row.Project || string(got.Source) != row.Source {
			t.Errorf("%+v: got %q %q, want %q %q", row.Facts, got.Project, got.Source, row.Project, row.Source)
		}
	}
}

func TestCoordinatorMatchesSharedFixture(t *testing.T) {
	for _, row := range loadFixture(t).Coordinators {
		got := Propose(row.Facts, ProviderName(row.Provider, ""), row.Loops, "ab12", "")
		if got.Name != row.Name || got.ID != row.ID {
			t.Errorf("%+v %s: got %q %q, want %q %q", row.Facts, row.Provider, got.Name, got.ID, row.Name, row.ID)
		}
	}
}

func TestSuccessorMatchesSharedFixture(t *testing.T) {
	for _, row := range loadFixture(t).Successors {
		var loops []string
		for _, l := range row.Loops {
			loops = append(loops, l.Loop)
		}
		name, id, ok := Successor(row.Predecessor.Loop, row.Predecessor.DisplayName, row.Provider, loops)
		if row.Name == nil {
			if ok {
				t.Errorf("%s: want no successor, got %q %q", row.Predecessor.Loop, name, id)
			}
			continue
		}
		if !ok || name != *row.Name || id != *row.ID {
			t.Errorf("%s: got %q %q %v, want %q %q", row.Predecessor.Loop, name, id, ok, *row.Name, *row.ID)
		}
	}
}

func TestIssuesMatchSharedFixture(t *testing.T) {
	for _, row := range loadFixture(t).Issues {
		bbProject, provider := row.BBProject, row.Provider
		if bbProject == "" {
			bbProject = "example-notes"
		}
		if provider == "" {
			provider = "Codex"
		}
		project := ProposedProject(Facts{BBProject: bbProject})
		taken := map[int]bool{}
		for _, n := range row.Taken {
			taken[n] = true
		}
		var kinds []string
		for _, i := range Issues(row.Typed, project, provider, taken) {
			kinds = append(kinds, string(i.Kind))
		}
		sort.Strings(kinds)
		want := append([]string(nil), row.Kinds...)
		sort.Strings(want)
		if strings.Join(kinds, ",") != strings.Join(want, ",") {
			t.Errorf("%q: got %v, want %v", row.Typed, kinds, want)
		}
	}
}

func TestLongNamesKeepRoleAndProvider(t *testing.T) {
	name := Name(strings.Repeat("A", 120), "Claude Code", 2)
	if utf8.RuneCountInString(name) > MaxNameChars || !strings.HasSuffix(name, " · Coordinator 2 (Claude Code)") {
		t.Fatalf("long name: %q", name)
	}
	got := Propose(Facts{BBProject: strings.Repeat("x", 90)}, "Codex", nil, "ab12", "")
	if len(got.ID) > MaxIDChars || !strings.HasSuffix(got.ID, "-coordinator") {
		t.Fatalf("long id: %q", got.ID)
	}
	if p, ok := Parse(got.Name); !ok || p.Provider != "Codex" {
		t.Fatalf("parse long name: %+v %v", p, ok)
	}
	wide := Name(strings.Repeat("A", 120), strings.Repeat("P", 80), 999)
	if p, ok := Parse(wide); utf8.RuneCountInString(wide) > MaxNameChars || !ok || p.Number != 999 {
		t.Fatalf("long provider: %q", wide)
	}
}

func TestProposalAlwaysFits(t *testing.T) {
	for _, bbProject := range []string{"Harbor - Docs", "A | B", "Example · Notes", strings.Repeat("A", 120), "tideTables"} {
		for _, provider := range []string{"Codex", "Example Agent With A Remarkably Long Provider Label"} {
			project := ProposedProject(Facts{BBProject: bbProject})
			name := Name(project.Project, provider, 1)
			if got := Issues(name, project, provider, nil); len(got) != 0 {
				t.Errorf("%q: %v", name, got)
			}
			if !strings.Contains(name, "…") && ProjectPart(name) != project.Project {
				t.Errorf("project part of %q: %q", name, ProjectPart(name))
			}
		}
	}
	if got := ProjectPart("Example Nots - Coordinator"); got != "Example Nots" {
		t.Errorf("project part: %q", got)
	}
}

func TestCleanAndRandom(t *testing.T) {
	if got := Clean("  Example‮ Notes\n\t· Coordinator "); got != "Example Notes · Coordinator" {
		t.Fatalf("clean: %q", got)
	}
	r := Random4()
	if len(r) != 4 || strings.Trim(r, "abcdefghijklmnopqrstuvwxyz0123456789") != "" {
		t.Fatalf("random4: %q", r)
	}
}

var providerOrModelWord = regexp.MustCompile(`(^|-)(claude|codex|antigravity|cursor|grok|gemini|gpt|opus|sonnet|haiku|neon|zed)(-|$)`)

func TestNewIDsHoldProjectAndRoleOnly(t *testing.T) {
	facts := Facts{BBProject: "example-notes"}
	providers := []string{"claude-code", "codex", "acp-antigravity", "cursor", "acp-zed"}
	for _, provider := range providers {
		shown := ProviderName(provider, "")
		first := Propose(facts, shown, nil, "ab12", "")
		if first.ID != "example-notes-coordinator" {
			t.Errorf("%s: first ID %q", provider, first.ID)
		}
		taken := []KnownLoop{{Loop: first.ID, DisplayName: first.Name, SameProject: true, Live: true}}
		second := Propose(facts, shown, taken, "ab12", "")
		if second.ID != "example-notes-coordinator-2" {
			t.Errorf("%s: second ID %q", provider, second.ID)
		}
		retired := []KnownLoop{{Loop: first.ID, DisplayName: first.Name, SameProject: true}}
		again := Propose(facts, shown, retired, "ab12", "")
		if again.ID != "example-notes-coordinator-r2" {
			t.Errorf("%s: ID after a retired loop %q", provider, again.ID)
		}
		for _, id := range []string{first.ID, second.ID, again.ID} {
			if providerOrModelWord.MatchString(id) {
				t.Errorf("%s: ID %q names a provider or model", provider, id)
			}
		}
	}
	for _, row := range loadFixture(t).Coordinators {
		if providerOrModelWord.MatchString(row.ID) {
			t.Errorf("fixture ID %q names a provider or model", row.ID)
		}
	}
	if got := Propose(Facts{BBProject: "codex-tools"}, "Codex", nil, "ab12", "").ID; got != "codex-tools-coordinator" {
		t.Errorf("a provider word in the project's own name: %q", got)
	}
}

func TestASuccessorLeavesTheOldProviderOutOfItsID(t *testing.T) {
	for _, tc := range []struct {
		loop, shown, provider string
		loops                 []string
		name, id              string
	}{
		{"example-coordinator-antigravity-2", "Example · Coordinator (Antigravity)", "Claude Code", nil, "Example · Coordinator (Claude Code)", "example-coordinator"},
		{"example-coordinator-antigravity-2", "Example · Coordinator (Antigravity)", "Claude Code", []string{"example-coordinator"}, "Example · Coordinator (Claude Code)", "example-coordinator-r2"},
		{"example-notes-claude", "Example Notes · Coordinator 2 (Claude Code)", "Codex", nil, "Example Notes · Coordinator 2 (Codex)", "example-notes-coordinator-2"},
		{"example-notes-coordinator", "Example Notes · Coordinator (Codex)", "Antigravity", nil, "Example Notes · Coordinator (Antigravity)", "example-notes-coordinator-r2"},
	} {
		name, id, ok := Successor(tc.loop, tc.shown, tc.provider, tc.loops)
		if !ok || name != tc.name || id != tc.id {
			t.Errorf("%s: got %q %q %v, want %q %q", tc.loop, name, id, ok, tc.name, tc.id)
		}
		if providerOrModelWord.MatchString(id) {
			t.Errorf("%s: successor ID %q names a provider or model", tc.loop, id)
		}
	}
}
