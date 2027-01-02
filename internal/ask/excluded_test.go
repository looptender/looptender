package ask

import (
	"encoding/json"
	"testing"
)

func TestEveryExcludedClassOfRequestIsDropped(t *testing.T) {
	cat := ParseCatalog(json.RawMessage(proposalFixtureSnapshot))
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
