package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
)

const completionSlotLimit = 64 << 10
const completionGrantTTL = 24 * time.Hour

// No rename was attempted, or exact old bytes were positively read back after
// a failed rename. This is a known refusal, not an uncertain consumed attempt.
var errCompletionUnpublished = errors.New("completion operation publication not performed")

var completionMarkers = []string{"BB_THREAD_ID", "LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP"}

// Local cooperative origin evidence, not authentication or a permission to strip
// markers. Generic legacy commands intentionally retain their existing policy.
type completionOriginValue struct {
	Caller             string `json:"caller"`
	Supervisor         string `json:"supervisor"`
	SupervisorIdentity string `json:"supervisorIdentity"`
}

func completionDirectory(path string) (string, os.FileInfo, error) {
	if !utf8.ValidString(path) || len(path) > 4096 || strings.ContainsRune(path, 0) || !filepath.IsAbs(path) {
		return "", nil, errRenewal
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", nil, errRenewal
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() {
		return "", nil, errRenewal
	}
	return filepath.Clean(real), info, nil
}

func completionOrigin(lookup func(string) (string, bool), resolve func(string) (string, os.FileInfo, error), stateDir string, issuer bool) (completionOriginValue, error) {
	var o completionOriginValue
	caller, present := lookup(completionMarkers[0])
	if issuer {
		for _, key := range completionMarkers {
			if _, ok := lookup(key); ok {
				return o, errRenewal
			}
		}
		return o, nil
	}
	if present && !transferThreadID.MatchString(caller) {
		return o, errRenewal
	}
	o.Caller = caller
	var first os.FileInfo
	for _, key := range completionMarkers[1:] {
		val, ok := lookup(key)
		if !ok {
			continue
		}
		path, info, err := resolve(val)
		if err != nil || info == nil {
			return o, errRenewal
		}
		if first != nil && !os.SameFile(first, info) {
			return o, errRenewal
		}
		if first == nil {
			first = info
			o.Supervisor = path
			v := reflect.ValueOf(info.Sys())
			if v.Kind() == reflect.Pointer && !v.IsNil() {
				v = v.Elem()
			}
			if v.Kind() != reflect.Struct {
				return o, errRenewal
			}
			dev, ino := v.FieldByName("Dev"), v.FieldByName("Ino")
			if !dev.IsValid() || !ino.IsValid() || !dev.CanInterface() || !ino.CanInterface() {
				return o, errRenewal
			}
			o.SupervisorIdentity = renewalHash(struct{ Dev, Ino any }{dev.Interface(), ino.Interface()})
		}
	}
	if first != nil {
		_, target, err := resolve(stateDir)
		if err != nil || target == nil || os.SameFile(first, target) {
			return o, control.ErrSupervisedSession
		}
	}
	return o, nil
}

type completionReceipt struct {
	Serial        uint64         `json:"serial"`
	ID            string         `json:"id"`
	Outcome       string         `json:"outcome"`
	RecordDigest  string         `json:"recordDigest"`
	RequestDigest string         `json:"requestDigest"`
	Authority     string         `json:"authority"`
	Before        string         `json:"before"`
	Result        string         `json:"result"`
	ResultAt      time.Time      `json:"resultAt"`
	At            time.Time      `json:"at"`
	Legacy        *renewalTicket `json:"legacy"`
}

type completionSlot struct {
	Version       int                    `json:"version"`
	Operation     string                 `json:"operation"`
	Serial        uint64                 `json:"serial"`
	ID            string                 `json:"id"`
	Kind          string                 `json:"kind"`
	Status        string                 `json:"status"`
	Principal     string                 `json:"principal"`
	Authority     string                 `json:"authority"`
	RequestDigest string                 `json:"requestDigest"`
	Before        string                 `json:"before"`
	BeforeAt      time.Time              `json:"beforeAt"`
	IssuedAt      time.Time              `json:"issuedAt"`
	ExpiresAt     time.Time              `json:"expiresAt"`
	Origin        *completionOriginValue `json:"origin"`
	Ticket        *renewalTicket         `json:"ticket"`
	Result        string                 `json:"result"`
	ResultAt      time.Time              `json:"resultAt"`
	TerminalAt    time.Time              `json:"terminalAt"`
	Previous      *completionReceipt     `json:"previous"`
	HistoryDigest string                 `json:"historyDigest"`
}

type completionIssueReview struct {
	Version         int       `json:"version"`
	Operation       string    `json:"operation"`
	Registration    string    `json:"registration"`
	RegistryDigest  string    `json:"registryDigest"`
	SlotDigest      string    `json:"slotDigest"`
	Authority       string    `json:"authority"`
	RequestDigest   string    `json:"requestDigest"`
	Delegate        string    `json:"delegate"`
	Before          string    `json:"before"`
	BeforeAt        time.Time `json:"beforeAt"`
	OwnerState      string    `json:"ownerState"`
	OwnerThread     string    `json:"ownerThread"`
	TargetThread    string    `json:"targetThread"`
	OwnerGeneration uint64    `json:"ownerGeneration"`
	CapturedAt      time.Time `json:"capturedAt"`
	ReviewExpiresAt time.Time `json:"reviewExpiresAt"`
	GrantExpiresAt  time.Time `json:"grantExpiresAt"`
	CancelLegacy    bool      `json:"cancelLegacy"`
}

type completionDelegationReport struct {
	Version      int                    `json:"version"`
	Outcome      string                 `json:"outcome"`
	Issues       []string               `json:"issues"`
	Review       *completionIssueReview `json:"review,omitempty"`
	ReviewDigest string                 `json:"reviewDigest,omitempty"`
	Delegation   string                 `json:"delegation,omitempty"`
	RecordDigest string                 `json:"recordDigest,omitempty"`
}

// Required exact fields at all object levels, in addition to duplicate, case,
// null/type and unknown-field rejection. No successful prefix on size overflow.
func completionDecode(raw []byte, dst any) error {
	if len(raw) > completionSlotLimit || !utf8.Valid(raw) || renewalDecode(raw, dst, false) != nil {
		return errRenewal
	}
	canonical, err := json.Marshal(dst)
	if err != nil {
		return errRenewal
	}
	var a, b any
	if json.Unmarshal(raw, &a) != nil || json.Unmarshal(canonical, &b) != nil {
		return errRenewal
	}
	var shape func(any, any) bool
	shape = func(a, b any) bool {
		am, aok := a.(map[string]any)
		bm, bok := b.(map[string]any)
		if aok != bok {
			return false
		}
		if aok {
			if len(am) != len(bm) {
				return false
			}
			for k, v := range bm {
				av, ok := am[k]
				if !ok || !shape(av, v) {
					return false
				}
			}
		}
		return true
	}
	if !shape(a, b) {
		return errRenewal
	}
	return nil
}
func completionID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "renewal_" + hex.EncodeToString(b[:]), nil
}
func completionHashOK(s string) bool { return clientBindingHash.MatchString(s) }
func completionLegacyValid(t renewalTicket) bool {
	return t.Version == 1 && renewalTicketID.MatchString(t.ID) && t.Operation == "completion_renewal" && completionHashOK(t.Binding) && completionHashOK(t.RequestDigest) && completionHashOK(t.ReviewDigest) && !t.IssuedAt.IsZero() && t.ExpiresAt.Sub(t.IssuedAt) == clientResumeTTL
}
func completionSlotValid(s completionSlot) bool {
	if s.Version != 2 || s.Operation != "completion_renewal" || s.Serial == 0 || !renewalTicketID.MatchString(s.ID) || !completionHashOK(s.Authority) || !completionHashOK(s.RequestDigest) || !completionHashOK(s.Before) || s.BeforeAt.IsZero() || s.IssuedAt.IsZero() {
		return false
	}
	if s.Kind != "delegated" && s.Kind != "direct" {
		return false
	}
	if s.Principal != "" && !transferThreadID.MatchString(s.Principal) {
		return false
	}
	if s.Kind == "delegated" && (s.Principal == "" || !s.ExpiresAt.After(s.IssuedAt) || s.ExpiresAt.Sub(s.IssuedAt) > completionGrantTTL) {
		return false
	}
	if s.Kind == "direct" && !s.ExpiresAt.IsZero() {
		return false
	}
	if s.Ticket != nil && (!completionLegacyValid(*s.Ticket) || s.Ticket.RequestDigest != s.RequestDigest || s.Origin == nil || s.Origin.Caller != s.Principal) {
		return false
	}
	if s.Origin != nil && ((s.Origin.Supervisor == "") != (s.Origin.SupervisorIdentity == "") || (s.Origin.Supervisor != "" && (!filepath.IsAbs(s.Origin.Supervisor) || len(s.Origin.Supervisor) > 4096 || !utf8.ValidString(s.Origin.Supervisor) || strings.ContainsRune(s.Origin.Supervisor, 0) || !completionHashOK(s.Origin.SupervisorIdentity)))) {
		return false
	}
	if s.Origin != nil && s.Origin.Caller != s.Principal {
		return false
	}
	if s.Previous != nil {
		p := s.Previous
		if p.Outcome == "legacy_cancelled" {
			if s.Serial != 1 || p.Serial != 0 || p.Legacy == nil || !completionLegacyValid(*p.Legacy) || p.Legacy.Consumed || p.ID != p.Legacy.ID {
				return false
			}
		} else if (p.Outcome != "applied_confirmed" && p.Outcome != "cancelled_before_consumption") || p.Serial == 0 || p.Serial != s.Serial-1 || p.Legacy != nil || !renewalTicketID.MatchString(p.ID) {
			return false
		}
		if !completionHashOK(p.RequestDigest) {
			return false
		}
		if p.Legacy == nil {
			if !completionHashOK(p.Authority) || !completionHashOK(p.Before) {
				return false
			}
			if p.Outcome == "applied_confirmed" {
				if !completionHashOK(p.Result) || p.ResultAt.IsZero() {
					return false
				}
			} else if p.Result != "" || !p.ResultAt.IsZero() {
				return false
			}
		} else if p.RequestDigest != p.Legacy.RequestDigest || p.Authority != "" || p.Before != "" || p.Result != "" || !p.ResultAt.IsZero() {
			return false
		}
		if !completionHashOK(p.RecordDigest) || !completionHashOK(s.HistoryDigest) || p.At.IsZero() {
			return false
		}
	} else if s.Serial != 1 || s.HistoryDigest != "" {
		return false
	}
	if !s.TerminalAt.IsZero() && s.TerminalAt.Before(s.IssuedAt) {
		return false
	}
	switch s.Status {
	case "active":
		return s.Result == "" && s.ResultAt.IsZero() && s.TerminalAt.IsZero() && (s.Ticket == nil || !s.Ticket.Consumed)
	case "cancelled_before_consumption":
		return s.Result == "" && s.ResultAt.IsZero() && !s.TerminalAt.IsZero() && (s.Ticket == nil || !s.Ticket.Consumed)
	case "consumed_unconfirmed":
		return s.Ticket != nil && s.Ticket.Consumed && s.Result == "" && s.ResultAt.IsZero() && s.TerminalAt.IsZero()
	case "applied_confirmed":
		return s.Ticket != nil && s.Ticket.Consumed && completionHashOK(s.Result) && s.ResultAt.After(s.BeforeAt) && !s.TerminalAt.IsZero()
	}
	return false
}

type completionSlotRead struct {
	digest string
	v1     *renewalTicket
	v2     *completionSlot
}

func readCompletionSlot(dir string) (completionSlotRead, error) {
	var out completionSlotRead
	if registry.CheckDirectory(dir) != nil {
		return out, errRenewal
	}
	raw, err := renewalRead(filepath.Join(dir, renewalTicketFile), completionSlotLimit)
	if errors.Is(err, os.ErrNotExist) {
		out.digest = "absent"
		return out, nil
	}
	if err != nil {
		return out, errRenewal
	}
	out.digest = freezeDigest(raw)
	var tag struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(raw, &tag) != nil {
		return out, errRenewal
	}
	switch tag.Version {
	case 1:
		t, err := loadRenewalTicket(dir)
		if err != nil {
			return out, errRenewal
		}
		out.v1 = &t
	case 2:
		var s completionSlot
		if completionDecode(raw, &s) != nil || !completionSlotValid(s) {
			return out, errRenewal
		}
		out.v2 = &s
	default:
		return out, errRenewal
	}
	return out, nil
}

// Caller holds registry, tick and control locks. Readback, not retry, resolves a
// lost response. Close+rename is a process-crash boundary, not power-loss safety.
func saveCompletionSlot(dir, expected string, s completionSlot) error {
	if !completionSlotValid(s) {
		return errRenewal
	}
	b, err := json.Marshal(s)
	if err != nil || len(b) > completionSlotLimit {
		return errRenewal
	}
	current, err := readCompletionSlot(dir)
	if err != nil || current.digest != expected {
		return errRenewal
	}
	f, err := os.CreateTemp(dir, ".completion-renewal-v2-*")
	if err != nil {
		return errCompletionUnpublished
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err == nil {
		var n int
		n, err = f.Write(b)
		if n != len(b) {
			err = io.ErrShortWrite
		}
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errCompletionUnpublished
	}
	if os.Rename(f.Name(), filepath.Join(dir, renewalTicketFile)) != nil {
		if after, readErr := readCompletionSlot(dir); readErr == nil && after.digest == expected {
			return errCompletionUnpublished
		}
		return errRenewal
	}
	return nil
}
func completionPredecessor(r completionSlotRead, ctl control.File) (uint64, *completionReceipt, string, error) {
	if r.v1 != nil {
		if r.v1.Consumed {
			return 0, nil, "", errRenewal
		}
		p := &completionReceipt{ID: r.v1.ID, Outcome: "legacy_cancelled", RecordDigest: r.digest, RequestDigest: r.v1.RequestDigest, At: ctl.UpdatedAt, Legacy: r.v1}
		return 1, p, renewalHash(p), nil
	}
	if r.v2 == nil {
		return 1, nil, "", nil
	}
	s := r.v2
	if s.Serial == math.MaxUint64 || (s.Status != "applied_confirmed" && s.Status != "cancelled_before_consumption") {
		return 0, nil, "", errRenewal
	}
	if s.Status == "applied_confirmed" && (renewalHash(ctl) == s.Before || !ctl.UpdatedAt.After(s.ResultAt)) {
		return 0, nil, "", errRenewal
	}
	p := &completionReceipt{Serial: s.Serial, ID: s.ID, Outcome: s.Status, RecordDigest: r.digest, RequestDigest: s.RequestDigest, Authority: s.Authority, Before: s.Before, Result: s.Result, ResultAt: s.ResultAt, At: s.TerminalAt}
	return s.Serial + 1, p, renewalHash(struct {
		Old     string
		Receipt *completionReceipt
	}{s.HistoryDigest, p}), nil
}

// Faults are test-only, nil in production, and cannot grant admission.
type completionDelegationFaults struct {
	BeforePublish func() error
	AfterConsume  func() error
	BeforeSave    func() error
	AfterSave     func(control.File) error
	SaveSlot      func(string, string, completionSlot) error
}
type completionContext struct {
	directory     string
	entry         registry.Entry
	cfg           *config.Config
	request       renewalRequest
	requestPath   string
	requestDigest string
	ctx           context.Context
}

func (c completionContext) observe(caller string, admit func(control.File, string) error) (string, string, control.File, renewalReview, error) {
	if c.ctx.Err() != nil {
		return "", "", control.File{}, renewalReview{}, errRenewal
	}
	current, ok := clientEntry(c.directory, c.entry.ID)
	if !ok || current != c.entry || c.cfg.CheckSources() != nil {
		return "", "", control.File{}, renewalReview{}, errRenewal
	}
	if _, ok = clientConfig(c.entry); !ok {
		return "", "", control.File{}, renewalReview{}, errRenewal
	}
	raw, err := renewalRead(c.requestPath, 32768)
	var req renewalRequest
	if err != nil || !utf8.Valid(raw) || renewalDecode(raw, &req, false) != nil || !validRenewalRequest(req) || renewalHash(req) != c.requestDigest {
		return "", "", control.File{}, renewalReview{}, errRenewal
	}
	return renewalObservation(c.entry, c.cfg, caller, c.request, admit)
}
func withCompletionContext(ctx context.Context, directory, id, path string, fn func(completionContext) error) error {
	if !freezeSupported() {
		return errRenewal
	}
	var req renewalRequest
	if path != "" {
		raw, err := renewalRead(path, 32768)
		if err != nil || !utf8.Valid(raw) || renewalDecode(raw, &req, false) != nil || !validRenewalRequest(req) {
			return errRenewal
		}
	}
	dir, err := registryDirectory(directory)
	if err != nil {
		return errRenewal
	}
	return registry.WithEntry(dir, id, func(entry registry.Entry) error {
		cfg, ok := clientConfig(entry)
		if !ok {
			return errRenewal
		}
		tick, err := lock.Acquire(entry.StateDir)
		if err != nil {
			return err
		}
		defer tick.Release()
		return fn(completionContext{dir, entry, cfg, req, path, renewalHash(req), ctx})
	})
}
func completionIssuer() error {
	_, err := completionOrigin(os.LookupEnv, completionDirectory, "", true)
	return err
}
func completionNamedAdmission(caller string) func(control.File, string) error {
	return func(ctl control.File, thread string) error {
		if !transferThreadID.MatchString(caller) || !transferThreadID.MatchString(thread) {
			return errRenewal
		}
		if control.CheckOwner(ctl, "", false) != nil {
			return errRenewal
		}
		return control.CheckHoldClearer(control.HoldClearer{Caller: caller, TargetThread: thread})
	}
}
func completionIssueObservation(c completionContext, delegate string) (string, control.File, string, uint64, string, error) {
	if completionIssuer() != nil {
		return "", control.File{}, "", 0, "", errRenewal
	}
	target := ""
	_, authority, ctl, _, err := c.observe(delegate, func(ctl control.File, thread string) error {
		target = thread
		return completionNamedAdmission(delegate)(ctl, thread)
	})
	owner := "known_absent"
	var generation uint64
	if ctl.Ownership != nil {
		owner = "present_bb"
		generation = ctl.Ownership.Generation
	}
	return authority, ctl, owner, generation, target, err
}

func completionDelegation(ctx context.Context, directory, id, op, path, reviewPath, expect, delegate, operationID string, expiry time.Time, now func() time.Time, fault completionDelegationFaults) (completionDelegationReport, int) {
	r := completionDelegationReport{Version: 2, Outcome: "refused", Issues: []string{}}
	if !freezeSupported() {
		r.Issues = append(r.Issues, "unsupported_platform")
		return r, exitFailed
	}
	if completionIssuer() != nil {
		r.Issues = append(r.Issues, "external_issuer_required")
		return r, exitFailed
	}
	save := saveCompletionSlot
	if fault.SaveSlot != nil {
		save = fault.SaveSlot
	}
	var supplied completionIssueReview
	if op == "issue-completion-delegation" {
		raw, err := renewalRead(reviewPath, completionSlotLimit)
		if err != nil || completionDecode(raw, &supplied) != nil || supplied.Version != 2 || supplied.Operation != "completion_delegation_review" || !completionHashOK(expect) || renewalHash(supplied) != expect {
			r.Issues = append(r.Issues, "review_unavailable")
			return r, exitFailed
		}
		delegate = supplied.Delegate
		expiry = supplied.GrantExpiresAt
	}
	err := withCompletionContext(ctx, directory, id, path, func(c completionContext) error {
		held, err := lock.AcquireNamed(c.entry.StateDir, lock.Control)
		if err != nil {
			return err
		}
		defer held.Release()
		slot, err := readCompletionSlot(c.entry.StateDir)
		if err != nil {
			return err
		}
		at := now().UTC()
		if op == "revoke-completion-delegation" {
			if slot.v2 == nil || slot.v2.ID != operationID || slot.digest != expect || slot.v2.Status != "active" || (slot.v2.Ticket != nil && slot.v2.Ticket.Consumed) {
				return errRenewal
			}
			// Revocation grants no control effect and must remain possible after source
			// or control drift; registration/config identity and exact slot still bind it.
			if fault.BeforePublish != nil {
				if err := fault.BeforePublish(); err != nil {
					return err
				}
			}
			if ctx.Err() != nil || completionIssuer() != nil {
				return errRenewal
			}
			s := *slot.v2
			s.Status = "cancelled_before_consumption"
			s.TerminalAt = at
			if publishErr := save(c.entry.StateDir, slot.digest, s); publishErr != nil {
				if errors.Is(publishErr, errCompletionUnpublished) {
					return publishErr
				}
				r.Outcome = "publication_unknown"
				return errRenewal
			}
			r.Outcome = "cancelled_before_consumption"
			r.Delegation = s.ID
			r.RecordDigest = renewalHash(s)
			return nil
		}
		authority, ctl, owner, generation, target, err := completionIssueObservation(c, delegate)
		if err != nil {
			return err
		}
		if at.IsZero() || !expiry.After(at) || expiry.Sub(at) > completionGrantTTL {
			return errRenewal
		}
		serial, previous, history, err := completionPredecessor(slot, ctl)
		if err != nil {
			return err
		}
		ownerThread := ""
		if ctl.Ownership != nil {
			ownerThread = ctl.Ownership.ThreadID
		}
		review := completionIssueReview{2, "completion_delegation_review", id, renewalHash(c.directory), slot.digest, authority, c.requestDigest, delegate, renewalHash(ctl), ctl.UpdatedAt, owner, ownerThread, target, generation, at, at.Add(clientResumeTTL), expiry, slot.v1 != nil}
		if op == "issue-completion-delegation" {
			if at.Before(supplied.CapturedAt) || !at.Before(supplied.ReviewExpiresAt) || supplied.ReviewExpiresAt.Sub(supplied.CapturedAt) != clientResumeTTL || expiry.Sub(supplied.CapturedAt) > completionGrantTTL {
				return errRenewal
			}
			review.CapturedAt = supplied.CapturedAt
			review.ReviewExpiresAt = supplied.ReviewExpiresAt
			if review != supplied {
				return errRenewal
			}
		} else if op != "review-completion-delegation" {
			return errRenewal
		}
		if fault.BeforePublish != nil {
			if err := fault.BeforePublish(); err != nil {
				return err
			}
		}
		again, againCtl, _, _, _, err := completionIssueObservation(c, delegate)
		fresh, readErr := readCompletionSlot(c.entry.StateDir)
		finalAt := now().UTC()
		if err != nil || readErr != nil || fresh.digest != slot.digest || again != authority || renewalHash(againCtl) != review.Before || finalAt.Before(review.CapturedAt) || !finalAt.Before(review.ReviewExpiresAt) || !finalAt.Before(expiry) {
			return errRenewal
		}
		if op == "review-completion-delegation" {
			r.Outcome = "reviewed"
			r.Review = &review
			r.ReviewDigest = renewalHash(review)
			return nil
		}
		grantID, err := completionID()
		if err != nil {
			return err
		}
		if previous != nil && previous.Legacy != nil {
			previous.At = finalAt
			history = renewalHash(previous)
		}
		s := completionSlot{Version: 2, Operation: "completion_renewal", Serial: serial, ID: grantID, Kind: "delegated", Status: "active", Principal: delegate, Authority: authority, RequestDigest: c.requestDigest, Before: review.Before, BeforeAt: ctl.UpdatedAt, IssuedAt: finalAt, ExpiresAt: expiry, Previous: previous, HistoryDigest: history}
		if publishErr := save(c.entry.StateDir, slot.digest, s); publishErr != nil {
			if errors.Is(publishErr, errCompletionUnpublished) {
				return publishErr
			}
			r.Outcome = "publication_unknown"
			return errRenewal
		}
		r.Outcome = "issued"
		r.Delegation = s.ID
		r.RecordDigest = renewalHash(s)
		return nil
	})
	if err != nil {
		r.Issues = append(r.Issues, "binding_or_operation_unavailable")
		if errors.Is(err, lock.ErrHeld) {
			return r, exitSkipped
		}
		return r, exitFailed
	}
	return r, exitOK
}

func completionExecutionObservation(c completionContext, s completionSlot, delegation string) (string, string, control.File, renewalReview, completionOriginValue, error) {
	o, err := completionOrigin(os.LookupEnv, completionDirectory, c.entry.StateDir, false)
	if err != nil {
		return "", "", control.File{}, renewalReview{}, o, err
	}
	admit := func(ctl control.File, thread string) error {
		if err := control.CheckHoldClearer(control.HoldClearer{Caller: o.Caller, TargetThread: thread}); err != nil {
			return err
		}
		if delegation != "" {
			if s.Kind != "delegated" || s.ID != delegation || s.Principal != o.Caller {
				return errRenewal
			}
			return completionNamedAdmission(o.Caller)(ctl, thread)
		}
		if s.Kind == "delegated" {
			return errRenewal
		}
		return control.CheckOwner(ctl, o.Caller, false)
	}
	b, a, ctl, review, err := c.observe(o.Caller, admit)
	if err != nil {
		return "", "", ctl, review, o, err
	}
	b = renewalHash(struct {
		Binding string
		Origin  completionOriginValue
	}{b, o})
	return b, a, ctl, review, o, nil
}
func completionActiveTime(s completionSlot, at time.Time) bool {
	return !at.Before(s.IssuedAt) && (s.Kind == "direct" || at.Before(s.ExpiresAt))
}

func completionRenewalV2(ctx context.Context, directory, id, op, path, ticket, expect, delegation string, private bool, now func() time.Time, fault completionDelegationFaults) (renewalReport, int) {
	r := renewalReport{Version: 2, RegistrationID: id, Outcome: "refused", ControlSave: "not_attempted", Issues: []string{}}
	if !freezeSupported() {
		r.Issues = append(r.Issues, "unsupported_platform")
		return r, exitFailed
	}
	save := saveCompletionSlot
	if fault.SaveSlot != nil {
		save = fault.SaveSlot
	}
	err := withCompletionContext(ctx, directory, id, path, func(c completionContext) error {
		if op == "prepare-completion-renewal" {
			held, err := lock.AcquireNamed(c.entry.StateDir, lock.Control)
			if err != nil {
				return err
			}
			defer held.Release()
			old, err := readCompletionSlot(c.entry.StateDir)
			if err != nil || old.v2 == nil {
				return errRenewal
			}
			s := *old.v2
			if s.Status == "consumed_unconfirmed" {
				return errRenewal
			}
			freshOperation := s.Status != "active"
			observed := s
			if freshOperation && delegation == "" {
				observed.Kind = "direct"
			}
			b, a, ctl, review, origin, err := completionExecutionObservation(c, observed, delegation)
			if err != nil {
				return err
			}
			at := now().UTC()
			if freshOperation {
				if delegation != "" {
					return errRenewal
				}
				serial, previous, history, err := completionPredecessor(old, ctl)
				if err != nil {
					return err
				}
				operationID, err := completionID()
				if err != nil {
					return err
				}
				s = completionSlot{Version: 2, Operation: "completion_renewal", Serial: serial, ID: operationID, Kind: "direct", Status: "active", Principal: origin.Caller, Authority: a, RequestDigest: c.requestDigest, Before: renewalHash(ctl), BeforeAt: ctl.UpdatedAt, IssuedAt: at, Previous: previous, HistoryDigest: history}
			} else if !completionActiveTime(s, at) || a != s.Authority || c.requestDigest != s.RequestDigest || s.Principal != origin.Caller || (s.Origin != nil && *s.Origin != origin) {
				return errRenewal
			}
			// Refresh only the ticket of this exact unconsumed operation. It cannot
			// silently abandon an authority binding or create a terminal predecessor.
			if s.Ticket != nil && s.Ticket.Consumed {
				return errRenewal
			}
			ticketID, err := completionID()
			if err != nil {
				return err
			}
			reviewDigest := renewalHash(struct {
				Binding   string
				Review    renewalReview
				Operation string
				Serial    uint64
			}{b, review, s.ID, s.Serial})
			s.Origin = &origin
			s.Ticket = &renewalTicket{1, ticketID, "completion_renewal", b, c.requestDigest, reviewDigest, at, at.Add(clientResumeTTL), false}
			if fault.BeforePublish != nil {
				if err := fault.BeforePublish(); err != nil {
					return err
				}
			}
			again, authority, _, _, nextOrigin, err := completionExecutionObservation(c, s, delegation)
			if err != nil || again != b || authority != a || nextOrigin != origin || !completionActiveTime(s, now().UTC()) || !now().UTC().Before(s.Ticket.ExpiresAt) {
				return errRenewal
			}
			if publishErr := save(c.entry.StateDir, old.digest, s); publishErr != nil {
				if errors.Is(publishErr, errCompletionUnpublished) {
					return publishErr
				}
				r.Outcome = "ticket_publication_unknown"
				return errRenewal
			}
			r.Outcome = "prepared"
			r.Ticket = ticketID
			r.ReviewDigest = reviewDigest
			r.ExpiresAt = &s.Ticket.ExpiresAt
			if private {
				review.Scope = &c.request
				review.Historical = &ctl
			}
			r.Review = &review
			return nil
		}
		if op != "apply-completion-renewal" {
			return errRenewal
		}
		var consumed completionSlot
		var consumedDigest string
		var origin completionOriginValue
		saved, saveErr := updateControlFromAnnotated(c.entry.StateDir, "completion_renewal", "", func(f *control.File) error {
			old, err := readCompletionSlot(c.entry.StateDir)
			if err != nil || old.v2 == nil {
				return errRenewal
			}
			s := *old.v2
			if s.Status != "active" || s.Ticket == nil || s.Ticket.Consumed || s.Ticket.ID != ticket || s.Ticket.ReviewDigest != expect || !completionHashOK(expect) {
				return errRenewal
			}
			b, a, ctl, _, o, err := completionExecutionObservation(c, s, delegation)
			at := now().UTC()
			t := s.Ticket
			if err != nil || !reflect.DeepEqual(ctl, *f) || s.Origin == nil || *s.Origin != o || s.Principal != o.Caller || a != s.Authority || c.requestDigest != s.RequestDigest || b != t.Binding || at.Before(t.IssuedAt) || !at.Before(t.ExpiresAt) || !completionActiveTime(s, at) {
				return errRenewal
			}
			origin = o
			s.Status = "consumed_unconfirmed"
			s.Ticket.Consumed = true
			if publishErr := save(c.entry.StateDir, old.digest, s); publishErr != nil {
				if errors.Is(publishErr, errCompletionUnpublished) {
					return publishErr
				}
				r.Outcome = "consumption_unknown"
				return errRenewal
			}
			consumed = s
			consumedDigest = renewalHash(s)
			r.Outcome = "consumed_unconfirmed"
			if fault.AfterConsume != nil {
				if err := fault.AfterConsume(); err != nil {
					return err
				}
			}
			verify := func() error {
				current, e := readCompletionSlot(c.entry.StateDir)
				again, authority, checked, _, currentOrigin, err := completionExecutionObservation(c, s, delegation)
				at := now().UTC()
				if e != nil || current.digest != consumedDigest || err != nil || again != b || authority != a || currentOrigin != origin || !reflect.DeepEqual(checked, *f) || !completionActiveTime(s, at) || at.Before(t.IssuedAt) || !at.Before(t.ExpiresAt) {
					return errRenewal
				}
				return nil
			}
			if err := verify(); err != nil {
				return err
			}
			next, err := control.RenewCompletion(*f)
			if err != nil {
				return err
			}
			restored := next
			restored.Completed = f.Completed
			if !reflect.DeepEqual(restored, *f) {
				return errRenewal
			}
			if fault.BeforeSave != nil {
				if err := fault.BeforeSave(); err != nil {
					return err
				}
			}
			if err := verify(); err != nil {
				return err
			}
			*f = next
			r.ControlSave = "unconfirmed"
			r.Outcome = "control_save_unknown"
			return nil
		}, func(_ control.File, change *incident.ControlChange) {
			if origin.Caller == "" {
				change.Caller = "terminal"
			} else {
				change.Caller = origin.Caller
			}
		})
		if saveErr != nil && !errors.Is(saveErr, errControlHistory) {
			return saveErr
		}
		// Use THIS positively acknowledged result, never a later control read.
		r.ControlSave = "confirmed"
		r.Outcome = "consumed_unconfirmed"
		if fault.AfterSave != nil {
			if err := fault.AfterSave(saved); err != nil {
				return err
			}
		}
		held, err := lock.AcquireNamed(c.entry.StateDir, lock.Control)
		if err != nil {
			return err
		}
		defer held.Release()
		currentOrigin, err := completionOrigin(os.LookupEnv, completionDirectory, c.entry.StateDir, false)
		if ctx.Err() != nil || err != nil || currentOrigin != origin || saved.Completed || !saved.UpdatedAt.After(consumed.BeforeAt) {
			return errRenewal
		}
		consumed.Status = "applied_confirmed"
		consumed.Result = renewalHash(saved)
		consumed.ResultAt = saved.UpdatedAt
		consumed.TerminalAt = now().UTC()
		if save(c.entry.StateDir, consumedDigest, consumed) != nil {
			r.Outcome = "receipt_publication_unknown"
			return errRenewal
		}
		r.Outcome = "completion_withdrawn"
		if errors.Is(saveErr, errControlHistory) {
			r.Outcome = "completion_withdrawn_with_history_gap"
			r.Issues = append(r.Issues, "incident_history_unavailable")
		}
		return nil
	})
	if err != nil {
		r.Issues = append(r.Issues, "binding_or_operation_unavailable")
		if errors.Is(err, lock.ErrHeld) {
			return r, exitSkipped
		}
		return r, exitFailed
	}
	if len(r.Issues) > 0 {
		return r, exitFailed
	}
	return r, exitOK
}

// A read-only routing hint. Every selected implementation validates its own slot
// under locks. Legacy writers refuse a racing v2 promotion rather than erase it.
func completionRenewalDispatch(ctx context.Context, directory, id, op, path, ticket, expect, delegation string, private bool) (renewalReport, int) {
	if freezeSupported() {
		dir, err := registryDirectory(directory)
		if err == nil {
			if entry, ok := clientEntry(dir, id); ok {
				slot, e := readCompletionSlot(entry.StateDir)
				if e == nil && slot.v2 != nil {
					return completionRenewalV2(ctx, directory, id, op, path, ticket, expect, delegation, private, time.Now, completionDelegationFaults{})
				}
			}
		}
	}
	if delegation != "" {
		return renewalReport{Version: 2, RegistrationID: id, Outcome: "refused", ControlSave: "not_attempted", Issues: []string{"delegation_unavailable"}}, exitFailed
	}
	return completionRenewal(ctx, directory, id, op, path, ticket, expect, os.Getenv("BB_THREAD_ID"), private, time.Now, renewalFaults{})
}

func completionDelegationCommand(e env, args []string) int {
	fs := flag.NewFlagSet("client "+args[0], flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	directory := fs.String("directory", "", "private registry directory")
	id := fs.String("id", "", "registration ID")
	path := fs.String("request-file", "", "absolute private current-scope request JSON")
	reviewPath := fs.String("issue-review-file", "", "absolute private returned review envelope JSON")
	expect := fs.String("expect-review", "", "exact issue-review digest")
	record := fs.String("expect-record", "", "exact canonical slot digest for cancellation")
	delegate := fs.String("delegate-bb-thread", "", "named non-target BB delegate")
	operation := fs.String("delegation", "", "exact grant or direct operation ID to cancel")
	expiry := fs.String("expires-at", "", "explicit RFC3339 grant expiry, at most24h")
	asJSON := fs.Bool("json", false, "print structured result")
	if err := fs.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("client: invalid completion delegation arguments")
		return exitUsage
	}
	var expires time.Time
	valid := fs.NArg() == 0 && clientRegistrationID.MatchString(*id)
	switch args[0] {
	case "review-completion-delegation":
		var err error
		expires, err = time.Parse(time.RFC3339Nano, *expiry)
		valid = valid && err == nil && filepath.IsAbs(*path) && transferThreadID.MatchString(*delegate) && *reviewPath == "" && *expect == "" && *record == "" && *operation == ""
	case "issue-completion-delegation":
		valid = valid && filepath.IsAbs(*path) && filepath.IsAbs(*reviewPath) && completionHashOK(*expect) && *delegate == "" && *expiry == "" && *record == "" && *operation == ""
	case "revoke-completion-delegation":
		valid = valid && *path == "" && *reviewPath == "" && *expect == "" && *delegate == "" && *expiry == "" && completionHashOK(*record) && renewalTicketID.MatchString(*operation)
		*expect = *record
	default:
		valid = false
	}
	if !valid {
		e.errf("client: invalid completion delegation arguments; see command --help")
		return exitUsage
	}
	r, code := completionDelegation(e.ctx, *directory, *id, args[0], *path, *reviewPath, *expect, *delegate, *operation, expires, time.Now, completionDelegationFaults{})
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(r) != nil {
			return exitFailed
		}
	} else {
		b, _ := json.MarshalIndent(r, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
	}
	return code
}
