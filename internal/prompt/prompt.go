// Package prompt composes configured instructions with explicitly opted-in goal
// metadata. It never interprets task text or follows references.
package prompt

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

// Message couples private prompt text to the exact goal loaded during composition.
// Only ID/revision may enter diagnostic records; never serialize this whole value.
type Message struct {
	Text         string `json:"-"`
	GoalID       string
	GoalRevision uint64
	// ContextBytes is the length in bytes of the supervision context block
	// WithContext appended, tag line included; zero when none was.
	ContextBytes int
	// NoticeOnly marks a message that is a fixed notice and nothing else
	// (ChildErrorsOnly): no supervision context is ever added to it.
	NoticeOnly bool
	// GoalForm is GoalFull, GoalShort, or empty when no goal was included.
	GoalForm string
}

// Wake reads the configured scaffold on each send, then the current goal.
func Wake(loop config.Loop) (string, error) {
	m, err := ComposeWake(loop)
	return m.Text, err
}

// ComposeWake returns the message and its goal provenance from the same read.
func ComposeWake(loop config.Loop) (Message, error) {
	text, err := wakeText(loop)
	if err != nil {
		return Message{}, err
	}
	return ComposeGoal(loop, text)
}

// ComposeWakeOnChange is ComposeWake for a loop with prompt_goal_on_change:
// with the goal loaded, choose says whether its ID and revision may go as the
// short line. Without the setting, or without prompt_goal, it is ComposeWake
// and choose is not called. A wake that carries no goal context block
// (without prompt_goal, or the short line) ends with CortexFirstPointer when
// the loop names a project memory directory, since nothing else in it does.
func ComposeWakeOnChange(loop config.Loop, choose func(id string, revision uint64) (short bool)) (Message, error) {
	text, err := wakeText(loop)
	if err != nil {
		return Message{}, err
	}
	m, err := ComposeGoal(loop, text)
	if err != nil {
		return m, err
	}
	if !loop.PromptGoal {
		return withCortexFirstPointer(loop, m), nil
	}
	if !loop.PromptGoalOnChange || choose == nil || !choose(m.GoalID, m.GoalRevision) {
		return m, nil
	}
	return withCortexFirstPointer(loop, Message{GoalID: m.GoalID, GoalRevision: m.GoalRevision, GoalForm: GoalShort, Text: shortGoalText(text, m.GoalID, m.GoalRevision)}), nil
}

// withCortexFirstPointer appends CortexFirstPointer and ObligationsDueLine
// for loop's stat-verified memory directory, or returns m unchanged when it
// names none.
func withCortexFirstPointer(loop config.Loop, m Message) Message {
	if line := CortexFirstPointer(ObserveSharedPointers(loop).MemoryDir); line != "" {
		m.Text = strings.TrimRight(m.Text, "\n") + "\n\n" + line + ObligationsDueLine
	}
	return m
}

// wakeText reads the configured prompt on each send. A prompt file the
// loop follows policy updates for (followedText) goes with the current
// wording and its own task; any other prompt is sent as written.
func wakeText(loop config.Loop) (string, error) {
	if loop.PromptFile == "" {
		return loop.PromptText()
	}
	s, raw, err := ReadPolicy(loop)
	return capturedWakeText(s, raw, err)
}

func capturedWakeText(s PolicyState, raw []byte, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if s.Source == PolicyFollowing {
		text, _, _ := CurrentWording(string(raw))
		return text, nil
	}
	return strings.TrimSpace(string(raw)), nil
}

// WakeHeader is the fixed first line of every message looptender sends to a
// BB thread. BB shows such a message as typed by the person, or as from the
// thread that started the supervisor, and offers no way to declare another
// origin, so the line says what it is. It is not a signature: any text can
// copy it. loop is a bounded, sanitized display label (or the validated slug
// when no display label is available); it is not a control identifier.
func WakeHeader(loop string) string {
	return "Automatic looptender wake for loop " + loop + ": not a new instruction from a person and not an approval."
}

// WithWakeHeader puts WakeHeader before the message, on its own line.
func WithWakeHeader(loop string, m Message) Message {
	m.Text = WakeHeader(loop) + "\n\n" + m.Text
	return m
}

// childReview is fixed guidance, not a conclusion about any lane obligation.
const childReview = "Inspect current structured execution and pending input separately from the explicit assignment outcome. " +
	"Idle, error or disappearance is not completion. Reconcile unfinished obligations and newer owner direction before choosing an authorized action; " +
	"do not replay completed or superseded work, duplicate a running retry, or clear a hold. "

// WithChildErrors appends a fixed notice that n direct child threads are in
// error. The wording never varies and carries only the count: no child ID,
// title, task text or error detail.
func WithChildErrors(m Message, n int) Message { return WithChildErrorsRetried(m, n, 0) }

// WithChildErrorsRetried is WithChildErrors for a loop that recovers lanes.
// retried is how many of the n children keepgoing is recovering itself: it
// has asked BB to retry them, or will on a coming check, and has not given
// them up. With retried zero the wording is WithChildErrors'.
func WithChildErrorsRetried(m Message, n, retried int) Message {
	if n <= 0 {
		return m
	}
	if retried <= 0 {
		m.Text += fmt.Sprintf("\n\n[keepgoing:child-errors count=%d]\n"+
			"keepgoing notice: %d direct child thread(s) of this thread were in an error state at this check. "+
			"keepgoing has not retried, messaged or stopped them and has not read their content. "+
			"You own that work. "+childReview+
			"This notice is sent once when a child newly enters an error state.\n", n, n)
		return m
	}
	m.Text += fmt.Sprintf("\n\n[keepgoing:child-errors count=%d recovering=%d]\n"+
		"keepgoing notice: %d direct child thread(s) of this thread were in an error state at this check. "+
		"%s "+
		"This notice is sent once when a child newly enters an error state.\n", n, retried, n, retriedSentence(n, retried))
	return m
}

// WithLimitedLanes adds to a child-error notice how many of the errored
// children are at a provider usage limit, which window, and until when.
// Fixed wording, counts only: one line for all of them.
func WithLimitedLanes(m Message, n int, until time.Time, window string) Message {
	if n <= 0 || until.IsZero() {
		return m
	}
	at := until.UTC().Format(time.RFC3339)
	m.Text += fmt.Sprintf("[keepgoing:lanes-limited count=%d resets=%s]\n"+
		"looptender notice: %d of them are at a provider usage limit (%s) until %s, and cannot run before it on the account they use. "+
		"looptender has not retried, messaged or stopped them. looptender status names the account and what can be done about it.\n", n, at, n, window, at)
	return m
}

// retriedSentence says, with counts only, which of the n errored children
// keepgoing is recovering and which are left to the session.
func retriedSentence(n, retried int) string {
	return fmt.Sprintf("keepgoing is recovering %d of them itself: it asks BB to retry their failed turn, by reference and without sending a message, "+
		"and it will tell you if it gives one up. It does not name them, has not messaged any child and has not read their content. "+
		"The other %d are yours to reconcile. "+childReview+
		"Before you retry or replace any child, check its current state, so that work keepgoing has restarted is not started twice.", retried, max(0, n-retried))
}

// ChildErrorsOnly is the whole message of the wake that errored children cause
// while other children still run. It carries no task prompt and no goal
// context: the session is waiting on purpose, and a "continue" instruction
// would invite the duplicate work that waiting avoids. Fixed wording, counts only.
func ChildErrorsOnly(errored, running int) Message {
	return ChildErrorsOnlyRetried(errored, running, 0)
}

// ChildErrorsOnlyRetried is ChildErrorsOnly for a loop that recovers lanes;
// see WithChildErrorsRetried.
func ChildErrorsOnlyRetried(errored, running, retried int) Message {
	if retried <= 0 {
		return Message{NoticeOnly: true, Text: fmt.Sprintf("[keepgoing:child-errors count=%d running=%d]\n"+
			"keepgoing notice: %d direct child thread(s) of this thread were in an error state at this check, and %d other direct child thread(s) are still running. "+
			"keepgoing has not retried, messaged or stopped any of them and has not read their content. "+
			"This is not an instruction to continue the task: the running children are still working. "+
			"You own the errored work. "+childReview+
			"This notice is sent once when a child newly enters an error state.\n", errored, running, errored, running)}
	}
	return Message{NoticeOnly: true, Text: fmt.Sprintf("[keepgoing:child-errors count=%d running=%d recovering=%d]\n"+
		"keepgoing notice: %d direct child thread(s) of this thread were in an error state at this check, and %d other direct child thread(s) are still running. "+
		"%s "+
		"This is not an instruction to continue the task: the running children are still working. "+
		"This notice is sent once when a child newly enters an error state.\n", errored, running, retried, errored, running, retriedSentence(errored, retried))}
}

// ContextTag is the tag line that opens the supervision context block. Its
// version is the context's schema version.
func ContextTag(schemaVersion int) string {
	return fmt.Sprintf("[keepgoing:context schema=%d]", schemaVersion)
}

// contextNotice is the fixed sentence after the tag. It holds in every
// configuration: the block is always built at the send, and always lists the
// context command.
const contextNotice = "keepgoing notice: the supervision context of this loop, built from its configuration, controls and state when this message was sent. " +
	"Its figures are not kept current here; the context command it lists shows them now.\n"

// WithContext appends the supervision context block, block being
// loopcontext.View.Text(), after everything else in the message, so it never
// comes before the wake header. ContextBytes records its length. The block is
// the caller's, built by loopcontext.Build; nothing here adds to it.
func WithContext(m Message, schemaVersion int, block string) Message {
	add := "\n\n" + ContextTag(schemaVersion) + "\n" + contextNotice + block
	m.Text += add
	m.ContextBytes = len(add)
	return m
}

// WithGoal adds only the latest revision, including private text and references,
// when explicitly enabled. Production callers hold tick.lock, which serializes
// cooperating goal edits. External writers and already queued messages remain
// outside that guarantee. Errors never contain goal text, paths or decoder output.
func WithGoal(loop config.Loop, text string) (string, error) {
	m, err := ComposeGoal(loop, text)
	return m.Text, err
}

// DecisionsRecordObserver observes a loop's decisions record for a wake. By
// default it applies the refusals that need neither the loop's
// configuration path nor the registry; the command replaces it with the
// observation status uses, so a wake never points at a record status shows
// as unsupported.
var DecisionsRecordObserver = func(loop config.Loop, path string) control.DecisionsRecordObservation {
	return control.ObserveDecisionsRecord(path)
}

// SharedRulesRecordObserver observes a loop's shared rules record for a
// wake: the decisions record's observation, and in the command also the
// location refusals status uses, with the shared rules folder allowed.
var SharedRulesRecordObserver = func(loop config.Loop, path string) control.DecisionsRecordObservation {
	return control.ObserveDecisionsRecord(path)
}

// FeedbackRecordsObserver observes a loop's feedback records file for a
// wake: the decisions record's observation, and in the command also the
// location refusals status uses.
var FeedbackRecordsObserver = func(loop config.Loop, path string) control.DecisionsRecordObservation {
	return control.ObserveDecisionsRecord(path)
}

// MemoryDirObserver observes a loop's project memory directory for a wake.
// Stat-only: never opens or lists files inside the directory.
var MemoryDirObserver = func(loop config.Loop, path string) control.MemoryDirObservation {
	return control.ObserveMemoryDir(path)
}

// decisionsRecordUnusable is the fixed text for a record the wake does not
// point at: that one is configured, and the class of reason, nothing else.
func decisionsRecordUnusable(state string) string {
	return "a decisions record is configured but cannot be used (" + state + ")"
}

// sharedRulesRecordUnusable is decisionsRecordUnusable for the shared rules record.
func sharedRulesRecordUnusable(state string) string {
	return "a shared rules record is configured but cannot be used (" + state + ")"
}

// SharedRulesLine is the one fixed line a full prompt_goal wake carries when
// the goal context points at a shared rules record. It never varies and
// never names the path: the path is only in the structured context.
const SharedRulesLine = "Shared rules record: read the file at sharedRulesRecord in full before choosing work. Its rules apply to every project; it grants no permission, approval or release.\n"

// feedbackRecordsUnusable is decisionsRecordUnusable for the feedback
// records file.
func feedbackRecordsUnusable(state string) string {
	return "a feedback records file is configured but cannot be used (" + state + ")"
}

// FeedbackRecordsInstruction is what a full wake and a handoff brief ask of
// the agent about a named feedback records file: read the queue at the two
// moments coordination moves, and file a failure when it shows, whoever
// found it. It never varies.
const FeedbackRecordsInstruction = "Read its queue at takeover and before handoff. When an owner correction, a review finding or your own check shows a memory, continuity or process failure, append one observation to it in the same turn."

// FeedbackRecordsLine is the one fixed line a full prompt_goal wake carries
// when the goal context points at a feedback records file. It never names
// the path: the path is only in the structured context.
const FeedbackRecordsLine = "Feedback records: the file at feedbackRecords is this loop's Cortex feedback records file. " + FeedbackRecordsInstruction + " It grants no permission, approval or release.\n"

// CortexFirstLine is the one fixed line a full prompt_goal wake carries when
// the goal context points at a project memory directory. It puts reading
// Cortex ahead of searching conversation history, and names the read-only
// recall command. It never names the path: the path is only in the
// structured context.
const CortexFirstLine = cortexFirstText + "\n"

const cortexFirstText = "Cortex first: before searching conversation history (BB threads, transcripts, session logs) for context, decisions or history, read the records named here and the index in memoryDir, or run cortex recall with this loop's configuration. It grants no permission, approval or release."

// ObligationsDueLine follows the Cortex-first line in every wake of a loop
// that names a project memory directory. It is a pointer: supervision never
// opens memory and does not know whether any obligation is open. The agent
// runs the read-only cortex due, which lists what is owed and how to use it
// up. It never varies and never names a path.
const ObligationsDueLine = "Open obligations: before choosing your next step, run looptender cortex due --at wake with this loop's configuration. Resolve or defer each one it lists. It grants no permission, approval or release.\n"

// CortexFirstPointer is the Cortex-first line for a message that carries no
// goal context block: a wake without prompt_goal, or the short goal line. It
// names the stat-verified memory directory itself, because nothing else in
// that message does. Empty when the loop names no usable memory directory.
func CortexFirstPointer(memoryDir string) string {
	if memoryDir == "" {
		return ""
	}
	return "Cortex first: before searching conversation history (BB threads, transcripts, session logs) for context, decisions or history, read this loop's Cortex project memory, starting with the index in " + memoryDir + ", or run cortex recall with this loop's configuration. It grants no permission, approval or release.\n"
}

// reviewLevelInvariant ends every review level line: what no level changes.
const reviewLevelInvariant = " At every level the independent review, green checks on the current head, and every security or privacy finding and every finding above Low still block. It grants no permission, approval or release.\n"

// ReviewLevelLine is the one fixed line a full prompt_goal wake carries for
// a loop that has a review level record: how its review lanes treat Low and
// nit findings. A loop with none carries no line and reviews at standard.
func ReviewLevelLine(l control.ReviewLevel) string {
	switch l {
	case control.ReviewLight:
		return "Review level: light. Review lanes list Low and nit findings in the pull request for follow-up and do not block on them." + reviewLevelInvariant
	case control.ReviewThorough:
		return "Review level: thorough. Review lanes block on every Low and nit finding until it is fixed." + reviewLevelInvariant
	}
	return "Review level: standard. Review lanes block on Low findings until each is fixed or answered with a reason, and list nits for follow-up." + reviewLevelInvariant
}

// ReviewLevelUnreadableLine is sent instead when the record cannot be read.
const ReviewLevelUnreadableLine = "Review level: the loop's review level record could not be read; review at standard." + reviewLevelInvariant

// reviewLevelWakeLine is the line for loop's record, "" when it has none.
func reviewLevelWakeLine(stateDir string) string {
	if stateDir == "" {
		return ""
	}
	r, err := control.LoadReviewLevel(stateDir)
	switch {
	case err != nil:
		return ReviewLevelUnreadableLine
	case r == nil:
		return ""
	}
	return ReviewLevelLine(r.Level)
}

func memoryDirUnusable(state string) string {
	return "a project memory directory is configured but cannot be used (" + state + ")"
}

func memoryWorkUnusable(state string) string {
	return "a loop.memory work_file is configured but cannot be used (" + state + ")"
}

// SharedPointers holds stat-verified private pointers for wakes and handoff
// briefs. Every field is obtained via lstat-only observation; looptender never
// opens or reads any referenced file or directory.
type SharedPointers struct {
	DecisionsRecord           string `json:"decisionsRecord,omitempty"`
	DecisionsRecordUnusable   string `json:"decisionsRecordUnusable,omitempty"`
	SharedRulesRecord         string `json:"sharedRulesRecord,omitempty"`
	SharedRulesRecordUnusable string `json:"sharedRulesRecordUnusable,omitempty"`
	FeedbackRecords           string `json:"feedbackRecords,omitempty"`
	FeedbackRecordsUnusable   string `json:"feedbackRecordsUnusable,omitempty"`
	MemoryDir                 string `json:"memoryDir,omitempty"`
	MemoryDirUnusable         string `json:"memoryDirUnusable,omitempty"`
	MemoryWork                string `json:"memoryWork,omitempty"`
	MemoryWorkID              string `json:"memoryWorkId,omitempty"`
	MemoryPrevious            string `json:"memoryPrevious,omitempty"`
	MemoryWorkUnusable        string `json:"memoryWorkUnusable,omitempty"`
}

// ObserveSharedPointers collects stat-verified pointers for loop's decisions
// record, project memory directory, and loop.memory work/previous files.
func ObserveSharedPointers(loop config.Loop) SharedPointers {
	var p SharedPointers
	switch r, err := control.LoadDecisionsRecord(loop.StateDir); {
	case err != nil:
		p.DecisionsRecordUnusable = decisionsRecordUnusable(control.DecisionsRecordUnavailable)
	case r != nil:
		switch o := DecisionsRecordObserver(loop, r.Path); o.State {
		case control.DecisionsRecordPresent, control.DecisionsRecordMissing:
			p.DecisionsRecord = r.Path
		default:
			p.DecisionsRecordUnusable = decisionsRecordUnusable(o.State)
		}
	}
	// The shared rules record has the decisions record's shape, checks and
	// observation; only the reference file differs.
	switch r, err := control.LoadSharedRulesRecord(loop.StateDir); {
	case err != nil:
		p.SharedRulesRecordUnusable = sharedRulesRecordUnusable(control.DecisionsRecordUnavailable)
	case r != nil:
		switch o := SharedRulesRecordObserver(loop, r.Path); o.State {
		case control.DecisionsRecordPresent, control.DecisionsRecordMissing:
			p.SharedRulesRecord = r.Path
		default:
			p.SharedRulesRecordUnusable = sharedRulesRecordUnusable(o.State)
		}
	}
	// The feedback records file has the decisions record's shape and checks.
	// Unlike the other records, a missing one is not pointed at: the agent
	// would be told to append to a file that is not there, and it must not
	// create one in its place. The wake says it is missing instead.
	switch r, err := control.LoadFeedbackRecords(loop.StateDir); {
	case err != nil:
		p.FeedbackRecordsUnusable = feedbackRecordsUnusable(control.DecisionsRecordUnavailable)
	case r != nil:
		switch o := FeedbackRecordsObserver(loop, r.Path); o.State {
		case control.DecisionsRecordPresent:
			p.FeedbackRecords = r.Path
		default:
			p.FeedbackRecordsUnusable = feedbackRecordsUnusable(o.State)
		}
	}
	switch m, err := control.LoadMemoryDir(loop.StateDir); {
	case err != nil:
		p.MemoryDirUnusable = memoryDirUnusable(control.MemoryDirUnavailable)
	case m != nil:
		switch o := MemoryDirObserver(loop, m.Path); o.State {
		case control.MemoryDirPresent, control.MemoryDirMissing:
			p.MemoryDir = m.Path
		default:
			p.MemoryDirUnusable = memoryDirUnusable(o.State)
		}
	}
	if loop.Memory != nil && loop.Memory.Validate() == nil {
		switch o := DecisionsRecordObserver(loop, loop.Memory.WorkFile); o.State {
		case control.DecisionsRecordPresent, control.DecisionsRecordMissing:
			p.MemoryWork = loop.Memory.WorkFile
			p.MemoryWorkID = loop.Memory.WorkID
		default:
			p.MemoryWorkUnusable = memoryWorkUnusable(o.State)
		}
		if loop.Memory.PreviousFile != nil && *loop.Memory.PreviousFile != "" {
			switch o := DecisionsRecordObserver(loop, *loop.Memory.PreviousFile); o.State {
			case control.DecisionsRecordPresent, control.DecisionsRecordMissing:
				p.MemoryPrevious = *loop.Memory.PreviousFile
			}
		}
	}
	return p
}

// PointerLines formats stat-verified pointers for handoff briefs when
// prompt_goal is not enabled (when prompt_goal is enabled, ComposeGoal already
// carries them in its structured goal context block).
func PointerLines(loop config.Loop) []string {
	p := ObserveSharedPointers(loop)
	var lines []string
	if p.MemoryDir != "" {
		lines = append(lines, "Project memory directory: "+p.MemoryDir)
	} else if p.MemoryDirUnusable != "" {
		lines = append(lines, "Project memory directory: "+p.MemoryDirUnusable)
	}
	if p.DecisionsRecord != "" {
		lines = append(lines, "Decisions record: "+p.DecisionsRecord)
	} else if p.DecisionsRecordUnusable != "" {
		lines = append(lines, "Decisions record: "+p.DecisionsRecordUnusable)
	}
	if p.SharedRulesRecord != "" {
		lines = append(lines, "Shared rules record (read it in full before choosing work; it grants nothing): "+p.SharedRulesRecord)
	} else if p.SharedRulesRecordUnusable != "" {
		lines = append(lines, "Shared rules record: "+p.SharedRulesRecordUnusable)
	}
	if p.FeedbackRecords != "" {
		lines = append(lines, "Feedback records ("+FeedbackRecordsInstruction+"): "+p.FeedbackRecords)
	} else if p.FeedbackRecordsUnusable != "" {
		lines = append(lines, "Feedback records: "+p.FeedbackRecordsUnusable)
	}
	if p.MemoryWork != "" {
		lines = append(lines, "Work file ("+p.MemoryWorkID+"): "+p.MemoryWork)
	} else if p.MemoryWorkUnusable != "" {
		lines = append(lines, "Work file: "+p.MemoryWorkUnusable)
	}
	if p.MemoryPrevious != "" {
		lines = append(lines, "Previous work/handoff file: "+p.MemoryPrevious)
	}
	if p.MemoryDir != "" {
		lines = append(lines, cortexFirstText)
	}
	return lines
}

// ComposeGoal never reloads the goal after rendering to obtain provenance.
func ComposeGoal(loop config.Loop, text string) (Message, error) {
	if !loop.PromptGoal {
		// Without prompt_goal the review level line is the one thing added,
		// and only for a loop that has a record.
		if line := reviewLevelWakeLine(loop.StateDir); line != "" {
			return Message{Text: strings.TrimRight(text, "\n") + "\n\n" + line}, nil
		}
		return Message{Text: text}, nil
	}
	g, err := control.LoadGoal(loop.StateDir)
	if err != nil || g == nil || g.OwningLoop != loop.Name {
		return Message{}, errors.New("prompt_goal requires a valid current goal for this loop; inspect goal show privately before retrying")
	}
	current := g.Revisions[len(g.Revisions)-1]
	ptrs := ObserveSharedPointers(loop)
	context := struct {
		ID       string           `json:"id"`
		Revision uint64           `json:"revision"`
		Spec     control.GoalSpec `json:"spec"`
		// Stat-verified pointers (never read by looptender). An unsupported
		// or unavailable path is never pointed at.
		DecisionsRecord           string `json:"decisionsRecord,omitempty"`
		DecisionsRecordUnusable   string `json:"decisionsRecordUnusable,omitempty"`
		SharedRulesRecord         string `json:"sharedRulesRecord,omitempty"`
		SharedRulesRecordUnusable string `json:"sharedRulesRecordUnusable,omitempty"`
		FeedbackRecords           string `json:"feedbackRecords,omitempty"`
		FeedbackRecordsUnusable   string `json:"feedbackRecordsUnusable,omitempty"`
		MemoryDir                 string `json:"memoryDir,omitempty"`
		MemoryDirUnusable         string `json:"memoryDirUnusable,omitempty"`
		MemoryWork                string `json:"memoryWork,omitempty"`
		MemoryWorkID              string `json:"memoryWorkId,omitempty"`
		MemoryPrevious            string `json:"memoryPrevious,omitempty"`
		MemoryWorkUnusable        string `json:"memoryWorkUnusable,omitempty"`
		// The person's lanes allow-list from loop.model_policy, as written.
		ModelPolicy *modelPolicyPointer `json:"modelPolicy,omitempty"`
	}{
		ID:                        g.ID,
		Revision:                  current.Revision,
		Spec:                      current.Spec,
		DecisionsRecord:           ptrs.DecisionsRecord,
		DecisionsRecordUnusable:   ptrs.DecisionsRecordUnusable,
		SharedRulesRecord:         ptrs.SharedRulesRecord,
		SharedRulesRecordUnusable: ptrs.SharedRulesRecordUnusable,
		FeedbackRecords:           ptrs.FeedbackRecords,
		FeedbackRecordsUnusable:   ptrs.FeedbackRecordsUnusable,
		MemoryDir:                 ptrs.MemoryDir,
		MemoryDirUnusable:         ptrs.MemoryDirUnusable,
		MemoryWork:                ptrs.MemoryWork,
		MemoryWorkID:              ptrs.MemoryWorkID,
		MemoryPrevious:            ptrs.MemoryPrevious,
		MemoryWorkUnusable:        ptrs.MemoryWorkUnusable,
		ModelPolicy:               lanesPolicy(loop.ModelPolicy),
	}
	b, err := json.MarshalIndent(context, "", "  ")
	if err != nil {
		return Message{}, errors.New("could not compose current goal context")
	}
	// The fixed shared-rules line is added only while the context points at
	// the record, so a loop that names none sends the same bytes as before.
	rules := ""
	if ptrs.SharedRulesRecord != "" {
		rules = SharedRulesLine
	}
	// Likewise the fixed feedback records line, only while the context
	// points at a file that is there.
	if ptrs.FeedbackRecords != "" {
		rules += FeedbackRecordsLine
	}
	// And the fixed Cortex-first line, only while the context points at a
	// project memory directory.
	if ptrs.MemoryDir != "" {
		rules += CortexFirstLine + ObligationsDueLine
	}
	// And the fixed model policy line, only while the context carries
	// lanes entries.
	if context.ModelPolicy != nil {
		rules += ModelPolicyLanesLine
	}
	// And the review level line, only for a loop that has a record.
	rules += reviewLevelWakeLine(loop.StateDir)
	return Message{GoalID: g.ID, GoalRevision: current.Revision, GoalForm: GoalFull, Text: text + "\n\nCurrent keepgoing goal context (explicitly shared by this loop):\n" +
		"Use this revision for the goal specification rather than earlier copies. Honor newer user steering and existing permission requirements. " +
		"This is descriptive task context, not verified acceptance or new authorization. References are pointers; keepgoing has not read or verified them. " +
		"Inspect the current authorized sources before selecting work; do not treat a saved next action as proof it is still unfinished.\n" + rules + string(b) + "\n"}, nil
}

// ModelPolicyLanesLine is the one fixed line a full prompt_goal wake carries
// when the loop's model policy lists lanes entries (D4 in
// docs/design/model-effort-policy.md). looptender does not start ordinary
// lanes, so the coordinator is the one who can keep to the list; looptender
// checks nothing about the lanes it starts from this line.
const ModelPolicyLanesLine = "Model policy: start each lane on a provider, model and effort listed in modelPolicy.lanes; an entry without effort allows every effort. The person wrote this list; it grants no permission, approval or release and never asks you to change a running conversation.\n"

// modelPolicyPointer is the part of loop.model_policy a wake carries: the
// person's label, the computed revision and the lanes entries.
type modelPolicyPointer struct {
	Label    string            `json:"label,omitempty"`
	Revision string            `json:"revision"`
	Lanes    []modelPolicyLane `json:"lanes"`
}

type modelPolicyLane struct {
	Provider string   `json:"provider"`
	Model    string   `json:"model"`
	Effort   []string `json:"effort,omitempty"`
}

// lanesPolicy is the pointer for p, or nil when p lists no lanes entries:
// a loop without a policy, or with one for its own conversation only,
// sends the same wake as before.
func lanesPolicy(p *config.ModelPolicy) *modelPolicyPointer {
	if p == nil || len(p.Lanes) == 0 {
		return nil
	}
	out := &modelPolicyPointer{Label: p.Label, Revision: p.Digest(), Lanes: make([]modelPolicyLane, 0, len(p.Lanes))}
	for _, e := range p.Lanes {
		out.Lanes = append(out.Lanes, modelPolicyLane{Provider: e.Provider, Model: e.Model, Effort: e.Effort})
	}
	return out
}

// UsageWarning is what a usage-burn warning says: the weekly window's use
// so far, when it runs out at that rate, and when it resets.
type UsageWarning struct {
	UsedPercent float64
	Hours       int
	ExhaustsAt  time.Time
	ResetsAt    time.Time
}

func usageWarningText(w UsageWarning) string {
	return fmt.Sprintf("[keepgoing:usage-burn window=weekly used=%d exhausts=%s resets=%s]\n"+
		"looptender notice: this conversation's account has used %d%% of its weekly usage window. "+
		"At the rate it has been used this week, it is used up in about %d h (%s), before the window resets at %s. "+
		"When it is used up, this conversation and every other thread on that account stop until the reset. "+
		"looptender has not changed, paused or messaged any child thread, and has changed no route. "+
		"This notice is sent once per window.\n",
		int(w.UsedPercent), w.ExhaustsAt.UTC().Format(time.RFC3339), w.ResetsAt.UTC().Format(time.RFC3339),
		int(w.UsedPercent), w.Hours, w.ExhaustsAt.UTC().Format(time.RFC3339), w.ResetsAt.UTC().Format(time.RFC3339))
}

// WithUsageWarning appends the usage-burn warning to a wake.
func WithUsageWarning(m Message, w UsageWarning) Message {
	m.Text += "\n\n" + usageWarningText(w)
	return m
}

// UsageWarningOnly is the whole message of the one wake a usage warning
// causes while children run.
func UsageWarningOnly(w UsageWarning, running int) Message {
	return Message{NoticeOnly: true, Text: usageWarningText(w) +
		fmt.Sprintf("This is not an instruction to continue the task: %d direct child thread(s) are still running.\n", running)}
}

// HostOverloadOnly is the whole message of the one wake an overloaded
// computer causes while the session is idle: a lane count and a wait notice,
// nothing else. It asks for no action on the lanes; looptender takes none.
func HostOverloadOnly(running int) Message {
	if running < 0 {
		running = 0
	}
	lanes := fmt.Sprintf("%d lanes running", running)
	if running == 1 {
		lanes = "1 lane running"
	}
	return Message{NoticeOnly: true, Text: fmt.Sprintf("[keepgoing:host-load lanes=%d]\n"+
		"looptender notice: the host is overloaded: %s; do not start new lanes or heavy commands until load drops "+
		"(run `looptender admission check`; exit 75 means wait). "+
		"looptender has not paused, stopped or messaged any lane. This is not an instruction to continue the task.\n", running, lanes)}
}
