package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/contextimport"
	"github.com/looptender/looptender/internal/control"
)

const (
	initContextImportCurrent = "current"
	initContextImportNone    = "none"
)

func initContextImportProblem(o initOptions, visited map[string]bool) error {
	switch o.contextImport {
	case "", initContextImportNone:
		return nil
	case initContextImportCurrent:
	default:
		return errors.New("--context-import is current or none")
	}
	if o.agent != "bb" {
		return errors.New("--context-import current needs a current conversation: only --agent bb sets up a loop on a conversation that already exists")
	}
	if !cortexImportPerson() {
		return fmt.Errorf("--context-import current refused: %v", contextimport.ErrNotPerson)
	}
	return nil
}

func initAskContextImport(o *initOptions, visited map[string]bool, ask func(label, value string) (string, error), out io.Writer) error {
	if visited["context-import"] || o.agent != "bb" || !cortexImportPerson() {
		return nil
	}
	fmt.Fprint(out, cortexImportQuestion)
	choice, err := ask("Choose 1-2", cortexImportDefaultChoice)
	if err != nil {
		return err
	}
	switch strings.TrimSpace(choice) {
	case "1":
		o.contextImport = initContextImportCurrent
	case "2":
		o.contextImport = initContextImportNone
	default:
		return errors.New("context import choice must be 1 or 2")
	}
	return nil
}

func initRecordContextImport(e env, o initOptions, stateDir string, tell io.Writer) {
	if o.contextImport != initContextImportCurrent {
		return
	}
	if ref, err := control.LoadMemoryDir(stateDir); err != nil || ref == nil {
		e.errf("init: warning: the context import was not requested: this loop has no project memory directory; run looptender cortex init, then looptender cortex import")
		return
	}
	now := cortexImportNow().UTC()
	rec := control.ContextImportRecord{RunID: contextimport.RunID(now), State: control.ContextImportRequested, RequestedAt: now, RequestedBy: "person", Requests: []time.Time{now}}
	if err := control.SaveContextImport(stateDir, rec); err != nil {
		e.errf("init: warning: the context import was not requested: %v; request it with looptender cortex import", err)
		return
	}
	fmt.Fprintln(tell, "Context import requested: the first full wake asks this conversation to write proposed project memory; review it with looptender cortex import review.")
}
