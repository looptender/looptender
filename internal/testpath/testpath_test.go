package testpath

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestAbsIsAbsoluteAndCleanHere(t *testing.T) {
	for _, slash := range []string{"/", "/example/repo", "/example/with space"} {
		if got := Abs(slash); !filepath.IsAbs(got) || filepath.Clean(got) != got {
			t.Errorf("%s became %s, which is not a clean absolute path here", slash, got)
		}
	}
	var read string
	if err := json.Unmarshal([]byte(InText(`"/example/repo"`, "/example")), &read); err != nil || read != Abs("/example/repo") {
		t.Errorf("a quoted path reads back as %q: %v", read, err)
	}
}

func TestAbsPerSystem(t *testing.T) {
	for goos, want := range map[string]string{"darwin": "/example/repo", "linux": "/example/repo", "windows": `C:\example\repo`} {
		if got := absFor(goos, "/example/repo"); got != want {
			t.Errorf("%s: %s, want %s", goos, got, want)
		}
	}
}

func TestInTextPerSystem(t *testing.T) {
	const text = "a: /example/one\nb: [/example/two, \"/example/three\"]\nc: {d: /example}\ne: https://example.com/example/x /examples ./example/y\n"
	if got := inTextFor("linux", text, "/example"); got != text {
		t.Errorf("linux changed the text:\n%s", got)
	}
	const want = "a: C:\\example\\one\nb: [C:\\example\\two, \"C:\\\\example\\\\three\"]\nc: {d: C:\\example}\ne: https://example.com/example/x /examples ./example/y\n"
	if got := inTextFor("windows", text, "/example"); got != want {
		t.Errorf("windows:\n%s\nwant\n%s", got, want)
	}
	if again := inTextFor("windows", want, "/example"); again != want {
		t.Errorf("rewriting twice changed the text:\n%s", again)
	}
}

func TestAPathWithNoLeadingSlashPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("accepted")
		}
	}()
	Abs("example/repo")
}

func TestAPathInJSONTextIsFoundAsJSONWritesIt(t *testing.T) {
	for _, path := range []string{"/example/repo", `C:\example\repo`} {
		b, err := json.Marshal(map[string]string{"dir": path})
		if err != nil {
			t.Fatal(err)
		}
		if want := `{"dir":"` + InJSON(path) + `"}`; string(b) != want {
			t.Errorf("%s, want %s", b, want)
		}
		if !Named(string(b), path) || !Named("Read "+path+" first.", path) {
			t.Errorf("%s is not found", path)
		}
		if Named(string(b), path+"-other") {
			t.Errorf("a path %s does not name is found", b)
		}
	}
	if got := InJSON("/example/repo"); got != "/example/repo" {
		t.Errorf("a POSIX path changed: %s", got)
	}
}
