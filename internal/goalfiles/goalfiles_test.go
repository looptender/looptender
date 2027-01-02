package goalfiles

import (
	"strings"
	"testing"
	"time"
)

func TestWhichFileNamesCount(t *testing.T) {
	for name, want := range map[string]bool{
		"plan.txt":                  true,
		"plan.md":                   true,
		"Plan.TXT":                  true,
		"plan (conflicted copy).md": true,
		"plan.progress.md":          false,
		"Plan.Progress.MD":          false,
		".plan.txt":                 false,
		"~plan.txt":                 false,
		"plan.rtf":                  false,
		"plan.txt.icloud":           false,
		"plan.txt.part":             false,
		"plan":                      false,
		".txt":                      false,
		"":                          false,
	} {
		if got := Counts(name); got != want {
			t.Errorf("Counts(%q) = %v, want %v", name, got, want)
		}
	}
	for name, want := range map[string]bool{"plan.rtf": true, "Plan.RTFD": true, "plan.docx": true, "plan.pages": true, ".plan.rtf": false, "plan.txt": false, "plan.rtf.txt": false, "": false} {
		if got := RichText(name); got != want {
			t.Errorf("RichText(%q) = %v, want %v", name, got, want)
		}
	}
	if got := ProgressName("plan.txt"); got != "plan.progress.md" {
		t.Errorf("ProgressName: %q", got)
	}
}

func TestAFirstLineNamesAProjectAndIsNotPartOfTheGoal(t *testing.T) {
	for _, c := range []struct {
		name, text, project, rest string
		found                     bool
	}{
		{"named", "Project: example-app\nAdd a page.\nbuild it\n", "example-app", "Add a page.\nbuild it\n", true},
		{"any case and spaces", "\n  project:   example-app  \nAdd a page.\n", "example-app", "\nAdd a page.\n", true},
		{"hidden characters in the line", "Pro\u200bject: example-app\nAdd a page.\n", "example-app", "Add a page.\n", true},
		{"no name", "Project:\nAdd a page.\n", "", "Add a page.\n", true},
		{"only line", "Project: example-app", "example-app", "", true},
		{"not first", "Add a page.\nProject: example-app\n", "", "Add a page.\nProject: example-app\n", false},
		{"other words first", "The Project: example-app\n", "", "The Project: example-app\n", false},
		{"empty", "\n\n", "", "\n\n", false},
	} {
		project, rest, found := ProjectLine(c.text)
		if project != c.project || rest != c.rest || found != c.found {
			t.Errorf("%s: got %q %q %v", c.name, project, rest, found)
		}
	}
}

func TestALabelIsCutToLettersDigitsAndHyphens(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{"plain", "Add a greeting page.\nIt greets.\n", "add-a-greeting-page"},
		{"path characters", "../../etc/example: a \\ page", "etc-example-a-page"},
		{"leading blank lines", "\n\n  Greeting Page 2  \n", "greeting-page-2"},
		{"nothing left", "...\nmore\n", "goal"},
		{"empty", "", "goal"},
		{"a reserved name", "CON", "goal-con"},
		{"hidden characters", "Gree\u200bting\x1b[31m page", "greeting-31m-page"},
		{"long", strings.Repeat("abcdefghi ", 10), "abcdefghi-abcdefghi-abcdefghi-abcdefghi"},
	} {
		got := Label(c.text)
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
		if len([]rune(got)) > MaxLabelChars || strings.ContainsAny(got, "/\\. ") || strings.HasPrefix(got, "-") || strings.HasSuffix(got, "-") {
			t.Errorf("%s: %q is not a plain label", c.name, got)
		}
	}
}

var fictionalStart = Started{At: time.Date(2027, 1, 2, 14, 2, 0, 0, time.UTC), Device: "example-device", ProjectDir: "/fictional/example-app",
	StatusCommand: "looptender status -c \"$HOME/fictional/looptender.yaml\""}

const fictionalBlock = "— Looptender —\nStarted 2027-01-02 14:02 on example-device.\nWorking in /fictional/example-app\nTo see progress, run: looptender status -c \"$HOME/fictional/looptender.yaml\"\n— end —\n"

func TestABlockIsFixedLinesFromStructuredFacts(t *testing.T) {
	if got := Block(fictionalStart); got != fictionalBlock {
		t.Fatalf("got\n%s\nwant\n%s", got, fictionalBlock)
	}
	odd := fictionalStart
	odd.Device, odd.ProjectDir = "example\ndevice\x1b[2J", "/fictional/two\nlines"
	got := Block(odd)
	if strings.Count(got, "\n") != 5 || strings.ContainsRune(got, 0x1b) || !strings.Contains(got, "on example device[2J.") || !strings.Contains(got, "Working in /fictional/two lines\n") {
		t.Fatalf("a fact with a line end or a control character changed the block's shape:\n%q", got)
	}
	bare := Block(Started{At: fictionalStart.At})
	if bare != "— Looptender —\nStarted 2027-01-02 14:02.\n— end —\n" {
		t.Fatalf("a block without the optional facts: %q", bare)
	}
}

func TestTheSeparatorLeavesOneEmptyLineBeforeABlock(t *testing.T) {
	for content, want := range map[string]string{"": "", "goal\n\n": "", "goal\n": "\n", "goal": "\n\n"} {
		if got := Separator([]byte(content)); got != want {
			t.Errorf("Separator(%q) = %q, want %q", content, got, want)
		}
	}
}

func TestWhatIsThePersonsTextIsReadFromTheRecordOfTheBlock(t *testing.T) {
	goal := "Add a fictional page.\nbuild it\n"
	whole := goal + "\n" + fictionalBlock
	mark := MarkOf([]byte(goal), fictionalBlock, 0)
	again := MarkOf([]byte(goal), fictionalBlock, 1)
	for _, c := range []struct {
		name    string
		content string
		mark    Mark
		state   State
		text    string
	}{
		{"nothing appended yet", goal, Mark{}, Fresh, goal},
		{"a block Looptender has no record of", whole, Mark{}, Foreign, ""},
		{"a block line with spaces around it and no record", goal + "  " + BlockBegin + "  \n", Mark{}, Foreign, ""},
		{"the block as appended", whole, mark, Intact, "\n"},
		{"text after the block", whole + "\nMake it blue.\nbuild it\n", mark, Intact, "\n\nMake it blue.\nbuild it\n"},
		{"text between the recorded text and the block", goal + "Typed before it showed.\n\n" + fictionalBlock + "And after.\n", mark, Intact, "Typed before it showed.\n\nAnd after.\n"},
		{"a copy of the block typed after the block", whole + fictionalBlock, mark, Intact, "\n" + fictionalBlock},
		{"the block saved over", goal, mark, Gone, ""},
		{"the block saved over with new text", goal + "Make it blue.\nbuild it\n", mark, Gone, "Make it blue.\nbuild it\n"},
		{"only the block's first line left", goal + BlockBegin + "\n", mark, Gone, BlockBegin + "\n"},
		{"the block saved over after it was put back", goal, again, GoneAgain, ""},
		{"the block put back after other text", goal + "Make it blue.\n\n" + fictionalBlock, again, Intact, "Make it blue.\n\n"},
		{"the text before the block edited", "Add a fictional site.\nbuild it\n\n" + fictionalBlock, mark, ChangedAbove, ""},
		{"the text before the block cut short", "Add a", mark, ChangedAbove, ""},
		{"a ready phrase typed above the block", "build it\n" + whole, mark, ChangedAbove, ""},
	} {
		got := Read([]byte(c.content), c.mark)
		if got.State != c.state || got.Text != c.text {
			t.Errorf("%s: got %s %q, want %s %q", c.name, got.State, got.Text, c.state, c.text)
		}
		if c.mark.Block != "" && strings.Contains(got.Text, BlockBegin) && c.state == Intact && !strings.Contains(c.name, "copy") {
			t.Errorf("%s: Looptender's own block is in the person's text: %q", c.name, got.Text)
		}
	}
}

func TestWithProgressBesideThePersonsNextTextFollowsTheRecordedContent(t *testing.T) {
	goal := "Add a fictional page.\nbuild it\n"
	mark := Mark{BeforeBytes: len(goal), BeforeDigest: Digest([]byte(goal)), Beside: true}
	for _, c := range []struct {
		name, content string
		state         State
		text          string
	}{
		{"as it was at the start", goal, Intact, ""},
		{"text added after it", goal + "\nMake it blue.\nbuild it\n", Intact, "\nMake it blue.\nbuild it\n"},
		{"a line that looks like a block added after it", goal + BlockBegin + "\n", Intact, BlockBegin + "\n"},
		{"the recorded text edited", "Add a fictional site.\nbuild it\nMake it blue.\nbuild it\n", ChangedAbove, ""},
		{"the recorded text cut short", "Add a", ChangedAbove, ""},
	} {
		if got := Read([]byte(c.content), mark); got.State != c.state || got.Text != c.text {
			t.Errorf("%s: got %s %q", c.name, got.State, got.Text)
		}
	}
}

func TestTheFirstWordsOfATextNameIt(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"Add a greeting page.\nIt greets.\n", "Add a greeting page."},
		{"\n\n  Make   it blue \n", "Make it blue"},
		{"one two three four five six seven eight nine ten", "one two three four five six seven eight…"},
		{strings.Repeat("x", 80), strings.Repeat("x", 60) + "…"},
		{"Add\x1b[2J a\u200b page", "Add[2J a page"},
		{"", ""},
	} {
		if got := FirstWords(c.text); got != c.want {
			t.Errorf("FirstWords(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}

func TestAChangeHasItsOwnKeyUnderTheSameFile(t *testing.T) {
	if Key("ab12", 0) != "ab12" || Key("ab12", 2) != "ab12+2" {
		t.Fatalf("keys: %q %q", Key("ab12", 0), Key("ab12", 2))
	}
	for identity, want := range map[string]struct {
		id    string
		round int
		ok    bool
	}{
		"ab12":     {"ab12", 0, true},
		"ab12+1":   {"ab12", 1, true},
		"ab12+0":   {"", 0, false},
		"ab12+01":  {"", 0, false},
		"ab12+x":   {"", 0, false},
		"ab12+1+2": {"", 0, false},
		"+1":       {"", 0, false},
		"":         {"", 0, false},
	} {
		id, round, ok := SplitKey(identity)
		if id != want.id || round != want.round || ok != want.ok {
			t.Errorf("SplitKey(%q) = %q %d %v", identity, id, round, ok)
		}
	}
}
