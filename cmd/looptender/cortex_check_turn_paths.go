package main

import (
	"errors"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func checkTurnTargetFromConfig(cfgPath string) (checkTurnTarget, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return checkTurnTarget{}, errors.New("the loop configuration cannot be loaded")
	}
	ref, err := control.LoadMemoryDir(cfg.Loop.StateDir)
	if err != nil || ref == nil {
		return checkTurnTarget{}, errors.New("the loop names no memory directory; run looptender memory-dir set")
	}
	target := checkTurnTarget{memoryDir: ref.Path, paths: []string{ref.Path}}
	shared, sharedErr := control.LoadSharedRulesRecord(cfg.Loop.StateDir)
	decisions, decisionsErr := control.LoadDecisionsRecord(cfg.Loop.StateDir)
	feedback, feedbackErr := control.LoadFeedbackRecords(cfg.Loop.StateDir)
	for _, named := range []struct {
		rec *control.DecisionsRecord
		err error
	}{{shared, sharedErr}, {decisions, decisionsErr}, {feedback, feedbackErr}} {
		if named.err == nil && named.rec != nil && named.rec.Path != "" && !pathWithin(ref.Path, named.rec.Path) {
			target.paths = append(target.paths, named.rec.Path)
		}
	}
	return target, nil
}
