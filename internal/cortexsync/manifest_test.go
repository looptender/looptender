package cortexsync

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func digestOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestBuildManifestDeterministicAndCanonical(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.FixedZone("UTC+2", 2*3600))
	e1 := Entry{RelativePath: "notes/plan.md", SHA256: digestOf("plan"), Bytes: 4, ModTime: now}
	e2 := Entry{RelativePath: "MEMORY.md", SHA256: digestOf("memory"), Bytes: 6, ModTime: now}
	e3 := Entry{RelativePath: "decisions.md", SHA256: digestOf("decisions"), Bytes: 9, ModTime: now}

	m1, err := BuildManifest("example-app", now, []Entry{e1, e2, e3})
	if err != nil {
		t.Fatalf("BuildManifest failed: %v", err)
	}
	m2, err := BuildManifest("example-app", now, []Entry{e3, e1, e2})
	if err != nil {
		t.Fatalf("BuildManifest reversed failed: %v", err)
	}

	if m1.SchemaVersion != SchemaVersion || m1.ProjectSlug != "example-app" {
		t.Fatalf("unexpected header: %+v", m1)
	}
	if m1.EntryCount != 3 || m1.TotalBytes != 19 {
		t.Fatalf("unexpected counts: count=%d bytes=%d", m1.EntryCount, m1.TotalBytes)
	}
	if m1.TreeSHA256 != m2.TreeSHA256 {
		t.Fatalf("TreeSHA256 not order-independent: %s vs %s", m1.TreeSHA256, m2.TreeSHA256)
	}
	wantOrder := []string{"MEMORY.md", "decisions.md", "notes/plan.md"}
	for i, want := range wantOrder {
		if m1.Entries[i].RelativePath != want {
			t.Errorf("entry[%d] = %q, want %q", i, m1.Entries[i].RelativePath, want)
		}
		if m1.Entries[i].ModTime.Location() != time.UTC {
			t.Errorf("entry[%d].ModTime not UTC: %v", i, m1.Entries[i].ModTime)
		}
	}

	// Verify exact canonical TreeSHA256 formula: "<rel>\x00<sha256>\x00<bytes>\n".
	canonical := "MEMORY.md\x00" + e2.SHA256 + "\x006\n" +
		"decisions.md\x00" + e3.SHA256 + "\x009\n" +
		"notes/plan.md\x00" + e1.SHA256 + "\x004\n"
	if wantTree := digestOf(canonical); m1.TreeSHA256 != wantTree {
		t.Fatalf("TreeSHA256 = %s, want %s", m1.TreeSHA256, wantTree)
	}

	// Empty manifest encodes entries as [] rather than null.
	emptyM, err := BuildManifest("empty-app", now, nil)
	if err != nil {
		t.Fatalf("empty BuildManifest failed: %v", err)
	}
	raw, err := json.Marshal(emptyM)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"entries":[]`) {
		t.Fatalf("expected non-null empty entries array in JSON: %s", string(raw))
	}
}

func TestBuildManifestValidationTable(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	goodHash := digestOf("ok")

	cases := []struct {
		name    string
		slug    string
		entries []Entry
		wantErr string
	}{
		{
			name:    "invalid slug uppercase",
			slug:    "BadSlug",
			wantErr: "invalid project slug",
		},
		{
			name:    "invalid slug empty",
			slug:    "",
			wantErr: "invalid project slug",
		},
		{
			name:    "empty relative path",
			slug:    "example",
			entries: []Entry{{RelativePath: "", SHA256: goodHash, Bytes: 1}},
			wantErr: "must not be empty",
		},
		{
			name:    "leading slash",
			slug:    "example",
			entries: []Entry{{RelativePath: "/MEMORY.md", SHA256: goodHash, Bytes: 1}},
			wantErr: "leading or trailing slash",
		},
		{
			name:    "trailing slash",
			slug:    "example",
			entries: []Entry{{RelativePath: "notes/", SHA256: goodHash, Bytes: 1}},
			wantErr: "leading or trailing slash",
		},
		{
			name:    "dot-dot traversal",
			slug:    "example",
			entries: []Entry{{RelativePath: "notes/../secret.md", SHA256: goodHash, Bytes: 1}},
			wantErr: "invalid segment",
		},
		{
			name:    "dot segment",
			slug:    "example",
			entries: []Entry{{RelativePath: "./MEMORY.md", SHA256: goodHash, Bytes: 1}},
			wantErr: "invalid segment",
		},
		{
			name:    "empty double-slash segment",
			slug:    "example",
			entries: []Entry{{RelativePath: "notes//a.md", SHA256: goodHash, Bytes: 1}},
			wantErr: "invalid segment",
		},
		{
			name:    "windows backslash",
			slug:    "example",
			entries: []Entry{{RelativePath: `notes\a.md`, SHA256: goodHash, Bytes: 1}},
			wantErr: "POSIX '/'",
		},
		{
			name:    "control character in path",
			slug:    "example",
			entries: []Entry{{RelativePath: "notes/a\nb.md", SHA256: goodHash, Bytes: 1}},
			wantErr: "non-graphic",
		},
		{
			name:    "uppercase hex sha256",
			slug:    "example",
			entries: []Entry{{RelativePath: "MEMORY.md", SHA256: strings.ToUpper(goodHash), Bytes: 1}},
			wantErr: "invalid lowercase sha256",
		},
		{
			name:    "short sha256",
			slug:    "example",
			entries: []Entry{{RelativePath: "MEMORY.md", SHA256: "abcdef", Bytes: 1}},
			wantErr: "invalid lowercase sha256",
		},
		{
			name:    "negative bytes",
			slug:    "example",
			entries: []Entry{{RelativePath: "MEMORY.md", SHA256: goodHash, Bytes: -1}},
			wantErr: "negative byte count",
		},
		{
			name: "duplicate exact path",
			slug: "example",
			entries: []Entry{
				{RelativePath: "MEMORY.md", SHA256: goodHash, Bytes: 1},
				{RelativePath: "MEMORY.md", SHA256: goodHash, Bytes: 1},
			},
			wantErr: "duplicate relative path",
		},
		{
			name: "case-colliding paths",
			slug: "example",
			entries: []Entry{
				{RelativePath: "WORK.md", SHA256: goodHash, Bytes: 1},
				{RelativePath: "work.md", SHA256: goodHash, Bytes: 1},
			},
			wantErr: "case-colliding relative paths",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := BuildManifest(tc.slug, now, tc.entries); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestDiffTable(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	shared := Entry{RelativePath: "MEMORY.md", SHA256: digestOf("same"), Bytes: 4, ModTime: now}
	localOnly := Entry{RelativePath: "local.md", SHA256: digestOf("local"), Bytes: 5, ModTime: now}
	remoteOnly := Entry{RelativePath: "remote.md", SHA256: digestOf("remote"), Bytes: 6, ModTime: now}
	divLocal := Entry{RelativePath: "decisions.md", SHA256: digestOf("v1"), Bytes: 2, ModTime: now}
	divRemote := Entry{RelativePath: "decisions.md", SHA256: digestOf("v2"), Bytes: 2, ModTime: now}
	caseLocal := Entry{RelativePath: "WORK.md", SHA256: digestOf("same-work"), Bytes: 9, ModTime: now}
	caseRemote := Entry{RelativePath: "work.md", SHA256: digestOf("same-work"), Bytes: 9, ModTime: now}

	// 1. Identical manifests -> inSync true.
	mSameA, _ := BuildManifest("app", now, []Entry{shared})
	mSameB, _ := BuildManifest("app", now.Add(time.Minute), []Entry{shared})
	resSame := Diff(mSameA, mSameB)
	if !resSame.InSync || resSame.Summary != (DiffSummary{Unchanged: 1}) || len(resSame.Items) != 1 || resSame.Items[0].Kind != DiffUnchanged {
		t.Fatalf("expected in-sync diff, got %+v", resSame)
	}

	// 2. Mixed unchanged, local_only, remote_only, diverged (content), and diverged (case collision).
	mLocal, err := BuildManifest("app", now, []Entry{shared, localOnly, divLocal, caseLocal})
	if err != nil {
		t.Fatal(err)
	}
	mRemote, err := BuildManifest("app", now, []Entry{shared, remoteOnly, divRemote, caseRemote})
	if err != nil {
		t.Fatal(err)
	}
	res := Diff(mLocal, mRemote)
	if res.InSync {
		t.Fatalf("expected InSync=false, got %+v", res)
	}
	wantSummary := DiffSummary{Unchanged: 1, LocalOnly: 1, RemoteOnly: 1, Diverged: 2}
	if res.Summary != wantSummary {
		t.Fatalf("summary = %+v, want %+v", res.Summary, wantSummary)
	}
	gotKinds := map[string]DiffKind{}
	for _, it := range res.Items {
		gotKinds[it.RelativePath] = it.Kind
	}
	wantKinds := map[string]DiffKind{
		"MEMORY.md":    DiffUnchanged,
		"WORK.md":      DiffDiverged,
		"decisions.md": DiffDiverged,
		"local.md":     DiffLocalOnly,
		"remote.md":    DiffRemoteOnly,
	}
	for k, want := range wantKinds {
		if gotKinds[k] != want {
			t.Errorf("diff[%q] = %q, want %q", k, gotKinds[k], want)
		}
	}
	// Verify deterministic sorted order.
	for i := 1; i < len(res.Items); i++ {
		if res.Items[i-1].RelativePath > res.Items[i].RelativePath {
			t.Fatalf("items not sorted: %+v", res.Items)
		}
	}
}
