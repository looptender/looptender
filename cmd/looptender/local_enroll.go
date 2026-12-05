package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/textfile"
)

var errEnrollNotPerson = errors.New("local enrollment approval is a person's: it is accepted only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker; nothing written")

// localCommand dispatches `looptender local enroll`. Filing a request is open
// to the coordinator; approving one is a person's.
func localCommand(e env, args []string) int {
	if len(args) == 0 || args[0] != "enroll" {
		e.errf("usage: looptender local enroll -c FILE (--request [--advance|--reenroll|--withdraw] | --show | --approve ID)")
		return exitUsage
	}
	fs := flag.NewFlagSet("local enroll", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	cfgPath := fs.String("c", "", configFlagHelp("loop configuration path"))
	request := fs.Bool("request", false, "file a pending request (any caller)")
	show := fs.Bool("show", false, "show the pending request")
	approve := fs.String("approve", "", "approve the pending request with this id (a person only)")
	advance := fs.Bool("advance", false, "request: same incarnation, next generation")
	reenroll := fs.Bool("reenroll", false, "request: new incarnation, next generation")
	withdraw := fs.Bool("withdraw", false, "request: return to ownerless control, keeping holds")
	principal := fs.String("principal", "", "local principal to enroll")
	ref := fs.String("enrollment-ref", "", "opaque reference to the person's decision")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	modes, actions := 0, 0
	for _, b := range []bool{*request, *show, *approve != ""} {
		if b {
			modes++
		}
	}
	action := control.LocalEnroll
	for a, b := range map[string]bool{control.LocalAdvance: *advance, control.LocalReenroll: *reenroll, control.LocalWithdraw: *withdraw} {
		if b {
			actions++
			action = a
		}
	}
	if fs.NArg() != 0 || modes != 1 || actions > 1 || (!*request && (actions > 0 || *principal != "" || *ref != "")) {
		e.errf("usage: looptender local enroll -c FILE (--request [--advance|--reenroll|--withdraw] | --show | --approve ID)")
		return exitUsage
	}
	if *approve != "" {
		// Checked before anything is read: an agent learns nothing and
		// changes nothing by trying.
		if overrideByPerson() != nil {
			e.errf("%v", errEnrollNotPerson)
			return exitUsage
		}
	}
	if !configDefault(e, "local enroll", fs, cfgPath) {
		return exitUsage
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		e.errf("%v", err)
		return exitUsage
	}
	switch {
	case *request:
		return localEnrollRequest(e, cfg, action, *principal, *ref)
	case *show:
		q, err := loadEnrollRequest(cfg)
		if err != nil {
			e.errf("no valid pending local enrollment request")
			return exitFailed
		}
		describeEnrollRequest(e, q)
		return exitOK
	}
	return localEnrollApprove(e, cfg, *approve)
}

// enrollBinding derives the coordinator binding from the configuration as it
// is now on disk.
func enrollBinding(cfg *config.Config) (control.LocalCoordinator, bool) {
	runtime, e := filepath.EvalSymlinks(cfg.Loop.StateDir)
	canonical, ce := filepath.EvalSymlinks(cfg.Path())
	if e != nil || ce != nil || cfg.Loop.Adapter != "antigravity" || cfg.CheckSources() != nil {
		return control.LocalCoordinator{}, false
	}
	return control.LocalCoordinator{SelectedConfig: cfg.Path(), CanonicalConfig: canonical, Runtime: runtime, Target: "primary", Sources: cfg.SourcesDigest()}, true
}

// enrollTransform says what approving q does to the exact control bytes raw.
// The same function runs at filing (a dry run) and under the control lock.
// incarnation is the fresh value a re-enrollment or first enrollment uses.
func enrollTransform(q control.LocalEnrollRequest, cfg *config.Config, incarnation string) func([]byte) ([]byte, error) {
	return func(raw []byte) ([]byte, error) {
		now := time.Now()
		if q.Action == control.LocalEnroll {
			owner := control.LocalOwner{Kind: "local", Principal: q.Principal, Incarnation: incarnation, Generation: 1, Coordinator: q.Coordinator, EnrollmentRef: q.EnrollmentRef}
			return control.EnrollLocal(raw, owner, now)
		}
		r, err := control.DecodeLocalControl(raw)
		if err != nil || r.Owner.Incarnation != q.Incarnation || r.Owner.Generation != q.Generation || r.Owner.Coordinator.Runtime != q.Coordinator.Runtime {
			return nil, control.ErrLocalEnroll
		}
		switch q.Action {
		case control.LocalWithdraw:
			// Allowed even when the configuration has changed since
			// enrollment: a person is never locked out of withdrawing.
			return r.Withdraw(now)
		case control.LocalAdvance:
			// An advance keeps the claim as it is, so it must still name
			// this configuration exactly.
			if !localClaimMatches(cfg, q.Coordinator.Runtime, r.Owner) {
				return nil, control.ErrLocalEnroll
			}
			next := r.Owner
			next.Generation++
			if q.EnrollmentRef != "" {
				next.EnrollmentRef = q.EnrollmentRef
			}
			return r.Reown(next, now)
		case control.LocalReenroll:
			// A re-enrollment binds the configuration as it is now, with a
			// new incarnation. The generation still rises, so nothing bound
			// to any earlier claim counts.
			next := control.LocalOwner{Kind: "local", Principal: q.Principal, Incarnation: incarnation, Generation: r.Owner.Generation + 1, Coordinator: q.Coordinator, EnrollmentRef: q.EnrollmentRef}
			return r.Reown(next, now)
		}
		return nil, control.ErrLocalEnroll
	}
}

func randomIncarnation() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func readControlRaw(cfg *config.Config) ([]byte, os.FileInfo, error) {
	return textfile.ReadRegularNoFollow(filepath.Join(cfg.Loop.StateDir, control.FileName), control.LocalControlLimit)
}

func localEnrollRequest(e env, cfg *config.Config, action, principal, ref string) int {
	binding, ok := enrollBinding(cfg)
	if !ok {
		e.errf("local enrollment needs an antigravity loop whose configuration and sources are readable and unchanged; nothing written")
		return exitFailed
	}
	raw, _, err := readControlRaw(cfg)
	if err != nil {
		e.errf("local enrollment needs an existing control record (disable the loop first); nothing written")
		return exitFailed
	}
	id, err := randomIncarnation()
	if err != nil {
		e.errf("%v", err)
		return exitFailed
	}
	q := control.LocalEnrollRequest{Version: 1, ID: id, Action: action, Principal: principal, EnrollmentRef: ref, Coordinator: binding, Control: control.ControlDigest(raw), RequestedAt: time.Now().UTC()}
	if action != control.LocalEnroll {
		r, err := control.DecodeLocalControl(raw)
		if err != nil {
			e.errf("no local claim to %s; nothing written", action)
			return exitFailed
		}
		q.Incarnation, q.Generation = r.Owner.Incarnation, r.Owner.Generation
		if action == control.LocalReenroll && q.Principal == "" {
			q.Principal = r.Owner.Principal
		}
	}
	if !q.Valid() {
		e.errf("local enrollment request incomplete (enroll and reenroll need --principal and --enrollment-ref; advance takes no --principal; withdraw takes neither); nothing written")
		return exitUsage
	}
	if _, err := enrollTransform(q, cfg, strings.Repeat("0", 32))(raw); err != nil {
		e.errf("this loop cannot be %sed now (a local claim needs a disabled loop with no BB owner, target, transfer or successor); nothing written", action)
		return exitFailed
	}
	out, err := json.MarshalIndent(q, "", "  ")
	if err != nil {
		return exitFailed
	}
	if err := snapshot.WriteFileAtomic(filepath.Join(cfg.Loop.StateDir, control.LocalEnrollName), append(out, '\n'), 0o600, true); err != nil {
		e.errf("request not saved: %v", err)
		return exitFailed
	}
	describeEnrollRequest(e, q)
	fmt.Fprintf(e.stdout, "Filed. A person approves it in the dock, or from an ordinary terminal:\n  looptender local enroll -c %s --approve %s\n", cfg.Path(), q.ID)
	return exitOK
}

func loadEnrollRequest(cfg *config.Config) (control.LocalEnrollRequest, error) {
	raw, _, err := textfile.ReadRegularNoFollow(filepath.Join(cfg.Loop.StateDir, control.LocalEnrollName), 64<<10)
	if err != nil {
		return control.LocalEnrollRequest{}, err
	}
	return control.DecodeLocalEnrollRequest(raw)
}

func describeEnrollRequest(e env, q control.LocalEnrollRequest) {
	fmt.Fprintf(e.stdout, "Local enrollment request %s: %s", q.ID, q.Action)
	if q.Principal != "" {
		fmt.Fprintf(e.stdout, " %s", q.Principal)
	}
	if q.Generation > 0 {
		fmt.Fprintf(e.stdout, " (claim generation %d)", q.Generation)
	}
	fmt.Fprintf(e.stdout, "\n  config:  %s\n  runtime: %s\n", q.Coordinator.SelectedConfig, q.Coordinator.Runtime)
}

func localEnrollApprove(e env, cfg *config.Config, id string) int {
	q, err := loadEnrollRequest(cfg)
	if err != nil || q.ID != id {
		e.errf("no pending local enrollment request with that id; nothing written")
		return exitFailed
	}
	binding, ok := enrollBinding(cfg)
	if !ok || binding != q.Coordinator {
		e.errf("stale request: the configuration, its sources or the runtime changed since it was filed; nothing written")
		return exitFailed
	}
	// Create the control lock file if this runtime never had one, then hold
	// the tick lock so no check runs between the read and the publication.
	if l, err := lock.AcquireNamed(cfg.Loop.StateDir, lock.Control); err == nil {
		l.Release()
	} else {
		e.errf("local control lock busy; nothing written")
		return exitSkipped
	}
	tick, err := lock.Acquire(cfg.Loop.StateDir)
	if err != nil {
		e.errf("the loop is being checked; nothing written, try again")
		return exitSkipped
	}
	defer tick.Release()
	raw, file, err := readControlRaw(cfg)
	if err != nil || control.ControlDigest(raw) != q.Control {
		e.errf("stale request: the control record changed since it was filed; nothing written")
		return exitFailed
	}
	inc := ""
	if q.Action == control.LocalEnroll || q.Action == control.LocalReenroll {
		if inc, err = randomIncarnation(); err != nil {
			e.errf("%v", err)
			return exitFailed
		}
	}
	var published []byte
	transform := enrollTransform(q, cfg, inc)
	req := localHoldRequest{runtime: q.Coordinator.Runtime, snapshot: raw, file: file,
		next: func(b []byte) ([]byte, error) {
			out, err := transform(b)
			published = out
			return out, err
		},
		recheck: func() bool { b, ok := enrollBinding(cfg); return ok && b == q.Coordinator },
	}
	err = saveLocalHold(e.ctx, req, nil)
	switch {
	case errors.Is(err, lock.ErrHeld):
		e.errf("local control lock busy; nothing written")
		return exitSkipped
	case errors.Is(err, errLocalStageCleanup):
		e.errf("%v", errLocalStageCleanup)
	}
	if err != nil {
		e.errf("local enrollment not saved; inspect the record")
		return exitFailed
	}
	// The request is consumed. If removal fails it is stale anyway: its
	// control digest no longer matches.
	if err := os.Remove(filepath.Join(cfg.Loop.StateDir, control.LocalEnrollName)); err != nil {
		e.errf("approved, but the request file was not removed: %v", err)
	}
	if q.Action == control.LocalWithdraw {
		fmt.Fprintln(e.stdout, "Local claim withdrawn. Holds kept; no goal or assignment write binds until a new enrollment.")
		return exitOK
	}
	r, err := control.DecodeLocalControl(published)
	if err != nil {
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "Local claim %s: principal %s, generation %d. Holds kept.\n", q.Action, r.Owner.Principal, r.Owner.Generation)
	if inc != "" {
		fmt.Fprintf(e.stdout, "Incarnation (shown once; give it to the coordinator's brief, keep it out of public text): %s\n", inc)
	}
	return exitOK
}
