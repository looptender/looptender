package sharedpaths

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"strings"
	"testing"
	"time"
)

func TestSharedPathsBudget(t *testing.T) {
	now := time.Unix(100, 0)
	for _, delta := range []time.Duration{-1, 0, 1} {
		b := budget{end: now.Add(delta), now: func() time.Time { return now }}
		if (b.check() == nil) != (delta > 0) {
			t.Fatalf("equality boundary %d", delta)
		}
	}
	if (budget{}).check() == nil {
		t.Fatal("zero budget")
	}
}
func TestSharedPathsConfigPolicy(t *testing.T) {
	base := "core.repositoryformatversion\n0\x00core.bare\nfalse\x00core.filemode\ntrue\x00"
	tests := []struct {
		name, s string
		ok      bool
	}{
		{"ordinary", base + "remote.origin.url\nhttps://example.com/project.git\x00remote.origin.fetch\n+refs/heads/*:refs/remotes/origin/*\x00branch.main.remote\norigin\x00branch.main.merge\nrefs/heads/main\x00user.name\nFictional # User\x00", true},
		{"implicit", base + "core.ignorecase\x00", true}, {"unicode", base + "user.name\n試験é\x00", true},
		{"value boundary", base + "user.name\n" + strings.Repeat("x", 4096) + "\x00", true},
		{"value overflow", base + "user.name\n" + strings.Repeat("x", 4097) + "\x00", false},
		{"duplicate", base + "core.filemode\nfalse\x00", false}, {"unknown", base + "core.autocrlf\nfalse\x00", false},
		{"include", base + "include.path\nfixture\x00", false}, {"filter", base + "filter.x.process\nfixture\x00", false},
		{"fsmonitor", base + "core.fsmonitor\nfalse\x00", false}, {"hooks", base + "core.hookspath\nfixture\x00", false},
		{"format", strings.Replace(base, "\n0", "\n1", 1), false}, {"bare", strings.Replace(base, "false", "true", 1), false},
		{"missing", "core.bare\nfalse\x00", false}, {"unterminated", strings.TrimSuffix(base, "\x00"), false},
		{"value newline", base + "user.name\nx\ny\x00", false}, {"bad utf8", base + "user.name\n\xff\x00", false},
		{"wrong fetch", base + "remote.origin.fetch\n+refs/heads/*:refs/remotes/other/*\x00", false},
		{"unknown extension", base + "extensions.worktreeconfig\ntrue\x00", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if (configPolicy([]byte(tt.s)) == nil) != tt.ok {
				t.Fatal("policy outcome")
			}
		})
	}
	// A valid prefix cannot justify dropping a forbidden suffix.
	if configPolicy([]byte(base)) != nil || configPolicy([]byte(base+"filter.x.clean\nfixture\x00")) == nil {
		t.Fatal("truncated prefix control")
	}
}
func TestSharedPathsRawPaths(t *testing.T) {
	record := func(p string) string {
		return ":100644 100644 " + strings.Repeat("a", 40) + " " + strings.Repeat("0", 40) + " M\x00" + p + "\x00"
	}
	raw := record("é/試験\nname\t.txt") + record("A") + record("a") + record("module/inside")
	paths, e := rawPaths([]byte(raw), []string{"module"})
	if e != nil || len(paths) != 3 {
		t.Fatalf("typed path set %v", e)
	}
	if _, ok := paths["é/試験\nname\t.txt"]; !ok {
		t.Fatal("lost exact Unicode delimiters")
	}
	for _, s := range []string{record("../escape"), record("/absolute"), record("x//y"), record("bad\xff"), record("x") + record("x"), strings.TrimSuffix(record("x"), "\x00"), strings.Replace(record("x"), " M\x00", " R100\x00", 1)} {
		if _, e := rawPaths([]byte(s), nil); e == nil {
			t.Fatal("malformed raw accepted")
		}
	}
	// Deliberate line-splitting loses the exact newline-bearing filename.
	if len(strings.Split(raw, "\n")) == 1 {
		t.Fatal("newline sensitivity missing")
	}
}
func fixtureIndex(paths ...string) []byte {
	b := []byte{'D', 'I', 'R', 'C', 0, 0, 0, 2, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(b[8:], uint32(len(paths)))
	for _, p := range paths {
		start := len(b)
		entry := make([]byte, 62)
		binary.BigEndian.PutUint32(entry[24:], 0100644)
		binary.BigEndian.PutUint16(entry[60:], uint16(len(p)))
		b = append(b, entry...)
		b = append(b, []byte(p)...)
		b = append(b, 0)
		for (len(b)-start)%8 != 0 {
			b = append(b, 0)
		}
	}
	return sealIndex(b)
}
func sealIndex(b []byte) []byte { sum := sha1.Sum(b); return append(b, sum[:]...) }
func TestSharedPathsIndexBeforeGit(t *testing.T) {
	valid := fixtureIndex("A", "a", "é\n\t")
	entries, e := parseIndex(valid)
	if e != nil || len(entries) != 3 {
		t.Fatal(e)
	}
	for _, tt := range []struct {
		name string
		edit func([]byte) []byte
	}{
		{"version3", func(b []byte) []byte { b[7] = 3; return b }},
		{"unmerged", func(b []byte) []byte { b[72] = 0x10; return b }},
		{"assume unchanged", func(b []byte) []byte { b[72] = 0x80; return b }},
		{"extended skip", func(b []byte) []byte { b[72] = 0x40; return b }},
		{"split link", func(b []byte) []byte { return append(b, []byte("link\x00\x00\x00\x00")...) }},
		{"unknown optional", func(b []byte) []byte { return append(b, []byte("UNTR\x00\x00\x00\x00")...) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := append([]byte{}, valid[:len(valid)-20]...)
			if _, e := parseIndex(sealIndex(tt.edit(b))); e == nil {
				t.Fatal("unsupported index accepted")
			}
		})
	}
	for _, p := range []string{".gitattributes", "nested/.gitattributes", "../escape"} {
		if _, e := parseIndex(fixtureIndex(p)); e == nil {
			t.Fatal("path accepted")
		}
	}
	corrupt := bytes.Clone(valid)
	corrupt[13] ^= 1
	if _, e := parseIndex(corrupt); e == nil {
		t.Fatal("checksum ignored")
	}
	tree := append([]byte("\x001 0\n"), make([]byte, 20)...)
	if !validCacheTree(tree) || validCacheTree(append(tree, 'x')) || validCacheTree([]byte("\x00-2 0\n")) {
		t.Fatal("TREE grammar")
	}
}
