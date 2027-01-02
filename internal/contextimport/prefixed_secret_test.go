package contextimport

import (
	"slices"
	"testing"
)

func TestScanFindsSecretsAssignedToPrefixedNames(t *testing.T) {
	value := "fictional" + "value123"
	for _, name := range []string{"DB_PASSWORD", "GITHUB_TOKEN", "APP_CLIENT_SECRET", "AWS_SECRET_ACCESS_KEY", "SERVICE_API_KEY"} {
		if got := ScanText(name + "=" + value); !slices.Contains(got, "secret_assignment") {
			t.Errorf("%s: found %v", name, got)
		}
	}
}

func TestScanLeavesOrdinaryNotesAndPlaceholdersAlone(t *testing.T) {
	for _, text := range []string{
		"The list call returns page_token: pagination continues until it is empty.",
		"page_token: next_page_cursor",
		"EXAMPLE_TOKEN=<your token>",
		"EXAMPLE_TOKEN=<your-token-here>",
		"EXAMPLE_TOKEN=your-token-here",
		"export EXAMPLE_TOKEN=\"$OTHER_TOKEN\"",
		"DB_PASSWORD=${EXAMPLE_PASSWORD}",
		"APP_SECRET=xxxxxxxxxxxx",
		"SERVICE_API_KEY=process.env.SERVICE_API_KEY",
		"max_tokens: 200000000",
	} {
		if got := ScanText(text); len(got) != 0 {
			t.Errorf("%q: found %v", text, got)
		}
	}
	for _, text := range []string{"db_password: fictional-9value", "DB_PASSWORD=fictionalvalue"} {
		if got := ScanText(text); !slices.Contains(got, "secret_assignment") {
			t.Errorf("%q: found %v", text, got)
		}
	}
}
