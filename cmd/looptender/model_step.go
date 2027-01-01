package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func modelStepCommand(e env, args []string) int {
	fs := flag.NewFlagSet("model-step", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("c", "", configFlagHelp("configuration"))
	models := fs.String("models", "", "comma-separated models the loop's conversation may step down through, strongest first (2 to 6)")
	off := fs.Bool("off", false, "turn step-down off")
	asJSON := fs.Bool("json", false, "print the setting as JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		e.errf("usage: model-step [-c CONFIG] [--models STRONGEST,NEXT[,...] | --off] [--json]")
		return exitUsage
	}
	if *off && *models != "" {
		e.errf("model-step: --off and --models do not go together")
		return exitUsage
	}
	if !configDefault(e, "model-step", fs, path) {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("model-step: configuration cannot be read or validated; run doctor for diagnostics")
		return exitUsage
	}
	dir := cfg.Loop.StateDir
	var setting *state.ModelStepSetting
	if *models != "" {
		setting = &state.ModelStepSetting{SetAt: time.Now().UTC()}
		for _, m := range strings.Split(*models, ",") {
			setting.Models = append(setting.Models, strings.TrimSpace(m))
		}
		if !setting.Valid() {
			e.errf("model-step: --models takes 2 to 6 model names, strongest first, each of its own weekly-limit family (no two opus or two sonnet models)")
			return exitUsage
		}
	}
	if *off || setting != nil {
		caller := os.Getenv("BB_THREAD_ID")
		if err := checkHoldClearer(cfg, caller); err != nil {
			e.errf("model-step refused: %v", err)
			return exitFailed
		}
		if os.MkdirAll(dir, 0o700) != nil {
			e.errf("model-step: the state directory cannot be created")
			return exitFailed
		}
		stayed := ""
		_, err := control.UpdateChecked(dir, func(f *control.File) error {
			if err := archiveOwnerCheck("model-step")(*f); err != nil {
				return err
			}
			if err := state.SaveModelStepSetting(dir, setting); err != nil {
				return err
			}
			if setting == nil {
				if rec, _ := state.LoadModelStep(dir); rec != nil && !rec.Failed {
					stayed = rec.To
					if rec.SetBack != nil {
						stayed = rec.SetBack.On
					}
				}
				if err := state.SaveModelStep(dir, nil); err != nil {
					return err
				}
				if err := state.SaveModelLimit(dir, state.ModelLimit{}); err != nil {
					return err
				}
			}
			return errModelStepNoControlChange
		})
		if err != nil && !errors.Is(err, errModelStepNoControlChange) {
			e.errf("model-step: %v", err)
			return exitFailed
		}
		if stayed != "" {
			e.errf("model-step: the step back is cancelled; the conversation stays on %s", stayed)
		}
		if setting != nil && cfg.Loop.Adapter != "bb" {
			e.errf("model-step: warning: step-down acts only on a BB conversation; this loop's adapter is %s", cfg.Loop.Adapter)
		}
	}
	v := describeModelStep(dir)
	if *asJSON {
		_ = json.NewEncoder(e.stdout).Encode(struct {
			SchemaVersion int            `json:"schemaVersion"`
			ModelStep     *modelStepView `json:"modelStep"`
		}{1, v})
		return exitOK
	}
	if v == nil {
		fmt.Fprintln(e.stdout, "model step-down: off")
		return exitOK
	}
	printModelStep(e.stdout, v)
	return exitOK
}

var errModelStepNoControlChange = errors.New("no control change")

type modelStepView struct {
	Models     []string         `json:"models,omitempty"`
	Unreadable bool             `json:"unreadable,omitempty"`
	InForce    *state.ModelStep `json:"inForce,omitempty"`
	OtherRoute bool             `json:"otherRoute,omitempty"`
}

func describeModelStep(stateDir string) *modelStepView {
	s, err := state.LoadModelStepSetting(stateDir)
	step, _ := state.LoadModelStep(stateDir)
	switch {
	case err != nil:
		return &modelStepView{Unreadable: true, InForce: step, OtherRoute: step != nil && onAnotherRoute(stateDir)}
	case s == nil && step == nil:
		return nil
	}
	v := &modelStepView{InForce: step, OtherRoute: step != nil && onAnotherRoute(stateDir)}
	if s != nil {
		v.Models = s.Models
	}
	return v
}

func onAnotherRoute(stateDir string) bool {
	st, err := state.Load(stateDir)
	return err == nil && st.Target() != state.Primary
}

func printStepOnAnotherRoute(w io.Writer, s *state.ModelStep) {
	reset := s.ResetsAt.Format(time.RFC3339)
	switch {
	case s.Failed:
		fmt.Fprintf(w, "  could not step down from %s to %s (%s): %s; the loop is on another route now\n", s.From, s.To, s.Window, s.Failure)
	case s.SetBack != nil:
		fmt.Fprintf(w, "  the loop is on another route; its first conversation %s: %s, and it could not be set back to %s; that is tried again when the loop returns to it\n", s.SetBack.LeftOn(), s.SetBackError, state.ModelAt(s.SetBack.Model, s.SetBack.Effort))
	default:
		fmt.Fprintf(w, "  the loop is on another route; its first conversation was left on %s instead of %s (%s) and steps back when the loop has returned to it, after %s\n", s.To, s.From, s.Window, reset)
	}
}

func printModelStep(w io.Writer, v *modelStepView) {
	switch {
	case v == nil:
		return
	case v.Unreadable:
		fmt.Fprintf(w, "model step-down: off: %s cannot be read; set it again with model-step\n", state.ModelStepSettingName)
	case len(v.Models) > 0:
		fmt.Fprintf(w, "model step-down: on, through %s, at a limit that leaves the account's other models\n", strings.Join(v.Models, ", "))
	default:
		fmt.Fprintln(w, "model step-down: off")
	}
	if s := v.InForce; s != nil && s.NextFailed && !s.StoodDown {
		fmt.Fprintf(w, "  the next model after %s could not be set; not tried again until %s\n", s.To, s.ResetsAt.Format(time.RFC3339))
	}
	if s := v.InForce; s != nil && s.StoodDown {
		why := "it was no longer on " + s.To + ", or step-down is off"
		if s.StoodDownWhy != "" {
			why = s.StoodDownWhy
		}
		fmt.Fprintf(w, "  not moved back from %s to %s after %s: %s; it stays on the model it is on\n", s.To, s.From, s.ResetsAt.Format(time.RFC3339), why)
	} else if s != nil && v.OtherRoute {
		printStepOnAnotherRoute(w, s)
	} else if s != nil && s.Failed {
		fmt.Fprintf(w, "  could not step down from %s to %s (%s): %s; not tried again until %s\n", s.From, s.To, s.Window, s.Failure, s.ResetsAt.Format(time.RFC3339))
	} else if s != nil && s.SetBack != nil {
		fmt.Fprintf(w, "  %s: %s, and it could not be set back to %s; that is tried again\n", s.SetBack.RunsOn(), s.SetBackError, state.ModelAt(s.SetBack.Model, s.SetBack.Effort))
	} else if s != nil && s.SetBackError != "" {
		fmt.Fprintf(w, "  on %s instead of %s (%s): %s, and the model could not be set back; steps back after %s, between turns, if it is still on %s\n", s.To, s.From, s.Window, s.SetBackError, s.ResetsAt.Format(time.RFC3339), s.To)
	} else if s != nil && s.NoReset {
		fmt.Fprintf(w, "  stepped down from %s to %s (%s); tries %s again after %s, between turns, if it is still on %s\n", s.From, s.To, s.Window, s.From, s.ResetsAt.Format(time.RFC3339), s.To)
	} else if s != nil {
		fmt.Fprintf(w, "  stepped down from %s to %s (%s); steps back after %s, between turns, if it is still on %s\n", s.From, s.To, s.Window, s.ResetsAt.Format(time.RFC3339), s.To)
	}
}
