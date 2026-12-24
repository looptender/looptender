package shellline

import (
	"fmt"
	"regexp"
	"strings"
)

type Var struct {
	Name  string
	Value string
}

type Line struct {
	Dir     string
	Set     []Var
	Unset   []string
	Command string
}

func (l Line) Text(goos string, posixQuote func(string) string) string {
	if goos == "windows" {
		return l.powerShell()
	}
	var parts []string
	if l.Dir != "" {
		parts = append(parts, "cd "+posixQuote(l.Dir)+" &&")
	}
	if len(l.Unset) > 0 {
		parts = append(parts, "env")
		for _, name := range l.Unset {
			parts = append(parts, "-u", name)
		}
	}
	for _, v := range l.Set {
		parts = append(parts, v.Name+"="+posixQuote(v.Value))
	}
	return strings.Join(append(parts, l.Command), " ")
}

func (l Line) powerShell() string {
	enter := ""
	if l.Dir != "" {
		enter = "Set-Location -LiteralPath " + QuotePowerShell(l.Dir) + " -ErrorAction Stop; "
	}
	var save, change, restore []string
	add := func(name, value string) {
		was := fmt.Sprintf("$was%d", len(save)+1)
		save = append(save, was+" = $env:"+name)
		change = append(change, "$env:"+name+" = "+value)
		restore = append(restore, "$env:"+name+" = "+was)
	}
	for _, name := range l.Unset {
		add(name, "$null")
	}
	for _, v := range l.Set {
		add(v.Name, QuotePowerShell(v.Value))
	}
	if len(save) == 0 {
		return enter + l.Command
	}
	return enter + "& { " + strings.Join(save, "; ") + "; try { " + strings.Join(change, "; ") + "; " + l.Command +
		" } finally { " + strings.Join(restore, "; ") + " } }"
}

func Setting(goos, name, value string, posixQuote func(string) string) string {
	if goos == "windows" {
		return "$env:" + name + " = " + QuotePowerShell(value)
	}
	return name + "=" + posixQuote(value)
}

var powerShellQuotes = regexp.MustCompile("['\u2018\u2019\u201a\u201b]")

func QuotePowerShell(s string) string {
	return "'" + powerShellQuotes.ReplaceAllString(s, "$0$0") + "'"
}

var powerShellPlain = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func PowerShellCommand(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = a
		if !powerShellPlain.MatchString(a) {
			parts[i] = QuotePowerShell(a)
			if i == 0 {
				parts[i] = "& " + parts[i]
			}
		}
	}
	return strings.Join(parts, " ")
}
