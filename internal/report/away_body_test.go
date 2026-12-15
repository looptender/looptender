package report

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestShortChannelsCarryTheAwayTextOnly(t *testing.T) {
	text := AwayText(map[string]any{"level": "routine", "needs": "refused"})
	away := Event{Type: "away", Loop: "away mode", Text: text + "\n\x00‮"}
	want := "Loop: away mode\nDevice label: example-device\nEvent: away\nSummary: " + text
	if got := string(ntfyBody(away, "example-device")); got != want {
		t.Fatalf("ntfy body = %q", got)
	}
	w := &Webhook{cfg: config.Report{Format: "pushover", Source: "example-device"}}
	if b, err := w.Body(away); err != nil || string(b) != want {
		t.Fatalf("pushover body = %q %v", b, err)
	}
	b, err := slackBody(away, "example-device")
	var slack struct {
		Blocks []struct {
			Text struct{ Text string } `json:"text"`
		} `json:"blocks"`
	}
	if err != nil || json.Unmarshal(b, &slack) != nil || len(slack.Blocks) != 1 || slack.Blocks[0].Text.Text != want {
		t.Fatalf("slack body = %s %v", b, err)
	}
	b, err = discordBody(away, "example-device")
	var discord struct{ Content string }
	if err != nil || json.Unmarshal(b, &discord) != nil || !strings.Contains(discord.Content, "Summary: Away mode \\(Routine\\): a loop is held after a refusal") {
		t.Fatalf("discord body = %s %v", b, err)
	}
	other := string(ntfyBody(Event{Type: "await_user", Loop: "example-loop", Text: "private text"}, "example-device"))
	if strings.Contains(other, "Summary") || strings.Contains(other, "private") {
		t.Fatalf("a loop event carried its text: %q", other)
	}
}
