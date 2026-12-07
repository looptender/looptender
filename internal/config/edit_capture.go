package config

import "path/filepath"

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

func (e *EditCapture) Primary() []byte {
	if e == nil || len(e.sources) == 0 {
		return nil
	}
	return append([]byte(nil), e.sources[0].raw...)
}

func (e *EditCapture) Capture() (CapturedConfig, error) { return e.Replay(e.Primary()) }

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
