package main

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

var adoptSchemaRoots = []reflect.Type{
	reflect.TypeOf(control.LocalOwner{}), reflect.TypeOf(state.File{}), reflect.TypeOf(control.File{}), reflect.TypeOf(incident.Journal{}),
	reflect.TypeOf(state.Ledger{}), reflect.TypeOf(health.Registry{}), reflect.TypeOf(report.DeliveryHistory{}), reflect.TypeOf(control.Goal{}),
	reflect.TypeOf(accounts.AccountHoldsFile{}),
}

var adoptSchemaFingerprints = map[int]string{
	1:  "d4e5947f3f88eeb97f1c01720852963f0200212620c05e88b857eb776a7827a2",
	2:  "66e6b2bc08152cee8471ad61274cad7b1ffdfb449f1716a2f62d4660e6ceb534",
	3:  "9a7aa1130ff38ab6bbcb65b4d0d80e1b52e4ce42304954aa922f44d685fe30f5",
	4:  "4c0b2fe163cafb87ef954ed2590ad21a69ac214ab5062c473a96609572d5bcb5",
	5:  "dc1f9bcc270d8fff7841264b2d32bb55a3865caf613828e0983cd77cf7efec9a",
	6:  "caa99878e54f0d0a3dde2da240155cd6b9b23db79beab3d6e5429b342c9ed73b",
	7:  "f6695f821d46c75967e144d4215846fc0817c7beac95700af1f546efbbfdad71",
	8:  "dc0fdbf1d2be4518c6c9f86fe07451868b39170ec166b04d7af4077c5824a16d",
	9:  "ef515a2aa8c900903127b17740f67b6676cbd89098963868b7d3d10814e006d0",
	10: "c980303d8c8ed338608f2428426cfa8e94b99d208d3e583c49562abef0350291",
	11: "6e50a7d2014b9f95985ba199c701114f03b8402e9ae22e8d870dbea16a6f8ca8",
	12: "29785242af3e4a63b4e8eb16675e45123a3b3ab35b2b534d4bb85a0b2a9c25d0",
	13: "8226c56af9ab8819da8c394e53a11d01f73561b386e9900309a8f4f63d7cb4d3",
	14: "63ed50bfd6439d2cdc890511ffa58edab11cc0617b70e8cb764d1b8fc8b27ccb",
	15: "fdd8e1bcfcbb626644990781e5cc4af19f5d983bd9d4e66a71f38c6b1a064044",
	16: "1f5803eacdbaf4428cf54ca044b75b0bc81fbea560bc4f0b14d20837ee3bb7f1",
	17: "29bd6552b40420246b228398d96bfeadaa6d94beb30a5454e12079566ad415c2",
	18: "4c8b0d76b990b2472a83a06c96746e2c519dcc428dccb032ee277fb33a5faf4a",
	19: "78c17798eecc492a9e703008d980ffaaae84869b4c14ae9ada4db1d54f4c1fa4",
}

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
		t.Fatalf("a record the state format follows changed (%d fields). An earlier build would drop what it does not know, "+
			"so raise adoptStateFormat in adopt_build.go and record this fingerprint for it in adoptSchemaFingerprints: %q", len(fields), got)
	}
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

func TestSchemaFingerprintSeesANestedField(t *testing.T) {
	before, _ := schemaFingerprint(reflect.TypeOf(schemaBefore{}))
	after, fields := schemaFingerprint(reflect.TypeOf(schemaAfter{}))
	again, _ := schemaFingerprint(reflect.TypeOf(schemaBefore{}))
	if before == after || before != again {
		t.Fatalf("fingerprint blind or unstable: %v", fields)
	}
}

func TestAdoptStateFormatCoversSelfResumeFields(t *testing.T) {
	got, fields := schemaFingerprint(adoptSchemaRoots...)
	for _, want := range []string{
		"control.File.awaitingOrigin.kind:string",
		"control.File.awaitingOrigin.generation:uint64",
		"control.File.selfResumed.hold:string",
		"control.File.selfResumed.generation:uint64",
		"control.File.pendingTransfer.hold:string",
	} {
		found := false
		for _, f := range fields {
			if f == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("the state-format fingerprint does not cover %s", want)
		}
	}
	if adoptStateFormat <= 10 || got == adoptSchemaFingerprints[10] {
		t.Fatalf("a format-10 build, whose pause refuses a control.json with these fields, would still be adopted (format %d)", adoptStateFormat)
	}
}
