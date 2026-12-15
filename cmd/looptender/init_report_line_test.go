package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestInitReportWritesTheTelegramBlockOnlyWhenAsked(t *testing.T) {
	for _, tc := range []struct {
		name   string
		extra  []string
		format string
		report string
	}{
		{"default", nil, "", "off"},
		{"off", []string{"--report", "off"}, "", "off"},
		{"telegram", []string{"--report", "telegram"}, "telegram", "telegram"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSetupFixture(t)
			code, out, errOut := f.run(t, coordinatorArgs(f, "claude", append([]string{"--json"}, tc.extra...)...), "")
			if code != 0 {
				t.Fatalf("%d: %s", code, errOut)
			}
			var rep initReport
			if err := json.Unmarshal([]byte(out), &rep); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if rep.Report != tc.report {
				t.Fatalf("report = %q, want %q", rep.Report, tc.report)
			}
			cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tc.format == "" && cfg.Loop.Report != nil:
				t.Fatalf("a report block was written: %+v", cfg.Loop.Report)
			case tc.format != "" && (cfg.Loop.Report == nil || cfg.Loop.Report.Format != tc.format || cfg.Loop.Report.Scheme != "telegram-bot"):
				t.Fatalf("report block %+v", cfg.Loop.Report)
			}
		})
	}
}

func TestInitReportRefusesOtherValues(t *testing.T) {
	f := newSetupFixture(t)
	code, _, errOut := f.run(t, coordinatorArgs(f, "claude", "--report", "webhook"), "")
	if code != exitUsage || !strings.Contains(errOut, "--report is telegram or off") {
		t.Fatalf("%d: %s", code, errOut)
	}
	if _, err := os.Lstat(f.destination); !os.IsNotExist(err) {
		t.Fatalf("setup directory written: %v", err)
	}
}

func TestInitReportLineSaysWhereReportsGo(t *testing.T) {
	f := newSetupFixture(t)
	code, out, errOut := f.run(t, coordinatorArgs(f, "claude", "--report", "telegram", "--dry-run"), "")
	if code != 0 || !strings.Contains(out, "Reports: this loop's state goes to the Telegram chat paired on this device") {
		t.Fatalf("%d: %s %s", code, out, errOut)
	}
}
