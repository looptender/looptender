package main

import (
	"regexp"
	"testing"

	"github.com/looptender/looptender/internal/coordname"
)

var loopIDProviderOrModelWord = regexp.MustCompile(`(^|-)(claude|codex|antigravity|cursor|grok|gemini|gpt|opus|sonnet|haiku|neon)(-|$)`)

func TestStudioCoordinatorIDHoldsProjectAndRoleOnly(t *testing.T) {
	repo := "/projects/example-notes"
	first := studioCoordinatorProposal(repo, "", nil, "ab12")
	if first.ID != "example-notes-coordinator" || first.Name != "Example Notes · Coordinator ("+studioCoordinatorProvider+")" {
		t.Fatalf("first proposal %q %q", first.Name, first.ID)
	}
	known := []coordname.KnownLoop{{Loop: first.ID, DisplayName: first.Name, SameProject: true, Live: true}}
	second := studioCoordinatorProposal(repo, "", known, "ab12")
	if second.ID != "example-notes-coordinator-2" {
		t.Fatalf("second proposal %q %q", second.Name, second.ID)
	}
	legacy := []coordname.KnownLoop{{Loop: "example-notes-coordinator-antigravity-2", DisplayName: "Example Notes · Coordinator (Antigravity)", SameProject: true, Live: true}}
	beside := studioCoordinatorProposal(repo, "", legacy, "ab12")
	if beside.ID != "example-notes-coordinator-2" {
		t.Fatalf("proposal beside an earlier loop %q %q", beside.Name, beside.ID)
	}
	if legacy[0].Loop != "example-notes-coordinator-antigravity-2" {
		t.Fatalf("an existing ID was changed to %q", legacy[0].Loop)
	}
	for _, id := range []string{first.ID, second.ID, beside.ID} {
		if loopIDProviderOrModelWord.MatchString(id) {
			t.Errorf("ID %q names a provider or model", id)
		}
	}
	if got := studioCoordinatorProposal("/projects/codex-tools", "", nil, "ab12").ID; got != "codex-tools-coordinator" {
		t.Errorf("a provider word in the project's own name: %q", got)
	}
}

func TestInitOffersTheProjectFolderAsTheLoopID(t *testing.T) {
	for project, want := range map[string]string{
		"/projects/example-notes": "example-notes",
		"/projects/Example Notes": "example-notes",
		"/projects/codex-tools":   "codex-tools",
		"/projects/日本語":           "my-loop",
	} {
		if got := initDefaultName(project); got != want {
			t.Errorf("%s: %q, want %q", project, got, want)
		}
	}
}
