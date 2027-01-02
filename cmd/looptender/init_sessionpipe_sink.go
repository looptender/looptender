package main

import (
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
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	sinkList       = "sessionpipe sink list"
	sinkManual     = "Check the sink list first. Reuse an active tier-0 sink if possible. Only add a sink if no entry is named looptender, no sink targets this file and the file and its folder are private. A duplicate name replaces the existing sink."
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
	var nameConflict sinkListing
	var active bool
	again := "Keep the existing sink. For manual setup, check sessionpipe sink list and choose an unused name and a new private file."
	for _, s := range *status.Sinks {
		switch {
		case s.writes(eventsFile) && s.paused():
			return sinkListing{conflict: "A paused sink targets the events file.", fix: "Check sessionpipe sink list and resolve the paused sink before continuing."}, nil
		case s.writes(eventsFile) && s.tier() == 0:
			active = true
		case s.writes(eventsFile):
			var l sinkListing
			l.conflict = "A sessionpipe sink already writes this file at tier " + strconv.Itoa(s.tier()) + ", which carries words and paths; looptender reads only tier 0."
			l.fix = "Choose a separate private events file and check the list again."
			return l, nil
		case s.Name == sinkName:
			nameConflict.conflict, nameConflict.fix = "sessionpipe already has a sink named "+sinkName+" that writes somewhere else.", again
			if other, ok := strings.CutPrefix(s.URL, "file:"); ok && filepath.IsAbs(other) && s.tier() == 0 && !s.paused() {
				nameConflict.conflict = "sessionpipe already has a sink named " + sinkName + ", and it writes another file: " + strconv.Quote(other) + "."
				nameConflict.fix = "If you verify that the file is private and separate from setup files, you can reuse it. In " + strconv.Quote(cfgPath) + ", set sessionpipe.events_file to " + strconv.Quote(other) + ", and skip adding a sink. " + again
			}
		}
	}
	if active {
		return sinkListing{here: true}, nil
	}
	return nameConflict, nil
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
	if !separateEventsFile(eventsFile, cfgPath) {
		fmt.Fprintln(e.stdout, "Choose a separate events file before adding a sink.")
		return "", sinkTaken
	}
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
		return "", sinkTaken
	case before.conflict != "":
		fmt.Fprintf(e.stdout, "%s Nothing was changed there. Adding one of the same name would replace it.\n%s\n", before.conflict, before.fix)
		return "", sinkTaken
	case before.here:
		fmt.Fprintln(e.stdout, "sessionpipe already writes this events file. Nothing was changed there.")
		return "", sinkInPlace
	}
	if runtime.GOOS != "windows" && !eventsFileIsPrivate(eventsFile) {
		fmt.Fprintln(e.stdout, "Setup does not offer to add the sink: other users of this computer could read the events file in that folder. Use a private folder and a file without other links or shared write access, or leave --events-file out.")
		return "", sinkTaken
	}
	return program, sinkLeftToPerson
}

func offerSink(e env, p initPrompter, lookPath func(string) (string, error), eventsFile, cfgPath string) sinkResult {
	program, already := sinkToOffer(e, lookPath, eventsFile, cfgPath)
	if program == "" {
		return already
	}
	check := reviewSinkDestination(eventsFile)
	if check == nil {
		fmt.Fprintln(e.stdout, "Setup could not read the events folder; check it with: "+sinkList)
		return sinkTaken
	}
	fmt.Fprintf(e.stdout, "\nTo see the session, sessionpipe must write its events to a file. Setup can run this one command for you:\n\n  %s\n\n", sessionpipeSinkLine(eventsFile))
	printSinkFacts(e.stdout, eventsFile)
	if !p.terminal || !p.flush() || !p.canSeeTypedAhead() {
		fmt.Fprintln(e.stdout, "Not run. This terminal cannot discard earlier input.")
		return sinkLeftToPerson
	}
	fmt.Fprint(e.stdout, "\nRun it now? Type yes to run it; any other answer leaves it for you: ")
	answer, err := readInitLine(e.ctx, p.r)
	fmt.Fprintln(e.stdout)
	if err != nil || strings.TrimSpace(answer) != "yes" {
		fmt.Fprintln(e.stdout, "Not run. Nothing was changed in sessionpipe.")
		return sinkLeftToPerson
	}
	return runSinkAdd(e, program, eventsFile, cfgPath, check)
}

func reviewSinkDestination(eventsFile string) func() error {
	folder, folderErr := snapshot.Stat(filepath.Dir(eventsFile))
	file, fileErr := snapshot.Lstat(eventsFile)
	if folderErr != nil || (fileErr != nil && !errors.Is(fileErr, os.ErrNotExist)) {
		return nil
	}
	return func() error {
		current, err := snapshot.Stat(filepath.Dir(eventsFile))
		if err != nil || !os.SameFile(folder, current) {
			return errors.New("the events folder changed during review")
		}
		now, err := snapshot.Lstat(eventsFile)
		if file == nil && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil || file == nil || !os.SameFile(file, now) {
			return errors.New("the events file changed during review")
		}
		return nil
	}
}

func printSinkFacts(w io.Writer, eventsFile string) {
	fmt.Fprintf(w, "What it changes:  one entry named %s in sessionpipe's own configuration. Nothing else there is turned on.\n", sinkName)
	fmt.Fprintf(w, "The file:         %s\n", eventsFile)
	if runtime.GOOS == "windows" {
		fmt.Fprintln(w, "                  It stays on this computer. Setup cannot tell who else can read it there; doctor reports its access list.")
	} else {
		fmt.Fprintln(w, "                  The folder mode excludes other accounts. Check access lists yourself now and after any file or folder changes.")
	}
	fmt.Fprintf(w, "What it holds:    %s\n", sinkHolds)
	fmt.Fprintln(w, "How long:         sessionpipe may first write events it still has waiting, and adds to the file until you remove the sink.")
	fmt.Fprintln(w, "To undo it:       Run sessionpipe sink list first. Only if this setup added the sink,")
	fmt.Fprintln(w, "                  it still writes to this file and no other loop uses it, run")
	fmt.Fprintf(w, "                  %s\n", sinkUndo)
	fmt.Fprintln(w, "                  Keep shared or pre-existing files.")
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
	case listErr == nil && after.here && after.conflict == "":
		fmt.Fprintln(e.stdout, "Done: sessionpipe lists the sink. It writes the file with the next event.")
		return sinkInPlace
	case listErr == nil && after.conflict == "" && errors.As(runErr, &exit) && exit.ExitCode() > 0:
		fmt.Fprintf(e.stdout, "sessionpipe ended with code %d and does not list the sink, so it was not added. It was not tried again.\n", exit.ExitCode())
		return sinkNotAdded
	}
	fmt.Fprintln(e.stdout, "Whether sessionpipe added the sink is unknown. It was not tried again.")
	return sinkUnknown
}

func eventsFileIsPrivate(file string) bool {
	folder, err := os.Lstat(filepath.Dir(file))
	if err != nil || !folder.IsDir() || !config.OwnedByUser(folder) || folder.Mode().Perm()&0077 != 0 {
		return false
	}
	info, err := os.Lstat(file)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	id, ok := state.IdentityOf(info)
	return ok && id.Nlink == 1 && info.Mode().IsRegular() && config.OwnedByUser(info) && info.Mode().Perm()&0022 == 0
}

func sinkStep(result sinkResult) string {
	switch result {
	case sinkTaken, sinkNotAdded, sinkUnknown:
		return "Check the sink list and resolve the problem before continuing. Do not repeat an unconfirmed add."
	}
	return sinkManual
}

func separateEventsFile(file, cfgPath string) bool {
	path, err := canonicalFuturePath(file)
	if err != nil {
		return false
	}
	for _, target := range []string{cfgPath, filepath.Join(filepath.Dir(cfgPath), wakeTextFile)} {
		other, err := canonicalFuturePath(target)
		if err != nil || strings.EqualFold(strings.TrimRight(path, ". "), other) || runtime.GOOS == "windows" && strings.Contains(filepath.Base(path), ":") {
			return false
		}
		a, ea := snapshot.Stat(file)
		b, eb := snapshot.Stat(target)
		if ea == nil && eb == nil && os.SameFile(a, b) {
			return false
		}
	}
	return true
}
