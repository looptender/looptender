package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/looptender/looptender/internal/cortexpack"
)

const cortexPackOfferLine = "Optional starter rules for AGENTS.md: see looptender cortex pack preview, then looptender cortex pack apply."

var cortexPackOfferTTY = func(out io.Writer) bool {
	f, ok := out.(*os.File)
	return ok && isTerminal(f) && cortexPackTTY()
}

func offerCortexPack(e env, project, slug string, private, asJSON bool) {
	if cortexPackSectionPresent(project) {
		return
	}
	if asJSON {
		e.errf("%s", cortexPackOfferLine)
		return
	}
	if cortexAgentSession() || !cortexPackOfferTTY(e.stdout) {
		fmt.Fprintln(e.stdout, cortexPackOfferLine)
		return
	}
	fmt.Fprint(e.stdout, "\nOptional: starter rules for this project's "+cortexpack.File+". Nothing is written until you confirm the exact lines. To skip this offer, use --no-pack.\n\n")
	args := []string{"apply", "--project", project}
	if private {
		args = append(args, "--private")
	}
	if cortexPackCommand(e, args) != exitOK {
		fmt.Fprintf(e.stdout, "The starter rules step did not finish. Cortex memory for project %s is set up. To try again: looptender cortex pack apply\n", slug)
	}
}

func cortexPackSectionPresent(project string) bool {
	root, err := cortexPackRoot(project)
	if err != nil {
		return false
	}
	data, _, err := cortexPackRead(root)
	if err != nil {
		return false
	}
	change, err := cortexpack.Plan(data, nil)
	return len(change.Already) > 0 || errors.Is(err, cortexpack.ErrEdited) || errors.Is(err, cortexpack.ErrOtherVersion)
}
