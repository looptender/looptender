//go:build unix

package main

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/router/core"
	"github.com/looptender/looptender/internal/router/front"
)

func TestRouterStatusSaysWhenTheDefaultLoginsReadingsDisagree(t *testing.T) {
	const hint = "readings disagree, check the default login mark"
	cases := []struct {
		name        string
		mark        bool
		defaultUsed string
		want        bool
	}{
		{name: "disagree", mark: true, defaultUsed: "0.80", want: true},
		{name: "agree", mark: true, defaultUsed: "0.12"},
		{name: "no mark", defaultUsed: "0.80"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cat := restrictionCatalog(t)
			cat.Entries[0].DefaultLogin = c.mark
			home := map[string]string{"client-main": "acct-main"}
			if c.mark {
				home["client-default"] = "acct-main"
			}
			h := &routerHandler{entries: cat.Entries, Router: core.New(core.Config{
				Order:  []string{"acct-main", "acct-spare"},
				Home:   home,
				Stated: func(client string) bool { return c.mark && client == "client-default" },
			})}
			reset := strconv.FormatInt(time.Now().Add(48*time.Hour).Unix(), 10)
			for client, used := range map[string]string{"client-default": c.defaultUsed, "client-main": "0.10"} {
				h.Report(front.Outcome{Client: client, Conversation: "c1", Status: 200, Limits: map[string]string{
					"anthropic-ratelimit-unified-7d-utilization": used,
					"anthropic-ratelimit-unified-7d-reset":       reset,
				}})
			}
			out := routerSubscriptionsOut(h.Status().Subscriptions)
			if len(out) != 2 || out[0].ID != "acct-main" || out[1].ID != "acct-spare" {
				t.Fatalf("the order changed: %+v", out)
			}
			js, err := json.Marshal(out[0])
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out[0].Text, hint) != c.want || strings.Contains(string(js), `"readingsDisagree":true`) != c.want {
				t.Fatalf("hint wanted %v: %s", c.want, js)
			}
			if out[0].Off != "" || strings.Contains(out[1].Text, hint) || h.entries[0].DefaultLogin != c.mark {
				t.Fatalf("the hint changed something else: %+v", out)
			}
		})
	}
}
