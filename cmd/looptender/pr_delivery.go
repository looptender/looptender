package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"reflect"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/prready"
)

func deliveryCommand(e env, args []string, gh prready.Query) int {
	if len(args) == 0 {
		e.errf("usage: looptender delivery track|capture|clear -c CONFIG --expected-revision N [--repo OWNER/NAME --pr N] [--json]")
		return exitUsage
	}
	action := args[0]
	fs := flag.NewFlagSet("delivery "+action, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("c", "", configFlagHelp("configuration path"))
	repo := fs.String("repo", "", "explicit github.com OWNER/NAME (track)")
	number := fs.Int("pr", 0, "positive PR number (track)")
	revision := fs.Uint64("expected-revision", 0, "required exact current binding revision, initially zero")
	asJSON := fs.Bool("json", false, "print cached diagnostic summary")
	if err := fs.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			fmt.Fprintln(e.stdout, "delivery track|capture|clear -c CONFIG --expected-revision N [--repo OWNER/NAME --pr N] [--json]\nExisting initialized loop only. Capture is an explicit single read, not readiness. Status reads cache only; no setup or control changes.")
			return exitOK
		}
		e.errf("delivery: invalid_arguments")
		return exitUsage
	}
	seen := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "expected-revision" {
			seen = true
		}
	})
	if !seen || fs.NArg() != 0 || (action != "track" && action != "clear" && action != "capture") || (action == "track" && !prready.Valid(*repo, *number)) || (action != "track" && (*repo != "" || *number != 0)) {
		e.errf("delivery: invalid_arguments")
		return exitUsage
	}
	if !configDefault(e, "delivery", fs, path) {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("delivery: configuration_unavailable")
		return exitFailed
	}
	if gh == nil {
		gh = prready.ExecGH("gh")
	}
	view, err := deliveryMutate(e, cfg, action, *repo, *number, *revision, gh, time.Now, realDeliveryOps())
	if err != nil {
		e.errf("delivery: unavailable_or_uncertain; no automatic retry; inspect cached status")
		return exitFailed
	}
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(view) != nil {
			return exitFailed
		}
	} else {
		if printDelivery(e.stdout, view) != nil {
			return exitFailed
		}
	}
	if action == "capture" && (view.Latest == nil || !view.Latest.CompleteCollection()) {
		return exitFailed
	}
	return exitOK
}
func deliveryStamp(t *deliveryTransaction, attempt uint64, now time.Time) prready.DeliveryStamp {
	caller := os.Getenv("BB_THREAD_ID")
	kind := "manual"
	if caller != "" {
		kind = "bb"
	}
	s := prready.DeliveryStamp{Attempt: attempt, Started: now.UTC(), SourcesDigest: t.cfg.SourcesDigest(), AddressDigest: deliveryHash([]byte(t.loc.address)), ControlDigest: deliveryHash(t.controlRaw), CallerKind: kind, Caller: caller}
	if t.ctl.Ownership != nil {
		s.OwnerThread = t.ctl.Ownership.ThreadID
		s.OwnerGeneration = t.ctl.Ownership.Generation
	}
	return s
}
func deliveryMutate(e env, cfg *config.Config, action, repo string, number int, expected uint64, gh prready.Query, now func() time.Time, ops deliveryOps) (*deliveryView, error) {
	t, err := openDelivery(cfg, ops)
	if err != nil {
		return nil, err
	}
	closed := false
	defer func() {
		if !closed {
			_ = t.close()
		}
	}() // all branches below explicitly check closure
	refuse := func() (*deliveryView, error) { closed = true; return nil, errors.Join(errDelivery, t.close()) }
	var r prready.DeliveryRecord
	if t.record == nil {
		if action != "track" || expected != 0 {
			return refuse()
		}
		r = prready.DeliveryRecord{Schema: 1, Loop: cfg.Loop.Name}
	} else {
		r = *t.record
	}
	if r.Revision != expected {
		return refuse()
	}
	if action == "track" || action == "clear" {
		if r.Revision == ^uint64(0) {
			return refuse()
		}
		r.Revision++
		r.Pending = nil
		r.Settled = nil
		r.Historical = nil
		r.Repo = repo
		r.PR = number
		r.Cleared = action == "clear"
		if action == "clear" {
			r.Repo = ""
			r.PR = 0
		}
		save := t.save(r)
		closed = true
		release := t.close()
		if save != nil || release != nil {
			return nil, errDelivery
		}
		return &deliveryView{State: action + "_saved", Revision: r.Revision, Attempt: r.Attempt, Attribution: "not_captured"}, nil
	}
	if r.Cleared || r.Attempt == ^uint64(0) {
		return refuse()
	}
	r.Attempt++
	if r.Settled != nil {
		r.Historical = r.Settled
	}
	r.Settled = nil
	stamp := deliveryStamp(t, r.Attempt, now())
	r.Pending = &stamp
	loc := t.loc
	reservationControl := append([]byte(nil), t.controlRaw...)
	save := t.save(r)
	closed = true
	release := t.close()
	if save != nil || release != nil {
		return nil, errDelivery
	}
	// No descriptor or lock survives into Q. Unknown reservation/release never queries.
	ops.before("reserved")
	if e.ctx.Err() != nil {
		return nil, errDelivery
	}
	observation := prready.CaptureObservation(e.ctx, gh, r.Repo, r.PR, now)
	ops.before("queried")
	p, err := openDelivery(cfg, ops)
	if err != nil {
		return nil, errDelivery
	}
	// Exact whole reserved record and physical control comparison: clear, rebind,
	// newer attempt, owner/hold/source/address movement cannot settle this attempt.
	valid := p.record != nil && reflect.DeepEqual(*p.record, r) && bytes.Equal(p.controlRaw, reservationControl) && p.loc.address == loc.address && os.SameFile(p.loc.info, loc.info) && cfg.SourcesDigest() == stamp.SourcesDigest && reflect.DeepEqual(deliveryStamp(p, stamp.Attempt, stamp.Started), stamp)
	if !valid {
		err = errors.Join(errDelivery, p.close())
		return nil, err
	}
	r.Pending = nil
	r.Settled = &prready.DeliveryCapture{Stamp: stamp, Observation: observation}
	save = p.save(r)
	release = p.close()
	if save != nil || release != nil {
		return nil, errDelivery
	}
	return deliveryViewOf(r, now(), true), nil
}
