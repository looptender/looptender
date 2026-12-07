package cortexsync

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const SchemaVersion = 1

const maxRelativePathBytes = 1024

type Entry struct {
	RelativePath string    `json:"relativePath"`
	SHA256       string    `json:"sha256"`
	Bytes        int64     `json:"bytes"`
	ModTime      time.Time `json:"modTime"`
}

type Manifest struct {
	SchemaVersion int       `json:"schemaVersion"`
	ProjectSlug   string    `json:"projectSlug"`
	GeneratedAt   time.Time `json:"generatedAt"`
	TreeSHA256    string    `json:"treeSha256"`
	EntryCount    int       `json:"entryCount"`
	TotalBytes    int64     `json:"totalBytes"`
	Entries       []Entry   `json:"entries"`
}

type DiffKind string

const (
	DiffUnchanged  DiffKind = "unchanged"
	DiffLocalOnly  DiffKind = "local_only"
	DiffRemoteOnly DiffKind = "remote_only"
	DiffDiverged   DiffKind = "diverged"
)

type DiffItem struct {
	RelativePath string   `json:"relativePath"`
	Kind         DiffKind `json:"kind"`
	Local        *Entry   `json:"local,omitempty"`
	Remote       *Entry   `json:"remote,omitempty"`
}

type DiffSummary struct {
	Unchanged  int `json:"unchanged"`
	LocalOnly  int `json:"localOnly"`
	RemoteOnly int `json:"remoteOnly"`
	Diverged   int `json:"diverged"`
}

type DiffResult struct {
	LocalTreeSHA256  string      `json:"localTreeSha256"`
	RemoteTreeSHA256 string      `json:"remoteTreeSha256"`
	InSync           bool        `json:"inSync"`
	Summary          DiffSummary `json:"summary"`
	Items            []DiffItem  `json:"items"`
}

func validSlug(s string) bool {
	if len(s) == 0 || len(s) > 48 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if i == 0 && !isAlnum {
			return false
		}
		if !isAlnum && c != '-' {
			return false
		}
	}
	return true
}

func validRelativePOSIXPath(p string) error {
	if p == "" {
		return errors.New("relative path must not be empty")
	}
	if len(p) > maxRelativePathBytes {
		return fmt.Errorf("relative path exceeds %d bytes", maxRelativePathBytes)
	}
	if !utf8.ValidString(p) {
		return errors.New("relative path must be valid UTF-8")
	}
	if strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return fmt.Errorf("relative path %q must not have a leading or trailing slash", p)
	}
	if strings.ContainsRune(p, '\\') {
		return fmt.Errorf("relative path %q must use POSIX '/' separators", p)
	}
	for _, r := range p {
		if r == 0 || !unicode.IsGraphic(r) {
			return fmt.Errorf("relative path %q contains non-graphic characters", p)
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("relative path %q contains invalid segment %q", p, seg)
		}
	}
	return nil
}

func validSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func BuildManifest(slug string, now time.Time, entries []Entry) (Manifest, error) {
	if !validSlug(slug) {
		return Manifest{}, fmt.Errorf("invalid project slug %q", slug)
	}
	sorted := make([]Entry, len(entries))
	seenFold := make(map[string]string, len(entries))
	var totalBytes int64
	for i, ent := range entries {
		if err := validRelativePOSIXPath(ent.RelativePath); err != nil {
			return Manifest{}, err
		}
		if !validSHA256Hex(ent.SHA256) {
			return Manifest{}, fmt.Errorf("entry %q has invalid lowercase sha256 digest", ent.RelativePath)
		}
		if ent.Bytes < 0 {
			return Manifest{}, fmt.Errorf("entry %q has negative byte count %d", ent.RelativePath, ent.Bytes)
		}
		fold := strings.ToLower(ent.RelativePath)
		if prev, dup := seenFold[fold]; dup {
			if prev == ent.RelativePath {
				return Manifest{}, fmt.Errorf("duplicate relative path %q", ent.RelativePath)
			}
			return Manifest{}, fmt.Errorf("case-colliding relative paths %q and %q", prev, ent.RelativePath)
		}
		seenFold[fold] = ent.RelativePath
		if !ent.ModTime.IsZero() {
			ent.ModTime = ent.ModTime.UTC()
		}
		sorted[i] = ent
		totalBytes += ent.Bytes
	}

	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].RelativePath < sorted[j].RelativePath
	})

	h := sha256.New()
	for _, ent := range sorted {
		_, _ = h.Write([]byte(ent.RelativePath))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(ent.SHA256))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(strconv.FormatInt(ent.Bytes, 10)))
		_, _ = h.Write([]byte{'\n'})
	}
	treeSum := hex.EncodeToString(h.Sum(nil))

	genAt := now
	if !genAt.IsZero() {
		genAt = genAt.UTC()
	}

	return Manifest{
		SchemaVersion: SchemaVersion,
		ProjectSlug:   slug,
		GeneratedAt:   genAt,
		TreeSHA256:    treeSum,
		EntryCount:    len(sorted),
		TotalBytes:    totalBytes,
		Entries:       sorted,
	}, nil
}

func Diff(local, remote Manifest) DiffResult {
	localByFold := make(map[string]Entry, len(local.Entries))
	for _, e := range local.Entries {
		localByFold[strings.ToLower(e.RelativePath)] = e
	}
	remoteByFold := make(map[string]Entry, len(remote.Entries))
	for _, e := range remote.Entries {
		remoteByFold[strings.ToLower(e.RelativePath)] = e
	}

	allFolds := make(map[string]struct{}, len(localByFold)+len(remoteByFold))
	for k := range localByFold {
		allFolds[k] = struct{}{}
	}
	for k := range remoteByFold {
		allFolds[k] = struct{}{}
	}

	items := make([]DiffItem, 0, len(allFolds))
	var summary DiffSummary
	for fk := range allFolds {
		le, hasL := localByFold[fk]
		re, hasR := remoteByFold[fk]
		switch {
		case hasL && !hasR:
			lc := le
			items = append(items, DiffItem{
				RelativePath: le.RelativePath,
				Kind:         DiffLocalOnly,
				Local:        &lc,
			})
			summary.LocalOnly++
		case !hasL && hasR:
			rc := re
			items = append(items, DiffItem{
				RelativePath: re.RelativePath,
				Kind:         DiffRemoteOnly,
				Remote:       &rc,
			})
			summary.RemoteOnly++
		default:
			lc, rc := le, re
			if le.RelativePath == re.RelativePath && le.SHA256 == re.SHA256 && le.Bytes == re.Bytes {
				items = append(items, DiffItem{
					RelativePath: le.RelativePath,
					Kind:         DiffUnchanged,
					Local:        &lc,
					Remote:       &rc,
				})
				summary.Unchanged++
			} else {
				items = append(items, DiffItem{
					RelativePath: le.RelativePath,
					Kind:         DiffDiverged,
					Local:        &lc,
					Remote:       &rc,
				})
				summary.Diverged++
			}
		}
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].RelativePath != items[j].RelativePath {
			return items[i].RelativePath < items[j].RelativePath
		}
		return items[i].Kind < items[j].Kind
	})

	inSync := summary.LocalOnly == 0 && summary.RemoteOnly == 0 && summary.Diverged == 0 &&
		local.TreeSHA256 == remote.TreeSHA256

	return DiffResult{
		LocalTreeSHA256:  local.TreeSHA256,
		RemoteTreeSHA256: remote.TreeSHA256,
		InSync:           inSync,
		Summary:          summary,
		Items:            items,
	}
}
