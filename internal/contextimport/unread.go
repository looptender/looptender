package contextimport

import (
	"fmt"
	"strings"

	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
)

const (
	UnreadScanIncomplete = "memory_scan_incomplete"
	UnreadByteLimit      = "byte_limit"
	UnreadFileLimit      = "file_limit"
)

type MemoryRead struct {
	Failed    bool
	Unread    int
	OverBytes int
	OverFiles int
	TooLarge  int
}

type MemoryUnread struct {
	Code          string `json:"code"`
	Files         int    `json:"files,omitempty"`
	AcceptRefused bool   `json:"acceptRefused"`
	Text          string `json:"text"`
}

func (m MemoryRead) Complete() bool {
	return !m.Failed && m.Unread == 0
}

func (m MemoryRead) Describe() []MemoryUnread {
	var out []MemoryUnread
	add := func(code string, files int, refused bool, text string) {
		out = append(out, MemoryUnread{Code: code, Files: files, AcceptRefused: refused, Text: fmt.Sprintf("Comparison incomplete (%s): %s", code, text)})
	}
	const effect = "Overlaps, duplicates and conflicts there are not found, and a reference to a record there counts as unknown. Nothing can be accepted until all of project memory can be read; rejecting still works."
	switch {
	case m.Failed:
		add(UnreadScanIncomplete, 0, true, "the project memory folder could not be read. "+effect)
	case m.Unread > 0:
		add(UnreadScanIncomplete, m.Unread, true, plural(m.Unread, "memory file or folder", "memory files or folders")+" could not be read. "+effect)
	}
	if n := m.OverBytes + m.TooLarge; n > 0 {
		text := plural(n, "memory file", "memory files") + " not searched for overlaps, larger than search reads."
		if m.TooLarge > 0 {
			text += fmt.Sprintf(" Records in %s over %d MiB are not read by any cortex command, so they are not compared either.", plural(m.TooLarge, "file", "files"), cortexrecords.MaxFileBytes>>20)
		}
		add(UnreadByteLimit, n, false, text)
	}
	if m.OverFiles > 0 {
		add(UnreadFileLimit, m.OverFiles, false, fmt.Sprintf("%s past the first %d not searched for overlaps.", plural(m.OverFiles, "memory file", "memory files"), cortexrecall.MaxFiles))
	}
	return out
}

func (c CheckResult) AcceptRefused() bool {
	for _, u := range c.Unread {
		if u.AcceptRefused {
			return true
		}
	}
	return false
}

func (c CheckResult) UnreadText() string {
	lines := make([]string, 0, len(c.Unread))
	for _, u := range c.Unread {
		lines = append(lines, u.Text)
	}
	return strings.Join(lines, "\n")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
