package probe

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/winbatch"
)

var (
	ErrACPNotRunnable  = errors.New("acp: the agent could not be started")
	ErrACPTimedOut     = errors.New("acp: the agent did not answer initialize in time")
	ErrACPAuthRequired = errors.New("acp: the agent answered initialize with authentication required")
	ErrACPHandshake    = errors.New("acp: the agent's answer to initialize was missing or malformed")
)

const acpAgentInfoLimit = 64

type ACPCapabilities struct {
	ProtocolVersion int
	Resume          bool
	LoadSession     bool
	Quota           bool
	AuthStatus      bool
	AgentName       string
	AgentVersion    string
}

func ReadACPCapabilities(ctx context.Context, command []string, extraEnv map[string]string, workdir string) (ACPCapabilities, error) {
	if len(command) == 0 || strings.TrimSpace(command[0]) == "" {
		return ACPCapabilities{}, ErrACPNotRunnable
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
		return ACPCapabilities{}, ErrACPNotRunnable
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return ACPCapabilities{}, ErrACPNotRunnable
	}
	winbatch.Quote(cmd)
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return ACPCapabilities{}, ErrACPNotRunnable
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

	caps, err := acpCapabilitiesFromStream(ctx, stdout, stdin)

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
	if ctx.Err() != nil {
		return ACPCapabilities{}, ErrACPTimedOut
	}
	return caps, err
}

func acpCapabilitiesFromStream(ctx context.Context, r io.Reader, w io.Writer) (ACPCapabilities, error) {
	reply, err := acpProbeCall(ctx, bufio.NewReaderSize(r, 4096), w, "keepgoing-init", "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]string{"name": "keepgoing", "version": "unreleased"},
	})
	if err != nil {
		return ACPCapabilities{}, ErrACPHandshake
	}
	if reply.rpcErr != nil {
		if code, ok := acpProbeErrorCode(reply.rpcErr); ok && code == acpProbeAuthRequiredCode {
			return ACPCapabilities{}, ErrACPAuthRequired
		}
		return ACPCapabilities{}, ErrACPHandshake
	}
	return acpCapabilitiesFromInitialize(reply.result)
}

func acpCapabilitiesFromInitialize(result map[string]json.RawMessage) (ACPCapabilities, error) {
	var caps ACPCapabilities
	if json.Unmarshal(result["protocolVersion"], &caps.ProtocolVersion) != nil || caps.ProtocolVersion < 1 {
		return ACPCapabilities{}, ErrACPHandshake
	}
	if info, err := acpProbeObject(result["agentInfo"]); err == nil {
		caps.AgentName = acpAgentInfoText(info, "name")
		caps.AgentVersion = acpAgentInfoText(info, "version")
	}
	if caps.ProtocolVersion != 1 {
		return caps, nil
	}
	advertised, err := acpProbeObject(result["agentCapabilities"])
	if err != nil {
		if _, present := result["agentCapabilities"]; present {
			return ACPCapabilities{}, ErrACPHandshake
		}
		return caps, nil
	}
	if sessions, err := acpProbeObject(advertised["sessionCapabilities"]); err == nil {
		_, err = acpProbeObject(sessions["resume"])
		caps.Resume = err == nil
	}
	caps.LoadSession = string(advertised["loadSession"]) == "true"
	_, err = acpProbeObject(advertised["quota"])
	caps.Quota = err == nil
	_, authErr := acpProbeObject(advertised["auth"])
	_, authStatusErr := acpProbeObject(advertised["authStatus"])
	caps.AuthStatus = authErr == nil || authStatusErr == nil
	return caps, nil
}

func acpAgentInfoText(info map[string]json.RawMessage, key string) string {
	var s string
	if !acpProbeString(info, key, &s) || s == "" || len(s) > acpAgentInfoLimit || !utf8.ValidString(s) {
		return ""
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return ""
		}
	}
	return s
}
