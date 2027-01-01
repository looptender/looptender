package main

import (
	"flag"
	"regexp"
	"strings"
)

var studioPlainWord = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=-]+$`)

type studioOpenMessage struct {
	name    string
	started bool
	mode    int
	address string
	why     string
	again   string
	stop    string
}

func (m studioOpenMessage) text() string {
	can := ""
	switch m.mode {
	case panelFullMode:
		can = "This page can change loops, accounts and settings."
	case panelControlsMode:
		can = "This page can pause, stop, resume and start loops."
	default:
		can = "This page is read-only."
	}
	if m.mode != panelReadOnly {
		can += " Who can do what: looptender " + m.name + " --help"
	}
	if m.address == "" {
		lead := "Opened Studio in your browser."
		if m.started {
			lead = "Started Studio and opened it in your browser."
		}
		return lead + "\n" + can + "\nIf no page opened: " + m.again + "    Close Studio: " + m.stop + "\n"
	}
	return studioLinkText("Studio is ready.", m.address, m.why) + can + "\nNew link: " + m.again + "    Close Studio: " + m.stop + "\n"
}

func studioLinkText(lead, address, why string) string {
	if why != "" {
		why += "\n"
	}
	return lead + " Open this link within 30 seconds (it works once):\n\n  " + address + "\n\n" + why + "Anyone who can read this terminal can use the link until then.\n"
}

func studioTerminalText(address, why string, person bool) string {
	can := "This page is read-only.\n"
	if person {
		can = "This page is read-only, apart from Ask.\n"
	}
	if address == "" {
		return "Studio is running in this terminal. Opened it in your browser.\n" + can + "If no page opened: press Enter for a link    Close Studio: press Ctrl-C\n"
	}
	return studioLinkText("Studio is running in this terminal.", address, why) + can + "New link: press Enter    Close Studio: press Ctrl-C\n"
}

func studioAgainCommand(name string, fs *flag.FlagSet) string {
	words := []string{"looptender", name}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "no-open" || f.Name == "studio" {
			return
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			if f.Value.String() == "true" {
				words = append(words, "--"+f.Name)
			}
			return
		}
		words = append(words, "--"+f.Name, studioWord(f.Value.String()))
	})
	return strings.Join(append(words, "--no-open"), " ")
}

func studioWord(s string) string {
	if studioPlainWord.MatchString(s) {
		return s
	}
	return commandQuote(s)
}

func studioNamed(text, name string) string {
	return strings.ReplaceAll(text, "looptender panel", "looptender "+name)
}

func studioStopCommand(name, panelDir string) string {
	command := "looptender " + name + " stop"
	if panelDir != "" {
		command += " --panel-directory " + studioWord(panelDir)
	}
	return command
}

func studioModesHelp(name string) string {
	part := func(title, text string) string {
		return title + "\n" + wrapIndented(text, "  ", 76)
	}
	return "\n" + strings.Join([]string{
		part("What the page can do by default, on macOS and Linux:", panelControlsExposure),
		part("With --allow-changes:", panelExposure+" "+panelFullModeNotice+" looptender "+name+" stop turns changes off."),
		part("With --read-only:", "The page cannot change anything."),
		part("The link --no-open prints:", "It works once, within 30 seconds, in a browser on this computer. Anyone who can read the terminal can use it until then."),
		part("When it stops:", "Studio stops by itself after --idle without a page reading from it. Supervision is not affected."),
	}, "\n")
}
