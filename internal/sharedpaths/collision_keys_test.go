package sharedpaths

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestCollisionOptInEmptyRules(t *testing.T) {
	lanes := []LanePaths{
		{LaneID: "lane-alpha", Paths: []string{"migrations/042_users.sql"}},
		{LaneID: "lane-beta", Paths: []string{"migrations/042_roles.sql"}},
	}

	for _, rules := range [][]CollisionKeyRule{nil, {}} {
		got, err := FindCollisions(rules, lanes)
		if err != nil {
			t.Fatalf("FindCollisions(%v) returned unexpected error: %v", rules, err)
		}
		if got.RulesEvaluated != 0 || got.CollisionCount != 0 || len(got.Collisions) != 0 {
			t.Fatalf("FindCollisions(%v) = %+v, want empty report", rules, got)
		}
	}
}

func TestCollisionDetectionScenarios(t *testing.T) {
	tests := []struct {
		name  string
		rules []CollisionKeyRule
		lanes []LanePaths
		want  CollisionReport
	}{
		{
			name: "two lanes same migration number different filenames",
			rules: []CollisionKeyRule{
				{Name: "migration", Pattern: `^migrations/([0-9]+)_`, Key: "$1"},
			},
			lanes: []LanePaths{
				{LaneID: "lane-alpha", Paths: []string{"migrations/042_users.sql"}},
				{LaneID: "lane-beta", Paths: []string{"migrations/042_roles.sql"}},
			},
			want: CollisionReport{
				RulesEvaluated: 1,
				CollisionCount: 1,
				Collisions: []Collision{
					{
						Rule: "migration",
						Key:  "042",
						Lanes: []CollisionLane{
							{LaneID: "lane-alpha", Paths: []string{"migrations/042_users.sql"}},
							{LaneID: "lane-beta", Paths: []string{"migrations/042_roles.sql"}},
						},
					},
				},
			},
		},
		{
			name: "single lane touching multiple files with same key does not self-collide",
			rules: []CollisionKeyRule{
				{Name: "migration", Pattern: `^migrations/([0-9]+)_`},
			},
			lanes: []LanePaths{
				{LaneID: "lane-alpha", Paths: []string{"migrations/042_up.sql", "migrations/042_down.sql"}},
			},
			want: CollisionReport{
				RulesEvaluated: 1,
				CollisionCount: 0,
				Collisions:     []Collision{},
			},
		},
		{
			name: "distinct keys across lanes do not collide",
			rules: []CollisionKeyRule{
				{Name: "migration", Pattern: `^migrations/([0-9]+)_`},
			},
			lanes: []LanePaths{
				{LaneID: "lane-alpha", Paths: []string{"migrations/042_users.sql"}},
				{LaneID: "lane-beta", Paths: []string{"migrations/043_roles.sql"}},
			},
			want: CollisionReport{
				RulesEvaluated: 1,
				CollisionCount: 0,
				Collisions:     []Collision{},
			},
		},
		{
			name: "named capture group with braced template",
			rules: []CollisionKeyRule{
				{Name: "migration", Pattern: `^migrations/(?P<num>[0-9]+)_`, Key: "${num}"},
			},
			lanes: []LanePaths{
				{LaneID: "lane-alpha", Paths: []string{"migrations/099_orders.sql"}},
				{LaneID: "lane-beta", Paths: []string{"migrations/099_invoices.sql"}},
			},
			want: CollisionReport{
				RulesEvaluated: 1,
				CollisionCount: 1,
				Collisions: []Collision{
					{
						Rule: "migration",
						Key:  "099",
						Lanes: []CollisionLane{
							{LaneID: "lane-alpha", Paths: []string{"migrations/099_orders.sql"}},
							{LaneID: "lane-beta", Paths: []string{"migrations/099_invoices.sql"}},
						},
					},
				},
			},
		},
		{
			name: "named capture groups combined template",
			rules: []CollisionKeyRule{
				{Name: "schema_migration", Pattern: `^db/(?P<schema>[a-z]+)/(?P<num>[0-9]+)_`, Key: "${schema}:${num}"},
			},
			lanes: []LanePaths{
				{LaneID: "lane-alpha", Paths: []string{"db/auth/007_tokens.sql"}},
				{LaneID: "lane-beta", Paths: []string{"db/auth/007_sessions.sql"}},
				{LaneID: "lane-gamma", Paths: []string{"db/billing/007_ledgers.sql"}},
			},
			want: CollisionReport{
				RulesEvaluated: 1,
				CollisionCount: 1,
				Collisions: []Collision{
					{
						Rule: "schema_migration",
						Key:  "auth:007",
						Lanes: []CollisionLane{
							{LaneID: "lane-alpha", Paths: []string{"db/auth/007_tokens.sql"}},
							{LaneID: "lane-beta", Paths: []string{"db/auth/007_sessions.sql"}},
						},
					},
				},
			},
		},
		{
			name: "default group-1 extraction when key omitted",
			rules: []CollisionKeyRule{
				{Name: "migration", Pattern: `^migrations/([0-9]+)_`},
			},
			lanes: []LanePaths{
				{LaneID: "lane-alpha", Paths: []string{"migrations/010_a.sql"}},
				{LaneID: "lane-beta", Paths: []string{"migrations/010_b.sql"}},
			},
			want: CollisionReport{
				RulesEvaluated: 1,
				CollisionCount: 1,
				Collisions: []Collision{
					{
						Rule: "migration",
						Key:  "010",
						Lanes: []CollisionLane{
							{LaneID: "lane-alpha", Paths: []string{"migrations/010_a.sql"}},
							{LaneID: "lane-beta", Paths: []string{"migrations/010_b.sql"}},
						},
					},
				},
			},
		},
		{
			name: "full-match fallback when key omitted and no capture group",
			rules: []CollisionKeyRule{
				{Name: "schema_file", Pattern: `schema/v[0-9]+\.json$`},
			},
			lanes: []LanePaths{
				{LaneID: "lane-alpha", Paths: []string{"services/a/schema/v3.json"}},
				{LaneID: "lane-beta", Paths: []string{"services/b/schema/v3.json"}},
			},
			want: CollisionReport{
				RulesEvaluated: 1,
				CollisionCount: 1,
				Collisions: []Collision{
					{
						Rule: "schema_file",
						Key:  "schema/v3.json",
						Lanes: []CollisionLane{
							{LaneID: "lane-alpha", Paths: []string{"services/a/schema/v3.json"}},
							{LaneID: "lane-beta", Paths: []string{"services/b/schema/v3.json"}},
						},
					},
				},
			},
		},
		{
			name: "empty extracted key after trim is skipped safely",
			rules: []CollisionKeyRule{
				{Name: "optional_group", Pattern: `^migrations/([0-9]+)?_`, Key: "$1"},
				{Name: "whitespace_group", Pattern: `^notes/( +)doc\.md$`},
			},
			lanes: []LanePaths{
				{LaneID: "lane-alpha", Paths: []string{"migrations/_a.sql", "notes/   doc.md"}},
				{LaneID: "lane-beta", Paths: []string{"migrations/_b.sql", "notes/   doc.md"}},
			},
			want: CollisionReport{
				RulesEvaluated: 2,
				CollisionCount: 0,
				Collisions:     []Collision{},
			},
		},
		{
			name: "windows backslash normalization and path deduplication",
			rules: []CollisionKeyRule{
				{Name: "migration", Pattern: `^migrations/([0-9]+)_`, Key: "$1"},
			},
			lanes: []LanePaths{
				{LaneID: "lane-alpha", Paths: []string{`migrations\042_users.sql`, `./migrations/042_users.sql`, `migrations/042_down.sql`}},
				{LaneID: "lane-beta", Paths: []string{`migrations\042_roles.sql`}},
			},
			want: CollisionReport{
				RulesEvaluated: 1,
				CollisionCount: 1,
				Collisions: []Collision{
					{
						Rule: "migration",
						Key:  "042",
						Lanes: []CollisionLane{
							{LaneID: "lane-alpha", Paths: []string{"migrations/042_down.sql", "migrations/042_users.sql"}},
							{LaneID: "lane-beta", Paths: []string{"migrations/042_roles.sql"}},
						},
					},
				},
			},
		},
		{
			name: "multi-rule and three-way lane collision sorted deterministically",
			rules: []CollisionKeyRule{
				{Name: "schema_version", Pattern: `^schemas/v([0-9]+)/`, Key: "v$1"},
				{Name: "migration", Pattern: `^migrations/([0-9]+)_`, Key: "$1"},
			},
			lanes: []LanePaths{
				{LaneID: "lane-gamma", Paths: []string{"migrations/042_gamma.sql", "schemas/v2/events.json"}},
				{LaneID: "lane-alpha", Paths: []string{"migrations/042_alpha.sql", "migrations/009_init.sql", "schemas/v2/users.json"}},
				{LaneID: "lane-beta", Paths: []string{"migrations/042_beta.sql", "migrations/009_seed.sql"}},
			},
			want: CollisionReport{
				RulesEvaluated: 2,
				CollisionCount: 3,
				Collisions: []Collision{
					{
						Rule: "migration",
						Key:  "009",
						Lanes: []CollisionLane{
							{LaneID: "lane-alpha", Paths: []string{"migrations/009_init.sql"}},
							{LaneID: "lane-beta", Paths: []string{"migrations/009_seed.sql"}},
						},
					},
					{
						Rule: "migration",
						Key:  "042",
						Lanes: []CollisionLane{
							{LaneID: "lane-alpha", Paths: []string{"migrations/042_alpha.sql"}},
							{LaneID: "lane-beta", Paths: []string{"migrations/042_beta.sql"}},
							{LaneID: "lane-gamma", Paths: []string{"migrations/042_gamma.sql"}},
						},
					},
					{
						Rule: "schema_version",
						Key:  "v2",
						Lanes: []CollisionLane{
							{LaneID: "lane-alpha", Paths: []string{"schemas/v2/users.json"}},
							{LaneID: "lane-gamma", Paths: []string{"schemas/v2/events.json"}},
						},
					},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := FindCollisions(tc.rules, tc.lanes)
			if err != nil {
				t.Fatalf("FindCollisions returned unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("FindCollisions mismatch:\ngot:  %+v\nwant: %+v", got, tc.want)
			}
		})
	}
}

func TestCollisionDeterministicOrderingAcrossPermutations(t *testing.T) {
	rulesA := []CollisionKeyRule{
		{Name: "migration", Pattern: `^migrations/([0-9]+)_`, Key: "$1"},
		{Name: "schema", Pattern: `^schemas/([a-z]+)/`, Key: "$1"},
	}
	rulesB := []CollisionKeyRule{
		{Name: "schema", Pattern: `^schemas/([a-z]+)/`, Key: "$1"},
		{Name: "migration", Pattern: `^migrations/([0-9]+)_`, Key: "$1"},
	}

	lanesA := []LanePaths{
		{LaneID: "lane-1", Paths: []string{"migrations/042_b.sql", "migrations/042_a.sql", "schemas/core/a.json"}},
		{LaneID: "lane-2", Paths: []string{"migrations/042_c.sql", "schemas/core/b.json"}},
		{LaneID: "lane-3", Paths: []string{"migrations/042_d.sql"}},
	}
	lanesB := []LanePaths{
		{LaneID: "lane-3", Paths: []string{"migrations/042_d.sql"}},
		{LaneID: "lane-2", Paths: []string{"schemas/core/b.json", "migrations/042_c.sql"}},
		{LaneID: "lane-1", Paths: []string{"schemas/core/a.json", "migrations/042_a.sql", "migrations/042_b.sql"}},
	}

	reportA, err := FindCollisions(rulesA, lanesA)
	if err != nil {
		t.Fatalf("FindCollisions(A) error: %v", err)
	}
	reportB, err := FindCollisions(rulesB, lanesB)
	if err != nil {
		t.Fatalf("FindCollisions(B) error: %v", err)
	}
	if !reflect.DeepEqual(reportA, reportB) {
		t.Fatalf("reports differ across input orderings:\nA: %+v\nB: %+v", reportA, reportB)
	}
}

func TestCollisionValidationRefusals(t *testing.T) {
	validRule := []CollisionKeyRule{
		{Name: "migration", Pattern: `^migrations/([0-9]+)_`, Key: "$1"},
	}
	validLanes := []LanePaths{
		{LaneID: "lane-alpha", Paths: []string{"migrations/042_users.sql"}},
		{LaneID: "lane-beta", Paths: []string{"migrations/042_roles.sql"}},
	}

	tooManyRules := make([]CollisionKeyRule, MaxCollisionKeyRules+1)
	for i := range tooManyRules {
		tooManyRules[i] = CollisionKeyRule{
			Name:    fmt.Sprintf("rule-%02d", i),
			Pattern: `^migrations/([0-9]+)_`,
		}
	}

	tests := []struct {
		name  string
		rules []CollisionKeyRule
		lanes []LanePaths
	}{
		{
			name: "duplicate rule names",
			rules: []CollisionKeyRule{
				{Name: "migration", Pattern: `^migrations/([0-9]+)_`},
				{Name: "migration", Pattern: `^db/([0-9]+)_`},
			},
			lanes: validLanes,
		},
		{
			name:  "empty rule name",
			rules: []CollisionKeyRule{{Name: "", Pattern: `^migrations/([0-9]+)_`}},
			lanes: validLanes,
		},
		{
			name:  "uppercase rule name",
			rules: []CollisionKeyRule{{Name: "Migration", Pattern: `^migrations/([0-9]+)_`}},
			lanes: validLanes,
		},
		{
			name:  "leading hyphen rule name",
			rules: []CollisionKeyRule{{Name: "-migration", Pattern: `^migrations/([0-9]+)_`}},
			lanes: validLanes,
		},
		{
			name:  "rule name with newline",
			rules: []CollisionKeyRule{{Name: "migration\n", Pattern: `^migrations/([0-9]+)_`}},
			lanes: validLanes,
		},
		{
			name:  "oversized rule name",
			rules: []CollisionKeyRule{{Name: strings.Repeat("a", 65), Pattern: `^migrations/([0-9]+)_`}},
			lanes: validLanes,
		},
		{
			name:  "empty pattern",
			rules: []CollisionKeyRule{{Name: "migration", Pattern: ""}},
			lanes: validLanes,
		},
		{
			name:  "invalid regex pattern",
			rules: []CollisionKeyRule{{Name: "migration", Pattern: `^migrations/([0-9+`}},
			lanes: validLanes,
		},
		{
			name:  "oversized pattern",
			rules: []CollisionKeyRule{{Name: "migration", Pattern: strings.Repeat("a", MaxCollisionKeyPatternBytes+1)}},
			lanes: validLanes,
		},
		{
			name:  "control char in pattern",
			rules: []CollisionKeyRule{{Name: "migration", Pattern: "^migrations/\n([0-9]+)_"}},
			lanes: validLanes,
		},
		{
			name:  "oversized key template",
			rules: []CollisionKeyRule{{Name: "migration", Pattern: `^migrations/([0-9]+)_`, Key: strings.Repeat("k", MaxCollisionKeyTemplateBytes+1)}},
			lanes: validLanes,
		},
		{
			name:  "control char in key template",
			rules: []CollisionKeyRule{{Name: "migration", Pattern: `^migrations/([0-9]+)_`, Key: "$1\n"}},
			lanes: validLanes,
		},
		{
			name:  "more than max rules",
			rules: tooManyRules,
			lanes: validLanes,
		},
		{
			name:  "empty lane ID",
			rules: validRule,
			lanes: []LanePaths{{LaneID: "", Paths: []string{"migrations/042_users.sql"}}},
		},
		{
			name:  "whitespace padded lane ID",
			rules: validRule,
			lanes: []LanePaths{{LaneID: " lane-alpha ", Paths: []string{"migrations/042_users.sql"}}},
		},
		{
			name:  "control char in lane ID",
			rules: validRule,
			lanes: []LanePaths{{LaneID: "lane\nalpha", Paths: []string{"migrations/042_users.sql"}}},
		},
		{
			name:  "duplicate lane IDs",
			rules: validRule,
			lanes: []LanePaths{
				{LaneID: "lane-alpha", Paths: []string{"migrations/042_users.sql"}},
				{LaneID: "lane-alpha", Paths: []string{"migrations/042_roles.sql"}},
			},
		},
		{
			name:  "empty path",
			rules: validRule,
			lanes: []LanePaths{{LaneID: "lane-alpha", Paths: []string{""}}},
		},
		{
			name:  "absolute posix path",
			rules: validRule,
			lanes: []LanePaths{{LaneID: "lane-alpha", Paths: []string{"/migrations/042_users.sql"}}},
		},
		{
			name:  "windows drive path",
			rules: validRule,
			lanes: []LanePaths{{LaneID: "lane-alpha", Paths: []string{`C:\migrations\042_users.sql`}}},
		},
		{
			name:  "parent directory traversal path",
			rules: validRule,
			lanes: []LanePaths{{LaneID: "lane-alpha", Paths: []string{"../migrations/042_users.sql"}}},
		},
		{
			name:  "dot path",
			rules: validRule,
			lanes: []LanePaths{{LaneID: "lane-alpha", Paths: []string{"."}}},
		},
		{
			name:  "control char in path",
			rules: validRule,
			lanes: []LanePaths{{LaneID: "lane-alpha", Paths: []string{"migrations/042_\nusers.sql"}}},
		},
		{
			name:  "oversized extracted key",
			rules: []CollisionKeyRule{{Name: "long_key", Pattern: `^migrations/(.+)$`}},
			lanes: []LanePaths{
				{LaneID: "lane-alpha", Paths: []string{"migrations/" + strings.Repeat("x", MaxCollisionKeyBytes+1)}},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := FindCollisions(tc.rules, tc.lanes); err == nil {
				t.Fatalf("FindCollisions succeeded, want validation error")
			}
		})
	}
}

func TestCollisionValidateRulesHelper(t *testing.T) {
	if err := ValidateCollisionKeyRules(nil); err != nil {
		t.Fatalf("ValidateCollisionKeyRules(nil) error: %v", err)
	}
	if err := ValidateCollisionKeyRules([]CollisionKeyRule{
		{Name: "migration", Pattern: `^migrations/([0-9]+)_`, Key: "$1"},
	}); err != nil {
		t.Fatalf("ValidateCollisionKeyRules(valid) error: %v", err)
	}
	if err := ValidateCollisionKeyRules([]CollisionKeyRule{
		{Name: "BadName", Pattern: `^migrations/([0-9]+)_`},
	}); err == nil {
		t.Fatalf("ValidateCollisionKeyRules(invalid) succeeded, want error")
	}
}
