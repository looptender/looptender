package main

import (
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
)

// Ancestors are observed cooperatively, never followed or claimed immutable.
// Missing optional roots are allowed only after all existing ancestors pass.
func referenceAncestors(path string, uid uint32, stat func(string) (os.FileInfo, error)) (map[string]os.FileInfo, error) {
	parts := []string{}
	for p := filepath.Dir(path); ; p = filepath.Dir(p) {
		parts = append(parts, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	seen := map[string]os.FileInfo{}
	missing := false
	for n := len(parts) - 1; n >= 0; n-- {
		p := parts[n]
		s, e := stat(p)
		if errors.Is(e, os.ErrNotExist) {
			missing = true
			seen[p] = nil
			continue
		}
		if e != nil || s == nil || missing {
			return nil, errMemoryReferences
		}
		owner, known := memoryUID(s)
		if !known || (owner != 0 && owner != uid) || !s.IsDir() || s.Mode()&os.ModeSymlink != 0 || s.Mode().Perm()&0022 != 0 {
			return nil, errMemoryReferences
		}
		seen[p] = s
	}
	return seen, nil
}
func referenceAncestorsSame(before map[string]os.FileInfo, stat func(string) (os.FileInfo, error)) bool {
	for p, want := range before {
		got, e := stat(p)
		if want == nil {
			if !errors.Is(e, os.ErrNotExist) {
				return false
			}
			continue
		}
		if e != nil || got == nil || !os.SameFile(want, got) || want.Mode() != got.Mode() {
			return false
		}
		beforeUID, bk := memoryUID(want)
		afterUID, ak := memoryUID(got)
		if !bk || !ak || beforeUID != afterUID {
			return false
		}
	}
	return true
}
func (b *referenceBuilder) openDirectory(path string) (memoryReferenceDirectory, os.FileInfo, map[string]os.FileInfo, string) {
	if reason := b.reserve(4096); reason != "" {
		return nil, nil, nil, reason
	}
	ancestors, e := referenceAncestors(path, b.uid, b.io.lstat)
	if e != nil {
		return nil, nil, nil, "ancestor_unavailable"
	}
	prior, e := b.io.lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		if referenceAncestorsSame(ancestors, b.io.lstat) {
			return nil, nil, ancestors, "missing"
		}
		return nil, nil, nil, "path_changed"
	}
	if e != nil || prior == nil || !memoryPrivateDirectory(prior) {
		return nil, nil, nil, "directory_unavailable"
	}
	f, e := b.io.openDirectory(path)
	if e != nil {
		return nil, nil, nil, "directory_unavailable"
	}
	b.result.AcceptedBytes += 256
	got, e := f.Stat()
	if e != nil || got == nil || !memoryPrivateDirectory(got) || !os.SameFile(prior, got) || !referenceAncestorsSame(ancestors, b.io.lstat) {
		_ = f.Close()
		return nil, nil, nil, "directory_changed"
	}
	return f, got, ancestors, ""
}
func (b *referenceBuilder) finishDirectory(path string, f memoryReferenceDirectory, want os.FileInfo, ancestors map[string]os.FileInfo) bool {
	after, e := f.Stat()
	current, pe := b.io.lstat(path)
	ae := referenceAncestorsSame(ancestors, b.io.lstat)
	ce := f.Close()
	b.result.AcceptedBytes += 256
	return e == nil && pe == nil && ce == nil && ae && after != nil && current != nil && memoryPrivateDirectory(after) && memoryPrivateDirectory(current) && os.SameFile(want, after) && os.SameFile(want, current) && want.ModTime().Equal(after.ModTime()) && want.ModTime().Equal(current.ModTime())
}
func (b *referenceBuilder) directory(index int, root memoryReferenceRoot) {
	f, st, ancestors, reason := b.openDirectory(root.Path)
	if reason != "" {
		if reason == "missing" && !root.Required {
			zero := 0
			b.result.Observations[index].Status = "absent_optional"
			b.result.Observations[index].Entries = &zero
			return
		}
		b.unavailable(index, reason)
		return
	}
	count := 0
	complete := false
	// Retain entries as observations immediately; sorting the bounded indices does
	// not change identity or hide entries returned with an error.
	indices := []int{}
	for !b.failed {
		if reason = b.reserve(8192); reason != "" {
			break
		}
		entries, e := f.ReadDir(1)
		if len(entries) > 1 {
			b.failed = true
			break
		}
		for _, entry := range entries {
			name := entry.Name()
			if len(name) > 4096 {
				b.failed = true
				break
			}
			b.result.AcceptedBytes += int64(len(name) + 256)
			count++
			raw := base64.StdEncoding.EncodeToString([]byte(name))
			o := memoryReferenceObservation{Ref: inventoryRef("memory_reference_entry_v1", b.result.Observations[index].Ref, raw), ParentRef: b.result.Observations[index].Ref, Kind: "setup_entry", RawNameBase64: raw, Status: "unprocessed"}
			j := b.add(o)
			if j < 0 {
				// Stop on whole-result failure, but still finish and close the directory.
				break
			}
			indices = append(indices, j)
			if !utf8.ValidString(name) || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "\x00\r\n/\\") || !inventoryPath(filepath.Join(root.Path, name)) {
				b.unavailable(j, "invalid_entry_name")
				continue
			}
			path := filepath.Join(root.Path, name)
			if !b.metadata.charge(path) {
				b.failed = true
				break
			}
			b.result.Observations[j].Path = path
		}
		if e != nil {
			if errors.Is(e, io.EOF) {
				complete = true
			} else {
				reason = "directory_read_unavailable"
			}
			break
		}
		if len(entries) == 0 {
			reason = "directory_read_unavailable"
			break
		}
	}
	if !b.finishDirectory(root.Path, f, st, ancestors) {
		complete = false
		reason = "directory_changed_or_close_failed"
	}
	if b.failed {
		return
	}
	if !complete {
		if reason == "" {
			reason = "directory_membership_unavailable"
		}
		b.unavailable(index, reason)
		for _, j := range indices {
			if b.result.Observations[j].Status == "unprocessed" {
				b.unavailable(j, "root_membership_unavailable")
			}
		}
		return
	}
	b.result.Observations[index].Status = "captured"
	b.result.Observations[index].Entries = &count
	sort.Slice(indices, func(i, j int) bool {
		return b.result.Observations[indices[i]].RawNameBase64 < b.result.Observations[indices[j]].RawNameBase64
	})
	for _, j := range indices {
		if b.failed {
			break
		}
		if b.result.Observations[j].Status == "unprocessed" {
			b.child(j)
		}
	}
}
func (b *referenceBuilder) child(index int) {
	path := b.result.Observations[index].Path
	f, st, ancestors, reason := b.openDirectory(path)
	if reason != "" {
		b.unavailable(index, reason)
		return
	}
	found := []string{}
	unavailable := false
	for _, name := range []string{config.FileName, config.LegacyFileName} {
		p := filepath.Join(path, name)
		if !inventoryPath(p) {
			b.unavailable(index, "invalid_config_path")
			unavailable = true
			continue
		}
		if b.ctx.Err() != nil {
			b.unavailable(index, "cancelled")
			unavailable = true
			break
		}
		_, e := b.io.lstat(p) // existence only; strict collector owns actual file admission.
		if e == nil {
			found = append(found, p)
		} else if !errors.Is(e, os.ErrNotExist) {
			b.unavailable(index, "config_selection_unavailable")
			unavailable = true
		}
	}
	if !b.finishDirectory(path, f, st, ancestors) {
		b.unavailable(index, "directory_changed_or_close_failed")
		return
	}
	if !unavailable {
		b.result.Observations[index].Status = "no_default_config"
		if len(found) > 0 {
			b.result.Observations[index].Status = "captured"
		}
	}
	if len(found) == 2 {
		b.result.Observations[index].Reasons = append(b.result.Observations[index].Reasons, "default_selection_ambiguous")
		b.result.UnresolvedSelection = true
	}
	for _, p := range found {
		b.reference(index, p, filepath.Base(p))
	}
}
