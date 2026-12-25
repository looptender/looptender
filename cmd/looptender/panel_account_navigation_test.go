package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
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
	if !strings.HasSuffix(target, "/studio/accounts?account="+id) {
		t.Fatalf("wrong account target: %q", target)
	}
	if resp, _ := dockRequest(t, http.MethodGet, address, nil); resp.StatusCode == http.StatusOK {
		t.Fatal("opening replay accepted")
	}
}

func TestEveryPanelOpeningLandsOnStudio(t *testing.T) {
	id := strings.Repeat("b", 32)
	for key, want := range map[string]string{
		studioOpeningKey(""):                   "/s/x/studio/",
		studioOpeningKey("l0123456789ab"):      "/s/x/studio/?loop=l0123456789ab",
		studioOpenKey:                          "/s/x/studio/",
		studioOpeningKey("accounts"):           "/s/x/studio/accounts",
		studioOpeningKey("accounts/" + id):     "/s/x/studio/accounts?account=" + id,
		studioOpeningKey("work/l0123456789ab"): "/s/x/studio/work?loop=l0123456789ab",
		"classic":                              "/s/x/studio/",
		"classic/l0123456789ab":                "/s/x/studio/?loop=l0123456789ab",
		"classic/a" + id:                       "/s/x/studio/accounts?account=" + id,
		"":                                     "/s/x/studio/",
		"l0123456789ab":                        "/s/x/studio/?loop=l0123456789ab",
		"a" + id:                               "/s/x/studio/accounts?account=" + id,
	} {
		if !panelOpeningKeyValid(key) {
			t.Errorf("%q refused", key)
		}
		if got := panelOpeningTarget("/s/x/", key, t.TempDir()); got != want {
			t.Errorf("%q opens %q, want %q", key, got, want)
		}
	}
	for _, key := range []string{studioOpenKey + "/", studioOpenKey + "/studio", studioOpenKey + "/../x", "lnothex", "anothex", "example", "classic/", "classic/lnothex", "classic/studio", "classic/classic", "classic/work/l0123456789ab", "classic/l0123456789ab/x", "studio/classic", "studio/l0123456789ab/x", studioOpeningKey("a" + id), studioOpeningKey("accounts/x"), studioOpeningKey("Accounts"), studioOpeningKey("accounts/" + id + "/x"), studioOpeningKey("accounts/" + strings.ToUpper(id)), studioOpeningKey("accounts/a" + id), studioOpeningKey("accounts/"), studioOpeningKey("work"), studioOpeningKey("work/"), studioOpeningKey("work/x"), studioOpeningKey("work/l0123456789ab/x")} {
		if panelOpeningKeyValid(key) {
			t.Errorf("%q accepted", key)
		}
	}
}

func earlierBuildOpeningKeyValid(key string) bool {
	if page, ok := strings.CutPrefix(key, studioOpenKey+"/"); ok {
		return panelKeyPattern.MatchString(page)
	}
	return key == "" || key == studioOpenKey || panelPageKeyValid(key)
}

func accountsPageBuildOpeningKeyValid(key string) bool {
	return key == studioOpeningKey(studioAccountsPage) || earlierBuildOpeningKeyValid(key)
}

func TestNewerCLIOpensStudioOnAPanelFromAnEarlierBuild(t *testing.T) {
	accounts := studioOpeningKey(studioAccountsPage)
	one := studioOpeningKey(studioAccountsPage + "/" + strings.Repeat("e", 32))
	for _, c := range []struct {
		name     string
		valid    func(string) bool
		key      string
		sent     []string
		fellBack string
	}{
		{"earlier panel, accounts", earlierBuildOpeningKeyValid, accounts, []string{accounts, studioOpenKey}, studioOpenKey},
		{"current panel, accounts", panelOpeningKeyValid, accounts, []string{accounts}, ""},
		{"earlier panel, loop", earlierBuildOpeningKeyValid, studioOpeningKey("l0123456789ab"), []string{studioOpeningKey("l0123456789ab")}, ""},
		{"current panel, one account", panelOpeningKeyValid, one, []string{one}, ""},
		{"accounts-page panel, one account", accountsPageBuildOpeningKeyValid, one, []string{one, accounts}, accounts},
		{"earlier panel, one account", earlierBuildOpeningKeyValid, one, []string{one, accounts, studioOpenKey}, studioOpenKey},
		{"current panel, work", panelOpeningKeyValid, studioOpeningKey("work/l0123456789ab"), []string{studioOpeningKey("work/l0123456789ab")}, ""},
		{"earlier panel, work", earlierBuildOpeningKeyValid, studioOpeningKey("work/l0123456789ab"), []string{studioOpeningKey("work/l0123456789ab"), studioOpeningKey("l0123456789ab")}, studioOpeningKey("l0123456789ab")},
	} {
		var sent []string
		opening, fellBack, err := panelOpeningOrStudio(func(k string) (string, error) {
			sent = append(sent, k)
			if !c.valid(k) {
				return "", errors.New(panelEarlierRefusal)
			}
			return "opening for " + k, nil
		}, c.key)
		if err != nil || fellBack != c.fellBack || !reflect.DeepEqual(sent, c.sent) || opening != "opening for "+sent[len(sent)-1] {
			t.Errorf("%s: %q %q %v sent %v", c.name, opening, fellBack, err, sent)
		}
	}
	other := errors.New("the panel did not answer on its private socket")
	for _, key := range []string{accounts, one} {
		var sent []string
		if _, fellBack, err := panelOpeningOrStudio(func(k string) (string, error) { sent = append(sent, k); return "", other }, key); err != other || fellBack != "" || len(sent) != 1 {
			t.Errorf("another failure was retried or hidden: %v %q %v", err, fellBack, sent)
		}
	}
	for _, notice := range []string{panelEarlierBuildNotice, panelEarlierAccountNotice} {
		if !strings.Contains(notice, "looptender panel stop") {
			t.Errorf("%q does not say how to land on the page", notice)
		}
	}
}

func TestEarlierCLIOpeningsStillWorkOnThisPanel(t *testing.T) {
	dir, rec, _ := panelServeInProcess(t, time.Hour)
	id := strings.Repeat("d", 32)
	for key, want := range map[string]string{
		"":                                "/studio/",
		studioOpenKey:                     "/studio/",
		studioOpeningKey("l0123456789ab"): "/studio/?loop=l0123456789ab",
		"l0123456789ab":                   "/studio/?loop=l0123456789ab",
		"a" + id:                          "/studio/accounts?account=" + id,
		"classic":                         "/studio/",
		"classic/l0123456789ab":           "/studio/?loop=l0123456789ab",
		"classic/a" + id:                  "/studio/accounts?account=" + id,
	} {
		if !strings.HasPrefix(key, "classic") && !earlierBuildOpeningKeyValid(key) {
			t.Fatalf("%q is not a key an earlier CLI sends", key)
		}
		target, _ := panelRedeem(t, panelOpenAddress(t, dir, rec, key))
		if !strings.HasSuffix(target, want) {
			t.Errorf("%q opens %q, want suffix %q", key, target, want)
		}
	}
	for _, key := range []string{"example", "lnothex", "a" + id + "/x"} {
		if address, err := panelRequestOpening(context.Background(), dir, rec, key, false); address != "" || err == nil || err.Error() != panelEarlierRefusal {
			t.Errorf("unknown key %q: %q, %v", key, address, err)
		}
	}
}

func TestPanelWorkNeedsALoopAndStudio(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("panel directories are Unix sockets here")
	}
	dir := panelShortDir(t)
	for _, args := range [][]string{{"--work"}, {"--work", "--no-open"}} {
		var out, errs bytes.Buffer
		full := append([]string{"--panel-directory", dir, "--offline"}, args...)
		if code := panelCommand(env{context.Background(), &out, &errs}, full); code != exitUsage || !strings.Contains(errs.String(), "no positional arguments") {
			t.Errorf("%v: exit %d, %s", args, code, errs.String())
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("a refused opening wrote %d files", len(entries))
	}
}
