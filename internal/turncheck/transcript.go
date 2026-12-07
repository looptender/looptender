package turncheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"
)

const (
	DefaultMaxScanBytes = 256 << 20
	readChunkBytes      = 256 << 10
)

var (
	ErrTurnStartNotFound = errors.New("turn start not found")
	ErrScanLimit         = errors.New("turn is longer than the scan limit")

	assistantMarker = []byte(`"assistant"`)
	userMarker      = []byte(`"user"`)
	toolResultMark  = []byte(`"tool_result"`)
	textMarker      = []byte(`"text"`)
	toolUseMarker   = []byte(`"tool_use"`)
)

type Turn struct {
	Start  time.Time
	Text   string
	Person string
}

type transcriptEntry struct {
	Type             string `json:"type"`
	IsMeta           bool   `json:"isMeta"`
	IsSidechain      bool   `json:"isSidechain"`
	IsCompactSummary bool   `json:"isCompactSummary"`
	Timestamp        string `json:"timestamp"`
	Message          struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func ClaudeCodeTurn(path string, maxScanBytes int64) (Turn, error) {
	f, err := os.Open(path)
	if err != nil {
		return Turn{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Turn{}, err
	}
	if maxScanBytes <= 0 {
		maxScanBytes = DefaultMaxScanBytes
	}
	var texts []string
	collected := 0
	var found *Turn
	visit := func(line []byte) bool {
		start, text, boundary := readEntry(line, collected < MaxTextBytes)
		if boundary {
			found = &Turn{Start: start, Person: text}
			return true
		}
		if text != "" {
			texts = append(texts, text)
			collected += len(text)
		}
		return false
	}
	if err := eachLineFromEnd(f, info.Size(), maxScanBytes, visit); err != nil {
		return Turn{}, err
	}
	if found == nil {
		return Turn{}, ErrTurnStartNotFound
	}
	for i, j := 0, len(texts)-1; i < j; i, j = i+1, j-1 {
		texts[i], texts[j] = texts[j], texts[i]
	}
	found.Text = strings.Join(texts, "\n\n")
	return *found, nil
}

func eachLineFromEnd(r io.ReaderAt, size, maxScan int64, visit func([]byte) bool) error {
	pos := size
	var carry []byte
	buf := make([]byte, readChunkBytes)
	for pos > 0 {
		if size-pos >= maxScan {
			return ErrScanLimit
		}
		n := int64(len(buf))
		if pos < n {
			n = pos
		}
		pos -= n
		if _, err := r.ReadAt(buf[:n], pos); err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		block := append(append(make([]byte, 0, int(n)+len(carry)), buf[:n]...), carry...)
		for {
			nl := bytes.LastIndexByte(block, '\n')
			if nl < 0 {
				break
			}
			if visit(block[nl+1:]) {
				return nil
			}
			block = block[:nl]
		}
		carry = block
	}
	if len(carry) > 0 {
		visit(carry)
	}
	return nil
}

func readEntry(line []byte, wantText bool) (time.Time, string, bool) {
	isAssistant := bytes.Contains(line, assistantMarker)
	if isAssistant && !wantText {
		return time.Time{}, "", false
	}
	if isAssistant && bytes.Contains(line, toolUseMarker) && !bytes.Contains(line, textMarker) {
		return time.Time{}, "", false
	}
	if !isAssistant && (!bytes.Contains(line, userMarker) || bytes.Contains(line, toolResultMark)) {
		return time.Time{}, "", false
	}
	var e transcriptEntry
	if json.Unmarshal(line, &e) != nil || e.IsSidechain {
		return time.Time{}, "", false
	}
	switch e.Type {
	case "assistant":
		return time.Time{}, assistantText(e.Message.Content), false
	case "user":
		if e.IsMeta || e.IsCompactSummary || !isPrompt(e.Message.Content) {
			return time.Time{}, "", false
		}
		ts, err := time.Parse(time.RFC3339Nano, e.Timestamp)
		if err != nil {
			return time.Time{}, "", false
		}
		return ts, promptText(e.Message.Content), true
	}
	return time.Time{}, "", false
}

func assistantText(raw json.RawMessage) string {
	if isJSONString(raw) {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
		return ""
	}
	var blocks []contentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func isPrompt(raw json.RawMessage) bool {
	if isJSONString(raw) {
		return true
	}
	var blocks []contentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return false
	}
	prompt := false
	for _, b := range blocks {
		switch {
		case b.Type == "tool_result":
			return false
		case b.Type == "image", b.Type == "document":
			prompt = true
		case b.Type == "text" && !strings.HasPrefix(b.Text, "[Request interrupted"):
			prompt = true
		}
	}
	return prompt
}

func promptText(raw json.RawMessage) string {
	if isJSONString(raw) {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s
	}
	var blocks []contentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func isJSONString(raw json.RawMessage) bool {
	trimmed := bytes.TrimLeft(raw, " \t\r\n")
	return len(trimmed) > 0 && trimmed[0] == '"'
}
