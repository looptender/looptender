package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStudioNeedNoteOnlyWithIdentifiers(t *testing.T) {
	whole := "Pick the schema for thr_example123 before /fictional/repo merges."
	masked := "Pick the schema for [hidden] before [hidden] merges."
	held := func(identifiers bool) dockReport {
		n := dockNeed{Key: "l000000000001", Loop: "Example · Coordinator", Kind: "held", Waiting: "held", By: "terminal", Reason: "It was marked as waiting from a terminal.", Note: masked, NoteMasked: true}
		if identifiers {
			n.Note, n.MaskedNote = whole, masked
		}
		return dockReport{ReadAt: dockNow, Complete: true, Identifiers: identifiers,
			Loops:    []dockLoop{{Key: "l000000000001", Name: "example-coordinator", State: "waiting_for_you", Can: []string{"resume", "stop"}}},
			NeedsYou: []dockNeed{n, {Key: "l000000000002", Loop: "Example · Lane", Kind: "held", Reason: "It is held for a person."}}}
	}

	local := buildStudioSnapshot(held(true), "v0.5.0")
	if got := local.NeedsYou[0]; got.Note != whole || !got.NoteMasked || got.MaskedNote != masked || got.NoteWithheld {
		t.Fatalf("identifiers read: %+v", got)
	}
	if got := local.NeedsYou[1]; got.Note != "" || got.NoteMasked || got.MaskedNote != "" || got.NoteWithheld {
		t.Fatalf("need without a note: %+v", got)
	}

	def := buildStudioSnapshot(held(false), "v0.5.0")
	if got := def.NeedsYou[0]; got.Note != "" || got.MaskedNote != "" || got.NoteMasked || !got.NoteWithheld {
		t.Fatalf("default read: %+v", got)
	}
	if def.NeedsYou[1].NoteWithheld {
		t.Fatalf("withheld set without a note: %+v", def.NeedsYou[1])
	}
	body, _ := json.Marshal(def)
	for _, leak := range []string{"Pick the schema", "[hidden]", "thr_example123"} {
		if strings.Contains(string(body), leak) {
			t.Fatalf("default read leaked %q", leak)
		}
	}
}
