package admission

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cases := []struct {
		name    string
		path    string
		deferAt string
		source  string
		err     string
	}{
		{"missing file is the default", filepath.Join(dir, "absent.yaml"), "high", "default", ""},
		{"empty file is the default level", write("empty.yaml", "\n"), "high", "", ""},
		{"overloaded", write("over.yaml", "load:\n  defer_at: overloaded\n"), "overloaded", "", ""},
		{"off", write("off.yaml", "load:\n  defer_at: off\n"), "off", "", ""},
		{"unknown level falls back", write("bad.yaml", "load:\n  defer_at: sometimes\n"), "high", "default", "not high, overloaded or off"},
		{"unknown key falls back", write("key.yaml", "load:\n  defer_after: high\n"), "high", "default", "not understood"},
		{"not yaml falls back", write("junk.yaml", "load: [\n"), "high", "default", "not understood"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := LoadFile(c.path)
			if s.DeferAt != c.deferAt {
				t.Fatalf("DeferAt = %q; want %q", s.DeferAt, c.deferAt)
			}
			want := c.source
			if want == "" {
				want = c.path
			}
			if s.Source != want {
				t.Fatalf("Source = %q; want %q", s.Source, want)
			}
			if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
				t.Fatalf("err = %v; want %q", err, c.err)
			}
		})
	}
}
