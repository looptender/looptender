package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	iofs "io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/loopcontext"
	"github.com/looptender/looptender/internal/reply"
	"github.com/looptender/looptender/internal/session"
)

const (
	awayTextUnread  = "unreadable"
	awayTextPersons = "person_only"
	awayTextHidden  = "identifiers_off"
)

func awayAskCommand(e env, args []string) int {
	fs := flag.NewFlagSet("away ask", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	file := fs.String("question-file", "", "a plain text file holding the question")
	cfgPath := fs.String("c", "", configFlagHelp("the asking loop's configuration file"))
	asJSON := fs.Bool("json", false, "machine-readable result")
	urgent := fs.Bool("urgent", false, "also send the person's phone one fixed line, with no text, when the caps allow")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *file == "" {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		e.errf("%s", awayUsage)
		return exitUsage
	}
	if !configDefault(e, "away ask", fs, cfgPath) {
		return exitUsage
	}
	refuse := func(err error) int {
		e.errf("away ask refused: %v; nothing was queued and the loop is not held", err)
		return exitFailed
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return refuse(errors.New("the loop's configuration could not be read"))
	}
	if err := messagesCallerProblem(cfg); err != nil {
		return refuse(errors.New("only the loop's own session may ask for it"))
	}
	text, err := awayQuestionText(*file)
	if err != nil {
		return refuse(err)
	}
	dir, err := awayDir()
	if err != nil {
		return refuse(err)
	}
	_, _, project := awayProjectOf(cfg.Loop)
	q, again, err := away.Ask(dir, away.Asker{Loop: cfg.Loop.Name, Key: awayLoopKey(cfg.Loop), ProjectKey: project}, text, awayNow().UTC())
	switch {
	case errors.Is(err, away.ErrNotCovered):
		return refuse(fmt.Errorf("%w, so ask the person as you usually do", err))
	case errors.Is(err, iofs.ErrPermission):
		return refuse(errors.New("this session may not write Looptender's away folder, as in a sandbox that allows writes only inside the workspace; keep the question in your own notes"))
	case err != nil:
		return refuse(err)
	}
	note := ""
	if *urgent {
		note = awayUrgentNote(e.ctx, cfg, q.ID, again)
	}
	if *asJSON {
		return awayPrintJSON(e, struct {
			Question away.Question `json:"question"`
			Already  bool          `json:"already"`
			Note     string        `json:"note,omitempty"`
		}{q, again, note})
	}
	verb := "queued"
	if again {
		verb = "already queued"
	}
	if note == "" {
		fmt.Fprintf(e.stdout, "%s: %s for the person's return (%s). Nothing is held, woken or pushed; carry on with the work that does not need the answer.\n", verb, q.Question, q.ID)
		return exitOK
	}
	fmt.Fprintf(e.stdout, "%s: %s for the person's return (%s). Nothing is held or woken; carry on with the work that does not need the answer.\n%s.\n", verb, q.Question, q.ID, awayNoteTexts[note])
	return exitOK
}

func awayLoopKey(l config.Loop) string {
	path := session.CleanPath(l.StateDir)
	if path == "" {
		path = filepath.Clean(l.StateDir)
	}
	sum := sha256.Sum256([]byte("away-loop:" + path))
	return hex.EncodeToString(sum[:8])
}

func awayReadText(path string) (string, error) {
	f, info, err := awayOpenRegular(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if info.Size() > away.MaxQuestionBytes+2 {
		return "", away.ErrQuestionSize
	}
	b, err := io.ReadAll(io.LimitReader(f, away.MaxQuestionBytes+3))
	return string(b), err
}

func awayQuestionText(path string) (string, error) {
	raw, err := awayReadText(path)
	if errors.Is(err, away.ErrQuestionSize) {
		return "", err
	}
	if err != nil {
		return "", errors.New("the question file must be a plain file this session can read, not a link or a special file")
	}
	text := reply.Clean(strings.TrimSuffix(strings.TrimSuffix(raw, "\n"), "\r"))
	if err := reply.Validate(text); err != nil {
		if errors.Is(err, reply.ErrTooLong) || errors.Is(err, reply.ErrEmpty) {
			return "", away.ErrQuestionSize
		}
		return "", errors.New(strings.Replace(err.Error(), "the reply", "the question", 1))
	}
	return text, nil
}

func awayQueued(id string) ([]away.Question, bool) {
	dir, err := awayDir()
	if err != nil {
		return nil, false
	}
	queued, err := away.Questions(dir, id)
	return queued, err == nil
}

func awayQuestionGuard() string {
	if awayByPerson() {
		return ""
	}
	return awayTextPersons
}

func awayWithheldText(why string) string {
	if why == awayTextPersons {
		return "shown to the person only"
	}
	return "unreadable"
}

func awayShowQuestions(dir, id string, s away.Summary, withhold string) away.Summary {
	if len(s.Questions) == 0 {
		return s
	}
	queued, _ := away.Questions(dir, id)
	byID := map[string]away.Question{}
	for _, q := range queued {
		byID[q.Question] = q
	}
	for i := range s.Questions {
		row := &s.Questions[i]
		if withhold != "" {
			row.Withheld = withhold
			continue
		}
		q := byID[row.Question]
		text, err := awayReadText(away.QuestionPath(dir, q))
		if err != nil || away.QuestionDigest([]byte(text)) != q.Digest || reply.Validate(text) != nil {
			row.Withheld = awayTextUnread
			continue
		}
		row.Text = text
	}
	return s
}

func awayQuestionsText(b *strings.Builder, rows []away.QuestionRow) {
	for _, q := range rows {
		fmt.Fprintf(b, "  %s asks (%s, %s):\n", q.Loop, q.At.Local().Format("15:04"), q.Question)
		if q.Withheld != "" {
			fmt.Fprintf(b, "    (text %s)\n", awayWithheldText(q.Withheld))
		} else {
			for _, line := range strings.Split(q.Text, "\n") {
				fmt.Fprintf(b, "    | %s\n", line)
			}
		}
		fmt.Fprintf(b, "    answer it: looptender reply --loop %s\n", loopcontext.Quote(q.Loop))
	}
}

func awayDecisionProblem(id, memory, loop string) string {
	if !away.ValidID(id) {
		return "away_unknown"
	}
	dir, err := awayDir()
	if err != nil {
		return "away_unchecked"
	}
	r, err := away.Find(dir, id)
	if err != nil {
		return "away_unchecked"
	}
	if r == nil {
		return "away_unknown"
	}
	loops, err := awayLoops("")
	if err != nil {
		return "away_unchecked"
	}
	unread := r.ScopesProject() && slices.ContainsFunc(loops, func(l awayLoopRef) bool { return l.cfg == nil && (loop == "" || l.entry.Loop == loop) })
	for _, l := range awayInScope(*r, loops) {
		if l.repo == "" || (loop != "" && l.entry.Loop != loop) {
			continue
		}
		own, err := awayCortexMemory(l.repo)
		if err != nil {
			unread = true
			continue
		}
		if own == "" {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(own); err == nil && resolved == memory {
			return ""
		}
	}
	if unread {
		return "away_unchecked"
	}
	return "away_out_of_scope"
}

func awayUnnamedOn(memory, loop string, now time.Time) (id string, unknown bool) {
	dir, err := awayDir()
	if err != nil {
		return "", true
	}
	r, err := away.Load(dir)
	if err != nil {
		return "", true
	}
	if r == nil || !r.Standing(now) {
		return "", false
	}
	switch awayDecisionProblem(r.ID, memory, loop) {
	case "":
		return r.ID, false
	case "away_unchecked":
		return "", true
	}
	return "", false
}

func awayUnnamedText(id string, unknown bool) string {
	if unknown {
		return "The away state could not be read or checked, so whether an absence covers this decision is unknown; it was recorded without an away id."
	}
	if id == "" {
		return ""
	}
	return fmt.Sprintf("%s is on for this loop, and this decision was recorded without its id. If the person decided it, that is right. If you decided it for them, pass --away %s next time; the summary lists this one without the id.", id, id)
}

func awayEndedOf(id string, now time.Time) (string, time.Time, bool) {
	dir, err := awayDir()
	if err != nil {
		return "", time.Time{}, false
	}
	r, err := away.Find(dir, id)
	if err != nil || r == nil {
		return "", time.Time{}, false
	}
	if !r.Active() {
		return r.EndedBy, r.EndedAt, !r.EndedAt.After(now)
	}
	return r.Lapse(now)
}

func awayEndedDecisionText(id, by string, at time.Time) string {
	when := at.Local().Format("2006-01-02 15:04")
	if by == away.EndPerson {
		return fmt.Sprintf("%s ended at %s: the person is back. Ask them as usual.", id, when)
	}
	return fmt.Sprintf("%s ended at %s (%s): the absence no longer stands. Ask the person as usual.", id, when, awayEndedByText(by))
}

func awayEndedByText(by string) string {
	switch by {
	case away.EndTime:
		return "its end time passed"
	case away.EndCeiling:
		return "its ceiling passed"
	case away.EndAgent:
		return "ended from an agent's session"
	case away.EndStop:
		return "stopped"
	case away.EndUnseen:
		return "no channel took the start notice"
	}
	return "its record could not be read"
}
