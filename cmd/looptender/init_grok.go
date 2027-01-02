package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/config"
)

const (
	grokProgram         = "grok"
	grokTransportPrint  = "print"
	grokTransportPrompt = "Run turns with (print/acp)"

	initGrokACPNotice = "Grok Build (formerly Cursor) runs through ACP (grok agent stdio) in a separate conversation; existing IDE chats are not attached. Experimental: tried once with a real login, on macOS; no real limit has been seen. Looptender never signs in, so sign in with grok first. Permission requests hold the loop for a person. A rate limit Grok Build reports can move the loop to a confirmed fallback; its reset time is unknown. Existing permissions are inherited."

	grokTransportQuestion = "Grok Build can run its turns in two ways:\n  print  one agent -p command per turn. Limits, permission requests and refusals look like ordinary errors or finished turns, and there are no fallbacks.\n  acp    grok agent stdio. Looptender can see a rate limit, hold for permission requests and use fallbacks. Experimental: tried once with a real login, on macOS."
)

func grokTransportProblem(o *initOptions) string {
	switch o.grokTransport {
	case "":
		return ""
	case config.CursorTransportACP, grokTransportPrint:
	default:
		return "--grok-transport is print or acp"
	}
	if o.agent != "" && o.agent != "cursor" {
		return "--grok-transport applies only to --agent cursor (Grok Build)"
	}
	return ""
}

func initFound(name string, lookPath func(string) (string, error)) bool {
	_, err := lookPath(name)
	return err == nil
}

func chooseGrokTransport(o *initOptions, lookPath func(string) (string, error)) {
	if o.agent != "cursor" || o.grokTransport != "" {
		return
	}
	o.grokTransport = grokTransportPrint
	if !initFound(initCLIName("cursor"), lookPath) && initFound(grokProgram, lookPath) {
		o.grokTransport = config.CursorTransportACP
	}
}

func askGrokTransport(w io.Writer, o *initOptions, p initPrompter, lookPath func(string) (string, error), visited map[string]bool) error {
	if visited["grok-transport"] {
		return nil
	}
	if !initFound(initCLIName("cursor"), lookPath) || !initFound(grokProgram, lookPath) {
		chooseGrokTransport(o, lookPath)
		return nil
	}
	fmt.Fprintln(w, grokTransportQuestion)
	var err error
	o.grokTransport, err = p.valid(grokTransportPrompt, grokTransportPrint, false, grokTransportAnswer)
	return err
}

func grokTransportAnswer(s string) error {
	if s != grokTransportPrint && s != config.CursorTransportACP {
		return errors.New("answer print or acp")
	}
	return nil
}

func fallbackGrokTransportAnswer(s string) error {
	if err := grokTransportAnswer(s); err != nil {
		return err
	}
	if s == grokTransportPrint {
		return errors.New("A Grok Build fallback runs through acp; print mode cannot be a fallback.")
	}
	return nil
}

func initGrokNotice(transport string) string {
	if transport == config.CursorTransportACP {
		return initGrokACPNotice
	}
	return initCursorNotice
}

func initGrokACPAgent(o initOptions, lookPath func(string) (string, error)) (config.Agent, error) {
	a := config.Agent{Adapter: "cursor", Provider: "cursor", Group: strings.TrimSpace(o.group)}
	if strings.Trim(a.Group, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.") != "" {
		return a, errors.New("quota group labels may contain only letters, digits, hyphens, underscores, and dots")
	}
	if a.Group == "" {
		a.Group = a.Provider
	}
	cli, err := lookPath(grokProgram)
	if err != nil {
		return a, errors.New("Grok Build CLI executable \"grok\" not found on PATH; --grok-transport acp needs it")
	}
	if cli, err = filepath.Abs(cli); err != nil {
		return a, err
	}
	a.Cursor = &config.Cursor{CLI: cli, Workdir: o.project, Model: o.model, Transport: config.CursorTransportACP}
	if o.account != "" {
		home, err := existingDirectory(o.account)
		if err != nil {
			return a, fmt.Errorf("account directory: %w", err)
		}
		a.Cursor.Env = map[string]string{"GROK_HOME": home}
	}
	return a, nil
}
