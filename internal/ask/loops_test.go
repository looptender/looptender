package ask

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func severalLoopsCatalog() Catalog {
	var loops []string
	for i := 1; i <= 18; i++ {
		loops = append(loops, fmt.Sprintf(`{"key":"k%02d","name":"example-%02d","can":["pause","stop"]}`, i, i))
	}
	loops = append(loops,
		`{"key":"held","name":"example-held","can":["resume","stop"]}`,
		`{"key":"gone","name":"example-gone","can":["pause"],"archived":true}`,
		`{"key":"bare","name":"","can":["pause"]}`,
	)
	return ParseCatalog(json.RawMessage(`{"loops":[` + strings.Join(loops, ",") + `],"accounts":{"state":"available","items":[]}}`))
}

func keysJSON(keys ...string) string {
	raw, _ := json.Marshal(keys)
	return string(raw)
}

func TestARequestForSeveralLoopsIsOnePauseOfUpToSixteen(t *testing.T) {
	cat := severalLoopsCatalog()
	var sixteen, seventeen []string
	for i := 1; i <= 17; i++ {
		key := fmt.Sprintf("k%02d", i)
		if i <= 16 {
			sixteen = append(sixteen, key)
		}
		seventeen = append(seventeen, key)
	}
	request := func(action, keys, rest string) string {
		return `{"kind":"loops","action":"` + action + `","keys":` + keys + rest + `}`
	}
	accepted := []struct {
		name string
		keys []string
	}{
		{"two loops", []string{"k02", "k01"}},
		{"a loop with no name", []string{"k01", "bare"}},
		{"sixteen loops", sixteen},
	}
	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			p := ValidateProposal(json.RawMessage(request("pause", keysJSON(tc.keys...), "")), cat)
			if p == nil {
				t.Fatal("dropped")
			}
			prepare, _ := json.Marshal(p.PrepareBody)
			confirm, _ := json.Marshal(p.ConfirmBody)
			want := fmt.Sprintf("%d loops", len(tc.keys))
			if p.Kind != "loops" || p.Action != "pause" || p.Key != "" || p.Target != want || p.Title != "Pause "+want || p.RequiresAllowChanges || p.PreparePath != "api/v2/loops/all/prepare" || p.ConfirmPath != "api/v2/loops/all/confirm" || string(prepare) != `{"action":"pause","only":`+keysJSON(tc.keys...)+`}` || string(confirm) != `{"action":"pause"}` || len(p.Loops) != len(tc.keys) {
				t.Fatalf("%+v with %s and %s", p, prepare, confirm)
			}
			for i, l := range p.Loops {
				name := cat.Loops[tc.keys[i]].Name
				if name == "" {
					name = tc.keys[i]
				}
				if l.Key != tc.keys[i] || l.Name != name {
					t.Fatalf("loop %d is %+v", i, l)
				}
			}
		})
	}
	refused := []struct{ name, raw string }{
		{"one loop", request("pause", keysJSON("k01"), "")},
		{"no loops", request("pause", `[]`, "")},
		{"no list", `{"kind":"loops","action":"pause"}`},
		{"seventeen loops", request("pause", keysJSON(seventeen...), "")},
		{"a loop twice", request("pause", keysJSON("k01", "k01"), "")},
		{"a loop nobody has", request("pause", keysJSON("k01", "k99"), "")},
		{"an archived loop", request("pause", keysJSON("k01", "gone"), "")},
		{"a loop that cannot be paused", request("pause", keysJSON("k01", "held"), "")},
		{"the word all", request("pause", keysJSON("k01", "all"), "")},
		{"the word all alone", request("pause", `"all"`, "")},
		{"a key that is not a token", request("pause", keysJSON("k01", "../k02"), "")},
		{"stop several", request("stop", keysJSON("k01", "k02"), "")},
		{"resume several", request("resume", keysJSON("held", "k02"), "")},
		{"pin several", request("own", keysJSON("k01", "k02"), "")},
		{"a key beside the list", request("pause", keysJSON("k01", "k02"), `,"key":"k03"`)},
		{"a mode beside the list", request("pause", keysJSON("k01", "k02"), `,"mode":"own"`)},
		{"an allowance beside the list", request("pause", keysJSON("k01", "k02"), `,"allowance":40`)},
		{"a switch beside the list", request("pause", keysJSON("k01", "k02"), `,"enabled":true`)},
		{"a name beside the list", request("pause", keysJSON("k01", "k02"), `,"name":"example"`)},
		{"lanes beside the list", request("pause", keysJSON("k01", "k02"), `,"lanes":true`)},
		{"a list on one loop's pause", `{"kind":"loop","action":"pause","key":"k01","keys":["k02","k03"]}`},
		{"a list on an account request", `{"kind":"account","action":"set_default_route_order","enabled":true,"keys":["k01","k02"]}`},
		{"a list on ending away", `{"kind":"away","action":"end","keys":["k01","k02"]}`},
		{"a list of accounts", `{"kind":"accounts","action":"pause","keys":["k01","k02"]}`},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			if !json.Valid([]byte(tc.raw)) {
				t.Fatalf("the example is not JSON: %s", tc.raw)
			}
			if p := ValidateProposal(json.RawMessage(tc.raw), cat); p != nil {
				t.Fatalf("became a card: %+v", p)
			}
		})
	}
}
