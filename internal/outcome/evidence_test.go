package outcome

import (
	"strings"
	"testing"
	"time"
)

func TestDecodePR(t *testing.T) {
	raw := `{"data":{"repository":{"pullRequest":{"number":42,"state":"MERGED","isDraft":false,"headRefOid":"` + head + `","mergeCommit":{"oid":"` + merge + `"},
	"latestReviews":{"totalCount":2,"nodes":[{"state":"APPROVED","commit":{"oid":"` + head + `"}},{"state":"COMMENTED","commit":null}]},
	"reviewThreads":{"totalCount":2,"nodes":[{"isResolved":true},{"isResolved":false}]},
	"commits":{"nodes":[{"commit":{"oid":"` + head + `","statusCheckRollup":{"contexts":{"totalCount":4,"nodes":[
	{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"},
	{"__typename":"CheckRun","name":"race","status":"IN_PROGRESS","conclusion":null},
	{"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"FAILURE"},
	{"__typename":"StatusContext","context":"ci/example","state":"SUCCESS"}]}}}}]}}}}}`
	p, err := DecodePR([]byte(raw), 42)
	if err != nil {
		t.Fatal(err)
	}
	if p.State != "MERGED" || p.Head != head || p.MergeCommit != merge || !p.ReviewsComplete || !p.ThreadsComplete || p.OpenThreads != 1 || !p.ChecksComplete || p.ChecksCommit != head {
		t.Fatalf("decoded %+v", p)
	}
	var got []string
	for _, c := range p.Checks {
		got = append(got, c.Name+"="+c.Result)
	}
	if g := strings.Join(got, ","); g != "test=passed,race=running,lint=failed,ci/example=passed" {
		t.Fatalf("checks %s", g)
	}
	if len(p.Reviews) != 2 || p.Reviews[0].Commit != head || p.Reviews[1].Commit != "" {
		t.Fatalf("reviews %+v", p.Reviews)
	}
}

func TestDecodePRRefusesAndMarksPartial(t *testing.T) {
	for name, raw := range map[string]string{
		"errors":       `{"errors":[{"message":"x"}],"data":null}`,
		"no pr":        `{"data":{"repository":{"pullRequest":null}}}`,
		"other number": `{"data":{"repository":{"pullRequest":{"number":7}}}}`,
		"not json":     `<html>`,
	} {
		if _, err := DecodePR([]byte(raw), 42); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	partial := `{"data":{"repository":{"pullRequest":{"number":42,"state":"OPEN","headRefOid":"` + head + `",
	"latestReviews":{"totalCount":101,"nodes":[]},"reviewThreads":{"totalCount":0,"nodes":[]},
	"commits":{"nodes":[{"commit":{"oid":"` + head + `","statusCheckRollup":{"contexts":{"totalCount":150,"nodes":[{"__typename":"CheckRun","name":"a","status":"COMPLETED","conclusion":"SUCCESS"}]}}}}]}}}}}`
	p, err := DecodePR([]byte(partial), 42)
	if err != nil {
		t.Fatal(err)
	}
	if p.ReviewsComplete || p.ChecksComplete || !p.ThreadsComplete {
		t.Fatalf("partial lists read as complete: %+v", p)
	}
	none := `{"data":{"repository":{"pullRequest":{"number":42,"state":"OPEN","headRefOid":"` + head + `","commits":{"nodes":[{"commit":{"oid":"` + head + `","statusCheckRollup":null}}]}}}}}`
	p, err = DecodePR([]byte(none), 42)
	if err != nil || !p.ChecksComplete || len(p.Checks) != 0 || p.ReviewsComplete {
		t.Fatalf("no rollup: %+v %v", p, err)
	}
}

func TestParseInstall(t *testing.T) {
	log := strings.Join([]string{
		"# Switch log",
		"2026-11-20T01:00:00Z current: builds/aaaaaaaaaaaa -> builds/444444444444 (v0.0.0-dev.444444444444); restarted",
		"- 2026-12-01 07:00 +07:00: `builds/444444444444` -> `builds/999999999999` (`v0.0.0-dev`, commit `9999999999999999999999999999999999999999`).",
		"- 2026-12-02 08:30 +07:00: `builds/999999999999` -> `builds/444444444444` (`v0.0.0-dev`, commit `" + build + "`, SHA-256 `abc`). Includes PRs #41, #42.",
		"- a line that names builds/444444444444 but is not a switch",
	}, "\n")
	in := ParseInstall("builds/444444444444\n", []byte(log))
	want := time.Date(2026, 12, 2, 1, 30, 0, 0, time.UTC)
	if in.Problem != "" || in.Pointer != "builds/444444444444" || in.Commit != build || !in.Since.Equal(want) || in.ContainsMerge != NotChecked {
		t.Fatalf("install %+v", in)
	}
	// An absolute link target and no switch log keep the pointer's prefix.
	in = ParseInstall("/example/looptender/builds/444444444444", nil)
	if in.Problem != "" || in.Commit != "444444444444" || !in.Since.IsZero() {
		t.Fatalf("install %+v", in)
	}
	// A commit in the log that does not start with the pointed build is ignored.
	in = ParseInstall("builds/444444444444", []byte("x -> builds/444444444444 commit "+other))
	if in.Commit != "444444444444" {
		t.Fatalf("mismatched log commit used: %+v", in)
	}
	// A longer build name that starts with the pointer's is another build.
	in = ParseInstall("builds/444444444444", []byte("x -> builds/4444444444445 commit 4444444444445555555555555555555555555555"))
	if in.Commit != "444444444444" || !in.Since.IsZero() {
		t.Fatalf("another build's line used: %+v", in)
	}
	for _, bad := range []string{"", "builds/notacommit", "builds/abc", "builds/444444444444\nbuilds/555555555555"} {
		if ParseInstall(bad, nil).Problem == "" {
			t.Errorf("pointer %q accepted", bad)
		}
	}
}

func TestDecodeVerifications(t *testing.T) {
	good := `{"records":[{"commit":"444444444444","result":"pass","at":"2026-12-06T09:00:00Z","scope":"smoke on example host"}]}`
	v, err := DecodeVerifications([]byte(good))
	if err != nil || len(v) != 1 || v[0].Result != "pass" {
		t.Fatalf("%+v %v", v, err)
	}
	for name, raw := range map[string]string{
		"no records":    `{}`,
		"bad result":    `{"records":[{"commit":"444444444444","result":"ok","at":"2026-12-06T09:00:00Z","scope":"s"}]}`,
		"bad commit":    `{"records":[{"commit":"main","result":"pass","at":"2026-12-06T09:00:00Z","scope":"s"}]}`,
		"no time":       `{"records":[{"commit":"444444444444","result":"pass","scope":"s"}]}`,
		"no scope":      `{"records":[{"commit":"444444444444","result":"pass","at":"2026-12-06T09:00:00Z"}]}`,
		"unknown field": `{"records":[{"commit":"444444444444","result":"pass","at":"2026-12-06T09:00:00Z","scope":"s","by":"x"}]}`,
		"newline scope": `{"records":[{"commit":"444444444444","result":"pass","at":"2026-12-06T09:00:00Z","scope":"a\nb"}]}`,
	} {
		if _, err := DecodeVerifications([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
