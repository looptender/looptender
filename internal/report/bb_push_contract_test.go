package report

import (
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
)

func TestBBPushContentPreservesEventAtDisplayLimits(t *testing.T) {
	for _, event := range config.ReportEvents {
		if event == "away" {
			continue
		}
		title, body := bbPushContent(Event{Type: event, Loop: strings.Repeat("🙂", 200), Text: "private task", Data: map[string]any{"detail": "private data"}}, strings.Repeat("🚀", 200))
		if len(utf16.Encode([]rune(title))) > 80 || len(utf16.Encode([]rune(body))) > 180 || !utf8.ValidString(body) {
			t.Fatal("content exceeds host display budget")
		}
		if !strings.Contains(title, event) || !strings.Contains(body, "Loop: ") || !strings.Contains(body, "Device: ") {
			t.Fatal("event or configured labels lost")
		}
		if strings.Contains(body, "private") || strings.Contains(body, "�") {
			t.Fatal("private text or split scalar")
		}
	}
	title, body := bbPushContent(Event{Type: "private unknown", Loop: "\x00\n\u202e"}, "\t")
	if title != "Looptender: unknown" || body != "Loop: unspecified · Device: unspecified" {
		t.Fatalf("unsafe content %q %q", title, body)
	}
	_, body = bbPushContent(Event{Type: "test", Loop: strings.Repeat("a", 79) + "🙂"}, strings.Repeat("e\u0301", 100))
	if strings.Contains(body, "🙂") || len(utf16.Encode([]rune(body))) > 180 {
		t.Fatal("non-BMP boundary exceeded")
	}
}

func TestBBPushAcknowledgementContract(t *testing.T) {
	for _, reply := range []string{`{"ok":true,"channels":["mobile"]}`, `{"channels":["web","desktop","mobile"],"ok":true}`} {
		if !validBBPushReply([]byte(reply)) {
			t.Fatalf("refused valid acknowledgement %s", reply)
		}
	}
	for _, reply := range []string{
		`null`, `[]`, `{}`, `{"ok":true}`, `{"ok":true,"channels":null}`, `{"ok":true,"channels":[]}`,
		`{"ok":false,"channels":["web"]}`, `{"ok":null,"channels":["web"]}`, `{"ok":"true","channels":["web"]}`,
		`{"OK":true,"channels":["web"]}`, `{"ok":true,"Channels":["web"]}`,
		`{"ok":true,"ok":true,"channels":["web"]}`, `{"ok":true,"channels":["web"],"channels":null}`,
		`{"ok":true,"channels":["unknown"]}`, `{"ok":true,"channels":["web","web"]}`, `{"ok":true,"channels":[null]}`,
		`{"ok":true,"channels":["web"],"extra":"private"}`, `{"ok":true,"channels":["web"]} {}`,
		`{"ok":true,"channels":["web"]`, strings.Repeat(" ", maxBBPushReply) + `{"ok":true,"channels":["web"]}`,
	} {
		if validBBPushReply([]byte(reply)) {
			t.Fatalf("accepted ambiguous acknowledgement %s", reply)
		}
	}
}

func TestBBPushAwayBodyCarriesOnlyStructuredFields(t *testing.T) {
	title, body := bbPushContent(Event{Type: "away", Loop: "example-secret-loop", Text: "private task", Data: map[string]any{"level": "quiet", "until": "18:40", "loops": 2, "changed": false, "scope": "project:example-secret"}}, "example-device")
	if title != "Looptender: away" || body != "Away mode started (Quiet), until 18:40 · 2 loops · Device: example-device" {
		t.Fatalf("away push %q %q", title, body)
	}
	_, body = bbPushContent(Event{Type: "away", Data: map[string]any{"level": "private level", "until": "private time", "loops": float64(1), "changed": true}}, "example-device")
	if body != "Away mode changed (level unknown), until time unknown · 1 loop · Device: example-device" {
		t.Fatalf("away push with unexpected fields %q", body)
	}
	_, body = bbPushContent(Event{Type: "away", Data: map[string]any{"level": "quiet", "until": "Tue 15 Dec 09:00", "open": true, "loops": 3}}, "example-device")
	if body != "Away mode started (Quiet), until you're back, at most until Tue 15 Dec 09:00 · 3 loops · Device: example-device" {
		t.Fatalf("away push for another day %q", body)
	}
	_, body = bbPushContent(Event{Type: "away", Data: map[string]any{"level": "quiet", "until": "Tue 15 private 09:00", "loops": 3}}, "example-device")
	if !strings.Contains(body, "until time unknown") {
		t.Fatalf("free text in the end time %q", body)
	}
}

func TestBBPushAwayDigestCarriesOnlyCounts(t *testing.T) {
	data := map[string]any{"digest": true, "level": "quiet", "needsYou": 2, "decided": float64(5), "failed": 1, "held": 3}
	title, body := bbPushContent(Event{Type: "away", Loop: "example-secret-loop", Text: "private task", Data: data}, "example-device")
	if title != "Looptender: so far" || body != "So far (Quiet): 2 need you · 5 decided · 1 failed · 3 held · Device: example-device" {
		t.Fatalf("digest push %q %q", title, body)
	}
	named := map[string]any{"digest": true, "level": "quiet", "needsYou": 0, "decided": 0, "failed": 0, "held": 0,
		"title": "example private title", "loop": "example-secret-loop", "project": "example-secret-app", "scope": "project:example-secret-app", "id": "aw-7f3c"}
	title, body = bbPushContent(Event{Type: "away", Loop: "example-secret-loop", Text: "example private title", Data: named}, "example-device")
	if title != "Looptender: so far" || body != "So far (Quiet): 0 need you · 0 decided · 0 failed · 0 held · Device: example-device" {
		t.Fatalf("digest push with names %q %q", title, body)
	}
	for _, bad := range []map[string]any{
		{"digest": true, "level": "quiet", "needsYou": "example-secret-app", "decided": 0, "failed": 0, "held": 0},
		{"digest": true, "level": "quiet", "needsYou": 1, "decided": -1, "failed": 0, "held": 0},
		{"digest": true, "level": "quiet", "needsYou": 1, "decided": 0, "failed": 1.5, "held": 0},
		{"digest": true, "level": "quiet", "needsYou": 1, "decided": -2, "failed": 0},
		{"digest": true, "level": "quiet", "needsYou": 100000, "decided": 0, "failed": 0, "held": 100000},
	} {
		_, body = bbPushContent(Event{Type: "away", Data: bad}, "example-device")
		if body != "So far (Quiet): counts unknown · Device: example-device" && body != "So far (Quiet): counts unknown · 0 held · Device: example-device" {
			t.Fatalf("digest push with bad counts %v: %q", bad, body)
		}
	}
	_, body = bbPushContent(Event{Type: "away", Data: map[string]any{"digest": true, "level": "example private level", "needsYou": 1, "decided": 0, "failed": 0, "held": 0}}, "example-device")
	if body != "So far (level unknown): 1 need you · 0 decided · 0 failed · 0 held · Device: example-device" {
		t.Fatalf("digest push with a free-text level %q", body)
	}
	title, _ = bbPushContent(Event{Type: "away", Data: map[string]any{"digest": "true", "level": "quiet", "until": "18:40", "loops": 1}}, "example-device")
	if title != "Looptender: away" {
		t.Fatalf("a digest flag that is not a boolean made a digest: %q", title)
	}
	for _, s := range []string{body, title} {
		if strings.Contains(s, "private") || strings.Contains(s, "secret") {
			t.Fatalf("private text leaked: %q", s)
		}
	}
}

func TestBBPushAwayDigestSaysWhatItCouldNotReadAndThatItEnded(t *testing.T) {
	for _, c := range []struct {
		data        map[string]any
		title, body string
	}{
		{map[string]any{"needsYou": 0, "decided": 0, "failed": 0, "held": 1, "unread": 2}, "Looptender: so far",
			"So far (Quiet): 0 need you · 0 decided · 0 failed · 1 held · 2 loops could not be read, so more may need you"},
		{map[string]any{"held": 3}, "Looptender: so far", "So far (Quiet): counts unknown · 3 held"},
		{map[string]any{"needsYou": 1, "decided": 0, "failed": 0, "held": 2, "ended": "agent_lowered"}, "Looptender: away mode ended",
			"Away mode ended by an agent (Quiet): 1 need you · 0 decided · 0 failed · 2 held"},
		{map[string]any{"held": 2, "ended": "end_time"}, "Looptender: away mode ended", "Away mode ended at its end time (Quiet): counts unknown · 2 held"},
		{map[string]any{"held": 2, "ended": "example private end"}, "Looptender: so far", "So far (Quiet): counts unknown · 2 held"},
	} {
		c.data["digest"], c.data["level"] = true, "quiet"
		title, body := bbPushContent(Event{Type: "away", Data: c.data}, "example-device")
		if title != c.title || body != c.body+" · Device: example-device" {
			t.Errorf("%v = %q %q", c.data, title, body)
		}
	}
}
