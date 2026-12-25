package winbatch

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var ErrUnsafe = errors.New("a batch file cannot be given this command line exactly")

const (
	maxLine        = 8191
	bareCharacters = `#$*+-./:?@\_`
	literalPercent = "%%cd:~,%"
)

type lineWriter struct {
	strings.Builder
	shellQuoted, argumentQuoted bool
	backslashes                 int
}

func commandLine(shell, script string, args []string) (string, error) {
	if strings.Contains(script, `"`) {
		return "", fmt.Errorf("%w: its path has a double quote", ErrUnsafe)
	}
	var w lineWriter
	for i, arg := range append([]string{script}, args...) {
		if strings.IndexFunc(arg, func(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }) >= 0 {
			return "", fmt.Errorf("%w: a line break or another control character", ErrUnsafe)
		}
		if !utf8.ValidString(arg) {
			return "", fmt.Errorf("%w: text that is not valid UTF-8", ErrUnsafe)
		}
		if i > 0 {
			w.WriteByte(' ')
		}
		w.argument(arg, i == 0)
	}
	line := `"` + shell + `" /e:ON /v:OFF /d /s /c "` + w.String() + `"`
	if len(utf16.Encode([]rune(line))) > maxLine {
		return "", fmt.Errorf("%w: it is too long", ErrUnsafe)
	}
	return line, nil
}

func (w *lineWriter) argument(arg string, always bool) {
	if !w.shellQuoted && (always || arg == "" || strings.HasSuffix(arg, `\`) || strings.IndexFunc(arg, special) >= 0) {
		w.toggle()
	}
	for _, r := range arg {
		switch {
		case r == '"':
			w.quote(`\"`)
			w.shellQuoted = !w.shellQuoted
			continue
		case r == ' ' || r == '\t':
			if !w.argumentQuoted {
				w.toggle()
			}
		case special(r) && !w.shellQuoted:
			w.toggle()
		}
		if r == '\\' {
			w.backslashes++
		} else {
			w.backslashes = 0
		}
		if r == '%' {
			w.WriteString(literalPercent)
		} else {
			w.WriteRune(r)
		}
	}
	if arg == "" && !w.argumentQuoted {
		w.toggle()
	}
	if w.argumentQuoted {
		w.toggle()
	}
	w.backslashes = 0
}

func (w *lineWriter) toggle() {
	w.quote(`"`)
	w.shellQuoted, w.argumentQuoted = !w.shellQuoted, !w.argumentQuoted
}

func (w *lineWriter) quote(text string) {
	w.WriteString(strings.Repeat(`\`, w.backslashes) + text)
	w.backslashes = 0
}

func special(r rune) bool {
	return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(bareCharacters, r))
}
