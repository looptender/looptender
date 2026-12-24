package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/testpath"
)

func TestChooseInitRepositories(t *testing.T) {
	resolve := func(p string) (string, error) {
		if strings.Contains(p, "missing") {
			return "", errors.New("no such directory")
		}
		return filepath.Clean(p), nil
	}
	project := testpath.Abs("/work/new-project")
	cases := []struct {
		name         string
		given, pred  []string
		want         string
		errorMention string
	}{
		{"default: the project", nil, nil, testpath.Abs("/work/new-project") + ":true:project", ""},
		{"continuing: the repositories the earlier loop tracked", nil, []string{testpath.Abs("/work/old-project"), testpath.Abs("/work/new-project/sub")}, testpath.Abs("/work/old-project") + ":false:predecessor," + testpath.Abs("/work/new-project/sub") + ":true:predecessor", ""},
		{"--repository wins over the earlier loop", []string{testpath.Abs("/work/new-project")}, []string{testpath.Abs("/work/old-project")}, testpath.Abs("/work/new-project") + ":true:flag", ""},
		{"duplicates are kept once", []string{testpath.Abs("/work/a"), testpath.Abs("/work/a/")}, nil, testpath.Abs("/work/a") + ":false:flag", ""},
		{"an earlier loop's repository that is gone is refused, naming --repository", nil, []string{testpath.Abs("/work/missing")}, "", "choose the repositories with --repository"},
		{"a --repository that is gone is refused", []string{testpath.Abs("/work/missing")}, nil, "", "repository " + testpath.Abs("/work/missing")},
	}
	for _, c := range cases {
		got, err := chooseInitRepositories(project, c.given, c.pred, resolve)
		if c.errorMention != "" {
			if err == nil || !strings.Contains(err.Error(), c.errorMention) {
				t.Errorf("%s: err %v", c.name, err)
			}
			continue
		}
		var parts []string
		for _, r := range got {
			parts = append(parts, r.Path+":"+map[bool]string{true: "true", false: "false"}[r.InProject]+":"+r.From)
		}
		if err != nil || strings.Join(parts, ",") != c.want {
			t.Errorf("%s: got %v %v", c.name, parts, err)
		}
	}
}
