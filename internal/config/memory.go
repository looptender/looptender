package config

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

type Memory struct {
	Version      int     `yaml:"version"`
	WorkFile     string  `yaml:"work_file"`
	WorkID       string  `yaml:"work_id"`
	PreviousFile *string `yaml:"previous_file,omitempty"`
}

var memoryID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)

func memoryPath(p string) bool {
	return p != "" && len(p) <= 4096 && utf8.ValidString(p) && !strings.ContainsAny(p, "\x00\r\n")
}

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
