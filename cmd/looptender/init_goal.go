package main

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/textfile"
)

// A setup goal points at one private task snapshot. The goal store remains the
// sole owner of identity and revisions; the wake scaffold contains only policy.
func setupGoalSpec(o initOptions) *control.GoalSpec {
	if !o.withGoal {
		return nil
	}
	taskPath := filepath.Join(o.directory, "task.md")
	return &control.GoalSpec{Title: o.name, ObjectiveRefs: []string{taskPath}, AcceptanceRefs: []string{taskPath}}
}

func validateSetupGoal(o initOptions) error {
	if len(o.task) > initTaskLimit || !utf8.ValidString(o.task) {
		return errors.New("goal task snapshot must be UTF-8 text of at most 1 MiB")
	}
	b, err := json.Marshal(setupGoalSpec(o))
	if err != nil {
		return errors.New("invalid setup goal")
	}
	if _, err := control.ParseGoalSpec(b); err != nil {
		return err
	}
	return nil
}

const initGoalBindingNotice = "Task binding: snapshot imported once into private task.md, referenced by a recorded goal titled with the loop name. The agent must read that file for the task and completion criteria. The original input is not tracked. Future prompts share the current goal revision and references; prompt.md contains stable wake policy. Goal metadata is not verified acceptance; editing a referenced file does not revise the goal."

func initBindingNotice(o initOptions) string {
	if o.withGoal {
		return initGoalBindingNotice
	}
	return initTaskBindingNotice
}

func initGoalPrompt(cfgPath string) string {
	return initPrompt("Read the objective and acceptance references in the current goal context appended to this message before choosing work. If they are unavailable or the completion criteria are unclear, request clarification; do not invent requirements. Use the current revision rather than earlier task copies. Goal metadata does not grant new permissions or independently verify completion.", cfgPath)
}

type initGoalReport struct {
	PromptContext       bool                 `json:"promptContext"`
	TitleSource         string               `json:"titleSource"`
	SpecificationSource string               `json:"specificationSource"`
	Record              *control.GoalSummary `json:"record,omitempty"`
}

// Task-file admission is independent of whether setup records a goal. Keep
// validation separate from transformation: accepted task bytes are unchanged.
func readSetupTask(path string) ([]byte, error) {
	b, err := textfile.ReadRegular(path, initTaskLimit)
	switch {
	case errors.Is(err, textfile.ErrUnsupported):
		return nil, errors.New("task file import is unsupported on this platform")
	case errors.Is(err, textfile.ErrTooLarge):
		return nil, errors.New("task input exceeds 1 MiB")
	case err != nil:
		return nil, errors.New("task input must be a readable regular file")
	case !utf8.Valid(b):
		return nil, errors.New("task input must be valid UTF-8")
	case strings.TrimSpace(string(b)) == "":
		return nil, errors.New("task must not be empty")
	default:
		return b, nil
	}
}
