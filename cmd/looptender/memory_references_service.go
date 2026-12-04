package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
)

// This decoder is stricter than ordinary service management. It only recovers
// declared config references for supported service-plan versions; it grants no
// runtime authority or enrollment.
func parseMemoryReferenceService(raw []byte, h serviceHost, dir string) (servicePlan, error) {
	var p servicePlan
	if len(raw) > 65536 || memoryJSON(raw) != nil {
		return p, errMemoryReferences
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return p, errMemoryReferences
	}
	var version int
	if json.Unmarshal(fields["schemaVersion"], &version) != nil || (version != 1 && version != 2) {
		return p, errMemoryReferences
	}
	if version == 2 {
		for _, key := range []string{"schemaVersion", "uid", "backend", "label", "definition", "stateDir", "config", "executable", "searchPath", "budgetMax", "budgetWindow", "budgetClock", "budgetEpoch"} {
			if _, ok := fields[key]; !ok {
				return p, errMemoryReferences
			}
		}
	}
	for key, value := range fields {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return p, errMemoryReferences
		}
		switch key {
		case "budgetMax", "budgetWindow":
			if version != 2 {
				return p, errMemoryReferences
			}
			var n int64
			if json.Unmarshal(value, &n) != nil {
				return p, errMemoryReferences
			}
		case "budgetClock", "budgetEpoch":
			if version != 2 {
				return p, errMemoryReferences
			}
			var s string
			if json.Unmarshal(value, &s) != nil {
				return p, errMemoryReferences
			}
		case "schemaVersion", "uid":
			var n int
			if json.Unmarshal(value, &n) != nil {
				return p, errMemoryReferences
			}
		case "backend", "label", "definition", "stateDir", "config", "executable", "searchPath":
			var s string
			if json.Unmarshal(value, &s) != nil {
				return p, errMemoryReferences
			}
		default:
			return p, errMemoryReferences
		}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || validateServicePlan(h, dir, p) != nil || !inventoryPath(p.Config) {
		return servicePlan{}, errMemoryReferences
	}
	return p, nil
}

// Same descriptor supplies privacy, bytes and post-read identity. No usable
// prefix survives any failure, including Close. No filesystem deadline implied.
type memoryReferenceServiceFile interface {
	io.Reader
	Stat() (os.FileInfo, error)
	Close() error
}

func readMemoryReferenceService(path string) ([]byte, error) {
	return readMemoryReferenceServiceWith(path, func(p string) (memoryReferenceServiceFile, error) { return openUsageEvidence(p) }, os.Lstat)
}
func readMemoryReferenceServiceWith(path string, open func(string) (memoryReferenceServiceFile, error), stat func(string) (os.FileInfo, error)) (data []byte, err error) {
	f, e := open(path)
	if e != nil {
		return nil, errMemoryReferences
	}
	defer func() {
		if f.Close() != nil {
			data = nil
			err = errMemoryReferences
		}
	}()
	before, e := f.Stat()
	if e != nil || !referencePrivateFile(before) {
		return nil, errMemoryReferences
	}
	data, e = io.ReadAll(io.LimitReader(f, 65537))
	if e != nil || len(data) > 65536 {
		return nil, errMemoryReferences
	}
	after, e := f.Stat()
	current, ce := stat(path)
	if e != nil || ce != nil || !referencePrivateFile(after) || !referencePrivateFile(current) || !os.SameFile(before, after) || !os.SameFile(before, current) || before.Size() != after.Size() || before.Size() != current.Size() || !before.ModTime().Equal(after.ModTime()) || !before.ModTime().Equal(current.ModTime()) {
		return nil, errMemoryReferences
	}
	return data, nil
}
func referencePrivateFile(info os.FileInfo) bool {
	if info == nil {
		return false
	}
	uid, known := memoryUID(info)
	current, supported := memoryCurrentUID()
	return supported && known && uid == current && info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0 && info.Size() >= 0 && info.Size() <= 65536
}
func (b *referenceBuilder) service(index int, s memoryReferenceService) {
	if s.Platform != b.io.platform || uint64(s.UID) != uint64(b.uid) {
		b.unavailable(index, "service_host_unavailable")
		return
	}
	// Backend defaults to launchd; admission above must precede construction.
	h := serviceHost{platform: s.Platform, home: s.Home, configHome: s.ConfigHome, uid: s.UID}
	path := filepath.Join(s.StateDir, h.recordName())
	if !inventoryPath(path) {
		b.unavailable(index, "invalid_service_path")
		return
	}
	if reason := b.reserve(65537); reason != "" {
		b.unavailable(index, reason)
		return
	}
	ancestors, e := referenceAncestors(path, b.uid, b.io.lstat)
	state, se := b.io.lstat(s.StateDir)
	if e != nil || se != nil || state == nil || !memoryPrivateDirectory(state) {
		b.unavailable(index, "service_ancestry_unavailable")
		return
	}
	raw, e := b.io.readService(path)
	if e != nil || len(raw) > 65536 || !referenceAncestorsSame(ancestors, b.io.lstat) {
		b.unavailable(index, "service_capture_unavailable")
		return
	}
	b.result.AcceptedBytes += int64(len(raw))
	p, e := parseMemoryReferenceService(raw, h, s.StateDir)
	if e != nil {
		b.unavailable(index, "service_record_invalid")
		return
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	if !b.metadata.charge([]string{path, digest}) {
		b.failed = true
		return
	}
	o := &b.result.Observations[index]
	o.Path = path
	o.SHA256 = digest
	o.Status = "captured"
	b.reference(index, p.Config, "saved_service_config")
}
