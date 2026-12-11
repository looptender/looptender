package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/cortexskills"
)

type cortexSkillProjects []string

func (p *cortexSkillProjects) String() string { return "" }
func (p *cortexSkillProjects) Set(s string) error {
	if len(*p) >= 4 || !validSkillPath(s) {
		return errors.New("invalid_project")
	}
	*p = append(*p, s)
	return nil
}
func validSkillPath(p string) bool {
	return filepath.IsAbs(p) && filepath.Clean(p) == p && len(p) <= cortexskills.MaxPathBytes && len(strings.Split(p, string(filepath.Separator))) <= 64 && !strings.ContainsRune(p, 0)
}

type skillLayout struct {
	code, path    string
	user, project bool
}

var skillLayouts = []skillLayout{
	{"claude", ".claude/skills", true, true},
	{"codex", ".codex/skills", true, true},
	{"gemini", ".gemini/skills", true, true},
	{"antigravity_cli", ".gemini/antigravity-cli/skills", true, true},
	{"agents", ".agents/skills", true, true},
	{"cursor", ".cursor/skills", true, true},
	{"grok", ".grok/skills", true, true},
	{"antigravity", ".gemini/config/skills", true, false},
	{"antigravity_ide_legacy", ".gemini/antigravity/skills", true, false},
	{"copilot", ".copilot/skills", true, false},
	{"opencode", ".config/opencode/skills", true, false},
	{"github", ".github/skills", false, true},
	{"opencode_project", ".opencode/skills", false, true},
	{"agent_legacy", ".agent/skills", false, true},
}

func skillLayoutsFor(scope string) []skillLayout {
	out := []skillLayout{}
	for _, l := range skillLayouts {
		if scope == "user" && l.user || scope == "project" && l.project {
			out = append(out, l)
		}
	}
	return out
}

func cortexSkillsCommand(e env, args []string) int {
	return cortexSkillsCommandHome(e, args, os.UserHomeDir)
}
func cortexSkillsCommandHome(e env, args []string, home func() (string, error)) int {
	return cortexSkillsCommandScan(e, args, home, scanCortexSkills)
}

func cortexSkillsCommandScan(e env, args []string, home func() (string, error), scan func([]cortexskills.Root) ([]cortexskills.Root, []cortexskills.Observation)) int {
	help := "usage: looptender cortex skills inventory [--user=false] [--project /absolute/project ...] [--private] [--json]\nOffline selected-layout observations only; discovery verification and ownership attribution are deferred. No skill bodies are output."
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(e.stdout, help)
		return 0
	}
	if len(args) == 0 || args[0] != "inventory" {
		e.errf("cortex skills: invalid_arguments")
		return exitUsage
	}
	fl := flag.NewFlagSet("skills inventory", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	user := fl.Bool("user", true, "observe the user layouts")
	private := fl.Bool("private", false, "include names and paths")
	asJSON := fl.Bool("json", false, "JSON output")
	var projects cortexSkillProjects
	fl.Var(&projects, "project", "absolute project directory; at most four")
	err := fl.Parse(args[1:])
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(e.stdout, help)
		return 0
	}
	if err != nil || fl.NArg() != 0 || (!*user && len(projects) == 0) {
		e.errf("cortex skills: invalid_arguments")
		return exitUsage
	}
	roots := []cortexskills.Root{}
	add := func(base, scope string) bool {
		for _, l := range skillLayoutsFor(scope) {
			p := filepath.Join(base, filepath.FromSlash(l.path))
			if !validSkillPath(p) {
				return false
			}
			roots = append(roots, cortexskills.Root{Path: p, Scope: scope, Layout: l.code})
		}
		return true
	}
	if *user {
		h, err := home()
		if err != nil || !validSkillPath(h) || !add(h, "user") {
			e.errf("cortex skills: user_root_unknown")
			return 1
		}
	}
	for _, p := range projects {
		if !add(p, "project") {
			e.errf("cortex skills: invalid_arguments")
			return exitUsage
		}
	}
	roots, obs := scan(roots)
	report := cortexskills.Build(roots, obs, *private)
	var output []byte
	if *asJSON {
		output, err = json.MarshalIndent(report, "", "  ")
		output = append(output, '\n')
	} else {
		var b strings.Builder
		fmt.Fprintf(&b, "coverage=%s discovery=not_verified ownership=unknown comparison=skill_md_bytes_only\ncandidate_observations=%d readable_installations=%d unique_files=%d unique_contents=%d\n", report.Coverage, report.CandidateObservations, report.ReadableInstallations, report.UniqueFiles, report.UniqueContents)
		for _, r := range report.Roots {
			fmt.Fprintf(&b, "%s scope=%s layout=%s state=%s coverage=%s entries=%d", r.Alias, r.Scope, r.Layout, r.State, r.Coverage, r.ObservedEntries)
			if *private {
				fmt.Fprintf(&b, " path=%q", r.Path)
			}
			b.WriteByte('\n')
		}
		for _, s := range report.Skills {
			fmt.Fprintf(&b, "%s root=%s state=%s metadata=%s file=%s content=%s", s.Alias, s.Root, s.State, s.Metadata, s.File, s.Content)
			if *private {
				fmt.Fprintf(&b, " directory_id=%q declared_name=%q path=%q link_target=%q", s.DirectoryID, s.DeclaredName, s.Path, s.LinkTarget)
			}
			b.WriteByte('\n')
		}
		for _, g := range report.Groups {
			fmt.Fprintf(&b, "group by=%s comparison=%s members=%s", g.By, g.Comparison, strings.Join(g.Members, ","))
			if *private && g.Value != "" {
				fmt.Fprintf(&b, " value=%q", g.Value)
			}
			b.WriteByte('\n')
		}
		output = []byte(b.String())
	}
	if err != nil {
		e.errf("cortex skills: output_refused")
		return 1
	}
	n, err := e.stdout.Write(output)
	if err != nil || n != len(output) {
		return 1
	}
	if report.Coverage == "incomplete" {
		return 1
	}
	return 0
}
