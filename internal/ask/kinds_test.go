package ask

import (
	"context"
	"encoding/json"
	"testing"
)

const kindsFixtureSnapshot = `{
	"schemaVersion": 2,
	"loops": [{"key": "l000000000001", "name": "example-api", "can": ["pause", "stop"], "routeCan": ["own"]}],
	"accounts": {"state": "available", "items": [{"id": "acct-a", "label": "Example A", "provider": "claude-code"}]},
	"away": {"active": true, "level": "routine"}
}`

var kindsFixtureRecords = Records{
	Schedules: []CatalogSchedule{
		{ID: "sch-nightly", Name: "Nightly triage", Enabled: true},
		{ID: "sch-audit", Name: "Six-hour audit", Enabled: false},
		{ID: "sch-sweep-a", Name: "Example sweep", Enabled: true},
		{ID: "sch-sweep-b", Name: "example sweep", Enabled: true},
		{ID: "not a token", Name: "Bad id", Enabled: true},
	},
	StartAtLogin: true,
}

func kindsCatalog() Catalog {
	return ParseCatalog(json.RawMessage(kindsFixtureSnapshot)).WithRecords(kindsFixtureRecords).Saying("disable nightly triage, the six-hour audit, example sweep, sch-sweep-b and bad id")
}

func TestValidateProposalAcceptsTheNewKinds(t *testing.T) {
	cases := []struct {
		name, raw                       string
		kind, action, id, target, title string
		preparePath, confirmPath        string
		prepareBody, confirmBody        string
	}{
		{
			name: "end away", raw: `{"kind":"away","action":"end"}`,
			kind: "away", action: "end", target: "Away mode", title: "End away mode",
			preparePath: "api/v2/away/prepare", confirmPath: "api/v2/away/confirm",
			prepareBody: `{"action":"end"}`, confirmBody: `{"action":"end"}`,
		},
		{
			name: "disable a schedule by the words of its name", raw: `{"kind":"schedule","action":"disable","name":" nightly TRIAGE "}`,
			kind: "schedule", action: "disable", id: "sch-nightly", target: "Nightly triage", title: "Disable the schedule Nightly triage",
			preparePath: "api/v2/schedules/prepare", confirmPath: "api/v2/schedules/confirm",
			prepareBody: `{"action":"disable","id":"sch-nightly"}`, confirmBody: `{"action":"disable","id":"sch-nightly"}`,
		},
		{
			name: "disable a schedule by its id", raw: `{"kind":"schedule","action":"disable","name":"sch-sweep-b"}`,
			kind: "schedule", action: "disable", id: "sch-sweep-b", target: "example sweep", title: "Disable the schedule example sweep",
			preparePath: "api/v2/schedules/prepare", confirmPath: "api/v2/schedules/confirm",
			prepareBody: `{"action":"disable","id":"sch-sweep-b"}`, confirmBody: `{"action":"disable","id":"sch-sweep-b"}`,
		},
		{
			name: "start at login off", raw: `{"kind":"settings","action":"set_menu_start_at_login","enabled":false}`,
			kind: "settings", action: "set_menu_start_at_login", target: "Start at login", title: "Stop starting the menu at login",
			preparePath: "api/v2/settings/prepare", confirmPath: "api/v2/settings/confirm",
			prepareBody: `{"action":"set_menu_start_at_login","enabled":false}`, confirmBody: `{"action":"set_menu_start_at_login"}`,
		},
	}
	cat := kindsCatalog()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := ValidateProposal(json.RawMessage(tc.raw), cat)
			if p == nil {
				t.Fatal("dropped")
			}
			if p.Kind != tc.kind || p.Action != tc.action || p.ID != tc.id || p.Target != tc.target || p.Title != tc.title || p.PreparePath != tc.preparePath || p.ConfirmPath != tc.confirmPath || p.RequiresAllowChanges || p.Summary == "" {
				t.Fatalf("%+v", p)
			}
			prepare, _ := json.Marshal(p.PrepareBody)
			confirm, _ := json.Marshal(p.ConfirmBody)
			if string(prepare) != tc.prepareBody || string(confirm) != tc.confirmBody {
				t.Fatalf("bodies %s and %s", prepare, confirm)
			}
			if tc.kind == "settings" && (p.Enabled == nil || *p.Enabled) {
				t.Fatalf("enabled %v", p.Enabled)
			}
		})
	}
}

func TestValidateProposalRefusesTheNewKindsOutsideTheirOneChange(t *testing.T) {
	full := kindsCatalog()
	notAway := ParseCatalog(json.RawMessage(`{"loops":[],"accounts":{"state":"available","items":[]},"away":{"active":false}}`)).WithRecords(kindsFixtureRecords).Saying("disable nightly triage, the six-hour audit, example sweep, sch-sweep-b and bad id")
	awayUnread := ParseCatalog(json.RawMessage(`{"loops":[],"accounts":{"state":"available","items":[]},"away":{"active":true,"unreadable":true}}`))
	noRecords := ParseCatalog(json.RawMessage(kindsFixtureSnapshot)).Saying("disable nightly triage, the six-hour audit, example sweep, sch-sweep-b and bad id")
	loginOff := ParseCatalog(json.RawMessage(kindsFixtureSnapshot)).WithRecords(Records{Schedules: kindsFixtureRecords.Schedules}).Saying("disable nightly triage, the six-hour audit, example sweep, sch-sweep-b and bad id")
	cases := []struct {
		name, raw string
		cat       Catalog
	}{
		{"end away while not away", `{"kind":"away","action":"end"}`, notAway},
		{"end away when the state cannot be read", `{"kind":"away","action":"end"}`, awayUnread},
		{"end away with no away record in the snapshot", `{"kind":"away","action":"end"}`, Catalog{}},
		{"start away", `{"kind":"away","action":"start"}`, full},
		{"start away with a level", `{"kind":"away","action":"start","level":"routine"}`, full},
		{"end away with a loop", `{"kind":"away","action":"end","key":"l000000000001"}`, full},
		{"end away with a name", `{"kind":"away","action":"end","name":"Nightly triage"}`, full},
		{"end away with a switch", `{"kind":"away","action":"end","enabled":true}`, full},
		{"lower away", `{"kind":"away","action":"lower"}`, full},
		{"enable a schedule", `{"kind":"schedule","action":"enable","name":"Six-hour audit"}`, full},
		{"run a schedule", `{"kind":"schedule","action":"run","name":"Nightly triage"}`, full},
		{"disable a schedule that is already off", `{"kind":"schedule","action":"disable","name":"Six-hour audit"}`, full},
		{"disable a schedule nobody has", `{"kind":"schedule","action":"disable","name":"Weekly report"}`, full},
		{"disable a schedule by part of a name", `{"kind":"schedule","action":"disable","name":"Nightly"}`, full},
		{"disable when two schedules carry the name", `{"kind":"schedule","action":"disable","name":"Example sweep"}`, full},
		{"disable a schedule whose id is not a token", `{"kind":"schedule","action":"disable","name":"Bad id"}`, full},
		{"disable with no name", `{"kind":"schedule","action":"disable"}`, full},
		{"disable with an id field", `{"kind":"schedule","action":"disable","id":"sch-nightly"}`, full},
		{"disable with a loop", `{"kind":"schedule","action":"disable","name":"Nightly triage","key":"l000000000001"}`, full},
		{"disable with a switch", `{"kind":"schedule","action":"disable","name":"Nightly triage","enabled":true}`, full},
		{"disable every schedule", `{"kind":"schedule","action":"disable","name":"all"}`, full},
		{"disable when the schedules were not read", `{"kind":"schedule","action":"disable","name":"Nightly triage"}`, noRecords},
		{"disable a schedule the person did not name", `{"kind":"schedule","action":"disable","name":"Nightly triage"}`, ParseCatalog(json.RawMessage(kindsFixtureSnapshot)).WithRecords(kindsFixtureRecords).Saying("what runs tonight?")},
		{"disable another schedule than the one they named", `{"kind":"schedule","action":"disable","name":"Nightly triage"}`, ParseCatalog(json.RawMessage(kindsFixtureSnapshot)).WithRecords(kindsFixtureRecords).Saying("disable the six-hour audit")},
		{"disable a schedule named only in no message at all", `{"kind":"schedule","action":"disable","name":"Nightly triage"}`, ParseCatalog(json.RawMessage(kindsFixtureSnapshot)).WithRecords(kindsFixtureRecords)},
		{"start at login on", `{"kind":"settings","action":"set_menu_start_at_login","enabled":true}`, full},
		{"start at login with no direction", `{"kind":"settings","action":"set_menu_start_at_login"}`, full},
		{"start at login off when it is not on", `{"kind":"settings","action":"set_menu_start_at_login","enabled":false}`, loginOff},
		{"start at login off when it was not read", `{"kind":"settings","action":"set_menu_start_at_login","enabled":false}`, noRecords},
		{"answer the start at login question", `{"kind":"settings","action":"answer_menu_start_at_login_not_now","enabled":false}`, full},
		{"mute a notice kind", `{"kind":"settings","action":"set_notify_kind","enabled":false}`, full},
		{"browser notifications", `{"kind":"settings","action":"set_browser_notify","enabled":false}`, full},
		{"start at login off with a name", `{"kind":"settings","action":"set_menu_start_at_login","enabled":false,"name":"example"}`, full},
		{"start at login off with an account", `{"kind":"settings","action":"set_menu_start_at_login","enabled":false,"account":"acct-a"}`, full},
		{"a loop request with a name", `{"kind":"loop","action":"pause","key":"l000000000001","name":"Nightly triage"}`, full},
		{"an account request with a name", `{"kind":"account","action":"set_default_route_order","enabled":true,"name":"Nightly triage"}`, full},
		{"two requests", `[{"kind":"away","action":"end"},{"kind":"schedule","action":"disable","name":"Nightly triage"}]`, full},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !json.Valid([]byte(tc.raw)) {
				t.Fatalf("the example is not JSON: %s", tc.raw)
			}
			if p := ValidateProposal(json.RawMessage(tc.raw), tc.cat); p != nil {
				t.Fatalf("became a card: %+v", p)
			}
		})
	}
}

type recordsReader struct {
	fixtureReader
	records Records
}

func (recordsReader) Snapshot(context.Context) (json.RawMessage, error) {
	return json.RawMessage(kindsFixtureSnapshot), nil
}

func (r recordsReader) Records(context.Context) Records { return r.records }

func TestAnAnswerCarriesARequestCheckedAgainstTheDevicesRecords(t *testing.T) {
	const disable = `{"parts":[{"t":"example"}],"prepare":{"kind":"schedule","action":"disable","name":"nightly triage"}}`
	const loginOff = `{"parts":[{"t":"example"}],"prepare":{"kind":"settings","action":"set_menu_start_at_login","enabled":false}}`
	cases := []struct {
		name, text string
		question   string
		records    Records
		readOnly   bool
		wantID     string
		want       bool
	}{
		{"a schedule the device has", disable, "disable nightly triage", kindsFixtureRecords, false, "sch-nightly", true},
		{"a schedule the person did not name", disable, "summarise the record about the fictional deploy", kindsFixtureRecords, false, "", false},
		{"a schedule named only in a loop title or a record", disable, "what is example-api doing?", kindsFixtureRecords, false, "", false},
		{"a schedule the device does not have", disable, "disable nightly triage", Records{}, false, "", false},
		{"start at login that is on", loginOff, "stop starting the menu at login", kindsFixtureRecords, false, "", true},
		{"start at login that is off", loginOff, "stop starting the menu at login", Records{}, false, "", false},
		{"a Studio that prepares nothing", disable, "disable nightly triage", kindsFixtureRecords, true, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, []Route{haiku}, stubTurn{result: answered(tc.text)})
			f.svc.reader = recordsReader{records: tc.records}
			if tc.readOnly {
				f.svc.WithoutProposals()
			}
			ex := f.ask(t, tc.question, "", "")
			if ex.Outcome != Answered || (ex.Answer.Prepare != nil) != tc.want {
				t.Fatalf("%+v", ex.Answer)
			}
			if tc.want && ex.Answer.Prepare.ID != tc.wantID {
				t.Fatalf("id %q", ex.Answer.Prepare.ID)
			}
		})
	}
}
