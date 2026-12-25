package winbatch

import (
	"errors"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

const (
	exampleShell  = `C:\example\cmd.exe`
	exampleScript = `C:\example\a,b\run.cmd`
	exampleStart  = `"C:\example\cmd.exe" /e:ON /v:OFF /d /s /c "`
)

func splitArguments(line string, doubledQuoteEndsQuoting bool) []string {
	var args []string
	var arg strings.Builder
	quoted, started := false, false
	for i := 0; i < len(line); i++ {
		n := 0
		for i+n < len(line) && line[i+n] == '\\' {
			n++
		}
		if n > 0 {
			started = true
			i += n
			if i == len(line) || line[i] != '"' {
				arg.WriteString(strings.Repeat(`\`, n))
				i--
				continue
			}
			arg.WriteString(strings.Repeat(`\`, n/2))
			if n%2 == 1 {
				arg.WriteByte('"')
			} else {
				i--
			}
			continue
		}
		switch c := line[i]; {
		case c == '"' && quoted && i+1 < len(line) && line[i+1] == '"':
			arg.WriteByte('"')
			i++
			quoted = !doubledQuoteEndsQuoting
		case c == '"':
			quoted, started = !quoted, true
		case (c == ' ' || c == '\t') && !quoted:
			if started {
				args = append(args, arg.String())
				arg.Reset()
				started = false
			}
		default:
			arg.WriteByte(c)
			started = true
		}
	}
	if started {
		args = append(args, arg.String())
	}
	return args
}

func exposed(line string) string {
	quoted := false
	for _, r := range line {
		if r == '"' {
			quoted = !quoted
		} else if !quoted && strings.ContainsRune("&|<>^()!,;=", r) {
			return string(r)
		}
	}
	return ""
}

func checkArguments(t *testing.T, args []string) {
	t.Helper()
	line, err := commandLine(exampleShell, exampleScript, args)
	if err != nil {
		t.Fatalf("%q: %v", args, err)
	}
	if !strings.HasPrefix(line, exampleStart) || !strings.HasSuffix(line, `"`) {
		t.Fatalf("%q: %s", args, line)
	}
	line = strings.ReplaceAll(line[len(exampleStart):len(line)-1], literalPercent, "%")
	if found := exposed(line); found != "" {
		t.Fatalf("%q: cmd.exe would act on %s in %s", args, found, line)
	}
	want := append([]string{exampleScript}, args...)
	for _, older := range []bool{false, true} {
		if got := splitArguments(line, older); !reflect.DeepEqual(got, want) {
			t.Fatalf("%q arrives as %q from %s (a doubled quote ends quoting: %v)", args, got, line, older)
		}
	}
}

func TestCommandLineKeepsEveryArgument(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	pieces := []string{`"`, `"`, `\`, `\`, " ", "\t", "&", "|", ">", "^", "%", "!", "(", ",", "=", "a", "B1", "é", "{", "-"}
	for range 200000 {
		args := make([]string, 1+random.Intn(3))
		for i := range args {
			for range random.Intn(9) {
				args[i] += pieces[random.Intn(len(pieces))]
			}
		}
		checkArguments(t, args)
	}
}

func TestCommandLineText(t *testing.T) {
	for arg, want := range map[string]string{
		"plain":              `plain`,
		`C:\example\file`:    `C:\example\file`,
		`C:\example\`:        `"C:\example\\"`,
		"":                   `""`,
		"two words":          `"two words"`,
		"a&b":                `"a&b"`,
		`key="value"`:        `"key=\"value\""`,
		`{"a":"b c"}`:        `"{\"a\":\"b c\"}"`,
		`{"a":"b & c"}`:      `"{\"a\":\"b "&" c\"}"`,
		`a\"b"`:              `"a\\\"b\""`,
		"100%":               `"100%%cd:~,%"`,
		`say "%EXAMPLE%" ok`: `"say \""%%cd:~,%EXAMPLE%%cd:~,%\"" ok"`,
	} {
		got, err := commandLine(exampleShell, exampleScript, []string{arg, "last"})
		if full := exampleStart + `"` + exampleScript + `" ` + want + ` last"`; err != nil || got != full {
			t.Errorf("%q: %s, %v; want %s", arg, got, err, full)
		}
	}
}

func TestCommandLineRefusesWhatCannotBePassed(t *testing.T) {
	for name, tc := range map[string]struct{ script, arg string }{
		"line feed":               {exampleScript, "fictional\nsecret"},
		"carriage return":         {exampleScript, "fictional\rsecret"},
		"zero":                    {exampleScript, "fictional\x00secret"},
		"end of file":             {exampleScript, "fictional\x1asecret"},
		"not text":                {exampleScript, "fictional\xffsecret"},
		"too long":                {exampleScript, strings.Repeat("fictional", maxLine/9)},
		"a line break in a path":  {"C:\\fictional\n\\run.cmd", "a"},
		"a quote in the path":     {`C:\fictional"\run.cmd`, "a"},
		"a percent makes it long": {exampleScript, "fictional" + strings.Repeat("%", maxLine/4)},
	} {
		line, err := commandLine(exampleShell, tc.script, []string{tc.arg})
		if line != "" || !errors.Is(err, ErrUnsafe) || strings.Contains(err.Error(), "fictional") {
			t.Errorf("%s: %q, %v", name, line, err)
		}
	}
}
