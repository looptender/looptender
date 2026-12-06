package main

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

// adoptSchemaRoots are the records a build rewrites in a loop's state
// directory: state.json, control.json, the incident journal, sends.json,
// health.json, deliveries.json and goal.json. Not covered: new values of an
// existing string field (an enum), which an older build may misread without
// any field changing, and records an older build only reads or appends to
// (runs.jsonl, the run graph, build-adoption.json).
var adoptSchemaRoots = []reflect.Type{
	reflect.TypeOf(control.LocalOwner{}), reflect.TypeOf(state.File{}), reflect.TypeOf(control.File{}), reflect.TypeOf(incident.Journal{}),
	reflect.TypeOf(state.Ledger{}), reflect.TypeOf(health.Registry{}), reflect.TypeOf(report.DeliveryHistory{}), reflect.TypeOf(control.Goal{}),
}

// adoptSchemaFingerprints holds, for each adoptStateFormat, the fingerprint
// of the records an earlier build would rewrite without understanding a
// field it does not know (adoptSchemaRoots). A daemon never switches to a build with a lower state format,
// so a field added to any of them must come with a new state format, or a
// build without the field could be switched to and drop it.
var adoptSchemaFingerprints = map[int]string{
	1: "d4e5947f3f88eeb97f1c01720852963f0200212620c05e88b857eb776a7827a2",
	// 2: owner hand-off moves: state.json gained pendingOwnerMove and
	// control.json's owner gained followed.
	2: "66e6b2bc08152cee8471ad61274cad7b1ffdfb449f1716a2f62d4660e6ceb534",
	// 3: state.json gained childMove (moving a left conversation's child
	// threads) and limitWaitReport's reason and reportSection.
	3: "9a7aa1130ff38ab6bbcb65b4d0d80e1b52e4ce42304954aa922f44d685fe30f5",
	// 4: state.json gained movedAt and movedControlAt (the mark transfer apply
	// leaves on its own hold; kept out of control.json so older builds can
	// still pause a moved loop).
	4: "4c0b2fe163cafb87ef954ed2590ad21a69ac214ab5062c473a96609572d5bcb5",
	// 5: state.json's childMove gained transfer and left (a child move made
	// by transfer apply, or its choice to leave the children).
	5: "dc1f9bcc270d8fff7841264b2d32bb55a3865caf613828e0983cd77cf7efec9a",
	// 6: state.json gained childSuccessors and childSuccessorsCreated
	// (successor threads replacing child lanes blocked on another provider)
	// and childMove's movedIds.
	6: "caa99878e54f0d0a3dde2da240155cd6b9b23db79beab3d6e5429b342c9ed73b",
	// 7: control.json gained the revision-bound completion declaration.
	7: "f6695f821d46c75967e144d4215846fc0817c7beac95700af1f546efbbfdad71",
	// 8: combined goal completion and incident schema 15 lifecycle/admission evidence.
	8: "dc0fdbf1d2be4518c6c9f86fe07451868b39170ec166b04d7af4077c5824a16d",
	// 9: tagged local ownership is preserved only by its restrictive writers.
	9: "ef515a2aa8c900903127b17740f67b6676cbd89098963868b7d3d10814e006d0",
	// 10: one step for five changes to state.json: the context's
	// handoffProposed (the handoff proposal made once per crossing of
	// propose_handoff_at_tokens, #788), per-route switch-back records
	// and return probes (#807), queuedError (how long an errored
	// target's queued messages have gone undispatched, #799), and
	// childHashesKeyed (child-error records keyed with the loop's
	// lanes.key, #805), and errorTurnSeen, errorTurnTarget, turnRestarted,
	// turnEpisodes and lastTurnEpisodeAt (an error episode started by a
	// turn that worked and failed again between two checks).
	10: "e536d28e9ea165fe75a72d080414bd1ee37cc08208085f3f9b1d0559994630ff",
}

// schemaFingerprint lists every JSON field reachable from t, by path, with
// its kind, and hashes the sorted list.
func schemaFingerprint(roots ...reflect.Type) (string, []string) {
	var fields []string
	seen := map[reflect.Type]bool{}
	var walk func(prefix string, t reflect.Type)
	walk = func(prefix string, t reflect.Type) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map {
			if t.Kind() == reflect.Map {
				prefix += "{}"
			} else if t.Kind() != reflect.Pointer {
				prefix += "[]"
			}
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || !strings.HasPrefix(t.PkgPath(), "github.com/looptender/") {
			fields = append(fields, prefix+":"+t.Kind().String())
			return
		}
		if seen[t] {
			fields = append(fields, prefix+":"+t.Name())
			return
		}
		seen[t] = true
		defer delete(seen, t)
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			name := strings.Split(f.Tag.Get("json"), ",")[0]
			if name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
			if f.Anonymous && f.Tag.Get("json") == "" {
				walk(prefix, f.Type)
				continue
			}
			walk(prefix+"."+name, f.Type)
		}
	}
	for _, r := range roots {
		walk(r.String(), r)
	}
	sort.Strings(fields)
	sum := sha256.Sum256([]byte(strings.Join(fields, "\n")))
	return hex.EncodeToString(sum[:]), fields
}

func TestAdoptStateFormatFollowsTheSchemas(t *testing.T) {
	got, fields := schemaFingerprint(adoptSchemaRoots...)
	if want := adoptSchemaFingerprints[adoptStateFormat]; got != want {
		t.Fatalf("a record a build rewrites in the state directory changed (%d fields). An earlier build would drop what it does not know, "+
			"so raise adoptStateFormat in adopt_build.go and record this fingerprint for it in adoptSchemaFingerprints: %q", len(fields), got)
	}
	// Each format has its own fingerprint: a rise without a change, or a
	// change recorded under an old number, is caught too.
	seen := map[string]int{}
	for format, fp := range adoptSchemaFingerprints {
		if other, ok := seen[fp]; ok {
			t.Fatalf("formats %d and %d share a fingerprint", format, other)
		}
		seen[fp] = format
		if format > adoptStateFormat {
			t.Fatalf("fingerprint recorded for format %d above adoptStateFormat %d", format, adoptStateFormat)
		}
	}
}

type schemaBefore struct {
	A    string `json:"a"`
	Nest *struct {
		B []int `json:"b"`
	} `json:"nest"`
}

type schemaAfter struct {
	A    string `json:"a"`
	Nest *struct {
		B []int `json:"b"`
		C bool  `json:"c,omitempty"`
	} `json:"nest"`
}

// A field added anywhere, even nested and optional, changes the
// fingerprint.
func TestSchemaFingerprintSeesANestedField(t *testing.T) {
	before, _ := schemaFingerprint(reflect.TypeOf(schemaBefore{}))
	after, fields := schemaFingerprint(reflect.TypeOf(schemaAfter{}))
	again, _ := schemaFingerprint(reflect.TypeOf(schemaBefore{}))
	if before == after || before != again {
		t.Fatalf("fingerprint blind or unstable: %v", fields)
	}
}
