package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/userdir"
)

const (
	agreementFileName      = "agreement.json"
	agreementSchemaVersion = 1
	agreementGoalLimit     = 300
	agreementDoneWhenLimit = 200
	agreementReadLimit     = 64 * 1024

	agreementPresetStandard = "standard"
	agreementPresetLocal    = "local"

	agreementStatusUnset     = "unset"
	agreementStatusConfirmed = "confirmed"
	agreementStatusChanged   = "changed outside a person's review"
	agreementStatusUnavail   = "unavailable"

	agreementSourcePreset = "preset"
	agreementFromTerminal = "terminal"
	agreementFromStudio   = "studio"
)

const projectAgreementUsage = "usage: looptender project agreement show [--project DIR] [--slug NAME] [--json]\n       looptender project agreement set [--project DIR] [--slug NAME] [--preset standard|local] [--goal TEXT] [--done-when TEXT] [--json]"

var errAgreementNotPerson = errors.New("setting a project's working agreement is a person's action; run it from an ordinary terminal outside BB, with no supervised-loop marker")

var errAgreementHandsOff = errors.New("the Hands-off preset is not built yet; choose standard or local")

var (
	errAgreementCheckout     = errors.New("the Cortex project folder holds a Git checkout (.git)")
	errAgreementLinkedFolder = errors.New("a folder on the path is a link or not a plain folder")
	errAgreementNotRegular   = errors.New("the file is a link or not a regular file")
	errAgreementTooLarge     = errors.New("the file is larger than 64 KiB")
	errAgreementBusy         = errors.New("another command is changing this working agreement; try again")
	errAgreementUnconfirmed  = errors.New("agreement.json was written, but the record of the person's confirmation was not")
)

type agreementFolder interface {
	read(name string) ([]byte, error)
	mkdir(name string) error
	replace(name string, data []byte) error
	publish(name string, data []byte) (bool, error)
	lock(name string) (func(), error)
	usable(name string) error
	close()
}

func pinnedRelative(base, path string) (string, error) {
	if !filepath.IsAbs(base) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", errors.New("the folder is not a clean absolute path")
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("the folder is not under its trusted base")
	}
	if rel == "." {
		return "", nil
	}
	return rel, nil
}

func agreementPersonCheck() bool { return agreementPersonCheckOn(runtime.GOOS) }

func agreementPersonCheckOn(goos string) bool {
	if goos == "darwin" || goos == "linux" {
		return reviewLevelByPerson()
	}
	return enrollByPerson()
}

func productionAgreementDigestDir() (string, error) {
	base, err := userdir.StateHome()
	if err != nil {
		return "", err
	}
	canon, err := canonicalFuturePath(base)
	if err != nil {
		return "", err
	}
	return filepath.Join(canon, userdir.DirName(), "agreements"), nil
}

var (
	agreementByPerson  = agreementPersonCheck
	agreementDigestDir = productionAgreementDigestDir
	agreementInput     = func() io.Reader { return os.Stdin }
	agreementNow       = time.Now
)

type agreementItem struct {
	Value      string `json:"value"`
	EveryHours int    `json:"everyHours,omitempty"`
	Source     string `json:"source"`
}

type agreementOutside struct {
	PaidCalls   agreementItem `json:"paidCalls"`
	Production  agreementItem `json:"production"`
	Credentials agreementItem `json:"credentials"`
	Publishing  agreementItem `json:"publishing"`
	Network     agreementItem `json:"network"`
}

type agreementItems struct {
	Pushing agreementItem    `json:"pushing"`
	Merging agreementItem    `json:"merging"`
	Outside agreementOutside `json:"outsideTheProject"`
	Lanes   agreementItem    `json:"lanes"`
}

type agreementRecord struct {
	SchemaVersion int            `json:"schemaVersion"`
	Project       string         `json:"project"`
	Preset        string         `json:"preset"`
	Goal          string         `json:"goal,omitempty"`
	DoneWhen      string         `json:"doneWhen,omitempty"`
	Items         agreementItems `json:"items"`
	AnsweredBy    string         `json:"answeredBy"`
	AnsweredAt    string         `json:"answeredAt"`
	AnsweredFrom  string         `json:"answeredFrom"`
}

type agreementDigest struct {
	SchemaVersion int    `json:"schemaVersion"`
	Project       string `json:"project"`
	SHA256        string `json:"sha256"`
	ConfirmedBy   string `json:"confirmedBy"`
	ConfirmedAt   string `json:"confirmedAt"`
	ConfirmedFrom string `json:"confirmedFrom"`
}

type agreementAnswers struct {
	Preset, Goal, DoneWhen string
}

type agreementShowReport struct {
	SchemaVersion int              `json:"schemaVersion"`
	Project       string           `json:"project"`
	Status        string           `json:"status"`
	Reason        string           `json:"reason,omitempty"`
	Unreadable    bool             `json:"unreadable,omitempty"`
	ConfirmedAt   string           `json:"confirmedAt,omitempty"`
	Agreement     *agreementRecord `json:"agreement,omitempty"`
}

func agreementPreset(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case agreementPresetStandard:
		return agreementPresetStandard, nil
	case agreementPresetLocal, "local-only", "local_only":
		return agreementPresetLocal, nil
	case "hands-off", "hands_off", "handsoff":
		return "", errAgreementHandsOff
	}
	return "", errors.New("the preset is standard or local")
}

func agreementTextProblem(name, s string, limit int) error {
	if !utf8.ValidString(s) {
		return fmt.Errorf("%s must be UTF-8 text", name)
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return fmt.Errorf("%s must be one line of text", name)
		}
	}
	if len(s) > limit {
		return fmt.Errorf("%s is %d bytes; at most %d", name, len(s), limit)
	}
	return nil
}

func validAgreementAnswers(a agreementAnswers) (agreementAnswers, error) {
	preset, err := agreementPreset(a.Preset)
	if err != nil {
		return agreementAnswers{}, err
	}
	out := agreementAnswers{Preset: preset, Goal: strings.TrimSpace(a.Goal), DoneWhen: strings.TrimSpace(a.DoneWhen)}
	if err := agreementTextProblem("the goal", out.Goal, agreementGoalLimit); err != nil {
		return agreementAnswers{}, err
	}
	if err := agreementTextProblem("done when", out.DoneWhen, agreementDoneWhenLimit); err != nil {
		return agreementAnswers{}, err
	}
	return out, nil
}

func buildAgreement(slug string, a agreementAnswers, now time.Time, from string) agreementRecord {
	preset := func(v string) agreementItem { return agreementItem{Value: v, Source: agreementSourcePreset} }
	items := agreementItems{
		Pushing: agreementItem{Value: "batched", EveryHours: 4, Source: agreementSourcePreset},
		Merging: preset("person"),
		Outside: agreementOutside{
			PaidCalls:   preset("none"),
			Production:  preset("none"),
			Credentials: preset("none"),
			Publishing:  preset("none"),
			Network:     preset("default_set"),
		},
		Lanes: preset("follow_coordinator"),
	}
	if a.Preset == agreementPresetLocal {
		items.Pushing = preset("on_request")
		items.Outside.Network = preset("provider_only")
	}
	return agreementRecord{
		SchemaVersion: agreementSchemaVersion,
		Project:       slug,
		Preset:        a.Preset,
		Goal:          a.Goal,
		DoneWhen:      a.DoneWhen,
		Items:         items,
		AnsweredBy:    "person",
		AnsweredAt:    now.UTC().Format(time.RFC3339),
		AnsweredFrom:  from,
	}
}

func agreementTempSuffix() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func agreementWriteAll(write func([]byte) (int, error), data []byte) error {
	for len(data) > 0 {
		n, err := write(data)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(data) {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func agreementReason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

func agreementDigestFolder(create bool) (agreementFolder, error) {
	dir, err := agreementDigestDir()
	if err != nil {
		return nil, err
	}
	return openAgreementFolder(dir, create)
}

func agreementProjectFolder(projectDir string) (agreementFolder, error) {
	return openAgreementFolder(projectDir, false)
}

func writeAgreement(projectDir string, rec agreementRecord, exclusive bool) (bool, error) {
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return false, err
	}
	data = append(data, '\n')
	sum := sha256.Sum256(data)
	digest, err := json.MarshalIndent(agreementDigest{
		SchemaVersion: agreementSchemaVersion,
		Project:       rec.Project,
		SHA256:        hex.EncodeToString(sum[:]),
		ConfirmedBy:   rec.AnsweredBy,
		ConfirmedAt:   rec.AnsweredAt,
		ConfirmedFrom: rec.AnsweredFrom,
	}, "", "  ")
	if err != nil {
		return false, err
	}
	proj, err := agreementProjectFolder(projectDir)
	if err != nil {
		return false, fmt.Errorf("the Cortex project folder: %s; nothing written", agreementReason(err))
	}
	defer proj.close()
	dig, err := agreementDigestFolder(true)
	if err != nil {
		return false, fmt.Errorf("the confirmation folder: %s; nothing written", agreementReason(err))
	}
	defer dig.close()
	unlock, err := dig.lock(rec.Project + ".lock")
	if err != nil {
		return false, fmt.Errorf("%s; nothing written", agreementReason(err))
	}
	defer unlock()
	if err := dig.usable(rec.Project + ".json"); err != nil {
		return false, fmt.Errorf("the confirmation record: %s; nothing written", agreementReason(err))
	}
	if exclusive {
		created, err := proj.publish(agreementFileName, data)
		if err != nil {
			return false, fmt.Errorf("agreement.json: %s; nothing written", agreementReason(err))
		}
		if !created {
			return false, nil
		}
	} else if err := proj.replace(agreementFileName, data); err != nil {
		return false, fmt.Errorf("agreement.json: %s; nothing written", agreementReason(err))
	}
	if err := dig.replace(rec.Project+".json", append(digest, '\n')); err != nil {
		return false, fmt.Errorf("%w (%s), so show reports it as changed outside a person's review; run set again", errAgreementUnconfirmed, agreementReason(err))
	}
	return true, nil
}

func agreementShow(projectDir, slug string) agreementShowReport {
	rep := agreementShowReport{SchemaVersion: agreementSchemaVersion, Project: slug, Status: agreementStatusUnset}
	unavailable := func(what string, err error) agreementShowReport {
		rep.Status, rep.Reason, rep.Agreement, rep.Unreadable = agreementStatusUnavail, what+": "+agreementReason(err), nil, false
		return rep
	}
	proj, err := agreementProjectFolder(projectDir)
	if err != nil {
		return unavailable("the Cortex project folder", err)
	}
	defer proj.close()
	data, err := proj.read(agreementFileName)
	if errors.Is(err, fs.ErrNotExist) {
		return rep
	}
	if err != nil {
		return unavailable("agreement.json", err)
	}
	rep.Status = agreementStatusChanged
	var rec agreementRecord
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&rec) != nil || rec.SchemaVersion != agreementSchemaVersion {
		rep.Unreadable = true
	} else {
		rep.Agreement = &rec
	}
	dig, err := agreementDigestFolder(false)
	if errors.Is(err, fs.ErrNotExist) {
		return rep
	}
	if err != nil {
		return unavailable("the confirmation folder", err)
	}
	defer dig.close()
	raw, err := dig.read(slug + ".json")
	if errors.Is(err, fs.ErrNotExist) {
		return rep
	}
	if err != nil {
		return unavailable("the confirmation record", err)
	}
	var d agreementDigest
	if json.Unmarshal(raw, &d) != nil {
		return rep
	}
	sum := sha256.Sum256(data)
	if d.SHA256 == hex.EncodeToString(sum[:]) && !rep.Unreadable {
		rep.Status = agreementStatusConfirmed
		rep.ConfirmedAt = d.ConfirmedAt
	}
	return rep
}

func agreementPresetLabel(p string) string {
	switch p {
	case agreementPresetStandard:
		return "Standard"
	case agreementPresetLocal:
		return "Local only"
	}
	return p
}

func agreementItemText(i agreementItem) string {
	v := i.Value
	switch {
	case v == "batched" && i.EveryHours > 0:
		v = fmt.Sprintf("batched, at most once every %d hours", i.EveryHours)
	case v == "default_set":
		v = "default set (model provider, the project's Git remote, package registries)"
	case v == "provider_only":
		v = "model provider only"
	}
	return fmt.Sprintf("%s (%s)", v, i.Source)
}

func printAgreementItems(w io.Writer, rec agreementRecord) {
	goal := rec.Goal
	if goal == "" {
		goal = "decide later"
	}
	fmt.Fprintf(w, "  Preset: %s\n  Goal: %s\n", agreementPresetLabel(rec.Preset), goal)
	if rec.DoneWhen != "" {
		fmt.Fprintf(w, "  Done when: %s\n", rec.DoneWhen)
	}
	it := rec.Items
	fmt.Fprintf(w, "  Pushing: %s\n  Merging: %s\n  Outside the project:\n", agreementItemText(it.Pushing), agreementItemText(it.Merging))
	fmt.Fprintf(w, "    Paid calls: %s\n    Production: %s\n    Credentials and secrets: %s\n    Publishing or copying to another project: %s\n    Network: %s\n",
		agreementItemText(it.Outside.PaidCalls), agreementItemText(it.Outside.Production), agreementItemText(it.Outside.Credentials), agreementItemText(it.Outside.Publishing), agreementItemText(it.Outside.Network))
	fmt.Fprintf(w, "  Lanes: %s\n", agreementItemText(it.Lanes))
}

func agreementQuestionText(slug string) string {
	return "Working agreement for " + slug + `

  1. Standard (recommended)
     Agents work on their own branch and push in batches, at most once
     every 4 hours. You merge. Project content goes only to your model
     provider, the project's Git remote and package registries for
     installs and tests. No paid calls, no production changes, no
     credentials, nothing published or copied to another project.
  2. Local only: the same, but nothing is pushed until you ask, and
     the network is your model provider only.

On a hosted project, a push or pull request can build and deploy by
itself and use your host's build minutes or deployment quota; batching
keeps that down. Turning previews off is a setting in your host that
only you change. You can change the agreement later with
looptender project agreement set.

`
}

const agreementGoalQuestion = `
Goal: what should be true when this is done, and the command that
proves it? (Enter to decide later; the agent will ask.)
`

func askAgreement(p initPrompter, slug string) (agreementAnswers, error) {
	fmt.Fprint(p.e.stdout, agreementQuestionText(slug))
	var preset string
	if _, err := p.valid("Choose 1-2", "1", false, func(s string) error {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "1", agreementPresetStandard:
			preset = agreementPresetStandard
		case "2", agreementPresetLocal:
			preset = agreementPresetLocal
		case "3", "hands-off":
			return errors.New("choose 1 or 2; the Hands-off preset is not built yet")
		default:
			return errors.New("choose 1 or 2")
		}
		return nil
	}); err != nil {
		return agreementAnswers{}, err
	}
	fmt.Fprint(p.e.stdout, agreementGoalQuestion)
	goal, err := p.valid("Goal", "decide later", false, func(s string) error {
		if s == "decide later" {
			return nil
		}
		return agreementTextProblem("the goal", strings.TrimSpace(s), agreementGoalLimit)
	})
	if err != nil {
		return agreementAnswers{}, err
	}
	if goal == "decide later" {
		goal = ""
	}
	return agreementAnswers{Preset: preset, Goal: goal}, nil
}

func projectCommand(e env, args []string) int {
	if len(args) > 0 && args[0] == "name" {
		return projectNameCommand(e, args[1:])
	}
	if len(args) == 0 || args[0] != "agreement" {
		e.errf("%s", projectAgreementUsage)
		return exitUsage
	}
	rest := args[1:]
	if len(rest) == 0 {
		e.errf("%s", projectAgreementUsage)
		return exitUsage
	}
	switch rest[0] {
	case "show":
		return projectAgreementShow(e, rest[1:])
	case "set":
		return projectAgreementSet(e, rest[1:])
	}
	e.errf("%s", projectAgreementUsage)
	return exitUsage
}

func resolveAgreementProject(e env, verb string, project string, projectVisited bool, slug string, slugVisited bool) (string, string, bool) {
	proj, err := resolveCortexProject(project, projectVisited, slug, slugVisited)
	if err != nil {
		e.errf("project agreement %s: %s", verb, formatCortexErr(err, false, "project could not be resolved"))
		return "", "", false
	}
	if !proj.Registered {
		e.errf("project agreement %s: project %s is not registered with Cortex; run looptender cortex init first; nothing written", verb, proj.Slug)
		return "", "", false
	}
	return filepath.Join(proj.ProjectsBase, proj.Slug), proj.Slug, true
}

func projectAgreementShow(e env, args []string) int {
	fl := flag.NewFlagSet("project agreement show", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	project := fl.String("project", "", "project directory (defaults to working directory)")
	slug := fl.String("slug", "", "registered Cortex project slug")
	asJSON := fl.Bool("json", false, "machine-readable JSON report")
	if err := fl.Parse(args); err != nil || fl.NArg() != 0 {
		e.errf("%s", projectAgreementUsage)
		return exitUsage
	}
	visited := map[string]bool{}
	fl.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	dir, name, ok := resolveAgreementProject(e, "show", *project, visited["project"], *slug, visited["slug"])
	if !ok {
		return exitUsage
	}
	rep := agreementShow(dir, name)
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(rep) != nil || rep.Status == agreementStatusUnavail {
			return exitFailed
		}
		return exitOK
	}
	switch rep.Status {
	case agreementStatusUnset:
		fmt.Fprintf(e.stdout, "Working agreement for %s: unset. Agents follow the shared defaults, which match Standard. A person sets it with looptender project agreement set.\n", name)
		return exitOK
	case agreementStatusConfirmed:
		fmt.Fprintf(e.stdout, "Working agreement for %s: confirmed by a person at %s.\n", name, rep.ConfirmedAt)
	case agreementStatusUnavail:
		fmt.Fprintf(e.stdout, "Working agreement for %s: unavailable (%s). It is not unset; check the file and folder, then run show again.\n", name, rep.Reason)
		return exitFailed
	default:
		fmt.Fprintf(e.stdout, "Working agreement for %s: %s. agreement.json differs from what a person last confirmed; a person runs looptender project agreement set to confirm or replace it.\n", name, rep.Status)
	}
	if rep.Agreement == nil {
		fmt.Fprintln(e.stdout, "  agreement.json could not be read.")
		return exitOK
	}
	printAgreementItems(e.stdout, *rep.Agreement)
	fmt.Fprintf(e.stdout, "  Answered: %s, from %s\n", rep.Agreement.AnsweredAt, rep.Agreement.AnsweredFrom)
	return exitOK
}

func projectAgreementSet(e env, args []string) int {
	fl := flag.NewFlagSet("project agreement set", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	project := fl.String("project", "", "project directory (defaults to working directory)")
	slug := fl.String("slug", "", "registered Cortex project slug")
	preset := fl.String("preset", "", "standard or local")
	goal := fl.String("goal", "", "optional goal, at most 300 bytes")
	doneWhen := fl.String("done-when", "", "optional: how we will know, at most 200 bytes")
	asJSON := fl.Bool("json", false, "machine-readable JSON report")
	if err := fl.Parse(args); err != nil || fl.NArg() != 0 {
		e.errf("%s", projectAgreementUsage)
		return exitUsage
	}
	visited := map[string]bool{}
	fl.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	if !agreementByPerson() {
		e.errf("project agreement set refused, nothing written: %v", errAgreementNotPerson)
		return exitFailed
	}
	given := visited["preset"] || visited["goal"] || visited["done-when"]
	if (given || *asJSON) && !visited["preset"] {
		e.errf("project agreement set: --preset standard|local is required with --goal, --done-when or --json; nothing written")
		return exitUsage
	}
	answers := agreementAnswers{Preset: *preset, Goal: *goal, DoneWhen: *doneWhen}
	if given {
		if _, err := validAgreementAnswers(answers); err != nil {
			e.errf("project agreement set: %v; nothing written", err)
			return exitUsage
		}
	}
	dir, name, ok := resolveAgreementProject(e, "set", *project, visited["project"], *slug, visited["slug"])
	if !ok {
		return exitUsage
	}
	if !given {
		input := agreementInput()
		p := initPrompter{e: e, r: bufio.NewReader(input), terminal: initInputIsTerminal(input)}
		if f, ok := input.(*os.File); ok && p.terminal {
			p.tty = f
		}
		var err error
		if answers, err = askAgreement(p, name); err != nil {
			msg := strings.TrimSuffix(err.Error(), "; no setup written")
			if strings.HasPrefix(msg, "input ended") {
				msg = "input ended before an answer (give --preset for scripts)"
			}
			e.errf("project agreement set: %s; nothing written", msg)
			return exitUsage
		}
	}
	answers, err := validAgreementAnswers(answers)
	if err != nil {
		e.errf("project agreement set: %v; nothing written", err)
		return exitUsage
	}
	rec := buildAgreement(name, answers, agreementNow(), agreementFromTerminal)
	if _, err := writeAgreement(dir, rec, false); err != nil {
		e.errf("project agreement set: %v", err)
		return exitFailed
	}
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(agreementShow(dir, name)) != nil {
			return exitFailed
		}
		return exitOK
	}
	fmt.Fprintf(e.stdout, "Working agreement for %s written and confirmed.\n", name)
	printAgreementItems(e.stdout, rec)
	return exitOK
}
