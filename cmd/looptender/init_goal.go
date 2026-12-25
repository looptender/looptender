package main

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/textfile"
)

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

const initInlineTaskBindingNotice = "Task binding: snapshot imported once. The agent gets the text from prompt.md in every turn, and private task.md keeps a copy that a recorded goal titled with the loop name refers to. The original input is not tracked; to change the task later, edit it in both files. Goal metadata is not verified acceptance."

func initBindingNotice(o initOptions) string {
	if o.withGoal && o.taskInline {
		return initInlineTaskBindingNotice
	}
	if o.withGoal {
		return initGoalBindingNotice
	}
	return initTaskBindingNotice
}

const initInlineTaskLead = "This is the full task as setup recorded it, revision 1 of the goal in the current goal context appended to this message, so you do not need to open the file that revision refers to. If the goal context shows a later revision, that revision replaces this text: read its references, and ask for access if you cannot."

const initGoalTaskRules = "If the completion criteria are unclear, request clarification; do not invent requirements. Goal metadata does not grant new permissions or independently verify completion."

func initInlineTaskText(task string) string {
	return initInlineTaskLead + "\n\n" + task + "\n\n" + initGoalTaskRules
}

func initGoalPrompt(o initOptions) string {
	cfgPath := filepath.Join(o.directory, config.FileName)
	if o.taskInline {
		return initPrompt(initInlineTaskText(o.task), cfgPath)
	}
	return initPrompt("Read the objective and acceptance references in the current goal context appended to this message before choosing work. If they are unavailable or the completion criteria are unclear, request clarification; do not invent requirements. Use the current revision rather than earlier task copies. Goal metadata does not grant new permissions or independently verify completion.", cfgPath)
}

type initGoalReport struct {
	PromptContext       bool                 `json:"promptContext"`
	TitleSource         string               `json:"titleSource"`
	SpecificationSource string               `json:"specificationSource"`
	Record              *control.GoalSummary `json:"record,omitempty"`
}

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
