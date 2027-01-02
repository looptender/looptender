package daemoninfo

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"time"
)

type ShutdownRequest struct {
	RunID     string    `json:"runID"`
	Nonce     string    `json:"nonce"`
	StateID   string    `json:"stateID"`
	StartedAt time.Time `json:"startedAt"`
	Version   string    `json:"version"`
	Binding   string    `json:"binding"`
	Caller    string    `json:"caller"`

	Proof *ShutdownProof `json:"proof,omitempty"`
}

type ShutdownProof struct {
	ConfigPath string `json:"configPath"`
	Source     string `json:"source"`
	Controls   string `json:"controls"`
}

const shutdownProtocol = 2

type ShutdownReason string

const (
	ShutdownBusy                 ShutdownReason = "busy"
	ShutdownConfigurationChanged ShutdownReason = "configuration_changed"
	ShutdownOtherConfiguration   ShutdownReason = "other_configuration"
	ShutdownControlsChanged      ShutdownReason = "controls_changed"
	ShutdownOwnerChanged         ShutdownReason = "owner_changed"
	ShutdownTransfer             ShutdownReason = "transfer"
	ShutdownInvocationChanged    ShutdownReason = "invocation_changed"
	ShutdownRecordsUnreadable    ShutdownReason = "records_unreadable"
)

var shutdownReasonText = map[ShutdownReason]string{
	ShutdownBusy:                 "a check or another shutdown is in progress; run it again when that ends",
	ShutdownConfigurationChanged: "the configuration file changed during this request; run it again",
	ShutdownOtherConfiguration:   "the supervisor in this state directory was started from another configuration file; name that file with -c",
	ShutdownControlsChanged:      "the loop's controls, goal or active target changed during this request; run it again",
	ShutdownOwnerChanged:         "the loop belongs to another owner than this request or this supervisor; run it as the current owner",
	ShutdownTransfer:             "the loop is being transferred or was transferred; finish or recover the transfer first",
	ShutdownInvocationChanged:    "another supervisor process answered than the one this request was for; run it again",
	ShutdownRecordsUnreadable:    "the loop's control, goal or state record, or its lock, cannot be read; repair it, or end the supervisor through the terminal or service that runs it",
}

type ShutdownRefusal struct {
	Reason ShutdownReason
	Detail error
}

func (r *ShutdownRefusal) Error() string {
	text, known := shutdownReasonText[r.Reason]
	switch {
	case r.Reason == "":
		return "shutdown refused: this supervisor's build gives no reason"
	case !known:
		return "shutdown refused: the supervisor gave a reason this build does not know"
	case r.Detail != nil:
		return "shutdown refused (" + string(r.Reason) + "): " + text + " (" + r.Detail.Error() + ")"
	}
	return "shutdown refused (" + string(r.Reason) + "): " + text
}

func (r *ShutdownRefusal) Unwrap() error { return r.Detail }

func (s Snapshot) ExplainsShutdown() bool { return s.ShutdownProtocol >= shutdownProtocol }

func shutdownResult(err error) string {
	var refusal *ShutdownRefusal
	switch {
	case err == nil:
		return "accepted"
	case errors.As(err, &refusal) && shutdownReasonText[refusal.Reason] != "":
		return "refused:" + string(refusal.Reason)
	}
	return "refused"
}

type shutdownWire struct {
	Request ShutdownRequest `json:"request"`
	MAC     string          `json:"mac"`
}

func (s *Server) EnableShutdown(fn func(ShutdownRequest) error) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shutdown = fn
	s.snapshot.Shutdown, s.snapshot.ShutdownProtocol = fn != nil, 0
	if fn != nil {
		s.snapshot.ShutdownProtocol = shutdownProtocol
	}
}

func (s *Server) serveShutdown(c net.Conn, line string) {
	var w shutdownWire
	if json.Unmarshal([]byte(line), &w) != nil || !validKey(w.Request.Nonce) {
		return
	}
	b, _ := json.Marshal(w.Request)
	if !hmac.Equal([]byte(w.MAC), []byte(sign(s.endpoint.Key, "shutdown-request\n", b))) {
		return
	}
	s.mu.Lock()
	snap, fn := s.snapshot, s.shutdown
	s.mu.Unlock()
	result := shutdownResult(&ShutdownRefusal{Reason: ShutdownInvocationChanged})
	if fn != nil && w.Request.RunID == snap.ShutdownID && w.Request.StateID == snap.StateID && w.Request.StartedAt.Equal(snap.StartedAt) && w.Request.Version == snap.Version {
		result = shutdownResult(fn(w.Request))
		_ = c.SetDeadline(time.Now().Add(exchangeTimeout))
	}
	b, _ = json.Marshal(result)
	_ = json.NewEncoder(c).Encode(response{b, sign(s.endpoint.Key, "shutdown-response\n"+w.Request.Nonce, b)})
}

func Shutdown(ctx context.Context, dir string, expected Snapshot, binding, caller string, proof *ShutdownProof) error {
	if !expected.Shutdown || !validKey(expected.ShutdownID) {
		return errors.New("shutdown unavailable: legacy daemon requires its original owned lifecycle manager")
	}
	identity, err := stateIdentity(dir)
	if err != nil || identity != expected.StateID {
		return errors.New("shutdown state identity mismatch")
	}
	ep, err := readEndpoint(filepath.Join(dir, FileName))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp4", ep.Address)
	if err != nil {
		return errors.New("shutdown endpoint unavailable")
	}
	defer c.Close()
	deadline, _ := ctx.Deadline()
	_ = c.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	req := ShutdownRequest{RunID: expected.ShutdownID, Nonce: hex.EncodeToString(nonce), StateID: expected.StateID, StartedAt: expected.StartedAt, Version: expected.Version, Binding: binding, Caller: caller, Proof: proof}
	b, _ := json.Marshal(req)
	if json.NewEncoder(c).Encode(shutdownWire{req, sign(ep.Key, "shutdown-request\n", b)}) != nil {
		return errors.New("shutdown outcome unknown; reconcile the same invocation")
	}
	var reply response
	if json.NewDecoder(io.LimitReader(c, 8192)).Decode(&reply) != nil || !hmac.Equal([]byte(reply.MAC), []byte(sign(ep.Key, "shutdown-response\n"+req.Nonce, reply.Snapshot))) {
		return errors.New("shutdown outcome unknown; reconcile the same invocation")
	}
	var result string
	if json.Unmarshal(reply.Snapshot, &result) != nil {
		return errors.New("shutdown outcome unknown; reconcile the same invocation")
	}
	if result == "accepted" {
		return nil
	}
	reason, _ := strings.CutPrefix(result, "refused")
	return &ShutdownRefusal{Reason: ShutdownReason(strings.TrimPrefix(reason, ":"))}
}
