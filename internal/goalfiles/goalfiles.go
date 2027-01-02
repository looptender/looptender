package goalfiles

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/looptender/looptender/internal/goalinbox"
)

const (
	Source        = "files"
	BlockBegin    = "— Looptender —"
	BlockEnd      = "— end —"
	MaxFileBytes  = 4 * goalinbox.MaxGoalBytes
	MaxLabelChars = 40
	EmptyLabel    = "goal"
	projectPrefix = "project:"
	blockTime     = "2006-01-02 15:04"
	changeMark    = "+"
)

func Counts(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "~") {
		return false
	}
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".progress.md") {
		return false
	}
	return strings.HasSuffix(lower, ".txt") || strings.HasSuffix(lower, ".md")
}

func RichText(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "~") {
		return false
	}
	lower := strings.ToLower(name)
	for _, end := range []string{".rtf", ".rtfd", ".doc", ".docx", ".odt", ".pages"} {
		if strings.HasSuffix(lower, end) {
			return true
		}
	}
	return false
}

func ProgressName(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	return name + ".progress.md"
}

func firstLine(text string) (start, end int, found bool) {
	for start < len(text) {
		end = start + strings.IndexByte(text[start:], '\n')
		if end < start {
			end = len(text)
		}
		if strings.TrimSpace(cleanLine(text[start:end])) != "" {
			return start, end, true
		}
		if end == len(text) {
			break
		}
		start = end + 1
	}
	return 0, 0, false
}

func cleanLine(line string) string {
	clean, _ := goalinbox.Clean(line)
	return strings.ReplaceAll(clean, "\n", " ")
}

func ProjectLine(text string) (name, rest string, found bool) {
	start, end, ok := firstLine(text)
	if !ok {
		return "", text, false
	}
	line := strings.TrimSpace(cleanLine(text[start:end]))
	if len(line) < len(projectPrefix) || !strings.EqualFold(line[:len(projectPrefix)], projectPrefix) {
		return "", text, false
	}
	if end < len(text) {
		end++
	}
	return strings.TrimSpace(line[len(projectPrefix):]), text[:start] + text[end:], true
}

var reservedLabels = map[string]bool{"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true, "com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true, "lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true}

func Label(text string) string {
	start, end, ok := firstLine(text)
	if !ok {
		return EmptyLabel
	}
	var b strings.Builder
	n, hyphen := 0, false
	for _, r := range strings.ToLower(cleanLine(text[start:end])) {
		if n == MaxLabelChars {
			break
		}
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if hyphen && n > 0 {
				b.WriteByte('-')
				n++
				if n == MaxLabelChars {
					break
				}
			}
			hyphen = false
			b.WriteRune(r)
			n++
		default:
			hyphen = true
		}
	}
	label := strings.Trim(b.String(), "-")
	switch {
	case label == "":
		return EmptyLabel
	case reservedLabels[label]:
		return EmptyLabel + "-" + label
	}
	return label
}

const (
	FirstWordsMax  = 8
	FirstCharsMax  = 60
	firstWordsMore = "…"
)

func FirstWords(text string) string {
	start, end, ok := firstLine(text)
	if !ok {
		return ""
	}
	words := strings.Fields(cleanLine(text[start:end]))
	more := len(words) > FirstWordsMax
	if more {
		words = words[:FirstWordsMax]
	}
	out := []rune(strings.Join(words, " "))
	if len(out) > FirstCharsMax {
		out, more = out[:FirstCharsMax], true
	}
	if more {
		return strings.TrimSpace(string(out)) + firstWordsMore
	}
	return string(out)
}

type Started struct {
	At            time.Time
	Device        string
	ProjectDir    string
	StatusCommand string
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(cleanLine(s)), " ")
}

func Block(s Started) string {
	var b strings.Builder
	b.WriteString(BlockBegin + "\n")
	b.WriteString("Started " + s.At.Format(blockTime))
	if device := oneLine(s.Device); device != "" {
		b.WriteString(" on " + device)
	}
	b.WriteString(".\n")
	if dir := oneLine(s.ProjectDir); dir != "" {
		b.WriteString("Working in " + dir + "\n")
	}
	if command := oneLine(s.StatusCommand); command != "" {
		b.WriteString("To see progress, run: " + command + "\n")
	}
	b.WriteString(BlockEnd + "\n")
	return b.String()
}

func Separator(content []byte) string {
	switch {
	case len(content) == 0 || bytes.HasSuffix(content, []byte("\n\n")):
		return ""
	case bytes.HasSuffix(content, []byte("\n")):
		return "\n"
	}
	return "\n\n"
}

func Digest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

type Mark struct {
	BeforeBytes  int
	BeforeDigest string
	Block        string
	PutBack      int
	Beside       bool
}

func MarkOf(before []byte, block string, putBack int) Mark {
	return Mark{BeforeBytes: len(before), BeforeDigest: Digest(before), Block: block, PutBack: putBack}
}

type State string

const (
	Fresh        State = "fresh"
	Foreign      State = "holds_a_block_not_in_the_record"
	Intact       State = "intact"
	Gone         State = "block_gone"
	GoneAgain    State = "block_gone_again"
	ChangedAbove State = "changed_above_the_block"
)

type Reading struct {
	State State
	Text  string
}

func hasBlockLine(content []byte) bool {
	for _, line := range strings.Split(string(content), "\n") {
		if strings.TrimSpace(cleanLine(line)) == BlockBegin {
			return true
		}
	}
	return false
}

func Read(content []byte, m Mark) Reading {
	if m.Block == "" && !m.Beside {
		if hasBlockLine(content) {
			return Reading{State: Foreign}
		}
		return Reading{State: Fresh, Text: string(content)}
	}
	if m.BeforeBytes < 0 || len(content) < m.BeforeBytes || Digest(content[:m.BeforeBytes]) != m.BeforeDigest {
		return Reading{State: ChangedAbove}
	}
	rest := content[m.BeforeBytes:]
	if m.Beside {
		return Reading{State: Intact, Text: string(rest)}
	}
	at := bytes.Index(rest, []byte(m.Block))
	switch {
	case at >= 0:
		return Reading{State: Intact, Text: string(rest[:at]) + string(rest[at+len(m.Block):])}
	case m.PutBack > 0:
		return Reading{State: GoneAgain}
	}
	return Reading{State: Gone, Text: string(rest)}
}

func Key(id string, round int) string {
	if round <= 0 {
		return id
	}
	return id + changeMark + strconv.Itoa(round)
}

func SplitKey(identity string) (id string, round int, ok bool) {
	id, tail, change := strings.Cut(identity, changeMark)
	if id == "" {
		return "", 0, false
	}
	if !change {
		return id, 0, true
	}
	round, err := strconv.Atoi(tail)
	if err != nil || round <= 0 || Key(id, round) != identity {
		return "", 0, false
	}
	return id, round, true
}
