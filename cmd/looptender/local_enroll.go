package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/textfile"
)

var errEnrollNotPerson = errors.New("local enrollment approval is a person's: it is accepted only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker (a variable that is present counts, even empty); nothing written")

const localEnrollUsage = "usage: looptender local enroll (-c FILE | --local-runtime DIR) (--request [--advance|--reenroll|--withdraw] | --show | --approve DIGEST | --reject DIGEST)"

// enrollByPerson is the approval guard. It is stricter than
// overrideByPerson: any BB thread identity or supervisor marker that is
// present, even empty, and the legacy marker, refuse, as for --via and
// completion delegation. It is cooperative evidence, not authentication.
func enrollByPerson() bool {
	for _, name := range completionMarkers {
		if _, ok := os.LookupEnv(name); ok {
			return false
		}
	}
	return true
}

// localCommand dispatches `looptender local enroll`. Filing a request is open
// to the coordinator; approving or rejecting one is a person's.
func localCommand(e env, args []string) int {
	if len(args) == 0 || args[0] != "enroll" {
		e.errf(localEnrollUsage)
		return exitUsage
	}
	fs := flag.NewFlagSet("local enroll", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	cfgPath := fs.String("c", "", configFlagHelp("loop configuration path"))
	runtimeDir := fs.String("local-runtime", "", "canonical runtime directory (withdrawal only; reads no configuration)")
	request := fs.Bool("request", false, "file a new pending request (any caller)")
	show := fs.Bool("show", false, "show the pending requests and their digests")
	approve := fs.String("approve", "", "approve the request with this content digest (a person only)")
	reject := fs.String("reject", "", "discard the request with this content digest (a person only)")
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
	for _, b := range []bool{*request, *show, *approve != "", *reject != ""} {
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
	runtimeOnly := *runtimeDir != ""
	if fs.NArg() != 0 || modes != 1 || actions > 1 || (!*request && (actions > 0 || *principal != "" || *ref != "")) ||
		(runtimeOnly && (*cfgPath != "" || (*request && action != control.LocalWithdraw))) {
		e.errf(localEnrollUsage)
		return exitUsage
	}
	if (*approve != "" || *reject != "") && !enrollByPerson() {
		// Checked before anything is read: an agent learns nothing and
		// changes nothing by trying.
		e.errf("%v", errEnrollNotPerson)
		return exitUsage
	}
	var cfg *config.Config
	runtime := *runtimeDir
	if runtimeOnly {
		canonical, err := filepath.EvalSymlinks(runtime)
		if !state.CleanPath(runtime) || runtime == filepath.Dir(runtime) || err != nil || canonical != runtime {
			e.errf("--local-runtime must be the existing canonical runtime directory")
			return exitUsage
		}
	} else {
		if !configDefault(e, "local enroll", fs, cfgPath) {
			return exitUsage
		}
		c, err := config.Load(*cfgPath)
		if err != nil {
			e.errf("%v (a person can still withdraw with --local-runtime)", err)
			return exitUsage
		}
		cfg = c
		if runtime, err = filepath.EvalSymlinks(cfg.Loop.StateDir); err != nil {
			e.errf("runtime directory unavailable: %v", err)
			return exitFailed
		}
	}
	switch {
	case *request:
		return localEnrollRequest(e, cfg, runtime, action, *principal, *ref)
	case *show:
		qs := pendingEnrollRequests(runtime)
		if len(qs) == 0 {
			fmt.Fprintln(e.stdout, "No pending local enrollment request.")
			return exitOK
		}
		for _, q := range qs {
			describeEnrollRequest(e, q.LocalEnrollRequest)
		}
		return exitOK
	case *reject != "":
		q, ok := findEnrollRequest(runtime, *reject)
		if !ok {
			e.errf("no pending local enrollment request with that digest; nothing changed")
			return exitFailed
		}
		if err := os.Remove(q.path); err != nil {
			e.errf("request not removed: %v", err)
			return exitFailed
		}
		fmt.Fprintln(e.stdout, "Request discarded.")
		return exitOK
	}
	return localEnrollApprove(e, cfg, runtime, *approve)
}

// enrollBinding derives the coordinator binding from the configuration as it
// is now on disk.
func enrollBinding(cfg *config.Config) (control.LocalCoordinator, bool) {
	if cfg == nil {
		return control.LocalCoordinator{}, false
	}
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
			// Needs no configuration binding: withdrawal only removes
			// authority, so a person is never locked out of it.
			return r.Withdraw(now)
		case control.LocalAdvance:
			// An advance keeps the claim as it is, so it must still name
			// this configuration exactly.
			if cfg == nil || !localClaimMatches(cfg, q.Coordinator.Runtime, r.Owner) {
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

func readControlRaw(runtime string) ([]byte, os.FileInfo, error) {
	return textfile.ReadRegularNoFollow(filepath.Join(runtime, control.FileName), control.LocalControlLimit)
}

func localEnrollRequest(e env, cfg *config.Config, runtime, action, principal, ref string) int {
	raw, _, err := readControlRaw(runtime)
	if err != nil {
		e.errf("local enrollment needs an existing control record (disable the loop first); nothing written")
		return exitFailed
	}
	id, err := randomIncarnation()
	if err != nil {
		e.errf("%v", err)
		return exitFailed
	}
	q := control.LocalEnrollRequest{Version: 1, ID: id, Action: action, Principal: principal, EnrollmentRef: ref, Control: control.ControlDigest(raw), RequestedAt: time.Now().UTC()}
	if action == control.LocalWithdraw {
		// Bound to the claim itself, not to the configuration, which may
		// have changed or gone.
		r, err := control.DecodeLocalControl(raw)
		if err != nil || r.Owner.Coordinator.Runtime != runtime {
			e.errf("no local claim for this runtime to withdraw; nothing written")
			return exitFailed
		}
		q.Coordinator = r.Owner.Coordinator
	} else {
		binding, ok := enrollBinding(cfg)
		if !ok {
			e.errf("local enrollment needs an antigravity loop whose configuration and sources are readable and unchanged; nothing written")
			return exitFailed
		}
		q.Coordinator = binding
	}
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
	if q.Action == control.LocalWithdraw {
		// The same withdrawal already pending is reused, not filed again.
		for _, p := range pendingEnrollRequests(runtime) {
			if p.Action == control.LocalWithdraw && p.Control == q.Control && p.Incarnation == q.Incarnation && p.Generation == q.Generation {
				q = p.LocalEnrollRequest
				describeEnrollRequest(e, q)
				fmt.Fprintf(e.stdout, "Already filed. A person approves it with --approve %s (no dock or prompt needed).\n", q.Digest())
				return exitOK
			}
		}
	}
	if err := saveEnrollRequest(runtime, q); err != nil {
		e.errf("request not saved: %v", err)
		return exitFailed
	}
	describeEnrollRequest(e, q)
	flagFor := "-c " + q.Coordinator.SelectedConfig
	if cfg == nil {
		flagFor = "--local-runtime " + runtime
	}
	if grantsAuthority(q) {
		fmt.Fprintf(e.stdout, "Filed. A person approves it in the dock, which also asks the system's Touch ID or password check (granting is refused while that check is not installed). Digest: %s\n", q.Digest())
	} else {
		fmt.Fprintf(e.stdout, "Filed. A person approves it, no dock or prompt needed:\n  looptender local enroll %s --approve %s\n", flagFor, q.Digest())
	}
	return exitOK
}

// saveEnrollRequest creates a new request file. It never replaces one: a
// pending request is immutable, so what a person was shown stays what they
// approve, and filing cannot displace another request.
func saveEnrollRequest(runtime string, q control.LocalEnrollRequest) error {
	dir := filepath.Join(runtime, control.LocalEnrollDir)
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return control.ErrLocalEnroll
	}
	grants := 0
	for _, p := range pendingEnrollRequests(runtime) {
		switch {
		case !grantsAuthority(p.LocalEnrollRequest):
			// At most one withdrawal is pending: one filed against older
			// control bytes can never be approved, so it is cleared.
			if q.Action == control.LocalWithdraw && p.Control != q.Control {
				_ = os.Remove(p.path)
			}
		default:
			grants++
		}
	}
	// The limit counts grant requests only, so requests an agent files can
	// never block a person's withdrawal.
	if grantsAuthority(q) && grants >= control.LocalEnrollPendingLimit {
		return fmt.Errorf("%d grant requests are pending; a person rejects one first (withdrawing is never limited)", control.LocalEnrollPendingLimit)
	}
	out, err := json.MarshalIndent(q, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, q.ID+".json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(out, '\n'))
	serr := f.Sync()
	return errors.Join(werr, serr, f.Close())
}

type pendingEnroll struct {
	control.LocalEnrollRequest
	path string
}

// pendingEnrollRequests returns the valid pending requests, oldest first. A
// file whose name is not its own id is ignored.
func pendingEnrollRequests(runtime string) []pendingEnroll {
	dir := filepath.Join(runtime, control.LocalEnrollDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []pendingEnroll
	for _, ent := range entries {
		path := filepath.Join(dir, ent.Name())
		raw, _, err := textfile.ReadRegularNoFollow(path, 64<<10)
		if err != nil {
			continue
		}
		q, err := control.DecodeLocalEnrollRequest(raw)
		if err != nil || ent.Name() != q.ID+".json" {
			continue
		}
		out = append(out, pendingEnroll{q, path})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RequestedAt.Before(out[j].RequestedAt) })
	return out
}

func findEnrollRequest(runtime, digest string) (pendingEnroll, bool) {
	for _, q := range pendingEnrollRequests(runtime) {
		if q.Digest() == digest {
			return q, true
		}
	}
	return pendingEnroll{}, false
}

func describeEnrollRequest(e env, q control.LocalEnrollRequest) {
	fmt.Fprintf(e.stdout, "Local enrollment request: %s", q.Action)
	if q.Principal != "" {
		fmt.Fprintf(e.stdout, " %s", q.Principal)
	}
	fmt.Fprintln(e.stdout)
	if q.Generation > 0 {
		fmt.Fprintf(e.stdout, "  claim:   incarnation %s, generation %d\n", q.Incarnation, q.Generation)
	}
	fmt.Fprintf(e.stdout, "  config:  %s\n  runtime: %s\n  filed:   %s\n  digest:  %s\n", q.Coordinator.SelectedConfig, q.Coordinator.Runtime, q.RequestedAt.Format(time.RFC3339), q.Digest())
}

// enrollRefusal is a refused approval: nothing was written.
type enrollRefusal struct {
	code int
	text string
}

func (r *enrollRefusal) Error() string { return r.text }

func refuseEnroll(code int, text string) error { return &enrollRefusal{code, text} }

// localEnrollDone is an applied approval.
type localEnrollDone struct {
	q           control.LocalEnrollRequest
	owner       *control.LocalOwner // nil after a withdrawal
	incarnation string              // a new incarnation, shown once
	warnings    []string
}

// grantsAuthority says whether approving q gives a claim authority: enroll,
// advance and re-enroll do; withdrawal only removes it.
func grantsAuthority(q control.LocalEnrollRequest) bool { return q.Action != control.LocalWithdraw }

// applyLocalEnroll approves the pending request with this content digest.
// grant is asked, before any lock is taken, for a request that grants
// authority; it is how the terminal and the panel each demand a person.
// Withdrawal never asks it.
func applyLocalEnroll(ctx context.Context, cfg *config.Config, runtime, digest string, grant func(digest string, q control.LocalEnrollRequest) error) (localEnrollDone, error) {
	q, ok := findEnrollRequest(runtime, digest)
	if !ok {
		return localEnrollDone{}, refuseEnroll(exitFailed, "no pending local enrollment request with that digest (a request edited after it was shown has another digest); nothing written")
	}
	if q.Coordinator.Runtime != runtime {
		return localEnrollDone{}, refuseEnroll(exitFailed, "the request names another runtime; nothing written")
	}
	recheck := func() bool { return true }
	if grantsAuthority(q.LocalEnrollRequest) {
		binding, ok := enrollBinding(cfg)
		if !ok || binding != q.Coordinator {
			return localEnrollDone{}, refuseEnroll(exitFailed, "stale request: the configuration, its sources or the runtime changed since it was filed; nothing written")
		}
		if err := grant(digest, q.LocalEnrollRequest); err != nil {
			return localEnrollDone{}, err
		}
		recheck = func() bool { b, ok := enrollBinding(cfg); return ok && b == q.Coordinator }
	}
	// Create the control lock file if this runtime never had one, then hold
	// the tick lock so no check runs between the read and the publication.
	if l, err := lock.AcquireNamed(runtime, lock.Control); err == nil {
		l.Release()
	} else {
		return localEnrollDone{}, refuseEnroll(exitSkipped, "local control lock busy; nothing written")
	}
	tick, err := lock.Acquire(runtime)
	if err != nil {
		return localEnrollDone{}, refuseEnroll(exitSkipped, "the loop is being checked; nothing written, try again")
	}
	defer tick.Release()
	raw, file, err := readControlRaw(runtime)
	if err != nil || control.ControlDigest(raw) != q.Control {
		return localEnrollDone{}, refuseEnroll(exitFailed, "stale request: the control record changed since it was filed; nothing written")
	}
	done := localEnrollDone{q: q.LocalEnrollRequest}
	if q.Action == control.LocalEnroll || q.Action == control.LocalReenroll {
		if done.incarnation, err = randomIncarnation(); err != nil {
			return localEnrollDone{}, refuseEnroll(exitFailed, err.Error())
		}
	}
	var published []byte
	transform := enrollTransform(q.LocalEnrollRequest, cfg, done.incarnation)
	req := localHoldRequest{runtime: runtime, snapshot: raw, file: file,
		next: func(b []byte) ([]byte, error) {
			out, err := transform(b)
			published = out
			return out, err
		},
		recheck: recheck,
	}
	err = saveLocalHold(ctx, req, nil)
	switch {
	case errors.Is(err, lock.ErrHeld):
		return localEnrollDone{}, refuseEnroll(exitSkipped, "local control lock busy; nothing written")
	case errors.Is(err, errLocalStageCleanup):
		done.warnings = append(done.warnings, errLocalStageCleanup.Error())
	}
	if err != nil {
		return localEnrollDone{}, errors.New("local enrollment not saved; inspect the record")
	}
	// Every pending request was bound to the old control bytes, so all are
	// now stale. Remove them; any left behind can no longer be approved.
	for _, p := range pendingEnrollRequests(runtime) {
		if err := os.Remove(p.path); err != nil {
			done.warnings = append(done.warnings, "a stale request file was not removed: "+err.Error())
		}
	}
	if grantsAuthority(q.LocalEnrollRequest) {
		r, err := control.DecodeLocalControl(published)
		if err != nil {
			return localEnrollDone{}, errors.New("local enrollment saved but unreadable; inspect the record")
		}
		done.owner = &r.Owner
	}
	return done, nil
}

// lines says what an applied approval did, in the words both the terminal
// and the panel use.
func (d localEnrollDone) lines() []string {
	if d.owner == nil {
		return []string{"Approved: local claim withdrawn. Holds kept; no goal or assignment write binds until a new enrollment."}
	}
	out := []string{fmt.Sprintf("Approved: local claim %s, principal %s, generation %d. Holds kept.", d.q.Action, d.owner.Principal, d.owner.Generation)}
	if d.incarnation != "" {
		out = append(out, "Incarnation (shown once; pass it to the coordinator's brief; cooperative evidence, not a credential): "+d.incarnation)
	}
	return out
}

// errTerminalGrant refuses a grant at a terminal. Granting is the dock's
// alone (the coordinator's decision of 2026-12-06, from the owner's words
// "dock plus touch id"; see docs/presence-helper.md): a terminal command can be
// started by an agent, and would put a Touch ID prompt in front of the
// person for a request they never reviewed in the dock.
const errTerminalGrant = "Granting a local claim is done in the dock: open the looptender panel, review this request there and confirm with Touch ID or your password. A terminal never grants. Nothing was changed. Withdrawing and rejecting still work here."

// refuseTerminalGrant is the terminal's grant function: it never grants.
// localEnrollApprove refuses a grant before reading further; this also
// refuses one that reached applyLocalEnroll.
func refuseTerminalGrant(string, control.LocalEnrollRequest) error {
	return refuseEnroll(exitUsage, errTerminalGrant)
}

// localEnrollApprove approves at a terminal: a withdrawal only. A grant is
// refused, pointing to the dock, before anything else is checked.
func localEnrollApprove(e env, cfg *config.Config, runtime, digest string) int {
	if q, ok := findEnrollRequest(runtime, digest); ok && grantsAuthority(q.LocalEnrollRequest) {
		e.errf("%s", errTerminalGrant)
		return exitUsage
	}
	done, err := applyLocalEnroll(e.ctx, cfg, runtime, digest, refuseTerminalGrant)
	return reportLocalEnroll(e, done, err)
}

// reportLocalEnroll prints an approval's result and returns its exit code.
func reportLocalEnroll(e env, done localEnrollDone, err error) int {
	for _, w := range done.warnings {
		e.errf("%s", w)
	}
	var refused *enrollRefusal
	if errors.As(err, &refused) {
		e.errf("%s", refused.text)
		return refused.code
	}
	if err != nil {
		e.errf("%v", err)
		return exitFailed
	}
	describeEnrollRequest(e, done.q)
	for _, l := range done.lines() {
		fmt.Fprintln(e.stdout, l)
	}
	return exitOK
}
