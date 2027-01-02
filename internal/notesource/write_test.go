package notesource

import (
	"strings"
	"testing"
	"time"
)

func TestFactsRefusalChecksTheNoteBeforeItsBodyIsRead(t *testing.T) {
	l := Listing{Notes: []Listed{{ID: "plain"}, {ID: "image", Attachments: 1}, {ID: "shared", Shared: true}, {ID: "locked", Locked: true, Shared: true, Attachments: 2}}}
	for id, want := range map[string]Refusal{"plain": Writable, "image": RefusedAttachment, "shared": RefusedShared, "locked": RefusedLocked, "absent": RefusedGone} {
		if _, got := FactsRefusal(l, id); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
	if _, got := FactsRefusal(Listing{FolderShared: true, Notes: l.Notes}, "plain"); got != RefusedShared {
		t.Errorf("a shared folder: %q", got)
	}
}

func TestBodyRefusalAllowsOnlyWhatARewriteWasSeenToKeep(t *testing.T) {
	for name, c := range map[string]struct {
		body string
		want Refusal
	}{
		"paragraphs":           {"<div>Tidy the example site</div><div><br></div><div>Make the footer work.</div>", Writable},
		"bold and a heading":   {`<div><h1>Fictional goal</h1></div><div><b>Now</b> <span style="font-size: 24px">big</span> <i>soon</i></div>`, Writable},
		"no tags at all":       {"A fictional goal, 1 < 2", Writable},
		"a bullet list":        {"<div>Goal</div><ul><li>one</li></ul>", RefusedList},
		"a numbered list":      {"<OL><LI>one</LI></OL>", RefusedList},
		"a checklist":          {`<ul class="checklist"><li>one</li></ul>`, RefusedList},
		"a link":               {`<div>See <a href="https://example.com">this</a></div>`, RefusedLink},
		"a table":              {"<div><table><tbody><tr><td>x</td></tr></tbody></table></div>", RefusedTable},
		"an image":             {`<div><img src="data:example"></div>`, RefusedAttachment},
		"an object":            {"<div><object></object></div>", RefusedAttachment},
		"an unknown tag":       {"<div><blockquote>x</blockquote></div>", RefusedFormatting},
		"a comment":            {"<div>x</div><!-- y -->", RefusedFormatting},
		"unknown, then a link": {`<pre>x</pre><a href="https://example.com">y</a>`, RefusedLink},
		"a spaced tag":         {"< table><tr></tr></table>", RefusedTable},
		"too long":             {"<div>" + strings.Repeat("x", MaxBodyBytes) + "</div>", RefusedFormatting},
	} {
		if got := BodyRefusal(c.body); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestWithLineAddsOnlyAtTheEndAndEscapesTheLine(t *testing.T) {
	body := "<div>Fictional goal</div>"
	once := WithLine(body, "Looptender, 2 Jan 09:00: working on <this> & that.", true)
	if once != body+"<div><br></div><div>Looptender, 2 Jan 09:00: working on &lt;this&gt; &amp; that.</div>" {
		t.Fatalf("%q", once)
	}
	twice := WithLine(once, "Looptender, 2 Jan 10:00: paused.", false)
	if !strings.HasPrefix(twice, once) || twice != once+"<div>Looptender, 2 Jan 10:00: paused.</div>" {
		t.Fatalf("%q", twice)
	}
	if BodyRefusal(twice) != Writable {
		t.Fatalf("looptender's own lines make the note unwritable")
	}
}

func TestOwnNoteSaysWhyInItsFirstLine(t *testing.T) {
	for _, r := range []Refusal{RefusedAttachment, RefusedList, RefusedLink, RefusedTable, RefusedLocked, RefusedShared, RefusedFormatting} {
		first, ok := OwnFirstLine(r)
		if !ok || !strings.HasPrefix(first, "Looptender: your goal note ") || !strings.HasSuffix(first, "so these lines are kept here and your note is left as it is.") {
			t.Errorf("%s: %q", r, first)
		}
		body := OwnNoteBody(first, "Looptender, 2 Jan 09:00: working on this.")
		if !strings.HasPrefix(body, "<div>Looptender: ") || BodyRefusal(body) != Writable {
			t.Errorf("%s: %q", r, body)
		}
	}
	for _, r := range []Refusal{Writable, RefusedGone} {
		if _, ok := OwnFirstLine(r); ok {
			t.Errorf("%q has a first line", r)
		}
	}
}

func TestStateLineComesFromAFixedListOfControlStates(t *testing.T) {
	at := time.Date(2027, 1, 2, 9, 5, 0, 0, time.UTC)
	for control, want := range map[string]string{
		"enabled":        "Looptender, 2 Jan 09:05: working on this.",
		"awaiting user":  "Looptender, 2 Jan 09:05: waiting for you; the loop is held for a person.",
		"paused":         "Looptender, 2 Jan 09:05: paused.",
		"stop requested": "Looptender, 2 Jan 09:05: stopping.",
		"completed":      "Looptender, 2 Jan 09:05: the agent marked this done. Looptender has not checked the work.",
		"superseded":     "Looptender, 2 Jan 09:05: another loop has taken this over.",
	} {
		if got, ok := StateLine(control, at); !ok || got != want {
			t.Errorf("%s: %q", control, got)
		}
	}
	for _, control := range []string{"", "disabled", "a fictional state"} {
		if _, ok := StateLine(control, at); ok {
			t.Errorf("%q has a line", control)
		}
	}
}

func TestLocalStampIsTheFormNotesAnswersIn(t *testing.T) {
	zone := time.FixedZone("example", 2*60*60)
	l, err := ParseListing("folder\tfalse\nnote\ta\t2027-01-02T11:00:07\t0\tfalse\tfalse\n", zone)
	if err != nil || LocalStamp(l.Notes[0].Modified, zone) != "2027-01-02T11:00:07" {
		t.Fatalf("%+v %v", l, err)
	}
}
