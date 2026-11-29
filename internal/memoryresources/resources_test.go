package memoryresources

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMemoryResourcesCanonicalParity(t *testing.T) {
	b, err := Embedded()
	if err != nil || b.Identity != digest(manifestBytes) || len(b.Members) != 9 {
		t.Fatal("embedded package unavailable", err)
	}
	for _, m := range b.Members {
		raw, err := os.ReadFile(filepath.Join("..", "..", "tools", filepath.FromSlash(m.Path)))
		if err != nil || !bytes.Equal(raw, m.Bytes) {
			t.Fatal("canonical bytes differ", m.Path, err)
		}
	}
	b.Members[0].Bytes[0] ^= 1
	again, err := Embedded()
	if err != nil || bytes.Equal(b.Members[0].Bytes, again.Members[0].Bytes) {
		t.Fatal("caller mutated embedded resource")
	}
}
func resourceFixture(t *testing.T, edit func(*manifest, []*zip.FileHeader, [][]byte)) ([]byte, []byte) {
	t.Helper()
	var m manifest
	if json.Unmarshal(manifestBytes, &m) != nil {
		t.Fatal("fixture manifest")
	}
	z, e := zip.NewReader(bytes.NewReader(archiveBytes), int64(len(archiveBytes)))
	if e != nil {
		t.Fatal(e)
	}
	headers := []*zip.FileHeader{}
	data := [][]byte{}
	b, e := Embedded()
	if e != nil {
		t.Fatal(e)
	}
	for i, f := range z.File {
		h := f.FileHeader
		headers = append(headers, &h)
		data = append(data, append([]byte{}, b.Members[i].Bytes...))
	}
	edit(&m, headers, data)
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for i, h := range headers {
		dest, e := w.CreateHeader(h)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = dest.Write(data[i]); e != nil {
			t.Fatal(e)
		}
	}
	if w.Close() != nil {
		t.Fatal("fixture archive")
	}
	raw := buf.Bytes()
	m.ArchiveSize = len(raw)
	m.ArchiveSHA256 = digest(raw)
	encoded, e := json.Marshal(m)
	if e != nil {
		t.Fatal(e)
	}
	return raw, append(encoded, '\n')
}
func TestMemoryResourcesRefuseInvalid(t *testing.T) {
	cases := map[string]func(*manifest, []*zip.FileHeader, [][]byte){
		"changed member": func(m *manifest, h []*zip.FileHeader, b [][]byte) { b[0][0] ^= 1 },
		"duplicate":      func(m *manifest, h []*zip.FileHeader, b [][]byte) { h[1].Name = h[0].Name },
		"traversal": func(m *manifest, h []*zip.FileHeader, b [][]byte) {
			h[0].Name = "../escape.py"
			m.Files[0].Path = h[0].Name
		},
		"absolute":     func(m *manifest, h []*zip.FileHeader, b [][]byte) { h[0].Name = "/escape.py" },
		"backslash":    func(m *manifest, h []*zip.FileHeader, b [][]byte) { h[0].Name = `continuity\__init__.py` },
		"extra name":   func(m *manifest, h []*zip.FileHeader, b [][]byte) { h[0].Name = "continuity/extra.py" },
		"symlink":      func(m *manifest, h []*zip.FileHeader, b [][]byte) { h[0].SetMode(os.ModeSymlink | 0600) },
		"directory":    func(m *manifest, h []*zip.FileHeader, b [][]byte) { h[0].SetMode(os.ModeDir | 0600) },
		"public":       func(m *manifest, h []*zip.FileHeader, b [][]byte) { h[0].SetMode(0644) },
		"compressed":   func(m *manifest, h []*zip.FileHeader, b [][]byte) { h[0].Method = zip.Deflate },
		"wrong format": func(m *manifest, h []*zip.FileHeader, b [][]byte) { m.Format = "future" },
		"wrong entry":  func(m *manifest, h []*zip.FileHeader, b [][]byte) { m.Entry = "continuity/projection.py" },
		"member bound": func(m *manifest, h []*zip.FileHeader, b [][]byte) { m.Files[0].Size = 256*1024 + 1 },
		"aggregate":    func(m *manifest, h []*zip.FileHeader, b [][]byte) { m.TotalBytes++ },
		"missing":      func(m *manifest, h []*zip.FileHeader, b [][]byte) { m.Files = m.Files[:8] },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			a, m := resourceFixture(t, edit)
			if b, e := validate(a, m, digest(m)); e == nil || len(b.Members) != 0 {
				t.Fatal("invalid artifact accepted")
			}
		})
	}
	for name, raw := range map[string][]byte{"missing": nil, "truncated": archiveBytes[:len(archiveBytes)-1], "oversize": make([]byte, MaxBytes+1)} {
		t.Run(name+" archive", func(t *testing.T) {
			if _, e := validate(raw, manifestBytes, manifestSHA256); e == nil {
				t.Fatal("broken archive accepted")
			}
		})
	}
	for name, raw := range map[string][]byte{"duplicate": bytes.Replace(manifestBytes, []byte(`"python":"3.9"`), []byte(`"python":"3.9","python":"3.9"`), 1), "trailing": append(append([]byte{}, manifestBytes...), []byte("{}")...), "missing": nil, "oversize": make([]byte, 16*1024+1)} {
		t.Run(name+" manifest", func(t *testing.T) {
			if _, e := validate(archiveBytes, raw, digest(raw)); e == nil {
				t.Fatal("invalid manifest accepted")
			}
		})
	}
}
func TestMemoryResourcesBoundIdentity(t *testing.T) {
	a, m := resourceFixture(t, func(m *manifest, h []*zip.FileHeader, b [][]byte) {
		b[0] = append(b[0], []byte("# different artifact\n")...)
		m.Files[0].Size = len(b[0])
		m.Files[0].SHA256 = digest(b[0])
		m.TotalBytes += len("# different artifact\n")
	})
	if _, e := validate(a, m, digest(m)); e != nil {
		t.Fatal("distinct self-consistent control invalid", e)
	}
	if _, e := validate(a, m, manifestSHA256); e == nil {
		t.Fatal("foreign artifact bypassed compiled identity")
	}
}
