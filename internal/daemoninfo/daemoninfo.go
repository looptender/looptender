package daemoninfo

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/billingenv"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const FileName = "daemon-endpoint.json"

const exchangeTimeout = 200 * time.Millisecond

type endpoint struct {
	Address string `json:"address"`
	Key     string `json:"key"`
}

type Snapshot struct {
	ShutdownID             string        `json:"shutdownID,omitempty"`
	Shutdown               bool          `json:"shutdown,omitempty"`
	ShutdownProtocol       int           `json:"shutdownProtocol,omitempty"`
	ProcessID              int           `json:"processID,omitempty"`
	InvocationID           string        `json:"invocationID,omitempty"`
	StateID                string        `json:"stateID"`
	Version                string        `json:"version"`
	StartedAt              time.Time     `json:"startedAt"`
	BuildStartedAt         *time.Time    `json:"buildStartedAt,omitempty"`
	ObservedAt             time.Time     `json:"observedAt"`
	Phase                  string        `json:"phase"`
	NextCheckAt            *time.Time    `json:"nextCheckAt,omitempty"`
	LastPassAt             *time.Time    `json:"lastPassAt,omitempty"`
	LastPassStartedAt      *time.Time    `json:"lastPassStartedAt,omitempty"`
	DryRun                 bool          `json:"dryRun"`
	ConfigUnavailableSince *time.Time    `json:"configUnavailableSince,omitempty"`
	Adoption               string        `json:"adoption,omitempty"`
	Owner                  *Owner        `json:"owner,omitempty"`
	InheritedBilling       *Inherited    `json:"inheritedBilling,omitempty"`
	ClaudeFolder           *ClaudeFolder `json:"claudeFolder,omitempty"`
}

type ClaudeFolder struct {
	ID           string `json:"id,omitempty"`
	FromVariable bool   `json:"fromVariable,omitempty"`
	key          string
}

func (c *ClaudeFolder) Known() bool { return c != nil && c.ID != "" }

func (c *ClaudeFolder) Is(dir string) bool {
	return c.Known() && hmac.Equal([]byte(c.ID), []byte(claudeFolderID(c.key, dir)))
}

func claudeFolderID(key, dir string) string {
	return sign(key, "claude-folder\n", []byte(filepath.Clean(dir)))
}

type Inherited struct {
	Names []string `json:"names"`
}

type Owner struct {
	Bound      bool   `json:"bound"`
	Generation uint64 `json:"generation"`
	Identity   string `json:"identity,omitempty"`
}

type response struct {
	Snapshot json.RawMessage `json:"snapshot"`
	MAC      string          `json:"mac"`
}

type Server struct {
	lease    *lock.DaemonLease
	listener net.Listener
	path     string
	endpoint endpoint
	done     chan struct{}
	mu       sync.Mutex
	passAt   time.Time
	snapshot Snapshot
	shutdown func(ShutdownRequest) error
}

func Start(stateDir, version string, dryRun bool) (*Server, error) {
	return StartWithLease(stateDir, version, dryRun, nil)
}

func StartWithLease(stateDir, version string, dryRun bool, lease *lock.DaemonLease) (*Server, error) {
	identity, err := stateIdentity(stateDir)
	if err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Server{lease: lease, listener: l, path: filepath.Join(stateDir, FileName), endpoint: endpoint{l.Addr().String(), hex.EncodeToString(key)}, done: make(chan struct{}), snapshot: Snapshot{ProcessID: os.Getpid(), InvocationID: localInvocationID(), StateID: identity, Version: version, StartedAt: time.Now().UTC(), Phase: "checking", DryRun: dryRun, InheritedBilling: &Inherited{Names: billingenv.Inherited(os.LookupEnv)}}}
	runID := sha256.Sum256(key)
	s.snapshot.ShutdownID = hex.EncodeToString(runID[:])
	b, _ := json.Marshal(s.endpoint)
	f, err := os.CreateTemp(stateDir, ".daemon-endpoint-*")
	if err != nil {
		l.Close()
		return nil, err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Chmod(0o600)
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = snapshot.Replace(f.Name(), s.path)
	}
	if err != nil {
		l.Close()
		return nil, err
	}
	go s.serve()
	return s, nil
}

func (s *Server) StartedAt() time.Time {
	if s == nil {
		return time.Time{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshot.StartedAt
}

func (s *Server) Continue(startedAt, lastPassStartedAt, lastPassAt time.Time) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	own := s.snapshot.StartedAt
	if startedAt.IsZero() || !startedAt.Before(own) {
		return
	}
	s.snapshot.StartedAt, s.snapshot.BuildStartedAt = startedAt.UTC(), &own
	if s.snapshot.LastPassAt == nil && !lastPassAt.IsZero() && !lastPassAt.Before(startedAt) && !lastPassAt.After(own) {
		ended := lastPassAt.UTC()
		s.snapshot.LastPassAt = &ended
		if !lastPassStartedAt.IsZero() && !lastPassStartedAt.Before(startedAt) && !lastPassStartedAt.After(lastPassAt) {
			began := lastPassStartedAt.UTC()
			s.snapshot.LastPassStartedAt = &began
		}
	}
}

func (s *Server) LastPassAt() time.Time {
	if s == nil {
		return time.Time{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.snapshot.LastPassAt == nil {
		return time.Time{}
	}
	return *s.snapshot.LastPassAt
}

func (s *Server) LastPassStartedAt() time.Time {
	if s == nil {
		return time.Time{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.snapshot.LastPassStartedAt == nil {
		return time.Time{}
	}
	return *s.snapshot.LastPassStartedAt
}

func (s *Server) Update(phase string, next *time.Time) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	switch {
	case phase == "checking":
		s.passAt = now
	case s.snapshot.Phase == "checking" && phase == "waiting":
		ended := now
		s.snapshot.LastPassAt = &ended
		if !s.passAt.IsZero() {
			began := s.passAt
			s.snapshot.LastPassStartedAt = &began
		}
	}
	s.snapshot.Phase, s.snapshot.NextCheckAt = phase, nil
	if next != nil {
		v := next.UTC()
		s.snapshot.NextCheckAt = &v
	}
}

func (s *Server) Close() {
	if s == nil {
		return
	}
	s.listener.Close()
	<-s.done
	if ep, err := readEndpoint(s.path); err == nil && ep == s.endpoint {
		_ = snapshot.Remove(s.path)
	}
}

func (s *Server) serve() {
	defer close(s.done)
	for {
		c, err := s.listener.Accept()
		if err != nil {
			return
		}
		_ = c.SetDeadline(time.Now().Add(exchangeTimeout))
		nonce, err := bufio.NewReader(io.LimitReader(c, 8192)).ReadString('\n')
		if err == nil && validKey(strings.TrimSuffix(nonce, "\n")) {
			s.mu.Lock()
			snap := s.snapshot
			snap.ObservedAt = time.Now().UTC()
			s.mu.Unlock()
			b, _ := json.Marshal(snap)
			_ = json.NewEncoder(c).Encode(response{b, sign(s.endpoint.Key, nonce, b)})
		}
		if err == nil && strings.HasPrefix(nonce, "lease-v1 ") {
			s.serveLease(c, nonce)
		}
		if err == nil && strings.HasPrefix(nonce, "{") {
			s.serveShutdown(c, nonce)
		}
		_ = c.Close()
	}
}

func ValidInvocationID(s string) bool {
	if len(s) != 32 || s == strings.Repeat("0", 32) {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func localInvocationID() string {
	if runtime.GOOS == "linux" {
		if id := os.Getenv("INVOCATION_ID"); ValidInvocationID(id) {
			return id
		}
	}
	return ""
}

func validKey(s string) bool { b, err := hex.DecodeString(s); return err == nil && len(b) == 32 }

func stateIdentity(dir string) (string, error) {
	p, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256([]byte(p))
	return hex.EncodeToString(h[:]), nil
}

func sign(key, nonce string, b []byte) string {
	k, _ := hex.DecodeString(key)
	m := hmac.New(sha256.New, k)
	m.Write([]byte(nonce))
	m.Write(b)
	return hex.EncodeToString(m.Sum(nil))
}

func readEndpoint(path string) (endpoint, error) {
	var ep endpoint
	info, err := snapshot.Lstat(path)
	if err != nil {
		return ep, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1024 {
		return ep, errors.New("invalid endpoint record")
	}
	f, err := snapshot.Open(path)
	if err != nil {
		return ep, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1025))
	if err != nil || len(b) > 1024 {
		return ep, errors.New("unreadable endpoint record")
	}
	if json.Unmarshal(b, &ep) != nil || !validKey(ep.Key) {
		return ep, errors.New("invalid endpoint record")
	}
	host, port, err := net.SplitHostPort(ep.Address)
	n, numErr := strconv.Atoi(port)
	if err != nil || host != "127.0.0.1" || numErr != nil || n < 1 || n > 65535 {
		return endpoint{}, errors.New("invalid loopback endpoint")
	}
	return ep, nil
}

func Query(ctx context.Context, stateDir string) (Snapshot, error) {
	var snap Snapshot
	ep, err := readEndpoint(filepath.Join(stateDir, FileName))
	if err != nil {
		return snap, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp4", ep.Address)
	if err != nil {
		return snap, errors.New("daemon endpoint did not respond")
	}
	defer c.Close()
	deadline, _ := ctx.Deadline()
	_ = c.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return snap, err
	}
	challenge := hex.EncodeToString(nonce) + "\n"
	if _, err := io.WriteString(c, challenge); err != nil {
		return snap, errors.New("daemon challenge failed")
	}
	var reply response
	if json.NewDecoder(io.LimitReader(c, 8192)).Decode(&reply) != nil {
		return snap, errors.New("invalid daemon response")
	}
	if !hmac.Equal([]byte(reply.MAC), []byte(sign(ep.Key, challenge, reply.Snapshot))) {
		return snap, errors.New("daemon response could not be verified")
	}
	if json.Unmarshal(reply.Snapshot, &snap) != nil || snap.StartedAt.IsZero() || snap.ObservedAt.IsZero() || (snap.Phase != "checking" && snap.Phase != "waiting") {
		return Snapshot{}, errors.New("invalid daemon snapshot")
	}
	if snap.ProcessID < 1 || snap.ProcessID > 2147483647 {
		snap.ProcessID = 0
	}
	if !ValidInvocationID(snap.InvocationID) {
		snap.InvocationID = ""
	}
	if snap.InheritedBilling != nil {
		snap.InheritedBilling.Names = billingenv.OnlyKnown(snap.InheritedBilling.Names)
	}
	if snap.ClaudeFolder != nil {
		snap.ClaudeFolder.key = ep.Key
	}
	identity, err := stateIdentity(stateDir)
	if err != nil || snap.StateID != identity {
		return Snapshot{}, errors.New("daemon response belongs to another state directory")
	}
	return snap, nil
}

func (s *Server) SetConfigUnavailable(since *time.Time) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.ConfigUnavailableSince = nil
	if since != nil {
		at := since.UTC()
		s.snapshot.ConfigUnavailableSince = &at
	}
}

func (s *Server) SetOwner(o Owner) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.Owner = &o
}

func (s *Server) SetClaudeFolder(dir string, fromVariable bool) {
	if s == nil {
		return
	}
	folder := &ClaudeFolder{FromVariable: fromVariable}
	if dir != "" {
		folder.ID = claudeFolderID(s.endpoint.Key, dir)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.ClaudeFolder = folder
}

func (s *Server) SetAdoption(mode string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.Adoption = mode
}
