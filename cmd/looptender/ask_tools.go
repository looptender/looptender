package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/looptender/looptender/internal/ask"
)

var askToolsStdin io.Reader = os.Stdin

func askToolsCommand(e env, args []string) int {
	fs := flag.NewFlagSet("ask-tools", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	mcp := fs.Bool("mcp", false, "serve Ask's read-only tools over MCP stdio")
	socket := fs.String("socket", "", "the Ask turn's private socket")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if !*mcp || *socket == "" || fs.NArg() != 0 {
		fmt.Fprintln(e.stderr, "usage: looptender ask-tools --mcp --socket PATH (started by an Ask turn, not by hand)")
		return exitUsage
	}
	if err := ask.Relay(*socket, os.Getenv(ask.TokenVar), askToolsStdin, e.stdout); err != nil {
		fmt.Fprintln(e.stderr, "ask-tools: the Ask turn is not reachable")
		return exitFailed
	}
	return exitOK
}
