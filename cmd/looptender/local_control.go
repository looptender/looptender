package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/textfile"
)

var errLocalStageCleanup = errors.New("local staging cleanup unconfirmed")

// A verified config binds both the spelling used to resolve relative inputs
// and the canonical file. Runtime-only stop uses neither config nor provider.
type localHoldRequest struct {
	runtime, incarnation, gate string
	snapshot                   []byte
	file                       os.FileInfo
	check                      func(control.LocalOwner) bool
	// next, when set, replaces the hold: it derives the whole new record
	// from the exact bytes read under the control lock (enrollment, advance,
	// re-enrollment, withdrawal). recheck is re-run before publication.
	next    func(raw []byte) ([]byte, error)
	recheck func() bool
}

func configuredLocalHold(cfg *config.Config, gate string) (localHoldRequest, bool) {
	raw, file, err := textfile.ReadRegularNoFollow(filepath.Join(cfg.Loop.StateDir, control.FileName), control.LocalControlLimit)
	if err != nil {
		return localHoldRequest{}, false
	}
	// Only route the distinct tagged array. The one-object legacy freeze keeps
	// its existing classifier, including after a failed or interrupted freeze.
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, _ := d.Token(); tok != json.Delim('[') {
		return localHoldRequest{}, false
	}
	tag, _ := d.Token()
	if tag != control.LocalControlTag {
		return localHoldRequest{}, false
	}
	r, err := control.DecodeLocalControl(raw)
	if err != nil {
		return localHoldRequest{}, true
	}
	req := localHoldRequest{runtime: r.Owner.Coordinator.Runtime, incarnation: r.Owner.Incarnation, gate: gate, snapshot: raw, file: file}
	req.check = func(o control.LocalOwner) bool { return localClaimMatches(cfg, req.runtime, o) }
	if !req.check(r.Owner) {
		return localHoldRequest{}, true
	}
	return req, true
}

// localClaimMatches says whether a local claim names this configuration: the
// selected spelling, its canonical file, the resolved runtime, the Antigravity
// primary and the full source digest, with the sources unchanged on disk.
func localClaimMatches(cfg *config.Config, runtime string, o control.LocalOwner) bool {
	actual, e := filepath.EvalSymlinks(cfg.Loop.StateDir)
	canonical, ce := filepath.EvalSymlinks(cfg.Path())
	c := o.Coordinator
	return e == nil && ce == nil && cfg.Loop.Adapter == "antigravity" && actual == runtime && c.Runtime == runtime && c.SelectedConfig == cfg.Path() && c.CanonicalConfig == canonical && c.Sources == cfg.SourcesDigest() && cfg.CheckSources() == nil
}

// localClaimed says whether the loop's runtime carries a tagged local claim.
// An unreadable or malformed tagged record counts as claimed, so it is
// refused on the local path rather than treated as an ownerless loop. Loops
// without a claim, including ordinary Antigravity loops, keep their path.
func localClaimed(cfg *config.Config) bool {
	o, err := control.LoadLocalOwner(cfg.Loop.StateDir)
	return o != nil || err != nil
}

// localAssignmentOwner returns the configured loop's local claim owner, or an
// error when the loop has no matching tagged claim.
func localAssignmentOwner(cfg *config.Config) (control.LocalOwner, error) {
	o, err := control.LoadLocalOwner(cfg.Loop.StateDir)
	if err != nil || o == nil || !localClaimMatches(cfg, o.Coordinator.Runtime, *o) {
		return control.LocalOwner{}, control.ErrAssignment
	}
	return *o, nil
}

func localHoldResult(e env, req localHoldRequest) int {
	err := saveLocalHold(e.ctx, req, nil)
	if errors.Is(err, lock.ErrHeld) {
		e.errf("local control lock busy")
		return exitSkipped
	}
	if errors.Is(err, errLocalStageCleanup) {
		e.errf("%v", errLocalStageCleanup)
	}
	if err != nil {
		e.errf("local control hold save unconfirmed; inspect the record")
		return exitFailed
	}
	fmt.Fprintln(e.stdout, "Restrictive hold saved. Provider action unconfirmed.")
	return exitOK
}

func localRuntimeCommand(e env, args []string) int {
	if len(args) == 0 || args[0] != "stop" {
		return exitUsage
	}
	fs := flag.NewFlagSet("control stop", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	dir := fs.String("local-runtime", "", "existing canonical runtime directory")
	inc := fs.String("incarnation", "", "expected local claim incarnation")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 0 || !state.CleanPath(*dir) || *dir == filepath.Dir(*dir) || !control.ValidLocalIncarnation(*inc) {
		return exitUsage
	}
	return localHoldResult(e, localHoldRequest{runtime: *dir, incarnation: *inc, gate: "stop"})
}
