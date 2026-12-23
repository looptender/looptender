package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
)

func (x *coordinatorAccountTest) served(t *testing.T, path string, body any, form string) studioCoordinatorReply {
	t.Helper()
	w := x.post(path, body, form, x.session)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
	studioValidateServed(t, "workNewCoordinatorReply", w.Body.Bytes())
	var rep studioCoordinatorReply
	if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestStudioCoordinatorRepliesMatchThePinnedStudio(t *testing.T) {
	for _, tc := range []struct {
		name    string
		route   bool
		change  bool
		start   int
		outcome string
	}{
		{"account", false, false, exitOK, "done"},
		{"route", true, false, exitOK, "done"},
		{"account changed after the review", false, true, exitOK, "review_again"},
		{"unclear start", false, false, exitFailed, "uncertain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newCoordinatorAccountTest(t)
			x.startOut = tc.start
			signedOut := x.addAccount(t, accounts.Entry{Label: "Example signed out", Provider: "claude-code", Mode: "explicit_directory", Directory: x.accountFolder(t, "account-out")}, "reported_absent")
			req := x.accountRequest()
			if tc.route {
				req = x.request()
				req.Route = "claude-opus-b"
			} else {
				x.noStandardRoutes(t)
			}
			got, raw := x.options(t)
			studioValidateServed(t, "workNewCoordinatorOptions", []byte(raw))
			if len(got.Accounts) != 1 || len(got.Unavailable) != 1 || (len(got.Routes) > 0) != tc.route {
				t.Fatalf("options %s", raw)
			}

			refused := x.accountRequest()
			refused.Account = signedOut
			if rep := x.served(t, studioCoordinatorPrepare, refused, x.formToken()); rep.Result == nil || rep.Result.Field != "account" {
				t.Fatalf("signed-out account: %+v", rep.Result)
			}

			rep := x.served(t, studioCoordinatorPrepare, req, x.formToken())
			if rep.Preview == nil {
				t.Fatalf("no preview: %+v", rep.Result)
			}
			if tc.change {
				x.updateAccounts(t, func(f *accounts.File) {
					e := accounts.Find(f, x.id)
					e.Attempt.Auth, e.Last.Auth = "reported_absent", "reported_absent"
				})
			}
			res := x.served(t, studioCoordinatorConfirm, studioCoordinatorConfirmRequest{Action: studioCoordinatorAction}, rep.Preview.Form)
			if res.Result == nil || res.Result.Outcome != tc.outcome {
				t.Fatalf("confirm: %+v", res.Result)
			}
		})
	}
}

func TestStudioCoordinatorRoutesNameTheirAccounts(t *testing.T) {
	x := newCoordinatorAccountTest(t)
	signedOut := x.addAccount(t, accounts.Entry{Label: "Example signed out", Provider: "claude-code", Mode: "explicit_directory", Directory: x.accountFolder(t, "account-out")}, "reported_absent")
	rewriteStudioWorkFile(t, x.routesPath, strings.Repeat("0", 31)+"a", x.id)
	rewriteStudioWorkFile(t, x.routesPath, strings.Repeat("0", 31)+"b", signedOut)

	got, raw := x.options(t)
	studioValidateServed(t, "workNewCoordinatorOptions", []byte(raw))
	names := map[string]string{}
	for _, a := range got.Accounts {
		names[a.ID] = a.Name
	}
	for _, a := range got.Unavailable {
		names[a.ID] = a.Name
	}
	shown := map[string]string{}
	for _, r := range got.Routes {
		shown[r.ID] = names[r.Account]
	}
	if shown["claude-sonnet-a"] != "Example One" || shown["claude-opus-b"] != "Example signed out" {
		t.Fatalf("a route's account has no name in the same reply: %s", raw)
	}
}
