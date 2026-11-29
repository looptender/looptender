// Package memoryresources verifies binary-owned code resources without filesystem
// or process operations. WORK semantics remain in the canonical Python source.
package memoryresources

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
)

const MaxBytes = 1 << 20

var ErrUnavailable = errors.New("memory resources unavailable")
var names = []string{"continuity/__init__.py", "continuity/core/__init__.py", "continuity/core/coordinator_coverage.py", "continuity/core/files.py", "continuity/core/project_work.py", "continuity/core/validation.py", "continuity/inspect_projection.py", "continuity/memory.py", "continuity/projection.py"}

type fileRecord struct {
	Path   string `json:"path"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
}
type manifest struct {
	Format        string       `json:"format"`
	Entry         string       `json:"entry"`
	Python        string       `json:"python"`
	Platforms     []string     `json:"platforms"`
	Files         []fileRecord `json:"files"`
	ArchiveSize   int          `json:"archiveSize"`
	ArchiveSHA256 string       `json:"archiveSha256"`
	TotalBytes    int          `json:"totalBytes"`
}
type Member struct {
	Path  string
	Bytes []byte
}
type Bundle struct {
	Identity string
	Entry    string
	Members  []Member
}

func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// Embedded returns detached, validated bytes. Merely importing this package
// performs no validation, extraction, environment lookup or interpreter work.
func Embedded() (Bundle, error) { return validate(archiveBytes, manifestBytes, manifestSHA256) }
func validate(archive, raw []byte, expected string) (Bundle, error) {
	fail := func() (Bundle, error) { return Bundle{}, ErrUnavailable }
	if len(raw) == 0 || len(raw) > 16*1024 || len(archive) == 0 || len(archive) > MaxBytes || digest(raw) != expected {
		return fail()
	}
	var m manifest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&m) != nil {
		return fail()
	}
	// The generator's canonical serialization rejects duplicates, trailing data,
	// missing fields and alternate spellings before any archive interpretation.
	canonical, err := json.Marshal(m)
	if err != nil || !bytes.Equal(append(canonical, '\n'), raw) || m.Format != "looptender-memory-resources-1" || m.Entry != "continuity/memory.py" || m.Python != "3.9" || len(m.Platforms) != 2 || m.Platforms[0] != "darwin" || m.Platforms[1] != "linux" || len(m.Files) != len(names) || m.ArchiveSize != len(archive) || m.ArchiveSHA256 != digest(archive) || m.TotalBytes < 1 || m.TotalBytes > MaxBytes {
		return fail()
	}
	z, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil || len(z.File) != len(names) || z.Comment != "" {
		return fail()
	}
	b := Bundle{Identity: expected, Entry: m.Entry}
	total := 0
	for i, name := range names {
		f, record := z.File[i], m.Files[i]
		if record.Path != name || record.Size < 1 || record.Size > 256*1024 || f.Name != name || f.Method != zip.Store || !f.Mode().IsRegular() || f.Mode().Perm() != 0600 || f.Flags&1 != 0 || f.UncompressedSize64 != uint64(record.Size) || f.CompressedSize64 != uint64(record.Size) {
			return fail()
		}
		r, e := f.Open()
		if e != nil {
			return fail()
		}
		data, e := io.ReadAll(io.LimitReader(r, int64(record.Size)+1))
		closeErr := r.Close()
		if e != nil || closeErr != nil || len(data) != record.Size || digest(data) != record.SHA256 {
			return fail()
		}
		total += len(data)
		if total > MaxBytes {
			return fail()
		}
		b.Members = append(b.Members, Member{Path: name, Bytes: data})
	}
	if total != m.TotalBytes {
		return fail()
	}
	return b, nil
}
