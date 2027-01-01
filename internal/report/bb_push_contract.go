package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
)

const maxBBPushReply = 4096

func bbPushContent(e Event, source string) (title, body string) {
	label := func(s string) string {
		var b strings.Builder
		units := 0
		for _, r := range s {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				continue
			}
			n := 1
			if r > 0xffff {
				n = 2
			}
			if units+n > 80 {
				break
			}
			b.WriteRune(r)
			units += n
		}
		return b.String()
	}
	device := ""
	if name := label(source); name != "" {
		device = " · Device: " + name
	}
	if e.Type == "away" {
		if digest, _ := e.Data["digest"].(bool); digest {
			title := "Looptender: so far"
			if _, ended := awayDigestEnded(e.Data); ended {
				title = "Looptender: away mode ended"
			}
			return title, awayDigestBody(e.Data) + device
		}
		return "Looptender: away", AwayText(e.Data) + device
	}
	return "Looptender: " + eventName(e.Type), "Loop: " + labelOr(label(e.Loop), "unspecified") + device
}

var awayPushLevels = map[string]string{"quiet": "Quiet", "routine": "Routine", "extended": "Extended", "unleashed": "Unleashed"}

var awayPushTime = regexp.MustCompile(`^(?:(?:Mon|Tue|Wed|Thu|Fri|Sat|Sun) [1-3]?[0-9] (?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) )?[0-2][0-9]:[0-5][0-9]$`)

func awayPushBody(data map[string]any) string {
	level, ok := awayPushLevels[fmt.Sprint(data["level"])]
	if !ok {
		level = "level unknown"
	}
	until, _ := data["until"].(string)
	if !awayPushTime.MatchString(until) {
		until = "time unknown"
	}
	verb := "started"
	if changed, _ := data["changed"].(bool); changed {
		verb = "changed"
	}
	end := "until " + until
	if open, _ := data["open"].(bool); open {
		end = "until you're back, at most until " + until
	}
	loops, ok := awayPushCount(data["loops"])
	if !ok {
		loops = 0
	}
	noun := "loops"
	if loops == 1 {
		noun = "loop"
	}
	return fmt.Sprintf("Away mode %s (%s), %s · %d %s", verb, level, end, loops, noun)
}

func awayPushCount(v any) (int, bool) {
	n := -1
	switch x := v.(type) {
	case int:
		n = x
	case float64:
		if x == float64(int(x)) {
			n = int(x)
		}
	}
	if n < 0 || n > 9999 {
		return 0, false
	}
	return n, true
}

var awayPushEnds = map[string]string{"end_time": " at its end time", "ceiling": " at its time limit", "agent_lowered": " by an agent", "stop": "", "unreadable": "", "person": ""}

var awayPushNeeds = map[string]string{
	"refused":        "a loop is held after a refusal or an account restriction",
	"spend":          "a loop is held over metered spend",
	"send_limit":     "a loop reached its send limit",
	"config_changed": "a loop is held because its configuration changed or its record cannot be read",
	"complete":       "a loop finished",
	"all_held":       "every loop in scope is held",
	"urgent":         "a loop has an urgent question",
}

func AwayText(data map[string]any) string {
	if digest, _ := data["digest"].(bool); digest {
		return awayDigestBody(data)
	}
	if code, ok := data["needs"].(string); ok {
		level, known := awayPushLevels[fmt.Sprint(data["level"])]
		if !known {
			level = "level unknown"
		}
		what, known := awayPushNeeds[code]
		if !known {
			what = "a loop needs you"
		}
		line := "Away mode (" + level + "): " + what
		if n, ok := awayPushCount(data["waiting"]); ok && code == "urgent" && n > 0 {
			line += fmt.Sprintf(" · %d waiting", n)
		}
		return line
	}
	return awayPushBody(data)
}

func awayDigestEnded(data map[string]any) (string, bool) {
	by, _ := data["ended"].(string)
	how, ok := awayPushEnds[by]
	return how, ok
}

func awayDigestBody(data map[string]any) string {
	level, ok := awayPushLevels[fmt.Sprint(data["level"])]
	if !ok {
		level = "level unknown"
	}
	head := "So far (" + level + "): "
	if how, ended := awayDigestEnded(data); ended {
		head = "Away mode ended" + how + " (" + level + "): "
	}
	held := ""
	if n, ok := awayPushCount(data["held"]); ok {
		held = fmt.Sprintf(" · %d held", n)
	}
	var counts [3]int
	for i, key := range []string{"needsYou", "decided", "failed"} {
		n, ok := awayPushCount(data[key])
		if !ok {
			return head + "counts unknown" + held
		}
		counts[i] = n
	}
	body := fmt.Sprintf("%s%d need you · %d decided · %d failed%s", head, counts[0], counts[1], counts[2], held)
	if n, ok := awayPushCount(data["unread"]); ok && n > 0 {
		noun := "loops"
		if n == 1 {
			noun = "loop"
		}
		body += fmt.Sprintf(" · %d %s could not be read, so more may need you", n, noun)
	}
	notes, ok := awayPushCount(data["notes"])
	loops, known := awayPushCount(data["noteLoops"])
	if ok && known && notes > 0 && loops > 0 {
		body += fmt.Sprintf(" · %d urgent %s from %d %s", notes, plural(notes, "note"), loops, plural(loops, "loop"))
	}
	return body
}

func validBBPushReply(body []byte) bool {
	if len(body) > maxBBPushReply {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(body))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return false
	}
	seenOK, seenChannels := false, false
	for d.More() {
		token, err = d.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return false
		}
		switch key {
		case "ok":
			if seenOK {
				return false
			}
			seenOK = true
			var value *bool
			if d.Decode(&value) != nil || value == nil || !*value {
				return false
			}
		case "channels":
			if seenChannels {
				return false
			}
			seenChannels = true
			var channels []string
			if d.Decode(&channels) != nil || len(channels) < 1 || len(channels) > 3 {
				return false
			}
			seen := map[string]bool{}
			for _, channel := range channels {
				if (channel != "web" && channel != "desktop" && channel != "mobile") || seen[channel] {
					return false
				}
				seen[channel] = true
			}
		default:
			return false
		}
	}
	token, err = d.Token()
	return err == nil && token == json.Delim('}') && seenOK && seenChannels && d.Decode(new(any)) == io.EOF
}

func plural(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}
