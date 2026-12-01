// Package admission reads this computer's admission settings: the load
// level from which every loop on it defers new provider work. The settings
// are per computer and per user, in admission.yaml in looptender's user
// configuration directory, not in any loop's configuration, so every loop
// applies the same level and a loop cannot set its own. A missing file is
// the default; nothing writes the file but a person.
package admission

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/userdir"
)

// FileName is the settings file in the user configuration directory.
const FileName = "admission.yaml"

const maxBytes = 64 << 10

// Settings are this computer's admission settings.
type Settings struct {
	// DeferAt is the load level from which new provider work is deferred:
	// high, overloaded or off.
	DeferAt string
	// Source is "default" when no file sets it, else the file's path.
	Source string
}

type file struct {
	Load struct {
		DeferAt string `yaml:"defer_at"`
	} `yaml:"load"`
}

// Default is the settings with no file.
func Default() Settings { return Settings{DeferAt: decide.DefaultDeferAt, Source: "default"} }

// Path is the settings file's path.
func Path() (string, error) { return userdir.Config(FileName) }

// pinned replaces the file in tests.
var pinned *Settings

// PinForTests makes Load return s for the rest of a test binary or until
// pinned again. It panics outside a test binary.
func PinForTests(s Settings) {
	if !testing.Testing() {
		panic("admission: PinForTests called outside a test binary")
	}
	pinned = &s
}

// Load reads this computer's settings. A missing file is the default. A file
// that cannot be read or is not understood is the default too, with an error
// that says so: admission never stops work because its settings are broken,
// and never turns itself off either.
func Load() (Settings, error) {
	if pinned != nil {
		return *pinned, nil
	}
	path, err := Path()
	if err != nil {
		return Default(), fmt.Errorf("admission settings: %w; using the default", err)
	}
	return LoadFile(path)
}

// LoadFile reads the settings at path.
func LoadFile(path string) (Settings, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Default(), fmt.Errorf("admission settings cannot be read (%v); using the default level %s", err, decide.DefaultDeferAt)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || len(b) > maxBytes {
		return Default(), fmt.Errorf("admission settings cannot be read; using the default level %s", decide.DefaultDeferAt)
	}
	return Parse(b, path)
}

// Parse reads settings from b, read from source.
func Parse(b []byte, source string) (Settings, error) {
	var v file
	if len(bytes.TrimSpace(b)) > 0 {
		d := yaml.NewDecoder(bytes.NewReader(b))
		d.KnownFields(true)
		if err := d.Decode(&v); err != nil && !errors.Is(err, io.EOF) {
			return Default(), fmt.Errorf("admission settings in %s are not understood (%v); using the default level %s", source, err, decide.DefaultDeferAt)
		}
	}
	s := Settings{DeferAt: v.Load.DeferAt, Source: source}
	if s.DeferAt == "" {
		s.DeferAt = decide.DefaultDeferAt
	}
	if !decide.ValidDeferAt(s.DeferAt) {
		return Default(), fmt.Errorf("admission settings in %s: load.defer_at %q is not high, overloaded or off; using the default level %s", source, s.DeferAt, decide.DefaultDeferAt)
	}
	return s, nil
}
