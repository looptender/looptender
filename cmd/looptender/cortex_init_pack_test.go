package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/cortexpack"
)

func packOfferFixture(t *testing.T, agents string, tty bool, answers string) (root, file string) {
	t.Helper()
	root, file = packFixture(t, agents)
	packAnswers(t, tty, answers)
	was := cortexPackOfferTTY
	cortexPackOfferTTY = func(io.Writer) bool { return tty }
	t.Cleanup(func() { cortexPackOfferTTY = was })
	for _, n := range cortexAgentMarker {
		t.Setenv(n, "")
		os.Unsetenv(n)
	}
	return root, file
}

func runPackInit(t *testing.T, ctx context.Context, root string, args ...string) (string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := cortexCommand(env{ctx: ctx, stdout: &out, stderr: &errs}, append([]string{"init", "--project", root}, args...))
	if code != exitOK {
		t.Fatalf("cortex init: %d %s %s", code, out.String(), errs.String())
	}
	proj, err := resolveCortexProject(root, true, "", false)
	if err != nil || !proj.Registered {
		t.Fatalf("the project is not registered: %v", err)
	}
	if info, err := os.Stat(proj.MemoryDir); err != nil || !info.IsDir() {
		t.Fatalf("no memory folder: %v", err)
	}
	return out.String(), errs.String()
}

func TestCortexInitWithoutAPersonNamesTheCommandOnly(t *testing.T) {
	const yes = "y\ny\ny\ny\ny\ny\n"
	for name, c := range map[string]struct {
		tty    bool
		marker string
		args   []string
	}{
		"no terminal":           {},
		"json in a terminal":    {tty: true, args: []string{"--json"}},
		"BB thread":             {tty: true, marker: cortexAgentMarker[0]},
		"supervised session":    {tty: true, marker: cortexAgentMarker[1]},
		"older session marking": {tty: true, marker: cortexAgentMarker[2]},
	} {
		t.Run(name, func(t *testing.T) {
			root, file := packOfferFixture(t, "# Example\n", c.tty, yes)
			if c.marker != "" {
				t.Setenv(c.marker, "example")
			}
			out, errs := runPackInit(t, context.Background(), root, c.args...)
			where := out
			if len(c.args) > 0 {
				where = errs
				var rep cortexInitReport
				if err := json.Unmarshal([]byte(out), &rep); err != nil || rep.Outcome != "initialized" {
					t.Fatalf("stdout is not the report alone: %v %s", err, out)
				}
			}
			if strings.Count(where, cortexPackOfferLine+"\n") != 1 || strings.Contains(out+errs, "[y/N]") {
				t.Fatalf("%s %s", out, errs)
			}
			packWant(t, file, "# Example\n")
		})
	}
}

func TestCortexInitNoPackSkipsTheOffer(t *testing.T) {
	for _, args := range [][]string{{"--no-pack"}, {"--no-pack", "--json"}} {
		root, file := packOfferFixture(t, "", true, "y\ny\ny\ny\ny\ny\n")
		if out, errs := runPackInit(t, context.Background(), root, args...); strings.Contains(out+errs, "starter rules") || strings.Contains(out, "[y/N]") {
			t.Fatalf("%s %s", out, errs)
		}
		packWant(t, file, "")
	}
}

func TestCortexInitSucceedsWhenTheOfferWritesNothing(t *testing.T) {
	for name, c := range map[string]struct{ answers, want string }{
		"every rule declined":     {"n\n\n\n\n\n", "is unchanged"},
		"the write not confirmed": {"\n\n\n\n\n\n", "is unchanged"},
		"input ends":              {"", "is unchanged"},
		"an unclear answer":       {"maybe\n", "did not finish. Cortex memory for project example-project is set up"},
	} {
		t.Run(name, func(t *testing.T) {
			root, file := packOfferFixture(t, "# Example\n", true, c.answers)
			if out, errs := runPackInit(t, context.Background(), root); !strings.Contains(out, "Initialized Cortex memory") || !strings.Contains(out, cortexpack.Digest()) || !strings.Contains(out, c.want) {
				t.Fatalf("%s %s", out, errs)
			}
			packWant(t, file, "# Example\n")
		})
	}
}

func TestCortexInitSucceedsWhenTheOfferIsInterrupted(t *testing.T) {
	root, file := packOfferFixture(t, "", true, "")
	ctx, cancel := context.WithCancel(context.Background())
	waiting, unblock := io.Pipe()
	t.Cleanup(func() { unblock.Close() })
	cortexPackStdin = packInterrupted{cancel, waiting}
	if out, errs := runPackInit(t, ctx, root); !strings.Contains(out, "is unchanged") {
		t.Fatalf("%s %s", out, errs)
	}
	packWant(t, file, "")
}

type packInterrupted struct {
	cancel context.CancelFunc
	from   io.Reader
}

func (r packInterrupted) Read(b []byte) (int, error) {
	r.cancel()
	return r.from.Read(b)
}

func TestCortexInitOutsideAWorkingTreeReportsTheRefusal(t *testing.T) {
	root, file := packOfferFixture(t, "", true, "y\ny\ny\ny\ny\ny\n")
	if err := os.Remove(filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	if out, errs := runPackInit(t, context.Background(), root); !strings.Contains(errs, "not_a_working_tree") || !strings.Contains(out, "did not finish. Cortex memory for project example-project is set up") {
		t.Fatalf("%s %s", out, errs)
	}
	packWant(t, file, "")
}

func TestCortexInitDoesNotOfferAgainOnceTheSectionIsThere(t *testing.T) {
	taken, err := cortexpack.Plan(nil, []string{"docs-upkeep"})
	if err != nil {
		t.Fatal(err)
	}
	section := string(taken.After)
	for name, agents := range map[string]string{
		"as written":    section,
		"edited":        strings.Replace(section, "Every few", "Every ten", 1),
		"other version": strings.Replace(section, "default@1", "default@2", 1),
	} {
		for _, tty := range []bool{true, false} {
			t.Run(name, func(t *testing.T) {
				root, file := packOfferFixture(t, agents, tty, "y\ny\ny\ny\ny\ny\n")
				if out, errs := runPackInit(t, context.Background(), root); strings.Contains(out+errs, "tarter rules") || strings.Contains(out, "[y/N]") {
					t.Fatalf("%s %s", out, errs)
				}
				packWant(t, file, agents)
			})
		}
	}
}
