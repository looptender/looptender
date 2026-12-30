package config

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func TestTheSchemaListsEveryReportEvent(t *testing.T) {
	raw, err := os.ReadFile("../../schema/looptender.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Properties struct {
			Loop struct {
				Properties struct {
					Report struct {
						Properties struct {
							Events struct {
								Items struct{ Enum []string }
							}
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	got := slices.Sorted(slices.Values(s.Properties.Loop.Properties.Report.Properties.Events.Items.Enum))
	want := slices.Sorted(slices.Values(append([]string{"all"}, ReportEvents...)))
	if !slices.Equal(got, want) {
		t.Fatalf("schema %v\nsource %v", got, want)
	}
}
