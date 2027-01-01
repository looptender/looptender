package pathlinks

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLocationsNameEveryLinkAndTheEnd(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(parts ...string) string { return filepath.Join(append([]string{root}, parts...)...) }
	for _, dir := range []string{at("first"), at("second", "tools")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{at("first", "tools"): at("second", "tools"), at("alias"): "first", at("loop"): "loop"} {
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("links are not available: %v", err)
		}
	}
	for path, want := range map[string][]string{
		at("second", "tools", "new"):   {at("second", "tools", "new")},
		at("first", "tools", "new"):    {at("first", "tools"), at("second", "tools", "new")},
		at("alias", "tools", "a", "b"): {at("alias"), at("first", "tools"), at("second", "tools", "a", "b")},
		at("second", "tools"):          {at("second", "tools")},
	} {
		if got := Locations(path); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	if got := Locations(at("loop")); len(got) != maxLinks+1 {
		t.Errorf("a link to itself: %d locations", len(got))
	}
}
