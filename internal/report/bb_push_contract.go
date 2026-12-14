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
		if b.Len() == 0 {
			return "unspecified"
		}
		return b.String()
	}
	if e.Type == "away" {
		if digest, _ := e.Data["digest"].(bool); digest {
			return "Looptender: so far", awayDigestBody(e.Data) + " · Device: " + label(source)
		}
		return "Looptender: away", awayPushBody(e.Data) + " · Device: " + label(source)
	}
	return "Looptender: " + eventName(e.Type), "Loop: " + label(e.Loop) + " · Device: " + label(source)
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

func awayDigestBody(data map[string]any) string {
	level, ok := awayPushLevels[fmt.Sprint(data["level"])]
	if !ok {
		level = "level unknown"
	}
	var counts [4]int
	for i, key := range []string{"needsYou", "decided", "failed", "held"} {
		n, ok := awayPushCount(data[key])
		if !ok {
			return "So far (" + level + "): counts unknown"
		}
		counts[i] = n
	}
	return fmt.Sprintf("So far (%s): %d need you · %d decided · %d failed · %d held", level, counts[0], counts[1], counts[2], counts[3])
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
