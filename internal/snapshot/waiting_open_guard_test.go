package snapshot

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	ownOpener      = "the opener that does not wait"
	createsNew     = "makes a new file and refuses one that is there"
	opensFolder    = "opens a folder"
	systemFile     = "reads a file of the operating system"
	programFile    = "reads a program or a file of another program, not a record of a loop"
	addsNonBlock   = "opens without waiting itself"
	personsOwnFile = "a file a person names, which may be a pipe"
)

var waitingOpenAllowed = map[string]string{
	"internal/adapter/runner/boot_linux.go":          systemFile,
	"internal/adapter/runner/claude_check.go":        programFile,
	"internal/adapter/runner/program_lookup.go":      programFile,
	"internal/adapter/runner/turn.go":                systemFile,
	"internal/adapter/sessionpipe/file_unix.go":      addsNonBlock,
	"internal/adapter/sessionpipe/pool.go":           programFile,
	"internal/adapter/sessionpipe/start_linux.go":    systemFile,
	"internal/lock/evidence_darwin.go":               addsNonBlock,
	"internal/lock/evidence_linux.go":                addsNonBlock,
	"internal/lock/inspect_linux.go":                 systemFile,
	"internal/lock/inspect_other.go":                 ownOpener,
	"internal/lock/inspect_unix.go":                  addsNonBlock,
	"internal/nativelane/record.go":                  createsNew,
	"internal/nativelane/request.go":                 opensFolder,
	"internal/nativelane/sign.go":                    createsNew,
	"internal/report/report.go":                      personsOwnFile,
	"internal/report/sessionpipe_pending_publish.go": createsNew,
	"internal/snapshot/create_scope.go":              createsNew,
	"internal/snapshot/open_windows.go":              createsNew,
	"internal/snapshot/regular_other.go":             ownOpener,
	"internal/snapshot/regular_unix.go":              ownOpener,
	"internal/snapshot/regular_windows.go":           ownOpener,
	"internal/state/executing.go":                    programFile,
}

func TestStateFilesAreOpenedWithoutWaiting(t *testing.T) {
	root := filepath.Join("..", "..")
	used := map[string]bool{}
	for _, dir := range []string{"adapter/runner", "adapter/bb", "adapter/sessionpipe", "away", "claim", "control", "daemoninfo", "health", "inbox", "incident", "lock", "loopmsg", "nativelane", "reply", "report", "session", "snapshot", "spendlog", "state", "supervise", "wakehint"} {
		entries, err := os.ReadDir(filepath.Join(root, "internal", dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			name := "internal/" + dir + "/" + entry.Name()
			for _, at := range waitingOpens(t, filepath.Join(root, filepath.FromSlash(name)), nil) {
				if waitingOpenAllowed[name] == "" {
					t.Errorf("%s:%s can wait for a named pipe in place of the file. Use snapshot.Open, ReadFile, OpenRegularFile or WriteRegular, or add the file to waitingOpenAllowed with the reason it is safe.", name, at)
				}
				used[name] = true
			}
		}
	}
	for name := range waitingOpenAllowed {
		if !used[name] {
			t.Errorf("%s no longer opens a file directly; remove it from waitingOpenAllowed", name)
		}
	}
	if got := waitingOpens(t, "example.go", []byte("package example\n\nimport \"os\"\n\nvar _, _ = os.ReadFile(\"state.json\")\n")); len(got) != 1 {
		t.Errorf("the check does not see a direct read: %q", got)
	}
}

func waitingOpens(t *testing.T, path string, source any) []string {
	t.Helper()
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, path, source, 0)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	ast.Inspect(file, func(n ast.Node) bool {
		s, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if from, ok := s.X.(*ast.Ident); ok && from.Name == "os" && slices.Contains([]string{"Open", "OpenFile", "ReadFile", "WriteFile", "Create"}, s.Sel.Name) {
			found = append(found, set.Position(s.Pos()).String()[len(path)+1:]+" os."+s.Sel.Name)
		}
		return true
	})
	return found
}
