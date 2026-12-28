//go:build unix

package channel

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/looptender/looptender/internal/router/front"
)

const SocketName = "router.sock"

const maxLine = 64 << 10

type request struct {
	Protocol int            `json:"protocol"`
	Op       string         `json:"op"`
	Ask      *front.Ask     `json:"ask,omitempty"`
	Outcome  *front.Outcome `json:"outcome,omitempty"`
	Retry    *string        `json:"retry,omitempty"`
	Lift     *string        `json:"lift,omitempty"`
}

type reply struct {
	Decision *front.Decision `json:"decision,omitempty"`
	Status   *Status         `json:"status,omitempty"`
	Cleared  *int            `json:"cleared,omitempty"`
	Lifted   *bool           `json:"lifted,omitempty"`
	Refused  string          `json:"refused,omitempty"`
}

type SubscriptionStatus struct {
	ID                 string              `json:"id"`
	Label              string              `json:"label,omitempty"`
	Provider           string              `json:"provider,omitempty"`
	Dir                string              `json:"dir,omitempty"`
	Login              string              `json:"login"`
	At                 time.Time           `json:"at,omitempty"`
	Until              time.Time           `json:"until,omitempty"`
	Person             bool                `json:"person,omitempty"`
	Windows            []Window            `json:"windows,omitempty"`
	ReadAt             time.Time           `json:"readAt,omitzero"`
	ServedAt           time.Time           `json:"servedAt,omitzero"`
	Off                string              `json:"off,omitempty"`
	OffUntil           time.Time           `json:"offUntil,omitempty"`
	Served             int64               `json:"served,omitempty"`
	LastServed         time.Time           `json:"lastServed,omitempty"`
	Refused            *Refusal            `json:"refused,omitempty"`
	Room               string              `json:"room,omitempty"`
	Model              bool                `json:"modelDependent,omitempty"`
	Held               bool                `json:"loginHeld,omitempty"`
	Restricted         time.Time           `json:"restrictedAt,omitzero"`
	RestrictionUnsaved bool                `json:"restrictionUnsaved,omitempty"`
	DefaultLogin       *DefaultLoginStatus `json:"defaultLogin,omitempty"`
}

type DefaultLoginStatus struct {
	Stated       bool      `json:"stated"`
	Windows      []Window  `json:"windows,omitempty"`
	ReadAt       time.Time `json:"readAt,omitzero"`
	LimitedUntil time.Time `json:"limitedUntil,omitzero"`
	Held         *Refusal  `json:"held,omitempty"`
	HeldUnsaved  bool      `json:"heldUnsaved,omitempty"`
	Disagrees    bool      `json:"readingsDisagree,omitempty"`
}

type Window struct {
	Name        string    `json:"name"`
	UsedPercent float64   `json:"usedPercent"`
	ResetsAt    time.Time `json:"resetsAt,omitzero"`
	At          time.Time `json:"at"`
}

type Refusal struct {
	Status    int       `json:"status"`
	ErrorType string    `json:"errorType,omitempty"`
	At        time.Time `json:"at"`
}

type Status struct {
	Subscriptions           []SubscriptionStatus `json:"subscriptions"`
	Clients                 int                  `json:"clients"`
	Decisions               int64                `json:"decisions"`
	Routed                  int64                `json:"routed"`
	NoRoom                  int64                `json:"noRoom"`
	LoginUnavailable        int64                `json:"loginUnavailable"`
	Serving                 string               `json:"serving,omitempty"`
	ServingAt               time.Time            `json:"servingAt,omitzero"`
	Next                    string               `json:"next,omitempty"`
	NextState               string               `json:"nextState,omitempty"`
	DefaultLoginHeld        *Refusal             `json:"defaultLoginHeld,omitempty"`
	DefaultLoginHeldUnsaved bool                 `json:"defaultLoginHeldUnsaved,omitempty"`
}

type StatusHandler interface {
	Status() Status
}

type RetryHandler interface {
	RetryLogin(subscription string) int
}

type LiftHandler interface {
	LiftRestriction(subscription string) (bool, error)
}

type Handler interface {
	Decide(context.Context, front.Ask) (front.Decision, error)
	Report(front.Outcome)
}

var ErrDirectory = errors.New("the router's directory must exist, belong to this user and be closed to everyone else")

var ErrRunning = errors.New("another router is already running in this directory")

var identity = struct {
	sync.RWMutex
	own  func() int
	peer func(*net.UnixConn) (uid int, ok bool)
}{own: os.Getuid, peer: systemPeerUID}

func ownUID() int {
	identity.RLock()
	defer identity.RUnlock()
	return identity.own()
}

func peerUID(c *net.UnixConn) (int, bool) {
	identity.RLock()
	peer := identity.peer
	identity.RUnlock()
	return peer(c)
}

var beforeBind = func() {}

func CheckDirectory(dir string) (os.FileInfo, error) {
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0o077 != 0 {
		return nil, ErrDirectory
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); !ok || int(sys.Uid) != ownUID() {
		return nil, ErrDirectory
	}
	return st, nil
}

func FolderIdentity(dir string) (string, error) {
	st, err := CheckDirectory(dir)
	if err != nil {
		return "", err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return "", ErrDirectory
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "looptender-router-folder\x00%d\x00%d", sys.Dev, sys.Ino))
	return hex.EncodeToString(sum[:8]), nil
}

func samePeer(c *net.UnixConn) bool {
	uid, ok := peerUID(c)
	return ok && uid == ownUID()
}

const maxPeers = 64

type Server struct {
	ln     *net.UnixListener
	accept func() (*net.UnixConn, error)
	path   string
	wg     sync.WaitGroup
	peers  chan struct{}
}

func Listen(dir string) (*Server, error) {
	checked, err := CheckDirectory(dir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, SocketName)
	if _, err := os.Lstat(path); err == nil {
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			c.Close()
			return nil, ErrRunning
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	beforeBind()
	old := syscall.Umask(0o077)
	ln, err := net.Listen("unix", path)
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	now, err := CheckDirectory(dir)
	st, serr := os.Lstat(path)
	if err != nil || serr != nil || !os.SameFile(checked, now) || st.Mode().Perm()&0o077 != 0 {
		ln.Close()
		return nil, ErrDirectory
	}
	u := ln.(*net.UnixListener)
	return &Server{ln: u, accept: u.AcceptUnix, path: path, peers: make(chan struct{}, maxPeers)}, nil
}

func (s *Server) Serve(h Handler) error {
	var wait time.Duration
	for {
		c, err := s.accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				s.wg.Wait()
				return nil
			}
			if temporary(err) {
				wait = backoff(wait)
				time.Sleep(wait)
				continue
			}
			s.wg.Wait()
			return err
		}
		wait = 0
		select {
		case s.peers <- struct{}{}:
		default:
			c.Close()
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() { <-s.peers }()
			defer c.Close()
			s.answer(c, h)
		}()
	}
}

func (s *Server) Close() error { return s.ln.Close() }

func (s *Server) answer(c *net.UnixConn, h Handler) {
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if !samePeer(c) {
		return
	}
	line, err := bufio.NewReaderSize(io.LimitReader(c, maxLine), maxLine).ReadBytes('\n')
	if err != nil {
		return
	}
	var rq request
	if json.Unmarshal(line, &rq) != nil {
		return
	}
	var out reply
	switch {
	case rq.Protocol != front.Protocol:
		out.Refused = "protocol"
	case rq.Op == "decide" && rq.Ask != nil:
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		d, err := h.Decide(ctx, *rq.Ask)
		cancel()
		if err != nil {
			out.Refused = "unavailable"
		} else {
			out.Decision = &d
		}
	case rq.Op == "report" && rq.Outcome != nil:
		h.Report(*rq.Outcome)
	case rq.Op == "retry" && rq.Retry != nil:
		rh, ok := h.(RetryHandler)
		if !ok {
			out.Refused = "request"
			break
		}
		n := rh.RetryLogin(*rq.Retry)
		out.Cleared = &n
	case rq.Op == "lift" && rq.Lift != nil && *rq.Lift != "":
		lh, ok := h.(LiftHandler)
		if !ok {
			out.Refused = "request"
			break
		}
		lifted, err := lh.LiftRestriction(*rq.Lift)
		if err != nil {
			out.Refused = "unsaved"
			break
		}
		out.Lifted = &lifted
	case rq.Op == "status":
		sh, ok := h.(StatusHandler)
		if !ok {
			out.Refused = "request"
			break
		}
		st := sh.Status()
		out.Status = &st
	default:
		out.Refused = "request"
	}
	b, err := json.Marshal(out)
	if err != nil {
		return
	}
	c.Write(append(b, '\n'))
}

func temporary(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && (ne.Timeout() || errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) || errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, syscall.EINTR) || errors.Is(err, syscall.ENOBUFS) || errors.Is(err, syscall.ENOMEM))
}

func backoff(wait time.Duration) time.Duration {
	if wait == 0 {
		return 5 * time.Millisecond
	}
	if wait *= 2; wait > time.Second {
		wait = time.Second
	}
	return wait
}

type Client struct {
	dir, path string
	protocol  int
}

func NewClient(dir string) *Client {
	return &Client{dir: dir, path: filepath.Join(dir, SocketName), protocol: front.Protocol}
}

func absent(err error) bool {
	return errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOTDIR)
}

func (c *Client) exchange(ctx context.Context, rq request) (reply, error) {
	rq.Protocol = c.protocol
	if _, err := CheckDirectory(c.dir); err != nil {
		return reply{}, front.ErrNoRouter
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.path)
	if err != nil {
		if ctx.Err() != nil {
			return reply{}, ctx.Err()
		}
		if absent(err) {
			return reply{}, front.ErrNoRouter
		}
		return reply{}, err
	}
	defer conn.Close()
	if u, ok := conn.(*net.UnixConn); !ok || !samePeer(u) {
		return reply{}, front.ErrNoRouter
	}
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	} else {
		conn.SetDeadline(time.Now().Add(10 * time.Second))
	}
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	b, err := json.Marshal(rq)
	if err != nil {
		return reply{}, err
	}
	if _, err := conn.Write(append(b, '\n')); err != nil {
		return reply{}, err
	}
	line, err := bufio.NewReaderSize(io.LimitReader(conn, maxLine), maxLine).ReadBytes('\n')
	if err != nil {
		if ctx.Err() != nil {
			return reply{}, ctx.Err()
		}
		return reply{}, err
	}
	var out reply
	if err := json.Unmarshal(line, &out); err != nil {
		return reply{}, err
	}
	return out, nil
}

func (c *Client) Decide(ctx context.Context, ask front.Ask) (front.Decision, error) {
	out, err := c.exchange(ctx, request{Op: "decide", Ask: &ask})
	if err != nil {
		return front.Decision{}, err
	}
	if out.Refused == "protocol" {
		return front.Decision{}, front.ErrNoRouter
	}
	if out.Decision == nil {
		return front.Decision{}, errors.New("the router gave no decision")
	}
	return *out.Decision, nil
}

func (c *Client) Report(o front.Outcome) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	c.exchange(ctx, request{Op: "report", Outcome: &o})
}

func (c *Client) Status(ctx context.Context) (Status, error) {
	out, err := c.exchange(ctx, request{Op: "status"})
	if err != nil {
		return Status{}, err
	}
	if out.Status == nil {
		return Status{}, errors.New("the router gave no status")
	}
	return *out.Status, nil
}

func (c *Client) LiftRestriction(ctx context.Context, subscription string) (bool, error) {
	out, err := c.exchange(ctx, request{Op: "lift", Lift: &subscription})
	if err != nil {
		return false, err
	}
	if out.Lifted == nil {
		return false, errors.New("the router did not lift the restriction")
	}
	return *out.Lifted, nil
}

func (c *Client) RetryLogin(ctx context.Context, subscription string) (int, error) {
	out, err := c.exchange(ctx, request{Op: "retry", Retry: &subscription})
	if err != nil {
		return 0, err
	}
	if out.Cleared == nil {
		return 0, errors.New("the router did not retry")
	}
	return *out.Cleared, nil
}
