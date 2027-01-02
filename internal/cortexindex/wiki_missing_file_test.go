package cortexindex

import "testing"

func TestWikiLinkWithExtensionToAMissingNoteIsReported(t *testing.T) {
	report := Check(Input{
		Index: []byte("- see [[gone.md]]\n- see [[plain.md]]\n- see [[kept.md]]\n"),
		Files: []File{{Path: "kept.md", Content: []byte("---\nname: kept\n---\n")}},
		Stat: func(rel string) string {
			if rel == "plain.md" {
				return TargetPresent
			}
			return TargetMissing
		},
	})
	var missing []string
	for _, f := range report.Findings {
		if f.Kind == FindingMissingTarget {
			missing = append(missing, f.Target)
		}
	}
	if len(missing) != 1 || missing[0] != "gone.md" {
		t.Fatalf("missing targets %v, want [gone.md]", missing)
	}
}

func TestWikiLinkOutsideTheMemoryDirectoryIsNotLookedUp(t *testing.T) {
	report := Check(Input{
		Index: []byte("- [[../outside.md]] [[/outside.md]] [[~/outside.md]]\n"),
		Stat: func(rel string) string {
			t.Errorf("looked up %q", rel)
			return TargetMissing
		},
	})
	if report.LinksNotChecked != 3 {
		t.Fatalf("not checked %d, want 3", report.LinksNotChecked)
	}
}
