package cortexpack

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
)

const pinnedDigest = "sha256:e383450a18b5325529a3bc89c45f2f937c918ea93cd6a22cb0afa6146f74c3fe"

func TestOnlyTheCIEntryIsSuggested(t *testing.T) {
	var suggested, ids []string
	for _, e := range Entries() {
		ids = append(ids, e.ID)
		if e.Suggested {
			suggested = append(suggested, e.ID)
		}
	}
	if !slices.Equal(suggested, []string{"prove-ci-changes"}) {
		t.Fatalf("suggested %v", suggested)
	}
	for _, id := range []string{"no-code-comments", "no-ai-attribution", "docs-upkeep"} {
		if !slices.Contains(ids, id) {
			t.Fatalf("%s is not offered", id)
		}
	}
}

func TestChangedEntriesNeedANewVersion(t *testing.T) {
	if Version != 1 || Digest() != pinnedDigest {
		t.Fatalf("version %d has digest %s; a changed entry needs a new version and a new pin", Version, Digest())
	}
}

func plan(t *testing.T, before string, take ...string) Change {
	t.Helper()
	c, err := Plan([]byte(before), take)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPlanKeepsEveryByteOutsideTheSection(t *testing.T) {
	for name, before := range map[string]string{
		"new file":            "",
		"ends in a newline":   "# Example\n\nKeep  this.\n",
		"no final newline":    "# Example\n\nKeep this.",
		"ends in blank lines": "# Example\n\n\n",
		"windows endings":     "# Example\r\n\r\nKeep this.\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			c := plan(t, before, "prove-ci-changes")
			if !bytes.HasPrefix(c.After, []byte(before)) {
				t.Fatalf("existing text changed: %q", c.After)
			}
			if strings.Contains(before, "\r\n") && strings.Count(string(c.After), "\n") != strings.Count(string(c.After), "\r\n") {
				t.Fatalf("mixed line endings: %q", c.After)
			}
			tail := "\n\nWritten later by a person.\n"
			full := string(c.After) + tail
			more := plan(t, full, "docs-upkeep")
			if !bytes.HasPrefix(more.After, []byte(before)) || !bytes.HasSuffix(more.After, []byte(tail)) {
				t.Fatalf("text around the section changed: %q", more.After)
			}
			if !slices.Equal(more.Already, []string{"prove-ci-changes"}) || !slices.Equal(more.Added, []string{"docs-upkeep"}) || strings.Count(string(more.After), markerWord) != 2 {
				t.Fatalf("second plan %+v", more)
			}
			again := plan(t, string(more.After), "docs-upkeep", "prove-ci-changes")
			if len(again.Added) != 0 || !bytes.Equal(again.After, more.After) {
				t.Fatalf("a repeated choice changed the file: %+v", again)
			}
		})
	}
}

func TestPlanTakesOnlyWhatIsNamed(t *testing.T) {
	if c := plan(t, "# Example\n"); len(c.Added) != 0 || string(c.After) != "# Example\n" {
		t.Fatalf("a plan with no choice added %v", c.Added)
	}
	c := plan(t, "", "docs-upkeep")
	for _, e := range Entries() {
		if strings.Contains(string(c.After), e.Rule) != (e.ID == "docs-upkeep") {
			t.Fatalf("%s: %s", e.ID, c.After)
		}
	}
	if _, err := Plan(nil, []string{"made-up"}); !errors.Is(err, ErrUnknownEntry) {
		t.Fatalf("unknown entry: %v", err)
	}
}

func TestAnEditedSectionIsAConflict(t *testing.T) {
	written := string(plan(t, "# Example\n", "prove-ci-changes", "docs-upkeep").After)
	begin := written[strings.Index(written, "<!--") : strings.Index(written, "-->")+3]
	for name, c := range map[string]struct {
		text string
		want error
	}{
		"reworded rule":       {strings.Replace(written, "Prove a CI change", "Try a CI change", 1), ErrEdited},
		"line added":          {strings.Replace(written, endMarker, "- A project rule.\n"+endMarker, 1), ErrEdited},
		"rule removed":        {strings.Replace(written, "- "+Entries()[0].Rule+"\n", "", 1), ErrEdited},
		"heading changed":     {strings.Replace(written, heading, "## Our rules", 1), ErrEdited},
		"end marker removed":  {strings.Replace(written, endMarker, "", 1), ErrEdited},
		"begin marker gone":   {strings.Replace(written, begin, "", 1), ErrEdited},
		"digest changed":      {strings.Replace(written, "sha256:", "sha256:0", 1), ErrEdited},
		"section copied":      {written + written, ErrEdited},
		"markers out of turn": {endMarker + "\n" + begin + "\n", ErrEdited},
		"another version":     {strings.Replace(written, "default@1 ", "default@2 ", 1), ErrOtherVersion},
		"not text":            {"\xff\xfe#\x00", ErrNotText},
	} {
		t.Run(name, func(t *testing.T) {
			if c.text == written {
				t.Fatal("the case edits nothing")
			}
			got, err := Plan([]byte(c.text), []string{"no-code-comments"})
			if !errors.Is(err, c.want) || string(got.After) != c.text {
				t.Fatalf("err %v, after %q", err, got.After)
			}
		})
	}
	if c := plan(t, strings.ReplaceAll(written, "\n", "\r\n"), "no-code-comments"); len(c.Already) != 2 {
		t.Fatalf("a checkout with Windows line endings: %+v", c)
	}
}
