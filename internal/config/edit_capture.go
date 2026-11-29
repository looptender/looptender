package config

import "path/filepath"

// EditCapture retains one complete acquisition for a primary-only edit. Paths,
// options and dependency bytes are private and cannot be replaced by a caller.
// Replay establishes parsing facts, never freshness or filesystem authority.
type EditCapture struct {
	path    string
	options CaptureOptions
	sources []editSource
}

type editSource struct {
	kind SourceKind
	path string
	raw  []byte
}

// CaptureForEdit uses exactly LoadCaptured's bounded acquisition policy. It
// refuses incomplete captures, including warning-only unavailable standard lists.
func CaptureForEdit(path string, options CaptureOptions) (*EditCapture, error) {
	return captureForEdit(path, options, captureReader(options))
}

func captureForEdit(path string, options CaptureOptions, read captureRead) (*EditCapture, error) {
	absolute, err := filepath.Abs(path)
	if err != nil || path == "" {
		return nil, ErrCaptureOptions
	}
	edit := &EditCapture{path: absolute, options: options}
	captured, err := loadCaptured(path, options, func(kind SourceKind, path string, limit int64) ([]byte, error) {
		raw, err := read(kind, path, limit)
		if err == nil && int64(len(raw)) <= limit && len(edit.sources) < 2 {
			edit.sources = append(edit.sources, editSource{kind, path, append([]byte(nil), raw...)})
		}
		return raw, err
	})
	if err != nil {
		return nil, err
	}
	if !captured.Complete || len(edit.sources) != len(captured.Sources) {
		return nil, ErrCaptureUnavailable
	}
	return edit, nil
}

// Primary returns a detached copy of the original primary bytes.
func (e *EditCapture) Primary() []byte {
	if e == nil || len(e.sources) == 0 {
		return nil
	}
	return append([]byte(nil), e.sources[0].raw...)
}

// Capture returns detached parse/capture facts for the original buffers.
func (e *EditCapture) Capture() (CapturedConfig, error) { return e.Replay(e.Primary()) }

// Replay substitutes only the primary buffer. It preserves the original path,
// acquisition options and copied dependencies, with no filesystem fallback.
func (e *EditCapture) Replay(primary []byte) (CapturedConfig, error) {
	if e == nil || len(e.sources) == 0 {
		return CapturedConfig{}, ErrCaptureUnavailable
	}
	used := make([]bool, len(e.sources))
	out, err := loadCaptured(e.path, e.options, func(kind SourceKind, path string, limit int64) ([]byte, error) {
		for i, s := range e.sources {
			if s.kind == kind && s.path == path && !used[i] {
				used[i] = true
				b := s.raw
				if i == 0 {
					b = primary
				}
				return append([]byte(nil), b...), nil
			}
		}
		return nil, ErrCaptureUnavailable
	})
	if err != nil {
		return out, err
	}
	for _, ok := range used {
		if !ok {
			return CapturedConfig{}, ErrCaptureUnavailable
		}
	}
	if !out.Complete {
		return out, ErrCaptureUnavailable
	}
	return out, nil
}
