package scenario

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/schedule"
	"github.com/looptender/looptender/internal/testkill"
)

const schedulesFile = "schedules.json"

type scheduleWorld struct {
	*World
	store schedule.Store
}

func newScheduleWorld(t *testing.T) *scheduleWorld {
	t.Helper()
	w := &scheduleWorld{World: NewWorld(t, scenarioStart)}
	w.store = schedule.Store{Dir: filepath.Join(w.Root, "schedules")}
	routes := filepath.Join(w.Root, "routes.yaml")
	if err := os.WriteFile(routes, []byte("version: 1\nroutes:\n  - {id: example-route, provider: claude-code, model: example-model, group: example-a, enter: headless}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.replaceEnv(schedule.DirEnv, w.store.Dir)
	w.replaceEnv("LOOPTENDER_ROUTES_FILE", routes)
	return w
}

func (w *scheduleWorld) add(name string) (id, revision string) {
	w.t.Helper()
	prompt := filepath.Join(w.Root, name+".md")
	if err := os.WriteFile(prompt, []byte("Fictional scheduled job "+name+".\n"), 0o600); err != nil {
		w.t.Fatal(err)
	}
	r := w.Must("schedule", "add", "--name", name, "--route", "example-route", "--prompt-file", prompt, "--workdir", w.Project,
		"--every", "24h", "--json")
	var added struct {
		Schedule schedule.Schedule `json:"schedule"`
	}
	if err := json.Unmarshal([]byte(r.Stdout), &added); err != nil {
		w.t.Fatalf("schedule add: %v\n%s", err, r.Stdout)
	}
	id, revision = added.Schedule.ID, added.Schedule.Revision
	w.Must("schedule", "enable", id, "--revision", revision)
	return id, revision
}

func (w *scheduleWorld) jobTurns(name string) int {
	w.t.Helper()
	var sends []Send
	readLines(w.t, filepath.Join(w.world, "sends.jsonl"), &sends)
	n := 0
	for _, m := range sends {
		if strings.Contains(m.Message, "Fictional scheduled job "+name+".") {
			n++
		}
	}
	return n
}

func (w *scheduleWorld) states(id string) string {
	w.t.Helper()
	f, err := w.store.Load()
	if err != nil {
		w.t.Fatal(err)
	}
	var out []string
	for _, o := range f.History(id) {
		out = append(out, o.State)
	}
	return strings.Join(out, " ")
}

func (w *scheduleWorld) pass() Result {
	w.t.Helper()
	w.standinsEnd()
	var r Result
	w.waitFor("the end of the killed run's process", func() bool {
		r = w.Must("schedule", "tick")
		return !strings.Contains(r.Stdout, "may still be running")
	})
	w.standinsEnd()
	return r
}

func (w *scheduleWorld) killedRun(name string) (id string) {
	w.t.Helper()
	id, revision := w.add(name)
	w.Must("schedule", "run-now", id, "--revision", revision, "--key", "first")
	if err := os.WriteFile(filepath.Join(w.world, "kill.turn"), nil, 0o600); err != nil {
		w.t.Fatal(err)
	}
	if r := w.Run("schedule", "tick"); r.Code != testkill.Code {
		w.t.Fatalf("SETUP FAILURE: the executor was not killed: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	w.standinsEnd()
	if n := w.jobTurns(name); n != 1 {
		w.t.Fatalf("SETUP FAILURE: %s ran %d turns before the kill", name, n)
	}
	return id
}

func TestFaultKilledScheduleRun(t *testing.T) {
	t.Parallel()
	w := newScheduleWorld(t)
	id := w.killedRun("held")
	if out := w.pass().Stdout + w.Must("schedule", "history", id).Stdout; !strings.Contains(out, id+"@manual-first  unknown (executor_gone)") {
		t.Errorf("the interrupted run is not unknown:\n%s", out)
	}
	for i := 0; i < 2; i++ {
		w.pass()
	}
	if got := w.states(id); got != "unknown" || w.jobTurns("held") != 1 {
		t.Errorf("after three passes the run is %q and ran %d turns", got, w.jobTurns("held"))
	}
	if r := w.Must("schedule", "list"); !strings.Contains(r.Stdout, "needs: looptender schedule reconcile "+id) {
		t.Errorf("schedule list does not show the hold:\n%s", r.Stdout)
	}
}

func TestFaultDamagedSchedules(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"empty", "truncated", "garbage"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			w := newScheduleWorld(t)
			held := w.killedRun("held")
			w.pass()
			due, revision := w.add("due")
			w.Must("schedule", "run-now", due, "--revision", revision, "--key", "first")

			good, err := os.ReadFile(w.store.Path())
			if err != nil {
				t.Fatal(err)
			}
			damaged := recordDamage[how](good)
			if err := os.WriteFile(w.store.Path(), damaged, 0o600); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{
				{"tick"}, {"tick"}, {"list"}, {"show", held}, {"history", held}, {"disable", due},
				{"enable", due, "--revision", revision},
				{"run-now", due, "--revision", revision, "--key", "second"},
				{"reconcile", held, "--occurrence", held + "@manual-first", "--outcome", "abandoned"},
			} {
				r := w.Run(append([]string{"schedule"}, args...)...)
				if r.Code != 1 || r.Stdout != "" || !strings.Contains(r.Stderr, schedulesFile) {
					t.Errorf("schedule %s: exit %d, stdout %q, stderr %q", args[0], r.Code, r.Stdout, r.Stderr)
				}
				now, err := os.ReadFile(w.store.Path())
				if err != nil || !bytes.Equal(now, damaged) {
					t.Errorf("schedule %s changed the damaged record: %v", args[0], err)
				}
			}
			if w.jobTurns("held") != 1 || w.jobTurns("due") != 0 {
				t.Errorf("with the record damaged, held ran %d turns and due %d", w.jobTurns("held"), w.jobTurns("due"))
			}

			if err := os.WriteFile(w.store.Path(), good, 0o600); err != nil {
				t.Fatal(err)
			}
			w.pass()
			w.pass()
			got := fmt.Sprintf("held %s after %d, due %s after %d", w.states(held), w.jobTurns("held"), w.states(due), w.jobTurns("due"))
			if got != "held unknown after 1, due succeeded after 1" {
				t.Errorf("the restored record: %s", got)
			}
		})
	}
}
