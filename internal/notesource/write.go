package notesource

import (
	"html"
	"regexp"
	"strings"
	"time"
)

const (
	MaxBodyBytes = 256 << 10
	MaxWrites    = 100
)

type Refusal string

const (
	Writable          Refusal = ""
	RefusedAttachment Refusal = "attachment"
	RefusedList       Refusal = "list"
	RefusedLink       Refusal = "link"
	RefusedTable      Refusal = "table"
	RefusedLocked     Refusal = "locked"
	RefusedShared     Refusal = "shared"
	RefusedFormatting Refusal = "formatting"
	RefusedGone       Refusal = "gone"
)

var tagName = regexp.MustCompile(`<\s*/?\s*([A-Za-z][A-Za-z0-9]*)`)

var tagRefusals = map[string]Refusal{
	"div": Writable, "br": Writable, "b": Writable, "i": Writable, "u": Writable, "strong": Writable, "em": Writable,
	"span": Writable, "font": Writable, "h1": Writable, "h2": Writable, "h3": Writable,
	"ul": RefusedList, "ol": RefusedList, "li": RefusedList, "dl": RefusedList, "dt": RefusedList, "dd": RefusedList,
	"a":     RefusedLink,
	"table": RefusedTable, "tbody": RefusedTable, "thead": RefusedTable, "tr": RefusedTable, "td": RefusedTable, "th": RefusedTable,
	"img": RefusedAttachment, "object": RefusedAttachment,
}

func FactsRefusal(l Listing, id string) (Listed, Refusal) {
	if l.FolderShared {
		return Listed{}, RefusedShared
	}
	for _, n := range l.Notes {
		if n.ID != id {
			continue
		}
		switch {
		case n.Locked:
			return n, RefusedLocked
		case n.Shared:
			return n, RefusedShared
		case n.Attachments > 0:
			return n, RefusedAttachment
		}
		return n, Writable
	}
	return Listed{}, RefusedGone
}

func BodyRefusal(body string) Refusal {
	if len(body) > MaxBodyBytes || strings.Contains(body, "<!") || strings.Contains(body, "<?") {
		return RefusedFormatting
	}
	worst := Writable
	for _, m := range tagName.FindAllStringSubmatch(body, -1) {
		r, known := tagRefusals[strings.ToLower(m[1])]
		switch {
		case !known:
			if worst == Writable {
				worst = RefusedFormatting
			}
		case r != Writable && (worst == Writable || worst == RefusedFormatting):
			worst = r
		}
	}
	return worst
}

func WithLine(body, line string, first bool) string {
	var b strings.Builder
	b.WriteString(body)
	if first {
		b.WriteString("<div><br></div>")
	}
	b.WriteString("<div>")
	b.WriteString(html.EscapeString(line))
	b.WriteString("</div>")
	return b.String()
}

func OwnNoteBody(first, line string) string {
	return "<div>" + html.EscapeString(first) + "</div>" + WithLine("", line, true)
}

var ownFirstLines = map[Refusal]string{
	RefusedAttachment: "Looptender: your goal note has an attached item, so these lines are kept here and your note is left as it is.",
	RefusedList:       "Looptender: your goal note has a list or a checklist, so these lines are kept here and your note is left as it is.",
	RefusedLink:       "Looptender: your goal note has a link, so these lines are kept here and your note is left as it is.",
	RefusedTable:      "Looptender: your goal note has a table, so these lines are kept here and your note is left as it is.",
	RefusedLocked:     "Looptender: your goal note is locked, so these lines are kept here and your note is left as it is.",
	RefusedShared:     "Looptender: your goal note is shared, so these lines are kept here and your note is left as it is.",
	RefusedFormatting: "Looptender: your goal note has formatting a program cannot write back safely, so these lines are kept here and your note is left as it is.",
}

func OwnFirstLine(r Refusal) (string, bool) {
	line, ok := ownFirstLines[r]
	return line, ok
}

var stateLines = map[string]string{
	"enabled":        "working on this.",
	"awaiting user":  "waiting for you; the loop is held for a person.",
	"paused":         "paused.",
	"stop requested": "stopping.",
	"completed":      "the agent marked this done. Looptender has not checked the work.",
	"superseded":     "another loop has taken this over.",
}

func StateLine(control string, at time.Time) (string, bool) {
	words, ok := stateLines[control]
	if !ok {
		return "", false
	}
	return "Looptender, " + at.Format("2 Jan 15:04") + ": " + words, true
}

func LocalStamp(t time.Time, loc *time.Location) string {
	return t.In(loc).Format(stampLayout)
}
