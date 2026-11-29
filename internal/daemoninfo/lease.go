package daemoninfo

import (
	"bytes"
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
	"unicode/utf8"

	"github.com/looptender/looptender/internal/lock"
)

var errLease = errors.New("cooperative daemon sample unavailable")

type leaseProof struct {
	Version int               `json:"version"`
	Sample  *lock.LeaseSample `json:"sample"`
}

func (s *Server) serveLease(c net.Conn, challenge string) {
	nonce := strings.TrimSuffix(strings.TrimPrefix(challenge, "lease-v1 "), "\n")
	if challenge != "lease-v1 "+nonce+"\n" || !validKey(nonce) {
		return
	}
	proof := leaseProof{Version: 1}
	if sample, ok := s.lease.Sample(); ok {
		proof.Sample = &sample
	}
	b, err := json.Marshal(proof)
	if err != nil {
		return
	}
	// No server/lease mutex is held over encoding, socket IO, or shutdown work.
	_ = json.NewEncoder(c).Encode(response{b, sign(s.endpoint.Key, challenge, b)})
}

// QueryLease is a separate strict, opt-in diagnostic. It creates/saves nothing,
// never acquires a lock and sends no shutdown request. It authenticates a sample
// of cooperating code under local-user key possession, not a kernel holder,
// malicious-same-user resistance, permission, run reference or current liveness.
// File content reads may have filesystem access-time effects. Only supported
// native local identities are accepted. The deadline bounds network IO, not an
// arbitrary failing kernel/filesystem operation.
func QueryLease(ctx context.Context, dir string) (lock.LeaseSample, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return lock.LeaseSample{}, errLease
	}
	directory, err := lock.OpenEvidence(dir, true)
	if err != nil {
		return lock.LeaseSample{}, errLease
	}
	defer directory.Close()
	held, err := lock.OpenEvidence(filepath.Join(dir, lock.Daemon+".lock"), false)
	if err != nil {
		return lock.LeaseSample{}, errLease
	}
	defer held.Close()
	record, err := lock.OpenEvidence(filepath.Join(dir, FileName), false)
	if err != nil {
		return lock.LeaseSample{}, errLease
	}
	defer record.Close()
	if !record.PrivateRegular() {
		return lock.LeaseSample{}, errLease
	}
	raw, err := readLeaseBound(record.File(), 1024)
	if err != nil {
		return lock.LeaseSample{}, errLease
	}
	var ep endpoint
	if !exactObject(raw, []string{"address", "key"}) || strictLeaseJSON(raw, &ep) != nil || !validKey(ep.Key) {
		return lock.LeaseSample{}, errLease
	}
	host, port, err := net.SplitHostPort(ep.Address)
	// Resolve no DNS and accept only the exact IPv4 loopback locator syntax.
	if err != nil || host != "127.0.0.1" || !validPort(port) {
		return lock.LeaseSample{}, errLease
	}
	if !directory.Unchanged() || !held.Unchanged() || !record.Unchanged() {
		return lock.LeaseSample{}, errLease
	}
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp4", ep.Address)
	if err != nil {
		return lock.LeaseSample{}, errLease
	}
	defer c.Close()
	deadline, _ := ctx.Deadline()
	_ = c.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	var nonce [32]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return lock.LeaseSample{}, errLease
	}
	challenge := "lease-v1 " + hex.EncodeToString(nonce[:]) + "\n"
	if n, err := io.WriteString(c, challenge); err != nil || n != len(challenge) {
		return lock.LeaseSample{}, errLease
	}
	answer, err := readLeaseBound(c, 8192)
	if err != nil {
		return lock.LeaseSample{}, errLease
	}
	var envelope response
	if !exactObject(answer, []string{"snapshot", "mac"}) || strictLeaseJSON(answer, &envelope) != nil || !validKey(envelope.MAC) || !hmac.Equal([]byte(envelope.MAC), []byte(sign(ep.Key, challenge, envelope.Snapshot))) {
		return lock.LeaseSample{}, errLease
	}
	sample, err := parseLeaseProof(envelope.Snapshot)
	if err != nil {
		return lock.LeaseSample{}, errLease
	}
	if sample.LockIdentity != held.Identity() || sample.DirectoryIdentity != directory.Identity() {
		return lock.LeaseSample{}, errLease
	}
	if !directory.Unchanged() || !held.Unchanged() || !record.Unchanged() {
		return lock.LeaseSample{}, errLease
	}
	// An in-place locator/key rewrite must also fail, not only file replacement.
	after, err := lock.OpenEvidence(filepath.Join(dir, FileName), false)
	if err != nil {
		return lock.LeaseSample{}, errLease
	}
	defer after.Close()
	again, err := readLeaseBound(after.File(), 1024)
	if err != nil || !after.PrivateRegular() || after.Identity() != record.Identity() || !bytes.Equal(raw, again) || !after.Unchanged() || !directory.Unchanged() || !held.Unchanged() || ctx.Err() != nil {
		return lock.LeaseSample{}, errLease
	}
	return sample, nil
}

func readLeaseBound(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, errLease
	}
	return b, nil
}
func validPort(s string) bool {
	if s == "" || len(s) > 5 || s[0] == '0' {
		return false
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
	}
	return n > 0 && n <= 65535
}
func exactObject(raw []byte, keys []string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || len(m) != len(keys) {
		return false
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	return true
}
func parseLeaseProof(raw []byte) (lock.LeaseSample, error) {
	var p leaseProof
	if !exactObject(raw, []string{"version", "sample"}) || strictLeaseJSON(raw, &p) != nil || p.Version != 1 || p.Sample == nil {
		return lock.LeaseSample{}, errLease
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	if !exactObject(fields["sample"], []string{"acquisition", "lockIdentity", "directoryIdentity", "sampledAt"}) {
		return lock.LeaseSample{}, errLease
	}
	s := *p.Sample
	if !validKey(s.Acquisition) || s.LockIdentity == "" || len(s.LockIdentity) > 128 || s.DirectoryIdentity == "" || len(s.DirectoryIdentity) > 128 || s.SampledAt.IsZero() {
		return lock.LeaseSample{}, errLease
	}
	return s, nil
}

// Validate the whole document, including duplicate keys at every level. Exact
// field-name sets above also reject encoding/json's case-insensitive aliases.
func strictLeaseJSON(raw []byte, out any) error {
	if !utf8.Valid(raw) {
		return errLease
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value func(int) error
	value = func(depth int) error {
		if depth > 8 {
			return errLease
		}
		t, err := d.Token()
		if err != nil {
			return errLease
		}
		delim, ok := t.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				k, err := d.Token()
				if err != nil {
					return errLease
				}
				key, ok := k.(string)
				if !ok || seen[key] {
					return errLease
				}
				seen[key] = true
				if value(depth+1) != nil {
					return errLease
				}
			}
			end, err := d.Token()
			if err != nil || end != json.Delim('}') {
				return errLease
			}
		case '[':
			for d.More() {
				if value(depth+1) != nil {
					return errLease
				}
			}
			end, err := d.Token()
			if err != nil || end != json.Delim(']') {
				return errLease
			}
		default:
			return errLease
		}
		return nil
	}
	if value(0) != nil {
		return errLease
	}
	if _, err := d.Token(); err != io.EOF {
		return errLease
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(out) != nil {
		return errLease
	}
	return nil
}
