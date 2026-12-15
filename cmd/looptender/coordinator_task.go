package main

import (
	"bytes"
	"fmt"
	"strings"
)

type coordinatorTaskFacts struct {
	Project   string
	Loop      string
	Config    string
	MemoryDir string
	Worktree  string
	Base      string
	Agreement agreementRecord
	Lanes     bool
	TalksTo   []string
	Slice     string
}

func coordinatorTask(f coordinatorTaskFacts) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are the coordinator for %s, supervised by Looptender as loop %s.\n\n", f.Project, f.Loop)
	b.WriteString("Before any project work:\n")
	fmt.Fprintf(&b, "1. Read the project memory in %s, starting with MEMORY.md, and the working agreement below.\n", f.MemoryDir)
	fmt.Fprintf(&b, "2. Run `looptender status -c %s` and confirm that this loop is supervised. Start no lanes and no project work until it is.\n\n", shellQuote(f.Config))
	fmt.Fprintf(&b, "You work in your own worktree, %s, detached at %s. Make changes on branches of your own; never commit to or push the project's default branch.\n", f.Worktree, f.Base)
	if f.Lanes {
		b.WriteString("Plan the work and hand bounded tasks to lanes with `looptender lanes spawn`; each lane is one task on its own branch.\n")
	} else {
		b.WriteString("Lanes are off for this loop: do the work yourself, or ask the person to turn lanes on.\n")
	}
	if len(f.TalksTo) > 0 {
		fmt.Fprintf(&b, "You may exchange messages with: %s.\n", strings.Join(f.TalksTo, ", "))
	}
	if f.Slice != "" {
		fmt.Fprintf(&b, "This project has another coordinator. Your slice of it: %s\n", f.Slice)
	}
	b.WriteString("\nWorking agreement:\n")
	var items bytes.Buffer
	printAgreementItems(&items, f.Agreement)
	b.Write(items.Bytes())
	return b.String()
}
