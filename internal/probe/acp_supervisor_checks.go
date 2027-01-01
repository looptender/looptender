package probe

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/winbatch"
)

const (
	ACPCheckPass       = "pass"
	ACPCheckDeviates   = "deviates"
	ACPCheckNotAsked   = "not_asked"
	ACPCheckUnanswered = "unanswered"
	ACPCheckSignIn     = "sign_in_required"
	ACPCheckEnded      = "ended"
	ACPCheckUnexpected = "unexpected_message"

	acpCheckFictionalSession = "00000000-0000-4000-8000-000000000001"
	acpCheckExtensionMethod  = "_looptender/check"
	acpCheckSessionNotFound  = -32002
	acpCheckMethodNotFound   = -32601
	acpCheckQuotaExceeded    = -32003
	ACPCheckRequestLimit     = 5
)

type ACPCheck struct {
	Outcome string
	Method  string
	Code    int
	HasCode bool
}

type ACPSupervisorChecks struct {
	Capabilities     ACPCapabilities
	LostSession      ACPCheck
	UnknownExtension ACPCheck
	AuthStatus       ACPCheck
	QuotaStatus      ACPCheck
	Framing          ACPCheck
	Requests         int
}

func RunACPSupervisorChecks(ctx context.Context, command []string, extraEnv map[string]string, workdir string) (ACPSupervisorChecks, error) {
	var checks ACPSupervisorChecks
	var streamErr error
	err := withACPProbeProcess(ctx, command, extraEnv, workdir, func(r io.Reader, w io.Writer) {
		checks, streamErr = acpSupervisorChecksFromStream(ctx, r, w, workdir)
	})
	if err != nil {
		return ACPSupervisorChecks{}, err
	}
	if streamErr != nil {
		if ctx.Err() != nil {
			return ACPSupervisorChecks{}, ErrACPTimedOut
		}
		return ACPSupervisorChecks{}, streamErr
	}
	return checks, nil
}

func withACPProbeProcess(ctx context.Context, command []string, extraEnv map[string]string, workdir string, use func(io.Reader, io.Writer)) error {
	if len(command) == 0 || strings.TrimSpace(command[0]) == "" {
		return ErrACPNotRunnable
	}
	env := envvar.WithoutSupervisorSession(os.Environ())
	for k, v := range extraEnv {
		env = append(env, k+"="+v)
	}
	cmd := exec.Command(command[0], command[1:]...)
	configureACPProbeProcess(cmd)
	cmd.Dir, cmd.Env = workdir, env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return ErrACPNotRunnable
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return ErrACPNotRunnable
	}
	winbatch.Quote(cmd)
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return ErrACPNotRunnable
	}
	waited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waited)
	}()
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			killACPProbeProcess(cmd)
			_ = stdin.Close()
		case <-done:
		}
	}()

	use(stdout, stdin)

	close(done)
	_ = stdin.Close()
	go func() { _, _ = io.Copy(io.Discard, stdout) }()
	exitTimer := time.NewTimer(acpProbeExitGrace)
	select {
	case <-waited:
		exitTimer.Stop()
	case <-exitTimer.C:
		killACPProbeProcess(cmd)
		<-waited
	}
	return nil
}

func acpSupervisorChecksFromStream(ctx context.Context, r io.Reader, w io.Writer, cwd string) (ACPSupervisorChecks, error) {
	reader := bufio.NewReaderSize(r, 4096)
	notAsked := ACPCheck{Outcome: ACPCheckNotAsked}
	checks := ACPSupervisorChecks{LostSession: notAsked, UnknownExtension: notAsked, AuthStatus: notAsked, QuotaStatus: notAsked, Framing: notAsked, Requests: 1}
	reply, err := acpProbeCall(ctx, reader, w, "keepgoing-init", "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]string{"name": "keepgoing", "version": "unreleased"},
	})
	if err != nil {
		return checks, ErrACPHandshake
	}
	if reply.rpcErr != nil {
		if code, ok := acpProbeErrorCode(reply.rpcErr); ok && code == acpProbeAuthRequiredCode {
			return checks, ErrACPAuthRequired
		}
		return checks, ErrACPHandshake
	}
	caps, err := acpCapabilitiesFromInitialize(reply.result)
	if err != nil {
		return checks, err
	}
	checks.Capabilities = caps
	if caps.ProtocolVersion != 1 {
		return checks, nil
	}
	checks.Framing = ACPCheck{Outcome: ACPCheckPass}

	type step struct {
		into   *ACPCheck
		id     string
		method string
		params any
		judge  func(acpProbeReply) ACPCheck
	}
	byCode := func(want int) func(acpProbeReply) ACPCheck {
		return func(reply acpProbeReply) ACPCheck {
			if reply.rpcErr == nil {
				return ACPCheck{Outcome: ACPCheckDeviates}
			}
			code, ok := acpProbeErrorCode(reply.rpcErr)
			switch {
			case ok && code == want:
				return ACPCheck{Outcome: ACPCheckPass, Code: code, HasCode: true}
			case ok && code == acpProbeAuthRequiredCode:
				return ACPCheck{Outcome: ACPCheckSignIn, Code: code, HasCode: true}
			default:
				return ACPCheck{Outcome: ACPCheckDeviates, Code: code, HasCode: ok}
			}
		}
	}
	var steps []step
	lost := map[string]any{"sessionId": acpCheckFictionalSession, "cwd": cwd, "mcpServers": []any{}}
	switch {
	case caps.Resume:
		steps = append(steps, step{&checks.LostSession, "keepgoing-check-session", "session/resume", lost, byCode(acpCheckSessionNotFound)})
	case caps.LoadSession:
		steps = append(steps, step{&checks.LostSession, "keepgoing-check-session", "session/load", lost, byCode(acpCheckSessionNotFound)})
	}
	steps = append(steps, step{&checks.UnknownExtension, "keepgoing-check-extension", acpCheckExtensionMethod, map[string]any{}, byCode(acpCheckMethodNotFound)})
	if caps.AuthStatus {
		steps = append(steps, step{&checks.AuthStatus, "keepgoing-check-auth", "auth/status", map[string]any{}, func(reply acpProbeReply) ACPCheck {
			if reply.rpcErr != nil {
				code, ok := acpProbeErrorCode(reply.rpcErr)
				return ACPCheck{Outcome: ACPCheckDeviates, Code: code, HasCode: ok}
			}
			var status string
			_, flagged := reply.result["authenticated"]
			if acpProbeString(reply.result, "status", &status) || acpProbeString(reply.result, "state", &status) || flagged {
				return ACPCheck{Outcome: ACPCheckPass}
			}
			return ACPCheck{Outcome: ACPCheckDeviates}
		}})
	}
	if caps.Quota {
		steps = append(steps, step{&checks.QuotaStatus, "keepgoing-check-quota", "quota/status", map[string]any{}, func(reply acpProbeReply) ACPCheck {
			if reply.rpcErr == nil {
				return ACPCheck{Outcome: ACPCheckPass}
			}
			code, ok := acpProbeErrorCode(reply.rpcErr)
			switch {
			case ok && code == acpCheckQuotaExceeded:
				return ACPCheck{Outcome: ACPCheckPass, Code: code, HasCode: true}
			case ok && code == acpProbeAuthRequiredCode:
				return ACPCheck{Outcome: ACPCheckSignIn, Code: code, HasCode: true}
			default:
				return ACPCheck{Outcome: ACPCheckDeviates, Code: code, HasCode: ok}
			}
		}})
	}
	for i, s := range steps {
		if checks.Requests >= ACPCheckRequestLimit {
			break
		}
		checks.Requests++
		reply, err := acpProbeCall(ctx, reader, w, s.id, s.method, s.params)
		if err != nil {
			unanswered := ACPCheck{Outcome: ACPCheckUnanswered}
			for _, rest := range steps[i:] {
				*rest.into = unanswered
				rest.into.Method = rest.method
			}
			var unexpected acpUnexpectedMessage
			switch {
			case ctx.Err() != nil:
				checks.Framing = unanswered
			case errors.Is(err, errACPIncompleteFrame), errors.Is(err, errACPWriteFailed):
				checks.Framing = ACPCheck{Outcome: ACPCheckEnded, Method: s.method}
			case errors.As(err, &unexpected):
				checks.Framing = ACPCheck{Outcome: ACPCheckUnexpected, Method: s.method}
			default:
				checks.Framing = ACPCheck{Outcome: ACPCheckDeviates, Method: s.method}
			}
			return checks, nil
		}
		*s.into = s.judge(reply)
		s.into.Method = s.method
	}
	return checks, nil
}
