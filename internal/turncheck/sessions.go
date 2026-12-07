package turncheck

import (
	"bufio"
	"encoding/json"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const maxTranscriptLineBytes = 64 << 20

type RecordedTurn struct {
	SessionID string
	Cwd       string
	Start     time.Time
	End       time.Time
	Person    string
	Assistant string
	Writes    []string
	Commands  []string
}

type recordedEntry struct {
	transcriptEntry
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
}

type toolUseBlock struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Input struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		Path         string `json:"path"`
		Command      string `json:"command"`
	} `json:"input"`
}

func ClaudeCodeTurns(r io.Reader) ([]RecordedTurn, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), maxTranscriptLineBytes)
	var turns []RecordedTurn
	var cur *RecordedTurn
	var session, cwd string
	for sc.Scan() {
		var e recordedEntry
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.IsSidechain {
			continue
		}
		if e.SessionID != "" {
			session = e.SessionID
		}
		if e.Cwd != "" {
			cwd = e.Cwd
		}
		ts, _ := time.Parse(time.RFC3339Nano, e.Timestamp)
		switch e.Type {
		case "user":
			if e.IsMeta || e.IsCompactSummary || !isJSONString(e.Message.Content) || ts.IsZero() {
				if cur != nil && !ts.IsZero() {
					cur.End = ts
				}
				continue
			}
			var person string
			_ = json.Unmarshal(e.Message.Content, &person)
			turns = append(turns, RecordedTurn{SessionID: session, Cwd: cwd, Start: ts, End: ts, Person: person})
			cur = &turns[len(turns)-1]
		case "assistant":
			if cur == nil {
				continue
			}
			if !ts.IsZero() {
				cur.End = ts
			}
			if text := assistantText(e.Message.Content); text != "" {
				if cur.Assistant != "" {
					cur.Assistant += "\n\n"
				}
				cur.Assistant += text
			}
			writes, commands := toolWrites(e.Message.Content)
			cur.Writes = append(cur.Writes, writes...)
			cur.Commands = append(cur.Commands, commands...)
		}
	}
	return turns, sc.Err()
}

var writingCommandRE = regexp.MustCompile(`>|\btee\b|\bsed -i|\b(?:mv|cp|rm|touch|mkdir|install|python3?|perl|ruby|node)\b|\blooptender cortex records\b|\bgit (?:commit|checkout|restore|mv|rm)\b`)

func toolWrites(raw json.RawMessage) (writes, commands []string) {
	if isJSONString(raw) {
		return nil, nil
	}
	var blocks []toolUseBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return nil, nil
	}
	for _, b := range blocks {
		if b.Type != "tool_use" {
			continue
		}
		switch b.Name {
		case "Write", "Edit", "MultiEdit", "NotebookEdit":
			for _, p := range []string{b.Input.FilePath, b.Input.NotebookPath, b.Input.Path} {
				if p != "" {
					writes = append(writes, p)
				}
			}
		case "Bash":
			if writingCommandRE.MatchString(b.Input.Command) {
				commands = append(commands, b.Input.Command)
			}
		}
	}
	return writes, commands
}

func (t RecordedTurn) TouchedAny(paths []string) bool {
	for _, p := range paths {
		if p == "" {
			continue
		}
		for _, w := range t.Writes {
			if pathWithinOrSame(p, w) {
				return true
			}
		}
		for _, c := range t.Commands {
			if strings.Contains(c, p) {
				return true
			}
		}
	}
	return false
}

func pathWithinOrSame(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
