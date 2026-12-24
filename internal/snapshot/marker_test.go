package snapshot

import "testing"

func TestFileWordsNameTheMarkerOnlyOnWindows(t *testing.T) {
	for goos, want := range map[string]string{
		"darwin":  "the file",
		"linux":   "the file",
		"windows": "example.json and example.json.present (whichever is there)",
	} {
		if got := fileWords(goos, "the file", "example.json"); got != want {
			t.Errorf("%s: %s", goos, got)
		}
	}
}
