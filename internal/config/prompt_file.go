package config

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/textfile"
)

const PromptFileMaxBytes = 4 << 20

var (
	ErrPromptUTF8  = errors.New("prompt file is not valid UTF-8")
	ErrPromptEmpty = errors.New("prompt file is empty")
)

func ValidatePromptFileBytes(raw []byte) error {
	if len(raw) > PromptFileMaxBytes {
		return textfile.ErrTooLarge
	}
	if !utf8.Valid(raw) {
		return ErrPromptUTF8
	}
	if strings.TrimSpace(string(raw)) == "" {
		return ErrPromptEmpty
	}
	return nil
}

func ReadPromptFile(path string) ([]byte, error) {
	raw, err := textfile.ReadRegular(path, PromptFileMaxBytes)
	if err != nil {
		return nil, err
	}
	if err = ValidatePromptFileBytes(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func PromptFileProblem(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, textfile.ErrNotExist):
		return "missing"
	case errors.Is(err, textfile.ErrTooLarge):
		return "too_large"
	case errors.Is(err, textfile.ErrNotRegular):
		return "not_regular"
	case errors.Is(err, textfile.ErrUnsupported):
		return "unsupported"
	case errors.Is(err, ErrPromptUTF8):
		return "invalid_utf8"
	case errors.Is(err, ErrPromptEmpty):
		return "empty"
	default:
		return "cannot_read"
	}
}
