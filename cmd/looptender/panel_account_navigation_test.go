package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPanelAccountOpeningSelectsOnlyThatAccount(t *testing.T) {
	dir, rec, _ := panelServeInProcess(t, time.Hour)
	id := strings.Repeat("a", 32)
	address := panelOpenAddress(t, dir, rec, "a"+id)
	target, _ := panelRedeem(t, address)
	if !strings.HasSuffix(target, "/#/accounts/"+id) {
		t.Fatalf("wrong account target: %q", target)
	}
	if resp, _ := dockRequest(t, http.MethodGet, address, nil); resp.StatusCode == http.StatusOK {
		t.Fatal("opening replay accepted")
	}
}

func TestPanelOpeningsLandOnStudioUnlessClassic(t *testing.T) {
	id := strings.Repeat("b", 32)
	for key, want := range map[string]string{
		studioOpeningKey(""):              "/s/x/studio/",
		studioOpeningKey("l0123456789ab"): "/s/x/studio/?loop=l0123456789ab",
		studioOpenKey:                     "/s/x/studio/",
		studioOpeningKey("accounts"):      "/s/x/studio/accounts",
		"":                                "/s/x/",
		"l0123456789ab":                   "/s/x/#/loop/l0123456789ab",
		"a" + id:                          "/s/x/#/accounts/" + id,
	} {
		if !panelOpeningKeyValid(key) {
			t.Errorf("%q refused", key)
		}
		if got := panelOpeningTarget("/s/x/", key); got != want {
			t.Errorf("%q opens %q, want %q", key, got, want)
		}
	}
	for _, key := range []string{studioOpenKey + "/", studioOpenKey + "/studio", studioOpenKey + "/../x", "lnothex", "studio/l0123456789ab/x", studioOpeningKey("a" + id), studioOpeningKey("accounts/x"), studioOpeningKey("Accounts")} {
		if panelOpeningKeyValid(key) {
			t.Errorf("%q accepted", key)
		}
	}
}

func TestPanelAccountConnectCapabilityIsExplicit(t *testing.T) {
	c, _, _ := connectFixture(t)
	state, err := newPanelState(54321, time.Hour, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	session, _ := state.newSession()
	h := &panelHandler{state: state, guard: newDockGuard(54321), page: newDockServer(54321, state, c.reader)}
	for _, on := range []bool{false, true} {
		h.changes = nil
		if on {
			h.changes = c
		}
		w := httptest.NewRecorder()
		h.served(w)(session)
		var v dockServed
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		var want []string
		if on {
			want = panelConnectProvidersFor(runtime.GOOS, runtime.GOARCH)
		}
		if !reflect.DeepEqual(v.AccountConnectProviders, want) {
			t.Fatal("connection capability differs from explicit mode/platform", v.AccountConnectProviders, want)
		}
	}
}

func earlierBuildOpeningKeyValid(key string) bool {
	if page, ok := strings.CutPrefix(key, studioOpenKey+"/"); ok {
		return panelKeyPattern.MatchString(page)
	}
	return key == "" || key == studioOpenKey || panelPageKeyValid(key)
}

func TestNewerCLIOpensStudioOnAPanelFromAnEarlierBuild(t *testing.T) {
	accounts := studioOpeningKey(studioAccountsPage)
	for _, c := range []struct {
		name    string
		valid   func(string) bool
		key     string
		sent    []string
		earlier bool
	}{
		{"earlier panel, accounts", earlierBuildOpeningKeyValid, accounts, []string{accounts, studioOpenKey}, true},
		{"current panel, accounts", panelOpeningKeyValid, accounts, []string{accounts}, false},
		{"earlier panel, loop", earlierBuildOpeningKeyValid, studioOpeningKey("l0123456789ab"), []string{studioOpeningKey("l0123456789ab")}, false},
	} {
		var sent []string
		opening, earlier, err := panelOpeningOrStudio(func(k string) (string, error) {
			sent = append(sent, k)
			if !c.valid(k) {
				return "", errors.New(panelEarlierRefusal)
			}
			return "opening for " + k, nil
		}, c.key)
		if err != nil || earlier != c.earlier || !reflect.DeepEqual(sent, c.sent) || opening != "opening for "+sent[len(sent)-1] {
			t.Errorf("%s: %q %v %v sent %v", c.name, opening, earlier, err, sent)
		}
	}
	other := errors.New("the panel did not answer on its private socket")
	var sent []string
	if _, earlier, err := panelOpeningOrStudio(func(k string) (string, error) { sent = append(sent, k); return "", other }, accounts); err != other || earlier || len(sent) != 1 {
		t.Errorf("another failure was retried or hidden: %v %v %v", err, earlier, sent)
	}
	if !strings.Contains(panelEarlierBuildNotice, "looptender panel stop") {
		t.Error("the notice does not say how to land on Accounts")
	}
}

func TestEarlierCLIOpeningsStillWorkOnThisPanel(t *testing.T) {
	dir, rec, _ := panelServeInProcess(t, time.Hour)
	id := strings.Repeat("d", 32)
	for key, want := range map[string]string{
		"":                                "/",
		studioOpenKey:                     "/studio/",
		studioOpeningKey("l0123456789ab"): "/studio/?loop=l0123456789ab",
		"l0123456789ab":                   "/#/loop/l0123456789ab",
		"a" + id:                          "/#/accounts/" + id,
	} {
		if !earlierBuildOpeningKeyValid(key) {
			t.Fatalf("%q is not a key an earlier CLI sends", key)
		}
		target, _ := panelRedeem(t, panelOpenAddress(t, dir, rec, key))
		if !strings.HasSuffix(target, want) {
			t.Errorf("%q opens %q, want suffix %q", key, target, want)
		}
	}
}
