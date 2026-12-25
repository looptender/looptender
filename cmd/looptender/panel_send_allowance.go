package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"path/filepath"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

type panelSendAllowanceReview struct {
	entry                     registry.Entry
	edit                      *config.SendAllowanceEdit
	sources, controls, ledger string
	current, proposed, used   int64
}

var errPanelSendAllowance = errors.New("send allowance could not be reviewed or changed; read the loop again")

func (c *panelChanges) sendAllowanceChange(key string, proposed int64, expected *panelSendAllowanceReview) (*panelSendAllowanceReview, error) {
	if c.caller != "" || proposed <= 0 {
		return nil, errPanelSendAllowance
	}
	entry, _, _, ok := panelEntry(c.registry, key)
	if !ok {
		return nil, errPanelSendAllowance
	}
	tick, err := lock.Acquire(entry.StateDir)
	if err != nil {
		return nil, errPanelSendAllowance
	}
	defer tick.Release()
	held, err := lock.AcquireNamed(entry.StateDir, lock.Control)
	if err != nil {
		return nil, errPanelSendAllowance
	}
	defer held.Release()
	cfg, ok := clientConfig(entry)
	if !ok || cfg.CheckSources() != nil {
		return nil, errPanelSendAllowance
	}
	var ctl control.File
	if readTransferRecord(entry.StateDir, control.FileName, &ctl) != nil || control.CheckTransferReady(ctl) != nil || control.CheckOwner(ctl, c.caller, false) != nil {
		return nil, errPanelSendAllowance
	}
	ledgerPath := filepath.Join(entry.StateDir, state.SendsName)
	info, err := snapshot.LstatRecord(ledgerPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, errPanelSendAllowance
	}
	f, err := snapshot.OpenRecord(ledgerPath)
	if err != nil {
		return nil, errPanelSendAllowance
	}
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	closeErr := f.Close()
	if err != nil || closeErr != nil || len(raw) > 1<<20 {
		return nil, errPanelSendAllowance
	}
	used, err := state.LoadSends(entry.StateDir)
	if err != nil {
		return nil, errPanelSendAllowance
	}
	sum := sha256.Sum256(raw)
	review := &panelSendAllowanceReview{entry: entry, sources: cfg.SourcesDigest(), controls: controlDigest(ctl), ledger: hex.EncodeToString(sum[:]), current: cfg.Loop.Limits.MaxSends, proposed: proposed, used: used}
	edit, err := cfg.PrepareSendAllowance(proposed)
	if err != nil {
		return nil, errPanelSendAllowance
	}
	if expected == nil {
		review.edit = edit
		return review, nil
	}
	if review.entry.ID != expected.entry.ID || review.entry.ConfigPath != expected.entry.ConfigPath || review.entry.StateDir != expected.entry.StateDir || review.entry.Loop != expected.entry.Loop || review.sources != expected.sources || review.controls != expected.controls || review.ledger != expected.ledger || review.current != expected.current || review.proposed != expected.proposed || review.used != expected.used {
		return nil, errPanelSendAllowance
	}
	fresh, _, _, ok := panelEntry(c.registry, key)
	if !ok || fresh.ID != entry.ID || fresh.ConfigPath != entry.ConfigPath || fresh.StateDir != entry.StateDir || fresh.Loop != entry.Loop {
		return nil, errPanelSendAllowance
	}
	if expected.edit == nil || expected.edit.Commit() != nil {
		return nil, errPanelSendAllowance
	}
	return review, nil
}

const panelSendAllowanceAction = "set_send_allowance"
