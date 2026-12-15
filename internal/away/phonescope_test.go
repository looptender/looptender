package away

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPhoneScopeIsCheckedSavedAndCleared(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "away")
	if p, err := LoadPhoneScope(dir); p != nil || err != nil {
		t.Fatalf("missing = %+v %v", p, err)
	}
	by := By{Kind: ByPerson, Device: "example-device", Check: CheckSession}
	good := PhoneScope{Scope: []string{"loop:example-loop", "project:example-app"}, Projects: []Project{{Name: "example-app", Key: "0123456789abcdef"}}, ChangedAt: t0, By: by}
	for _, bad := range []PhoneScope{
		{Scope: nil, ChangedAt: t0, By: by},
		{Scope: []string{"project:example-app"}, ChangedAt: t0, By: by},
		{Scope: []string{"loop:example-loop", "loop:example-loop"}, ChangedAt: t0, By: by},
		{Scope: []string{"loop:example-loop"}, By: by},
		{Scope: []string{"loop:example-loop"}, ChangedAt: t0, By: By{Kind: ByAgent, Check: CheckSession}},
		{Scope: []string{"everything"}, ChangedAt: t0, By: by},
	} {
		if err := SavePhoneScope(dir, bad); err == nil {
			t.Errorf("saved %+v", bad)
		}
	}
	if err := SavePhoneScope(dir, good); err != nil {
		t.Fatal(err)
	}
	p, err := LoadPhoneScope(dir)
	if err != nil || p == nil || len(p.Scope) != 2 || !p.ChangedAt.Equal(t0) {
		t.Fatalf("loaded %+v %v", p, err)
	}
	if err := os.WriteFile(filepath.Join(dir, PhoneScopeName), []byte(`{"version":1,"scope":["project:example-app"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, err := LoadPhoneScope(dir); p != nil || err == nil {
		t.Fatalf("an invalid file loaded: %+v", p)
	}
	if err := ClearPhoneScope(dir); err != nil {
		t.Fatal(err)
	}
	if p, err := LoadPhoneScope(dir); p != nil || err != nil {
		t.Fatalf("after clear = %+v %v", p, err)
	}
	if err := ClearPhoneScope(dir); err != nil {
		t.Fatalf("clearing twice = %v", err)
	}
}
