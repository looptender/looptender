package daemoninfo

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/lock"
)

func leaseFixture(t *testing.T) (string, *lock.Lock, *Server) {
	t.Helper()
	dir := t.TempDir()
	l, err := lock.AcquireNamed(dir, lock.Daemon)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Release() })
	if l.DiagnosticLease() == nil {
		t.Skip("native diagnostic identity unsupported")
	}
	s, err := StartWithLease(dir, "example-build", false, l.DiagnosticLease())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return dir, l, s
}
func TestLeaseQueryAcquisitionAndLegacy(t *testing.T) {
	dir, l, s := leaseFixture(t)
	before, err := os.ReadFile(filepath.Join(dir, lock.Daemon+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	sample, err := QueryLease(context.Background(), dir)
	if err != nil || sample.Acquisition == "" || sample.SampledAt.IsZero() {
		t.Fatal(sample, err)
	}
	if _, err := Query(context.Background(), dir); err != nil {
		t.Fatal("legacy query changed", err)
	}
	copied := t.TempDir()
	x, err := lock.AcquireNamed(copied, lock.Daemon)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Release()
	raw, _ := os.ReadFile(s.path)
	os.WriteFile(filepath.Join(copied, FileName), raw, 0600)
	if _, err := QueryLease(context.Background(), copied); err == nil {
		t.Fatal("copied cross-directory proof accepted")
	}
	l.RevokeDiagnostic()
	if _, err := QueryLease(context.Background(), dir); err == nil {
		t.Fatal("revoked proof accepted")
	}
	after, _ := os.ReadFile(filepath.Join(dir, lock.Daemon+".lock"))
	if string(after) != string(before) {
		t.Fatal("inspection changed lock bytes")
	}
	l.Release()
	next, err := lock.AcquireNamed(dir, lock.Daemon)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Release()
	if _, err := QueryLease(context.Background(), dir); err == nil {
		t.Fatal("same directory/new acquisition accepted stale responder")
	}
}
func TestLeaseQueryLegacyUnavailable(t *testing.T) {
	dir, l, s := leaseFixture(t)
	s.Close()
	legacy, err := Start(dir, "example", false)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	if _, err := QueryLease(context.Background(), dir); err == nil {
		t.Fatal("legacy response elevated to proof")
	}
	if _, err := Query(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	l.Release()
}
func TestLeaseRevokeDoesNotWaitForShutdown(t *testing.T) {
	_, l, s := leaseFixture(t)
	entered, unblock := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-unblock:
		default:
			close(unblock)
		}
	}()
	s.EnableShutdown(func(ShutdownRequest) error { close(entered); <-unblock; return nil })
	// Exercise the actual blocking handler on a separately owned in-memory connection.
	c, peer := net.Pipe()
	defer c.Close()
	defer peer.Close()
	req := ShutdownRequest{RunID: s.snapshot.ShutdownID, StateID: s.snapshot.StateID, StartedAt: s.snapshot.StartedAt, Version: s.snapshot.Version, Nonce: strings.Repeat("1", 64)}
	b, _ := json.Marshal(req)
	wire, _ := json.Marshal(shutdownWire{Request: req, MAC: sign(s.endpoint.Key, "shutdown-request\n", b)})
	done := make(chan struct{})
	go func() { s.serveShutdown(c, string(wire)+"\n"); close(done) }()
	<-entered
	released := make(chan struct{})
	go func() { l.Release(); close(released) }()
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("release waits for shutdown callback")
	}
	if _, ok := l.DiagnosticLease().Sample(); ok {
		t.Fatal("blocked callback kept lease eligible")
	}
	// Let the existing handler finish without changing its callback side effects.
	close(unblock)
	peer.Close()
	<-done
}
func TestLeaseStrictDocuments(t *testing.T) {
	sample := lock.LeaseSample{Acquisition: strings.Repeat("a", 64), LockIdentity: "example-lock", DirectoryIdentity: "example-dir", SampledAt: time.Now().UTC()}
	good, _ := json.Marshal(leaseProof{Version: 1, Sample: &sample})
	if _, err := parseLeaseProof(good); err != nil {
		t.Fatal(err)
	}
	cases := []string{strings.Replace(string(good), `"version":1`, `"version":1,"version":1`, 1), strings.Replace(string(good), `"version":1`, `"Version":1`, 1), strings.Replace(string(good), `"version":1`, `"version":2`, 1), strings.Replace(string(good), `"version":1`, `"version":1.0`, 1), strings.Replace(string(good), `"sample":{`, `"sample":{"extra":1,`, 1), strings.Replace(string(good), `"acquisition":`, `"acquis\u0069tion":"`+strings.Repeat("a", 64)+`","acquisition":`, 1), string(good) + ` {}`, `{"version":1,"sample":null}`}
	for _, bad := range cases {
		if _, err := parseLeaseProof([]byte(bad)); err == nil {
			t.Fatalf("accepted malformed proof %s", bad)
		}
	}
	for _, bad := range []string{`{"address":"a","address":"b","key":"c"}`, `{"x":{"a":1,"a":2}}`, `{} {}`, `{"x":1} garbage`} {
		var x any
		if strictLeaseJSON([]byte(bad), &x) == nil {
			t.Fatal("accepted ambiguous document")
		}
	}
}

// Fake responder signs deliberately adversarial private replies. No real daemon,
// shutdown transport, process data or provider is consulted.
func TestLeaseQueryAdversarialResponses(t *testing.T) {
	for _, kind := range []string{"good", "wrong_directory", "wrong_lock", "replay", "oversized", "trailing", "duplicate", "endpoint_replaced", "lock_replaced", "directory_replaced", "delayed_sample"} {
		t.Run(kind, func(t *testing.T) {
			dir, l, s := leaseFixture(t)
			s.Close()
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			ep := endpoint{Address: listener.Addr().String(), Key: strings.Repeat("a", 64)}
			raw, _ := json.Marshal(ep)
			os.WriteFile(filepath.Join(dir, FileName), raw, 0600)
			sample, _ := l.DiagnosticLease().Sample()
			done := make(chan struct{})
			go func() {
				defer close(done)
				c, err := listener.Accept()
				if err != nil {
					return
				}
				defer c.Close()
				c.SetDeadline(time.Now().Add(time.Second))
				challenge, _ := bufio.NewReader(c).ReadString('\n')
				proof := leaseProof{Version: 1, Sample: &sample}
				if kind == "wrong_directory" {
					proof.Sample.DirectoryIdentity = "example-other"
				}
				if kind == "wrong_lock" {
					proof.Sample.LockIdentity = "example-other"
				}
				b, _ := json.Marshal(proof)
				if kind == "duplicate" {
					b = []byte(strings.Replace(string(b), `"version":1`, `"version":1,"version":1`, 1))
				}
				mac := sign(ep.Key, challenge, b)
				if kind == "replay" {
					mac = sign(ep.Key, "lease-v1 "+strings.Repeat("b", 64)+"\n", b)
				}
				answer, _ := json.Marshal(response{Snapshot: b, MAC: mac})
				if kind == "trailing" {
					answer = append(answer, []byte(" {}")...)
				}
				if kind == "oversized" {
					answer = append(answer, []byte(strings.Repeat(" ", 8193))...)
				}
				if kind == "endpoint_replaced" {
					os.Rename(filepath.Join(dir, FileName), filepath.Join(dir, "example-old-endpoint"))
					os.WriteFile(filepath.Join(dir, FileName), raw, 0600)
				}
				if kind == "lock_replaced" {
					os.Rename(filepath.Join(dir, lock.Daemon+".lock"), filepath.Join(dir, "example-old-lock"))
					os.WriteFile(filepath.Join(dir, lock.Daemon+".lock"), nil, 0600)
				}
				if kind == "directory_replaced" {
					moved := filepath.Join(t.TempDir(), "example-original")
					if err := os.Rename(dir, moved); err != nil {
						t.Error(err)
						return
					}
					if err := os.Mkdir(dir, 0700); err != nil {
						t.Error(err)
						return
					}
					os.WriteFile(filepath.Join(dir, lock.Daemon+".lock"), nil, 0600)
					os.WriteFile(filepath.Join(dir, FileName), raw, 0600)
				}
				if kind == "delayed_sample" {
					l.RevokeDiagnostic()
				}
				c.Write(answer)
			}()
			got, err := QueryLease(context.Background(), dir)
			<-done
			if kind == "good" || kind == "delayed_sample" {
				if err != nil || got.Acquisition != sample.Acquisition || !got.SampledAt.Equal(sample.SampledAt) {
					t.Fatal(got, err)
				}
				if kind == "delayed_sample" {
					if _, ok := l.DiagnosticLease().Sample(); ok {
						t.Fatal("revoked lease revived after historical delivery")
					}
				}
			} else if err == nil {
				t.Fatal("adversarial proof accepted", kind)
			}
		})
	}
}
func TestLeaseQueryUnsafeRecords(t *testing.T) {
	dir, _, s := leaseFixture(t)
	s.Close()
	p := filepath.Join(dir, FileName)
	for _, raw := range []string{strings.Repeat("x", 1025), `{"address":"127.0.0.1:9","key":"` + strings.Repeat("a", 64) + `","extra":1}`, `{"address":"example.com:9","key":"` + strings.Repeat("a", 64) + `"}`, `{"address":"127.0.0.1:9","key":"` + strings.Repeat("a", 64) + `","key":"` + strings.Repeat("a", 64) + `"}`} {
		os.WriteFile(p, []byte(raw), 0600)
		if _, err := QueryLease(context.Background(), dir); err == nil {
			t.Fatal("unsafe locator accepted")
		}
	}
	os.Remove(p)
	os.Symlink(filepath.Join(dir, lock.Daemon+".lock"), p)
	if _, err := QueryLease(context.Background(), dir); err == nil {
		t.Fatal("symlink accepted")
	}
	os.Remove(p)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := QueryLease(ctx, dir); err == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestLeaseReaderBounds(t *testing.T) {
	for _, n := range []int{1024, 8192} {
		b, err := readLeaseBound(strings.NewReader(strings.Repeat("x", n)), int64(n))
		if err != nil || len(b) != n {
			t.Fatal("exact bound refused")
		}
		if _, err := readLeaseBound(strings.NewReader(strings.Repeat("x", n+1)), int64(n)); err == nil {
			t.Fatal("overflow accepted")
		}
	}
}

func TestLeaseLocatorMustRemainPrivate(t *testing.T) {
	dir, _, s := leaseFixture(t)
	if err := os.Chmod(s.path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := QueryLease(context.Background(), dir); err == nil {
		t.Fatal("public key locator accepted")
	}
	os.Chmod(s.path, 0600)
	alias := filepath.Join(dir, "example-alias")
	if err := os.Link(s.path, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := QueryLease(context.Background(), dir); err == nil {
		t.Fatal("aliased key locator accepted")
	}
	os.Remove(alias)
}
