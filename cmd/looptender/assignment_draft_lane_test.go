package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
)

func TestDraftChecksALooptenderLaneHandoffAsSettlementDoes(t *testing.T) {
	var example string
	for _, line := range strings.Split(nativelane.HandoffInstructions("docs-pass"), "\n") {
		if strings.HasPrefix(line, "{") {
			example = line
		}
	}
	draft := func(body string, env string, args ...string) (int, string, string) {
		t.Helper()
		t.Setenv(nativelane.EnvLaneID, env)
		path := filepath.Join(t.TempDir(), "handoff.json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errs bytes.Buffer
		code := run(context.Background(), append([]string{"assignment", "handoff", "--draft", "--file", path}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}
	cases := []struct {
		name, body, env string
		args            []string
		want            string
	}{
		{"inside the lane", example, "docs-pass", nil, ""},
		{"named lane", example, "", []string{"--lane", "docs-pass"}, ""},
		{"another lane", example, "tests-pass", nil, "handoff not accepted for Looptender lane tests-pass: declaredBy is not this lane's ID"},
		{"own fields", `{"lane":"docs-pass","status":"merged"}`, "docs-pass", nil, "fields the lane handoff schema does not define: lane, status"},
		{"no lane ID", example, "", nil, "pass --lane ID"},
		{"not a lane ID", example, "", []string{"--lane", "Bad ID"}, "not a Looptender lane ID"},
	}
	for _, c := range cases {
		code, out, errs := draft(c.body, c.env, c.args...)
		lane := c.env
		if len(c.args) == 2 {
			lane = c.args[1]
		}
		_, settleErr := control.ParseLaneHandoff([]byte(c.body), lane)
		if c.want == "" {
			if code != 0 || settleErr != nil || !strings.Contains(out, "docs-pass") {
				t.Fatalf("%s: draft exit %d (%s), settlement %v, output %s", c.name, code, errs, settleErr, out)
			}
			continue
		}
		if code != exitUsage || !strings.Contains(errs, c.want) {
			t.Fatalf("%s: exit %d, stderr %q, want %q", c.name, code, errs, c.want)
		}
		if c.name != "no lane ID" && settleErr == nil {
			t.Fatalf("%s: draft refused what settlement accepts", c.name)
		}
	}
	var out, errs bytes.Buffer
	if code := run(context.Background(), []string{"assignment", "show", "--lane", "docs-pass"}, &out, &errs); code != exitUsage {
		t.Fatalf("--lane without --draft: exit %d", code)
	}
}
