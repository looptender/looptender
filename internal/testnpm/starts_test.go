package testnpm

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

var startedWithoutQuoting = map[string]struct {
	starts int
	reason string
}{
	"cmd/looptender/accounts_claude_quota.go accountClaudeCodesign": {2, "/usr/bin/codesign, on macOS"},
	"cmd/looptender/adopt_build_other.go adoptCommand":              {1, "a Looptender build; adopting one is refused on Windows"},
	"cmd/looptender/build_freshness.go freshIsServiceProcess":       {1, "/bin/ps"},
	"cmd/looptender/open.go openLaunch":                             {1, "the macOS open command; the agent's program is quoted"},
	"cmd/looptender/panel.go panelEnsure":                           {1, "Looptender itself"},
	"cmd/looptender/panel.go runPanelCommand":                       {1, "a browser; the panel is refused on Windows"},
	"cmd/looptender/panel_browser.go panelLookup":                   {1, "desktop lookups on macOS and Linux"},
	"cmd/looptender/service_launchd.go launchctlRun":                {1, "/bin/launchctl"},
	"cmd/looptender/start.go startBackground":                       {1, "Looptender itself"},
	"cmd/looptender/start_launch.go startLaunched":                  {1, "launchctl or systemd-run"},
	"cmd/looptender/start_launch.go lingerOn":                       {1, "loginctl"},
	"cmd/looptender/start_launch.go removeLaunched":                 {2, "launchctl or systemctl"},
	"cmd/looptender/start_launch.go launchctlPrint":                 {1, "launchctl"},
	"cmd/looptender/start_launch.go launchJobRunning":               {1, "systemctl"},
	"cmd/looptender/start_launch.go launchctlBootout":               {1, "launchctl"},
	"cmd/looptender/studio_loop_open.go confirmStudioLoopOpen":      {1, "the macOS open command; the agent's program is quoted"},
	"cmd/looptender/telegram_service.go telegramServiceRun":         {1, "launchctl or systemctl"},
	"internal/adapter/runner/claude_check.go deviceConnect":         {1, "/usr/bin/sandbox-exec"},
	"internal/adapter/runner/claude_check.go version":               {1, "the device check, which needs the macOS sandbox"},
	"internal/adapter/runner/runner.go wrapperAgrees":               {1, "Looptender itself"},
	"internal/adapter/runner/turn.go wrapperCommand":                {1, "Looptender itself; the turn's program and arguments go in a variable"},
	"internal/cloud/secrets.go RunSecurity":                         {1, "the macOS security command"},
	"internal/netretry/netretry.go shell":                           {2, "cmd.exe or /bin/sh with a line a person wrote"},
	"internal/recordsign/key.go security":                           {1, "the macOS security command"},
	"internal/router/login/claude.go readMacKeychain":               {1, "/usr/bin/security"},
}

func TestEveryOutsideProgramIsQuotedOrListed(t *testing.T) {
	root := filepath.Join("..", "..")
	windows := build.Default
	windows.GOOS, windows.GOARCH, windows.CgoEnabled = "windows", "amd64", false
	used := map[string]bool{}
	starts := 0
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if d.Name() == "testdata" || rel == "internal/scenario" || rel == "internal/gittest" || strings.HasPrefix(rel, "internal/test") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
				return nil
			}
			if match, err := windows.MatchFile(filepath.Dir(path), d.Name()); err != nil || !match {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			for _, decl := range file.Decls {
				started, quoted := countStarts(decl)
				starts += started
				key := rel + " " + declName(decl)
				if listed, ok := startedWithoutQuoting[key]; ok && started > 0 {
					used[key] = true
					quoted += listed.starts
				}
				if started != quoted {
					t.Errorf("%s starts %d outside programs but only %d are quoted or listed: call winbatch.Quote just before the start, or list it with a reason", key, started, quoted)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if starts < 50 {
		t.Errorf("found only %d starts", starts)
	}
	for key := range startedWithoutQuoting {
		if !used[key] {
			t.Errorf("%s is listed but starts nothing", key)
		}
	}
}

func countStarts(decl ast.Decl) (started, quoted int) {
	ast.Inspect(decl, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			switch selector(n.Fun) {
			case "exec.Command", "exec.CommandContext", "os.StartProcess", "syscall.StartProcess":
				started++
			case "winbatch.Quote":
				quoted++
			}
		case *ast.CompositeLit:
			if selector(n.Type) == "exec.Cmd" {
				started++
			}
		}
		return true
	})
	return started, quoted
}

func selector(e ast.Expr) string {
	s, ok := e.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	x, ok := s.X.(*ast.Ident)
	if !ok {
		return ""
	}
	return x.Name + "." + s.Sel.Name
}

func declName(decl ast.Decl) string {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		return d.Name.Name
	case *ast.GenDecl:
		for _, spec := range d.Specs {
			if v, ok := spec.(*ast.ValueSpec); ok {
				return v.Names[0].Name
			}
		}
	}
	return ""
}
