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

const FileName = "admission.yaml"

const maxBytes = 64 << 10

type Settings struct {
	DeferAt string
	Source  string
}

type file struct {
	Load struct {
		DeferAt string `yaml:"defer_at"`
	} `yaml:"load"`
}

func Default() Settings { return Settings{DeferAt: decide.DefaultDeferAt, Source: "default"} }

func Path() (string, error) { return userdir.Config(FileName) }

var pinned *Settings

func PinForTests(s Settings) {
	if !testing.Testing() {
		panic("admission: PinForTests called outside a test binary")
	}
	pinned = &s
}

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
