package sharedpaths

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"reflect"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

// A descriptor is a bounded observation of supplied configuration and existing
// control, not SDK identity authentication or a claim of ownership.
type admittedDescriptor struct {
	sources string
	roots   []string
	control []byte
}

func captureDescriptor(r Request, a *acquisition) (admittedDescriptor, string) {
	var zero admittedDescriptor
	if !cleanAbsolute(r.Record.ConfigPath) || r.Record.FollowsStandard {
		return zero, "unavailable_sources"
	}
	// Inspect supplied source paths before the captured parser opens dependencies.
	primary, e := descriptorRead(a, r.Record.ConfigPath, int(config.CaptureMaxBytes))
	if e != nil {
		return zero, "unavailable_sources"
	}
	preview, e := config.Parse(primary)
	if e != nil || preview.Loop.FollowsStandard() {
		return zero, "unavailable_sources"
	}
	if fallback := preview.Loop.Fallbacks; fallback != "" {
		if !filepath.IsAbs(fallback) {
			fallback = filepath.Join(filepath.Dir(r.Record.ConfigPath), fallback)
		}
		if _, e = descriptorRead(a, fallback, int(config.CaptureMaxBytes)); e != nil {
			return zero, "unavailable_sources"
		}
	}
	captured, e := config.LoadCaptured(r.Record.ConfigPath, config.CaptureOptions{PrivateNoFollow: true})
	for _, source := range captured.Sources {
		if source.Problem == "close_failed" {
			return zero, "cleanup_unknown"
		}
	}
	if e != nil || !captured.Complete || captured.Config == nil {
		return zero, "unavailable_sources"
	}
	cfg := captured.Config
	for _, s := range captured.Sources {
		raw, e := descriptorRead(a, s.Path, int(config.CaptureMaxBytes))
		h := sha256.Sum256(raw)
		if e != nil || hex.EncodeToString(h[:]) != s.SHA256 {
			return zero, "unavailable_sources"
		}
	}
	l := cfg.Loop
	if l.Name != r.Record.Loop || l.Adapter != "bb" || l.BB == nil || l.BB.NewThread || l.Provider != r.Record.Provider || l.FollowsStandard() || !cleanAbsolute(l.StateDir) {
		return zero, "unavailable_reference"
	}
	if r.Record.RegistryStateDir != "" && r.Record.RegistryStateDir != l.StateDir {
		return zero, "unavailable_reference"
	}
	if len(l.Progress.Repositories) < 1 || len(l.Progress.Repositories) > 16 {
		return zero, "unavailable_sources"
	}
	seen := map[string]bool{}
	for _, root := range l.Progress.Repositories {
		if !cleanAbsolute(root) || seen[root] {
			return zero, "unavailable_sources"
		}
		seen[root] = true
	}
	raw, e := descriptorRead(a, filepath.Join(l.StateDir, control.FileName), wireByteLimit)
	if e != nil {
		return zero, "unavailable_owner"
	}
	// Reject duplicate/case-aliased top-level fields before the standard control
	// decoder. Unknown fields refuse; observations never repair a control record.
	value, e := parseBindingValue(raw)
	if e != nil {
		return zero, "unavailable_owner"
	}
	obj, ok := value.(map[string]any)
	if !ok {
		return zero, "unavailable_owner"
	}
	fields := map[string]bool{}
	typ := reflect.TypeOf(control.File{})
	for i := 0; i < typ.NumField(); i++ {
		tag := typ.Field(i).Tag.Get("json")
		for j, c := range tag {
			if c == ',' {
				tag = tag[:j]
				break
			}
		}
		fields[tag] = true
	}
	for k := range obj {
		if !fields[k] {
			return zero, "unavailable_owner"
		}
	}
	var ctl control.File
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&ctl) != nil || ctl.Ownership == nil || ctl.PendingTransfer != nil || ctl.SupersededBy != "" || control.CheckOwner(ctl, r.Record.ThreadID, false) != nil {
		return zero, "unavailable_owner"
	}
	target := l.BB.Thread
	if ctl.BBTarget != "" {
		target = ctl.BBTarget
	}
	if target != r.Record.ThreadID {
		return zero, "unavailable_owner"
	}
	return admittedDescriptor{cfg.SourcesDigest(), append([]string(nil), l.Progress.Repositories...), raw}, ""
}

// Metadata-only admission precedes content acquisition; the second opened
// descriptor must retain that exact stamp and private mode. Parents are checked
// by acquisition, and the retained observation participates in closing equality.
func descriptorRead(a *acquisition, path string, limit int) ([]byte, error) {
	_, before, e := a.observe(path, 0, false)
	if e != nil || before.absent || before.meta.mode&0077 != 0 {
		return nil, errUnavailable
	}
	raw, after, e := a.remember(path, limit, true)
	if e != nil || before.meta != after.meta {
		return nil, errUnavailable
	}
	return raw, nil
}
