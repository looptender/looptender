package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	sinkName       = "looptender"
	sinkUndo       = "sessionpipe sink remove " + sinkName
	sinkHolds      = "That file will hold the activity of every agent session on this computer, not only this one: states and times, and each session's title, folder, repository, branch, model, link and account id, and this computer's name. It holds no conversation text, but a title can be the start of a first prompt. looptender keeps only this session's states and times."
	sinkOutputSize = 1 << 20
)

var (
	sinkAddTimeout  = 30 * time.Second
	sinkListTimeout = 15 * time.Second
)

func sessionpipeSinkArgs(eventsFile string) []string {
	return []string{"sink", "add", "file:" + eventsFile, "--tier", "0", "--name", sinkName}
}

type sinkResult int

const (
	sinkLeftToPerson sinkResult = iota
	sinkInPlace
	sinkTaken
	sinkNotAdded
	sinkUnknown
)

type sinkListing struct {
	here     bool
	conflict string
	fix      string
}

func readSinks(ctx context.Context, program, eventsFile, cfgPath string) (sinkListing, error) {
	ctx, cancel := context.WithTimeout(ctx, sinkListTimeout)
	defer cancel()
	cmd := sessionpipe.Command(ctx, program, "status", "--json")
	out := &doctorBuffer{remaining: sinkOutputSize}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return sinkListing{}, err
	}
	var status struct {
		Sinks *[]struct {
			Name string `json:"name"`
			sessionpipeSink
		} `json:"sinks"`
	}
	if err := json.Unmarshal(out.Bytes(), &status); err != nil {
		return sinkListing{}, err
	}
	if status.Sinks == nil {
		return sinkListing{}, errors.New("no list of sinks")
	}
	var l sinkListing
	again := "If you no longer need it, run " + sinkUndo + " and then the command below."
	for _, s := range *status.Sinks {
		switch {
		case s.writes(eventsFile) && s.tier() == 0:
			l.here = true
		case s.writes(eventsFile):
			l.conflict = "A sessionpipe sink already writes this file at tier " + strconv.Itoa(s.tier()) + ", which carries words and paths; looptender reads only tier 0."
			l.fix = "Remove that sink yourself (sessionpipe sink list names it), delete the file, then run the command below."
			return l, nil
		case s.Name == sinkName:
			l.conflict, l.fix = "sessionpipe already has a sink named "+sinkName+" that writes somewhere else.", again
			if other, ok := strings.CutPrefix(s.URL, "file:"); ok && filepath.IsAbs(other) && s.tier() == 0 {
				l.conflict = "sessionpipe already has a sink named " + sinkName + ", and it writes another file: " + strconv.Quote(other) + "."
				l.fix = "That file can serve this loop too: in " + strconv.Quote(cfgPath) + ", set sessionpipe.events_file to " + strconv.Quote(other) + ", and skip the command below. " + again
			}
		}
	}
	if l.here {
		l.conflict, l.fix = "", ""
	}
	return l, nil
}

func addSink(ctx context.Context, program, eventsFile string) error {
	ctx, cancel := context.WithTimeout(ctx, sinkAddTimeout)
	defer cancel()
	err := sessionpipe.Command(ctx, program, sessionpipeSinkArgs(eventsFile)...).Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func sinkOffered(o initOptions, asJSON bool, input io.Reader) bool {
	return !o.nonInteractive && !o.dryRun && !asJSON && initInputIsTerminal(input) && !fromAgentSession() && !inChatShell()
}

func sinkToOffer(e env, lookPath func(string) (string, error), eventsFile, cfgPath string) (program string, already sinkResult) {
	program, err := lookPath("sessionpipe")
	if err != nil {
		fmt.Fprintln(e.stdout, "The sessionpipe command was not found, so its one step is left for you.")
		return "", sinkLeftToPerson
	}
	if program, err = filepath.Abs(program); err != nil {
		return "", sinkLeftToPerson
	}
	before, err := readSinks(e.ctx, program, eventsFile, cfgPath)
	switch {
	case err != nil:
		fmt.Fprintln(e.stdout, "sessionpipe did not give its list of sinks, so setup does not offer to add one.")
		return "", sinkLeftToPerson
	case before.conflict != "":
		fmt.Fprintf(e.stdout, "%s Nothing was changed there: adding one of the same name would replace it.\n%s\n", before.conflict, before.fix)
		return "", sinkTaken
	case before.here:
		fmt.Fprintln(e.stdout, "sessionpipe already writes this events file. Nothing was changed there.")
		return "", sinkInPlace
	}
	if runtime.GOOS != "windows" && !eventsFileIsPrivate(eventsFile) {
		fmt.Fprintln(e.stdout, "Setup does not offer to add the sink: other users of this computer could read the events file in that folder. Make the folder private (chmod 700), or leave --events-file out.")
		return "", sinkLeftToPerson
	}
	return program, sinkLeftToPerson
}

func offerSink(e env, r *bufio.Reader, lookPath func(string) (string, error), eventsFile, cfgPath string) sinkResult {
	program, already := sinkToOffer(e, lookPath, eventsFile, cfgPath)
	if program == "" {
		return already
	}
	fmt.Fprintf(e.stdout, "\nTo see the session, sessionpipe must write its events to a file. Setup can run this one command for you:\n\n  %s\n\n", sessionpipeSinkLine(eventsFile))
	printSinkFacts(e.stdout, eventsFile)
	fmt.Fprint(e.stdout, "\nRun it now? Type yes to run it; any other answer leaves it for you: ")
	answer, err := readInitLine(e.ctx, r)
	fmt.Fprintln(e.stdout)
	if err != nil || strings.TrimSpace(answer) != "yes" {
		fmt.Fprintln(e.stdout, "Not run. Nothing was changed in sessionpipe.")
		return sinkLeftToPerson
	}
	return runSinkAdd(e, program, eventsFile, cfgPath, nil)
}

func printSinkFacts(w io.Writer, eventsFile string) {
	fmt.Fprintf(w, "What it changes:  one entry named %s in sessionpipe's own configuration. Nothing else there is turned on.\n", sinkName)
	fmt.Fprintf(w, "The file:         %s\n", eventsFile)
	if runtime.GOOS == "windows" {
		fmt.Fprintln(w, "                  It stays on this computer. Setup cannot tell who else can read it there; doctor reports its access list.")
	} else {
		fmt.Fprintln(w, "                  It stays on this computer, where only your account can read it.")
	}
	fmt.Fprintf(w, "What it holds:    %s\n", sinkHolds)
	fmt.Fprintln(w, "How long:         sessionpipe may first write events it still has waiting, and adds to the file until you remove the sink.")
	fmt.Fprintf(w, "To undo it:       %s\n", sinkUndo)
	fmt.Fprintln(w, "                  The file stays; delete it yourself.")
}

func runSinkAdd(e env, program, eventsFile, cfgPath string, check func() error) sinkResult {
	dir, err := userdir.Config()
	if err != nil {
		e.errf("Cannot locate the setup lock: %v", err)
		return sinkNotAdded
	}
	held, err := lock.AcquireNamed(dir, "sessionpipe-sink")
	if err != nil {
		e.errf("Cannot lock Sessionpipe setup: %v", err)
		return sinkNotAdded
	}
	defer held.Release()
	pinned := func(string) (string, error) { return program, nil }
	if ready, result := sinkToOffer(e, pinned, eventsFile, cfgPath); ready == "" {
		return result
	}
	if check != nil {
		if err := check(); err != nil {
			e.errf("%v", err)
			return sinkNotAdded
		}
	}
	runErr := addSink(e.ctx, program, eventsFile)
	after, listErr := readSinks(e.ctx, program, eventsFile, cfgPath)
	var exit *exec.ExitError
	switch {
	case listErr == nil && after.here:
		fmt.Fprintln(e.stdout, "Done: sessionpipe lists the sink. It writes the file with the next event.")
		return sinkInPlace
	case listErr == nil && errors.As(runErr, &exit) && exit.ExitCode() > 0:
		fmt.Fprintf(e.stdout, "sessionpipe ended with code %d and does not list the sink, so it was not added. It was not tried again.\n", exit.ExitCode())
		return sinkNotAdded
	}
	fmt.Fprintln(e.stdout, "Whether sessionpipe added the sink is unknown. It was not tried again.")
	return sinkUnknown
}

func eventsFileIsPrivate(file string) bool {
	if info, err := os.Lstat(file); err == nil {
		return info.Mode().IsRegular() && (info.Mode().Perm()&0o077 == 0 || sessionpipe.FolderIsPrivate(file))
	} else if !errors.Is(err, os.ErrNotExist) {
		return false
	}
	folder, err := os.Stat(filepath.Dir(file))
	return err == nil && folder.IsDir() && folder.Mode().Perm()&0o077 == 0
}

func sinkStep(result sinkResult) string {
	switch result {
	case sinkTaken:
		return "Once you have settled the sink named above, and only if this loop still needs its own, tell sessionpipe to write the events file:"
	case sinkNotAdded:
		return "At this computer's own terminal, run it yourself to see why it failed:"
	case sinkUnknown:
		return "Look at sessionpipe sink list first. Only if it has no sink named " + sinkName + ", tell sessionpipe to write the events file:"
	}
	return "Once, at this computer's own terminal, tell sessionpipe to write the events file:"
}
