package runner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/winbatch"
)

const envTurnACP = "KEEPGOING_RUN_TURN_ACP"

const antigravityStderrLimit = 64 << 10

type antigravityTurnSpec struct {
	Turn        string `json:"turn"`
	HandshakeMs int64  `json:"handshakeMs"`
	ExitMs      int64  `json:"exitMs"`
	CancelMs    int64  `json:"cancelMs"`
	WriteMs     int64  `json:"writeMs"`
	Model       string `json:"model,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Effort      string `json:"effort,omitempty"`
	Profile     string `json:"profile,omitempty"`
	SignedIn    bool   `json:"signedIn,omitempty"`
}

const acpStopDrain = 2 * time.Second

type antigravityPipeWriter struct {
	w        *os.File
	timeout  time.Duration
	onTrip   func()
	mu       sync.Mutex
	armed    string
	prompted string
}

func (p *antigravityPipeWriter) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_ = p.w.SetWriteDeadline(time.Now().Add(p.timeout))
	timer := time.AfterFunc(p.timeout, p.onTrip)
	n, err := p.w.Write(b)
	timer.Stop()
	_ = p.w.SetWriteDeadline(time.Time{})
	if p.armed != "" && err == nil && n == len(b) {
		p.prompted, p.armed = p.armed, ""
	}
	return n, err
}

func (p *antigravityPipeWriter) armPrompt(session string) {
	p.mu.Lock()
	p.armed = session
	p.mu.Unlock()
}

func (p *antigravityPipeWriter) cancelPrompt(deadline time.Time) bool {
	for !p.mu.TryLock() {
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
	defer p.mu.Unlock()
	if p.prompted == "" {
		return false
	}
	frame, err := acpRequest("", "session/cancel", map[string]string{"sessionId": p.prompted})
	if err != nil {
		return false
	}
	_ = p.w.SetWriteDeadline(deadline)
	n, err := p.w.Write(frame)
	_ = p.w.SetWriteDeadline(time.Time{})
	return err == nil && n == len(frame)
}

func runAntigravityACPTurn(dir string, argv []string, raw string) int {
	d := Dir(dir)
	var spec antigravityTurnSpec
	if json.Unmarshal([]byte(raw), &spec) != nil || !validStopID(spec.Turn) ||
		spec.HandshakeMs <= 0 || spec.ExitMs <= 0 || spec.CancelMs <= 0 || spec.WriteMs <= 0 {
		return 2
	}
	current := func() bool {
		turn, ok, err := d.antigravityTurn()
		return err == nil && ok && turn == spec.Turn
	}
	var agentErr *os.File
	record := func(code int) int {
		if agentErr != nil {
			agentErr.Close()
		}
		if !current() {
			return code
		}
		tmp := d.path("exit.tmp-" + spec.Turn)
		if snapshot.WriteRegular(tmp, []byte(strconv.Itoa(code)+"\n"), 0o600) == nil {
			if !current() || publishExit(dir, tmp) != nil {
				os.Remove(tmp)
			} else {
				emitTurnExitWakeHint(dir, turnExitEventID(spec.Turn))
			}
		}
		return code
	}
	turnDir := d.antigravityTurnDir(spec.Turn)
	out := antigravityOutcome{turn: spec.Turn, failed: true}
	if !current() {
		return 2
	}
	fail := func(code int) int {
		_ = turnDir.saveAntigravityOutcome(out)
		return record(code)
	}
	prompt, err := readBounded(d.path("prompt"), antigravityACPFrameLimit)
	if err != nil {
		return fail(2)
	}
	saved, err := d.antigravitySession()
	if err != nil {
		return fail(2)
	}
	if spec.Profile == "" && spec.Mode == "" && saved != "" {
		set, err := d.antigravityModeSet(saved)
		if err != nil {
			return fail(2)
		}
		if set {
			_ = turnDir.saveAntigravityFacts(antigravityFacts{turn: spec.Turn, modeFailure: "mode_reset_required", endedAt: time.Now()})
			return fail(2)
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(2)
	}
	stderr, err := snapshot.OpenRegularFile(d.path("stderr"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fail(2)
	}
	defer stderr.Close()
	agentErr = stderr
	agentIn, toAgent, err := os.Pipe()
	if err != nil {
		return fail(2)
	}
	fromAgent, agentOut, err := os.Pipe()
	if err != nil {
		agentIn.Close()
		toAgent.Close()
		return fail(2)
	}
	errRead, agentErrPipe, err := os.Pipe()
	if err != nil {
		agentIn.Close()
		toAgent.Close()
		fromAgent.Close()
		agentOut.Close()
		return fail(2)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	configureAgentProcess(cmd)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = agentIn, agentOut, agentErrPipe
	cmd.Env = turnChildEnv()
	winbatch.Quote(cmd)
	err = cmd.Start()
	agentIn.Close()
	agentOut.Close()
	agentErrPipe.Close()
	if err != nil {
		toAgent.Close()
		fromAgent.Close()
		errRead.Close()
		return fail(127)
	}
	tree := newAgentTree(cmd)
	unregister := registerOwnedChildTerminator(tree.Kill)
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		_, _ = io.Copy(&limitedWriter{w: stderr, left: antigravityStderrLimit}, errRead)
	}()
	waited := make(chan error, 1)
	agentGone := make(chan struct{})
	go func() {
		waitErr := cmd.Wait()
		unregister()
		tree.MarkReaped()
		tree.Close()
		waited <- waitErr
		close(agentGone)
	}()

	abortAgent := func() {
		tree.Kill()
		_ = toAgent.Close()
		_ = fromAgent.Close()
	}

	var setupOnce, cancelOnce sync.Once
	setupDone := make(chan struct{})
	cancelStart := make(chan struct{})
	exchangeDone := make(chan struct{})
	var timers sync.WaitGroup
	timers.Add(2)
	go func() {
		defer timers.Done()
		timer := time.NewTimer(time.Duration(spec.HandshakeMs) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-setupDone:
		case <-exchangeDone:
		case <-timer.C:
			abortAgent()
		}
	}()
	go func() {
		defer timers.Done()
		select {
		case <-cancelStart:
		case <-exchangeDone:
			return
		}
		timer := time.NewTimer(time.Duration(spec.CancelMs) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-exchangeDone:
		case <-timer.C:
			abortAgent()
		}
	}()
	writer := &antigravityPipeWriter{
		w:       toAgent,
		timeout: time.Duration(spec.WriteMs) * time.Millisecond,
		onTrip:  abortAgent,
	}
	var stopping atomic.Bool
	registerOwnedChildCanceller(func() {
		stopping.Store(true)
		select {
		case <-exchangeDone:
			return
		default:
		}
		deadline := time.Now().Add(min(acpStopDrain, time.Duration(spec.CancelMs)*time.Millisecond))
		if !writer.cancelPrompt(deadline) {
			return
		}
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		select {
		case <-agentGone:
		case <-timer.C:
		}
	})
	hold := turnDir.AntigravityACPHoldCheckpoint(spec.Turn)
	checkpoint := func(ctx context.Context, c AntigravityACPCheckpoint) error {
		if stopping.Load() {
			return errAntigravityRecords
		}
		if c.BeforePrompt {
			writer.armPrompt(c.SessionID)
			setupOnce.Do(func() { close(setupDone) })
			if !current() {
				return errAntigravityRecords
			}
			if spec.Profile == "" && spec.Mode != "" {
				if err := d.saveAntigravityMode(c.SessionID, spec.Mode); err != nil {
					return err
				}
			}
		}
		err := hold(ctx, c)
		if err == nil && c.NeedsUser {
			cancelOnce.Do(func() { close(cancelStart) })
		}
		return err
	}
	var result AntigravityACPOutcome
	var exErr error
	var grok GrokACPOutcome
	switch spec.Profile {
	case ACPProfileGrok:
		grok, exErr = ExchangeGrokACP(context.Background(), fromAgent, writer, saved, cwd, string(prompt), GrokACPSettings{Model: spec.Model, Authenticate: spec.SignedIn && !d.GrokAuthLatched(), Latch: d.latchGrokAuth, Release: d.releaseGrokAuth}, checkpoint)
		result = grok.AntigravityACPOutcome
	case ACPProfileGeneric:
		result, exErr = ExchangeGenericACPWith(context.Background(), fromAgent, writer, saved, cwd, string(prompt), GenericACPSettings{Model: spec.Model, Effort: spec.Effort}, checkpoint)
	default:
		result, exErr = ExchangeAntigravityACPWith(context.Background(), fromAgent, writer, saved, cwd, string(prompt), AntigravityACPSettings{Mode: spec.Mode, Model: spec.Model, Effort: spec.Effort}, checkpoint)
	}
	close(exchangeDone)
	timers.Wait()
	if stopping.Load() {
		result, grok, exErr = AntigravityACPOutcome{SessionID: result.SessionID, Failed: true}, GrokACPOutcome{}, errAntigravityRecords
	}
	out.session, out.needsUser = result.SessionID, result.NeedsUser
	out.returned = exErr == nil && result.TurnReturned && !result.NeedsUser && !result.Failed
	out.failed = exErr != nil || result.Failed
	if !acpIdentifier(out.session) {
		out.session = ""
	}
	switch spec.Profile {
	case ACPProfileGrok:
		_ = turnDir.saveGrokFacts(grokFacts{turn: spec.Turn, rateLimited: grok.RateLimited, resetsAt: grok.QuotaReset, signInNeeded: grok.SignInNeeded, modelMismatch: grok.ModelMismatch, refused: grok.Refused})
	case ACPProfileGeneric:
		_ = turnDir.saveGenericACPFacts(genericACPFacts{turn: spec.Turn, refused: result.Refused, authRequired: result.AuthRequired, sessionNotFound: result.SessionNotFound, quotaExceeded: result.QuotaExceeded, quotaResetsAt: result.QuotaResetsAt, noSessionCapability: result.NoSessionCapability, unsupportedProtocolVersion: result.UnsupportedProtocolVersion, optionUnavailable: result.OptionUnavailable})
	default:
		_ = turnDir.saveAntigravityFacts(antigravityFacts{turn: spec.Turn, model: result.Model, refused: result.Refused, modelBlocked: result.ModelBlocked, modeFailure: result.ModeFailure, promptError: result.PromptError, errorCode: result.ErrorCode, endedAt: time.Now(), quotaExceeded: result.QuotaExceeded, quotaResetsAt: result.QuotaResetsAt, authRequired: result.AuthRequired, sessionNotFound: result.SessionNotFound, unopenable: result.Unopenable})
	}
	_ = turnDir.saveACPUnknownKinds(spec.Turn, result.UnknownKinds, result.UnnamedKinds)
	saveErr := turnDir.saveAntigravityOutcome(out)

	_ = toAgent.Close()
	go func() { _, _ = io.Copy(io.Discard, fromAgent) }()
	code := -1
	timer := time.NewTimer(time.Duration(spec.ExitMs) * time.Millisecond)
	defer timer.Stop()
	select {
	case err := <-waited:
		code = exitCodeOf(err)
	case <-timer.C:
		tree.Kill()
		<-waited
	}
	_ = fromAgent.Close()
	select {
	case <-stderrDone:
	case <-time.After(100 * time.Millisecond):
		_ = errRead.Close()
		<-stderrDone
	}
	_ = errRead.Close()
	if saveErr != nil && code == 0 {
		code = 2
	}
	return record(code)
}

func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

func readBounded(path string, limit int64) ([]byte, error) {
	f, err := snapshot.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, errors.New("runner: input exceeds its limit")
	}
	return b, nil
}
