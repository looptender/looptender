package report

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func loadedReport(t *testing.T, format, source string) config.Report {
	t.Helper()
	text := "version: 1\nloop:\n  name: example-loop\n  state_dir: state\n  adapter: bb\n  bb:\n    thread: thr_example123\n  prompt: Continue the loop.\n  report:\n    format: " + format + "\n"
	if source != "" {
		text += "    source: " + source + "\n"
	}
	if format == "bb-push" {
		text += "    bb_push:\n      cli: " + filepath.Join(t.TempDir(), "fictional-bb") + "\n      thread: thr_example123\n      project: proj_example\n      environment: env_example\n      host: host_example\n"
	}
	c, err := config.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return *c.Loop.Report
}

func TestAReportNeverPresentsTheLoopNameAsADevice(t *testing.T) {
	e := Event{Type: "await_user", Loop: "example-loop"}
	body := func(format, source string) string {
		c := loadedReport(t, format, source)
		if format == "bb-push" {
			_, b := bbPushContent(e, c.Source)
			return b
		}
		b, err := (&Webhook{cfg: c, now: time.Now}).Body(e)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, format := range []string{"ntfy", "slack", "discord", "pushover", "bb-push"} {
		if got := body(format, ""); !strings.Contains(got, "Loop: example-loop") || strings.Contains(got, "Device") {
			t.Errorf("%s without a source: %s", format, got)
		}
		if got := body(format, "laptop"); !strings.Contains(got, "Loop: example-loop") || !strings.Contains(got, "Device") || !strings.Contains(got, "laptop") {
			t.Errorf("%s with a source: %s", format, got)
		}
	}
	if got := body("standard", ""); !strings.Contains(got, `"source":"example-loop"`) {
		t.Errorf("the generic webhook's sender changed: %s", got)
	}
}
