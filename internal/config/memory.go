package config

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Memory references coordinator-owned resources. Parsing never opens them or
// establishes ownership, acceptance, runtime evidence or execution availability.
// A nil binding (including YAML null) means no mapping was supplied.
type Memory struct {
	Version  int    `yaml:"version"`
	WorkFile string `yaml:"work_file"`
	WorkID   string `yaml:"work_id"`
	// Nil, including YAML null, means no checkpoint was selected. Empty is invalid.
	PreviousFile *string `yaml:"previous_file,omitempty"`
}

var memoryID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)

func memoryPath(p string) bool {
	return p != "" && len(p) <= 4096 && utf8.ValidString(p) && !strings.ContainsAny(p, "\x00\r\n")
}

// Validate is pure. The same bounds apply before and after path resolution.
func (m *Memory) Validate() error {
	if m == nil {
		return nil
	}
	if m.Version != 1 || !memoryID.MatchString(m.WorkID) || !memoryPath(m.WorkFile) || (m.PreviousFile != nil && !memoryPath(*m.PreviousFile)) {
		return errors.New("loop.memory binding is invalid")
	}
	return nil
}

func (m *Memory) resolve(base string) error {
	if m == nil {
		return nil
	}
	m.WorkFile = resolve(base, m.WorkFile)
	if m.PreviousFile != nil {
		p := resolve(base, *m.PreviousFile)
		m.PreviousFile = &p
	}
	return m.Validate()
}
