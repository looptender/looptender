package nativelane

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLaneGitIsForCodexLanesOnlyAndNeedsANewerBuild(t *testing.T) {
	dir := t.TempDir()
	if err := EnableWith(dir, 1, 1, "claude-code", GitOptions{On: true}); err == nil {
		t.Fatal("lane Git enabled for Claude Code lanes")
	}
	if err := EnableWith(dir, 1, 1, "codex", GitOptions{Network: true}); err == nil {
		t.Fatal("lane network enabled without lane Git")
	}
	if _, exists, _ := Load(dir); exists {
		t.Fatal("a refused enable wrote the record")
	}
	if err := EnableWith(dir, 1, 1, "codex", GitOptions{On: true, Network: true}); err != nil {
		t.Fatal(err)
	}
	f, _, err := Load(dir)
	if err != nil || f.Version != VersionWithLaneGit || !f.LaneGit || !f.LaneNetwork {
		t.Fatalf("enabled with Git: %+v %v", f, err)
	}
	if err := Enable(dir, 1, 1, "codex"); err != nil {
		t.Fatal(err)
	}
	if f, _, err := Load(dir); err != nil || f.Version != VersionWithProvider || f.LaneGit || f.LaneNetwork {
		t.Fatalf("enabled again without Git: %+v %v", f, err)
	}
}

func TestLoadRefusesALaneGitRecordThatDoesNotHoldTogether(t *testing.T) {
	const nonce = "0123456789abcdef0123456789abcdef"
	for name, body := range map[string]string{
		"git on claude code":     `{"version":3,"enabled":true,"maxActive":1,"maxPerDay":1,"laneProvider":"claude-code","laneGit":true,"lanes":[]}`,
		"git on the legacy kind": `{"version":3,"enabled":true,"maxActive":1,"maxPerDay":1,"laneGit":true,"lanes":[]}`,
		"network without git":    `{"version":3,"enabled":true,"maxActive":1,"maxPerDay":1,"laneProvider":"codex","laneNetwork":true,"lanes":[]}`,
		"git at version 2":       `{"version":2,"enabled":true,"maxActive":1,"maxPerDay":1,"laneProvider":"codex","laneGit":true,"lanes":[]}`,
		"nonce on a claude lane": `{"version":3,"enabled":true,"maxActive":1,"maxPerDay":1,"laneProvider":"codex","lanes":[{"id":"a","adapter":"claude","profileNonce":"` + nonce + `"}]}`,
		"short nonce":            `{"version":3,"enabled":true,"maxActive":1,"maxPerDay":1,"laneProvider":"codex","lanes":[{"id":"a","adapter":"codex","profileNonce":"0123"}]}`,
		"upper-case nonce":       `{"version":3,"enabled":true,"maxActive":1,"maxPerDay":1,"laneProvider":"codex","lanes":[{"id":"a","adapter":"codex","profileNonce":"0123456789ABCDEF0123456789ABCDEF"}]}`,
		"network without nonce":  `{"version":3,"enabled":true,"maxActive":1,"maxPerDay":1,"laneProvider":"codex","lanes":[{"id":"a","adapter":"codex","profileNetwork":true}]}`,
		"nonce at version 2":     `{"version":2,"enabled":true,"maxActive":1,"maxPerDay":1,"laneProvider":"codex","lanes":[{"id":"a","adapter":"codex","profileNonce":"` + nonce + `"}]}`,
	} {
		dir := t.TempDir()
		os.MkdirAll(Dir(dir), 0o700)
		os.WriteFile(filepath.Join(Dir(dir), fileName), []byte(body), 0o600)
		if _, _, err := Load(dir); !errors.Is(err, ErrRecord) {
			t.Errorf("%s: %v", name, err)
		}
	}
	dir := t.TempDir()
	os.MkdirAll(Dir(dir), 0o700)
	os.WriteFile(filepath.Join(Dir(dir), fileName), []byte(`{"version":3,"enabled":true,"maxActive":1,"maxPerDay":1,"laneProvider":"codex","lanes":[{"id":"a","adapter":"codex","profileNonce":"`+nonce+`","profileNetwork":true}]}`), 0o600)
	if f, _, err := Load(dir); err != nil || !f.Lanes[0].LaneRepository() {
		t.Fatalf("a lane Git lane from an earlier enable: %+v %v", f, err)
	}
}

func TestALanesOriginNeverCarriesACredential(t *testing.T) {
	for raw, want := range map[string]string{
		"https://example-user:example-token@git.example.com/example/app.git":                    "https://git.example.com/example/app.git",
		"https://example-token@git.example.com/example/app.git":                                 "https://git.example.com/example/app.git",
		"https://git.example.com/example/app.git?access_token=example-token":                    "https://git.example.com/example/app.git",
		"ssh://git@git.example.com/example/app.git":                                             "ssh://git@git.example.com/example/app.git",
		"ssh://git@git.example.com/example/app.git?access_token=example-token#example-fragment": "ssh://git@git.example.com/example/app.git",
		"ssh://git:example-token@git.example.com/example/app.git":                               "ssh://git.example.com/example/app.git",
		"git@git.example.com:example/app.git":                                                   "git@git.example.com:example/app.git",
		"git:example-token@git.example.com:example/app.git":                                     "git.example.com:example/app.git",
		"/srv/example/app.git":         "/srv/example/app.git",
		"file:///srv/example/app.git":  "/srv/example/app.git",
		"https://exa mple.com/app.git": "",
		"":                             "",
	} {
		if got := laneOriginURL(raw); got != want {
			t.Errorf("%q: got %q, want %q", raw, got, want)
		}
	}
}
