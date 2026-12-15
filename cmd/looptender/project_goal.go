package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/pinneddir"
)

const projectGoalDefault = "Follow your loop's task and the project's working agreement. Within those limits, take the next available item on the project's roadmap in order. Ask the person when the next item needs them or nothing is left to do. Continue any independent work already authorized."
const projectGoalMarker = "goal-adoption.json"

type projectGoalAdoption struct {
	Version       int    `json:"version"`
	Project       string `json:"project"`
	ID            string `json:"id"`
	InitialSource string `json:"initialSource"`
}

type projectGoalView struct {
	Previous  bool               `json:"previous,omitempty"`
	Project   string             `json:"project"`
	Source    string             `json:"source"`
	ID        string             `json:"id,omitempty"`
	Default   string             `json:"default,omitempty"`
	Revisions []projectGoalEntry `json:"revisions"`
}

type projectGoalEntry struct {
	Revision     uint64                       `json:"revision,omitempty"`
	RecordedAt   time.Time                    `json:"recordedAt"`
	Writer       string                       `json:"writer"`
	Surface      string                       `json:"surface"`
	UsingDefault bool                         `json:"usingDefault"`
	ListStarted  bool                         `json:"listStarted"`
	Ready        int                          `json:"ready"`
	Waiting      int                          `json:"waitingPerson"`
	Done         int                          `json:"done"`
	Snapshot     *control.ProjectGoalRevision `json:"snapshot,omitempty"`
}

func projectGoalAgreement(dir, slug string) (control.ProjectGoalRevision, error) {
	var r control.ProjectGoalRevision
	report := agreementShow(dir, slug)
	if report.Status == agreementStatusUnset {
		dig, err := agreementDigestFolder(false)
		if err == nil {
			defer dig.close()
			_, err = dig.read(slug + ".json")
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return r, errors.New("working agreement missing or unavailable")
		}
		return r, nil
	}
	a := report.Agreement
	if report.Status != agreementStatusConfirmed || a == nil || a.Project != slug || a.AnsweredBy != "person" || (a.AnsweredFrom != agreementFromTerminal && a.AnsweredFrom != agreementFromStudio) {
		return r, errors.New("working agreement needs review")
	}
	at, err := time.Parse(time.RFC3339, a.AnsweredAt)
	answers, problem := validAgreementAnswers(agreementAnswers{Preset: a.Preset, Goal: a.Goal, DoneWhen: a.DoneWhen})
	if err != nil || at.IsZero() || problem != nil || answers.Goal != a.Goal || answers.DoneWhen != a.DoneWhen {
		return r, errors.New("invalid working agreement")
	}
	return control.ProjectGoalRevision{RecordedAt: at, Writer: a.AnsweredBy, Surface: a.AnsweredFrom, Goal: a.Goal, DoneWhen: a.DoneWhen}, nil
}

func readProjectGoal(dir, slug string) (*control.ProjectGoal, error) {
	folder, err := pinneddir.Open(dir, false)
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	answer, err := projectGoalAgreement(dir, slug)
	if err != nil {
		return nil, err
	}
	raw, historyErr := folder.ReadFile(control.GoalName, control.GoalRecordLimit)
	marker, markerErr := folder.ReadFile(projectGoalMarker, 4096)
	if errors.Is(historyErr, pinneddir.ErrNotExist) && errors.Is(markerErr, pinneddir.ErrNotExist) {
		g := &control.ProjectGoal{Project: slug}
		if answer.Goal != "" || answer.DoneWhen != "" {
			g.Revisions = []control.ProjectGoalRevision{answer}
		}
		return g, nil
	}
	var adoption projectGoalAdoption
	if historyErr != nil || markerErr != nil {
		return nil, errors.New("project history or adoption record missing or unreadable")
	}
	if !goalRecordJSON(marker, reflect.TypeOf(adoption), true) || json.Unmarshal(marker, &adoption) != nil ||
		adoption.Version != 1 || adoption.Project != slug || (adoption.InitialSource != "agreement" && adoption.InitialSource != "direct") {
		return nil, errors.New("invalid project goal adoption record")
	}
	if !goalRecordJSON(raw, reflect.TypeOf(control.ProjectGoal{}), true) {
		return nil, errors.New("malformed project goal history")
	}
	g, err := control.ParseProjectGoal(raw, slug)
	if err != nil || g.ID != adoption.ID {
		return nil, errors.New("invalid project goal history or binding")
	}
	var original control.ProjectGoalRevision
	if adoption.InitialSource == "agreement" {
		original = g.Revisions[0]
		if original.Goal == "" && original.DoneWhen == "" {
			return nil, errors.New("missing adopted agreement answer")
		}
	}
	if original.Goal != answer.Goal || original.DoneWhen != answer.DoneWhen {
		return nil, errors.New("working agreement and adopted goal conflict")
	}
	return g, nil
}

func describeProjectGoal(g *control.ProjectGoal, private bool) projectGoalView {
	view := projectGoalView{Project: g.Project, Source: "default", ID: g.ID, Revisions: []projectGoalEntry{}}
	for i := range g.Revisions {
		r := &g.Revisions[i]
		entry := projectGoalEntry{
			Revision: r.Revision, RecordedAt: r.RecordedAt,
			Writer: r.Writer, Surface: r.Surface,
			UsingDefault: r.Goal == "", ListStarted: r.Next != nil,
		}
		for _, item := range r.Next {
			switch item.State {
			case "ready":
				entry.Ready++
			case "waiting_person":
				entry.Waiting++
			case "done":
				entry.Done++
			}
		}
		if private {
			entry.Snapshot = r
		}
		view.Revisions = append(view.Revisions, entry)
	}
	switch {
	case len(g.Revisions) == 0 || g.Revisions[len(g.Revisions)-1].Goal == "":
		view.Default = projectGoalDefault
	case g.ID == "":
		view.Source = "agreement"
	default:
		view.Source = "recorded"
	}
	return view
}

func showProjectGoal(e env, project, slug string, asJSON, private, previous bool) int {
	if private && !agreementByPerson() {
		e.errf("goal show: private project history is available only to a person in an ordinary terminal")
		return exitFailed
	}
	p, err := resolveCortexProject(project, project != "", slug, slug != "")
	if err != nil || !p.Registered || p.Registry.Projects[p.RepoPath].MemoryDir != p.MemoryDir {
		e.errf("goal show: select a registered Cortex project by directory or slug")
		return exitUsage
	}
	g, err := readProjectGoal(filepath.Dir(p.MemoryDir), p.Slug)
	if err != nil {
		e.errf("goal show: project goal unavailable: %v", err)
		return exitFailed
	}
	if previous {
		n := len(g.Revisions)
		if n < 2 {
			e.errf("goal show: no previous project revision")
			return exitFailed
		}
		g.Revisions = g.Revisions[n-2 : n-1]
	}
	view := describeProjectGoal(g, private)
	view.Previous = previous
	if asJSON || private {
		b, _ := json.MarshalIndent(view, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
		return exitOK
	}
	heading := "Project goal"
	if previous {
		heading = "Previous revision of project goal"
	}
	fmt.Fprintf(e.stdout, "%s for %s: %s\n", heading, view.Project, view.Source)
	if view.Default != "" {
		label := "Using default · Set a goal"
		if previous {
			label = "This revision used the default"
		}
		fmt.Fprintln(e.stdout, label+"\n"+view.Default)
	}
	if view.ID != "" {
		fmt.Fprintln(e.stdout, "History:", view.ID)
	}
	for _, r := range view.Revisions {
		label := "Agreement"
		if r.Revision != 0 {
			label = fmt.Sprintf("Revision %d", r.Revision)
		}
		list := "list not started"
		if r.ListStarted {
			list = fmt.Sprintf("%d ready, %d waiting on you, %d done", r.Ready, r.Waiting, r.Done)
		}
		fmt.Fprintf(e.stdout, "%s · %s via %s · %s · %s\n", label, r.Writer, r.Surface, r.RecordedAt.Format(time.RFC3339), list)
	}
	return exitOK
}
