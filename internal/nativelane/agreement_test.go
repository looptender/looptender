package nativelane

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/prompt"
)

func TestARequestedLaneGetsTheWorkingAgreementOnce(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	const items = "  Preset: Standard\n  Merging: person (preset)\n"
	for _, c := range []struct {
		name, brief string
		agreement   prompt.WorkingAgreement
		want        string
		count       int
	}{
		{"delivered", "Update the example guide.", prompt.WorkingAgreement{Project: "example-app", Items: items}, "Working agreement for example-app", 1},
		{"already in the brief", "Update the example guide.\n" + items, prompt.WorkingAgreement{Project: "example-app", Items: items}, "Update the example guide.", 1},
		{"unusable", "Update the example guide.", prompt.WorkingAgreement{Project: "example-app", Unusable: "changed outside a person's review"}, "workingAgreementUnusable: changed outside a person's review", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			enableCodex(t, dir, 1, 1)
			req := codexRequest(t, dir, "docs")
			req.PromptFile, req.PromptText = "", c.brief
			if _, err := RequestSpawn(req, now); err != nil {
				t.Fatal(err)
			}
			f := &fakeSpawn{}
			deps := startDeps(f, now, true)
			deps.Agreement = func() prompt.WorkingAgreement { return c.agreement }
			if _, err := StartRequested(context.Background(), dir, "example-loop", codexResolver, deps); err != nil || len(f.prompts) != 1 {
				t.Fatalf("start: %v, %d prompts", err, len(f.prompts))
			}
			got := f.prompts[0]
			if !strings.HasPrefix(got, "Update the example guide.") || !strings.Contains(got, c.want) || strings.Count(got, "Preset: Standard") != c.count || !strings.HasSuffix(got, HandoffInstructions("docs")) {
				t.Fatalf("lane brief:\n%s", got)
			}
		})
	}
}
