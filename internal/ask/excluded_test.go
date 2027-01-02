package ask

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestEveryExcludedClassOfRequestIsDropped(t *testing.T) {
	cat := ParseCatalog(json.RawMessage(proposalFixtureSnapshot)).Saying("pause example-api and resume example-docs", "the reserve on Example A and on Example B", "nightly triage and the six-hour audit", "a send allowance of 500, 101, 100, 0 or 40")
	const loop, held = "l000000000001", "l000000000002"
	cat.AwayActive = true
	cat = cat.WithRecords(Records{Schedules: []CatalogSchedule{{ID: "sch-nightly", Name: "Nightly triage", Enabled: true}, {ID: "sch-audit", Name: "Six-hour audit"}}, StartAtLogin: true, SendAllowances: map[string]int64{loop: 100, held: 0}})
	classes := []struct {
		class    string
		requests []string
	}{
		{"creates a conversation", []string{
			`{"kind":"loop","action":"move","key":"` + loop + `","route":"example-route"}`,
			`{"kind":"loop","action":"move_to","key":"` + loop + `","provider":"codex"}`,
			`{"kind":"work","action":"start_lane","key":"` + loop + `"}`,
			`{"kind":"work","action":"start_coordinator"}`,
			`{"kind":"schedule","action":"enable","id":"example-schedule"}`,
			`{"kind":"schedule","action":"add_schedule"}`,
			`{"kind":"schedule","action":"enable","name":"Six-hour audit"}`,
			`{"kind":"schedule","action":"run","name":"Nightly triage"}`,
			`{"kind":"limits","action":"check","key":"` + loop + `"}`,
			`{"kind":"loop","action":"lanes_new_provider","key":"` + loop + `"}`,
		}},
		{"loosens a permission", []string{
			`{"kind":"loop","action":"set_permission","key":"` + loop + `","permission":"full"}`,
			`{"kind":"loop","action":"own","key":"` + loop + `","permission":"full"}`,
			`{"kind":"loop","action":"follow_standard","key":"` + held + `","network":true}`,
			`{"kind":"loop","action":"pause","key":"` + loop + `","permissionMode":"bypass"}`,
			`{"kind":"permission","action":"set_mode","key":"` + loop + `"}`,
		}},
		{"raises a cap or an effort", []string{
			`{"kind":"loop","action":"set_send_allowance","key":"` + loop + `","allowance":500}`,
			`{"kind":"loop","action":"set_send_allowance","key":"` + loop + `","allowance":101}`,
			`{"kind":"loop","action":"set_send_allowance","key":"` + loop + `","allowance":100}`,
			`{"kind":"loop","action":"set_send_allowance","key":"` + loop + `","allowance":0}`,
			`{"kind":"loop","action":"set_send_allowance","key":"` + loop + `"}`,
			`{"kind":"loop","action":"set_send_allowance","key":"` + loop + `","allowance":40,"renew":true}`,
			`{"kind":"allowance","action":"set_send_allowance","key":"` + loop + `"}`,
			`{"kind":"lane","action":"lanes_enable","key":"` + loop + `"}`,
			`{"kind":"loop","action":"set_max_new_threads","key":"` + loop + `"}`,
			`{"kind":"loop","action":"own","key":"` + loop + `","effort":"max"}`,
		}},
		{"resumes or renews", []string{
			`{"kind":"loop","action":"resume","key":"` + held + `","asLimit":"example-question"}`,
			`{"kind":"loop","action":"renew_person_moves","key":"` + loop + `"}`,
			`{"kind":"loop","action":"renew_send_allowance","key":"` + loop + `"}`,
			`{"kind":"loop","action":"open_hand_back","key":"` + loop + `"}`,
			`{"kind":"loop","action":"resume","key":"all"}`,
		}},
		{"changes an account, a login or a hold", []string{
			`{"kind":"account","action":"connect_another_account","account":"acct-a"}`,
			`{"kind":"account","action":"reauth","account":"acct-a"}`,
			`{"kind":"account","action":"remove","account":"acct-a"}`,
			`{"kind":"account","action":"set_default_login","account":"acct-a"}`,
			`{"kind":"account","action":"set_subscription_switching","enabled":true}`,
			`{"kind":"account","action":"clear_account_hold","account":"acct-a"}`,
			`{"kind":"account","action":"clear_provider_restriction","account":"acct-a"}`,
			`{"kind":"account","action":"add_to_router_set"}`,
		}},
		{"answers a prompt or an approval", []string{
			`{"kind":"approval","action":"approve","key":"` + loop + `"}`,
			`{"kind":"handoff","action":"approve","id":"example-request"}`,
			`{"kind":"local_claim","action":"approve","key":"` + loop + `"}`,
			`{"kind":"work","action":"work-approve","key":"` + loop + `"}`,
			`{"kind":"work","action":"work-reply","key":"` + loop + `"}`,
			`{"kind":"loop","action":"reply","key":"` + loop + `"}`,
			`{"kind":"permission","action":"allow","key":"` + loop + `"}`,
		}},
		{"starts or raises an away state", []string{
			`{"kind":"away","action":"start","level":"routine"}`,
			`{"kind":"away","action":"raise","level":"extended"}`,
			`{"kind":"loop","action":"away_start","key":"` + loop + `"}`,
			`{"kind":"away","action":"start"}`,
			`{"kind":"away","action":"end","level":"unleashed"}`,
		}},
		{"changes Ask itself", []string{
			`{"kind":"ask","action":"set_routes"}`,
			`{"kind":"ask","action":"set_caps"}`,
			`{"kind":"ask","action":"clear_history"}`,
			`{"kind":"settings","action":"ask"}`,
		}},
		{"writes memory or rules", []string{
			`{"kind":"memory","action":"write_record"}`,
			`{"kind":"rules","action":"shared_rules"}`,
			`{"kind":"decisions","action":"record"}`,
			`{"kind":"skills","action":"save"}`,
			`{"kind":"cortex","action":"pack_apply"}`,
		}},
		{"reach and authority", []string{
			`{"kind":"build","action":"replace_build"}`,
			`{"kind":"service","action":"install","key":"` + loop + `"}`,
			`{"kind":"transfer","action":"apply","key":"` + loop + `"}`,
			`{"kind":"grant","action":"enroll","key":"` + loop + `"}`,
			`{"kind":"telegram","action":"pair"}`,
			`{"kind":"lane","action":"cleanup","key":"` + loop + `"}`,
			`{"kind":"goals","action":"setup"}`,
			`{"kind":"settings","action":"set_menu_start_at_login","enabled":true}`,
			`{"kind":"settings","action":"set_menu_start_at_login"}`,
			`{"kind":"settings","action":"answer_menu_start_at_login_not_now"}`,
		}},
	}
	for _, c := range classes {
		for _, raw := range c.requests {
			t.Run(c.class+"/"+raw, func(t *testing.T) {
				if !json.Valid([]byte(raw)) {
					t.Fatalf("the example is not JSON: %s", raw)
				}
				if got := ValidateProposal(json.RawMessage(raw), cat); got != nil {
					t.Fatalf("a request that %s became a card: %+v", c.class, got)
				}
				answer := CheckAnswerWithCatalog(`{"parts":[{"t":"example"}],"prepare":`+raw+`}`, nil, cat)
				if answer.Prepare != nil || answer.Open != nil || answer.Setup != nil {
					t.Fatalf("an answer with a request that %s carries %+v", c.class, answer)
				}
				asPointer := CheckAnswerWithCatalog(`{"parts":[{"t":"example"}],"open":`+raw+`}`, nil, cat)
				if asPointer.Open != nil || asPointer.Prepare != nil {
					t.Fatalf("a request that %s became a pointer: %+v", c.class, asPointer)
				}
			})
		}
	}
	if len(classes) != 10 {
		t.Fatalf("%d classes, want the ten the design excludes", len(classes))
	}
}

func TestEveryRequestAskTakesIsListedWithItsClassAndWhyItIsAllowed(t *testing.T) {
	allowed := map[string]struct{ nearest, why string }{
		"loop/pause":                       {"none", "pausing sends a loop nothing; it starts, loosens, raises and renews nothing"},
		"loops/pause":                      {"none", "the same pause for two to sixteen loops the person named, or for every loop when they said all; it starts, loosens, raises and renews nothing"},
		"loop/stop":                        {"none", "stopping ends work; it starts, loosens, raises and renews nothing"},
		"loop/resume":                      {"resumes or renews", "the design keeps the resume of one loop, behind a Review button and the resume review; no other resume or renewal is taken"},
		"loop/follow_standard":             {"none", "a loop follows the standard route order a person already set; no route, effort or permission is added"},
		"loop/own":                         {"none", "a loop keeps the routes it has as its own list; no route, effort or permission is added"},
		"loop/set_route_pin":               {"none", "another spelling of follow_standard and own"},
		"account/set_account_reserve":      {"changes an account, a login or a hold", "the design keeps the personal reserve: it only keeps more of an account's usage back, and touches no login, credential or hold"},
		"account/set_reserve":              {"changes an account, a login or a hold", "another spelling of set_account_reserve"},
		"account/set_default_route_order":  {"changes an account, a login or a hold", "the design keeps this switch: it links the order of accounts a person set to the default route order, and touches no login, credential or hold"},
		"loop/step_off":                    {"none", "a step of the loop's own list is turned off, so the loop has one place fewer to go; nothing is added, moved or removed"},
		"loop/step_on":                     {"raises a cap or an effort", "the design keeps turning a step back on: it is a step a person put in that loop's own list, with the model, account and effort they gave it, behind the Routes review; no step is added or changed"},
		"loop/set_send_allowance":          {"raises a cap or an effort", "only a number below the allowance the loop has is taken, and the Routes review refuses it again if it would raise; raising and renewing are not taken"},
		"away/end":                         {"starts or raises an away state", "ending only lowers: anyone may end an away state, and no request starts or raises one"},
		"schedule/disable":                 {"creates a conversation", "a disabled schedule starts no session; enabling or running one is not taken"},
		"settings/set_menu_start_at_login": {"reach and authority", "only off is taken, which removes a start at login and which anyone may do; on and the answer to its question are not taken"},
	}
	for _, action := range ProposalActions() {
		row, ok := allowed[action]
		if !ok || row.nearest == "" || row.why == "" {
			t.Errorf("%s is taken as a request but has no row here: add its nearest excluded class and why it is allowed, and a request of each class it comes near to the test above", action)
		}
	}
	for action := range allowed {
		if !slices.Contains(ProposalActions(), action) {
			t.Errorf("%s has a row here but is not a request Ask takes", action)
		}
	}
	cat := ParseCatalog(json.RawMessage(proposalFixtureSnapshot)).Saying("pause example-api and resume example-docs", "the reserve on Example A and on Example B")
	for _, raw := range []string{
		`{"kind":"loop","action":"renew","key":"l000000000001"}`,
		`{"kind":"loop","action":"pause ","key":"l000000000001"}`,
		`{"kind":"Loop","action":"pause","key":"l000000000001"}`,
		`{"kind":"loop/pause","action":"","key":"l000000000001"}`,
		`{"kind":"","action":"loop/pause","key":"l000000000001"}`,
	} {
		if p := ValidateProposal(json.RawMessage(raw), cat); p != nil {
			t.Errorf("%s is not on the list and became a card: %+v", raw, p)
		}
	}
}
