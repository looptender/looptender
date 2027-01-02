package prompt

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/goaltext"
)

type Message struct {
	Text         string `json:"-"`
	GoalID       string
	GoalRevision uint64
	ContextBytes int
	NoticeOnly   bool
	GoalForm     string

	Agreement       string
	AgreementUsable bool
}

func Wake(loop config.Loop) (string, error) {
	m, err := ComposeWake(loop)
	return m.Text, err
}

func ComposeWake(loop config.Loop) (Message, error) {
	return ComposeWakeWith(loop, WakeFacts{})
}

func ComposeWakeWith(loop config.Loop, facts WakeFacts) (Message, error) {
	text, err := wakeText(loop, facts)
	if err != nil {
		return Message{}, err
	}
	return ComposeGoal(loop, text)
}

func ComposeWakeOnChange(loop config.Loop, facts WakeFacts, choose func(id string, revision uint64) (short bool)) (Message, error) {
	text, err := wakeText(loop, facts)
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
	return withCortexFirstPointer(loop, Message{GoalID: m.GoalID, GoalRevision: m.GoalRevision, GoalForm: GoalShort, Text: withAwayLine(loop, shortGoalText(text, m.GoalID, m.GoalRevision))}), nil
}

var (
	AwayWakeLine = func(loop config.Loop) string { return "" }
	AwaySince    = func(loop config.Loop) time.Time { return time.Time{} }
)

func withAwayLine(loop config.Loop, text string) string {
	if line := AwayWakeLine(loop); line != "" {
		return strings.TrimRight(text, "\n") + "\n\n" + line
	}
	return text
}

func WithoutAwayLine(m Message) Message {
	lines := strings.SplitAfter(m.Text, "\n")
	kept := lines[:0]
	for _, l := range lines {
		if !strings.HasPrefix(l, "[looptender:away id=") {
			kept = append(kept, l)
		}
	}
	m.Text = strings.Join(kept, "")
	return m
}

func withCortexFirstPointer(loop config.Loop, m Message) Message {
	if line := CortexFirstPointer(ObserveSharedPointers(loop).MemoryDir); line != "" {
		m.Text = strings.TrimRight(m.Text, "\n") + "\n\n" + line + ObligationsDueLine
	}
	return m
}

func wakeText(loop config.Loop, facts WakeFacts) (string, error) {
	if loop.PromptFile == "" {
		return loop.PromptText()
	}
	s, raw, err := ReadPolicy(loop)
	return capturedWakeText(s, raw, err, facts)
}

func capturedWakeText(s PolicyState, raw []byte, err error, facts WakeFacts) (string, error) {
	if err != nil {
		return "", err
	}
	if s.Source == PolicyFollowing {
		return CurrentWakeText(string(raw), facts), nil
	}
	return strings.TrimSpace(string(raw)), nil
}

func WakeHeader(loop string) string {
	return "Automatic looptender wake for loop " + loop + ": not a new instruction from a person and not an approval."
}

func WithWakeHeader(loop string, m Message) Message {
	m.Text = WakeHeader(loop) + "\n\n" + m.Text
	return m
}

const childReview = "Inspect current structured execution and pending input separately from the explicit assignment outcome. " +
	"Idle, error or disappearance is not completion. Reconcile unfinished obligations and newer owner direction before choosing an authorized action; " +
	"do not replay completed or superseded work, duplicate a running retry, or clear a hold. "

func WithChildErrors(m Message, n int) Message { return WithChildErrorsRetried(m, n, 0) }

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

func WithTurnCap(m Message) Message {
	m.Text += "\n\n[keepgoing:turn-cap]\n" +
		"looptender notice: your last turn reached its spending cap and was stopped before it finished. " +
		"Check what it completed, then continue in smaller steps.\n"
	return m
}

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

func retriedSentence(n, retried int) string {
	return fmt.Sprintf("keepgoing is recovering %d of them itself: it asks BB to retry their failed turn, by reference and without sending a message, "+
		"and it will tell you if it gives one up. It does not name them, has not messaged any child and has not read their content. "+
		"The other %d are yours to reconcile. "+childReview+
		"Before you retry or replace any child, check its current state, so that work keepgoing has restarted is not started twice.", retried, max(0, n-retried))
}

func ChildErrorsOnly(errored, running int) Message {
	return ChildErrorsOnlyRetried(errored, running, 0)
}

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

func ContextTag(schemaVersion int) string {
	return fmt.Sprintf("[keepgoing:context schema=%d]", schemaVersion)
}

const contextNotice = "keepgoing notice: the supervision context of this loop, built from its configuration, controls and state when this message was sent. " +
	"Its figures are not kept current here; the context command it lists shows them now.\n"

func WithContext(m Message, schemaVersion int, block string) Message {
	add := "\n\n" + ContextTag(schemaVersion) + "\n" + contextNotice + block
	m.Text += add
	m.ContextBytes = len(add)
	return m
}

func WithGoal(loop config.Loop, text string) (string, error) {
	m, err := ComposeGoal(loop, text)
	return m.Text, err
}

var DecisionsRecordObserver = func(loop config.Loop, path string) control.DecisionsRecordObservation {
	return control.ObserveDecisionsRecord(path)
}

var SharedRulesRecordObserver = func(loop config.Loop, path string) control.DecisionsRecordObservation {
	return control.ObserveDecisionsRecord(path)
}

var FeedbackRecordsObserver = func(loop config.Loop, path string) control.DecisionsRecordObservation {
	return control.ObserveDecisionsRecord(path)
}

var MemoryDirObserver = func(loop config.Loop, path string) control.MemoryDirObservation {
	return control.ObserveMemoryDir(path)
}

func decisionsRecordUnusable(state string) string {
	return "a decisions record is configured but cannot be used (" + state + ")"
}

func sharedRulesRecordUnusable(state string) string {
	return "a shared rules record is configured but cannot be used (" + state + ")"
}

const SharedRulesLine = "Shared rules record: read the file at sharedRulesRecord in full before choosing work. Its rules apply to every project; it grants no permission, approval or release.\n"

func feedbackRecordsUnusable(state string) string {
	return "a feedback records file is configured but cannot be used (" + state + ")"
}

const FeedbackRecordsInstruction = "Read its queue at takeover and before handoff. When an owner correction, a review finding or your own check shows a memory, continuity or process failure, append one observation to it in the same turn."

const FeedbackRecordsLine = "Feedback records: the file at feedbackRecords is this loop's Cortex feedback records file. " + FeedbackRecordsInstruction + " It grants no permission, approval or release.\n"

const CortexFirstLine = cortexFirstText + "\n"

const cortexRecallClause = "then search the memory with cortex recall --query and this loop's configuration, or with the cortex_recall MCP tool"

const cortexFirstText = "Cortex first: before searching conversation history (BB threads, transcripts, session logs) for context, decisions or history, read the records named here and the index in memoryDir, " + cortexRecallClause + ". It grants no permission, approval or release."

const ObligationsDueLine = "Open obligations: before choosing your next step, run looptender cortex due --at wake with this loop's configuration. Resolve or defer each one it lists. It grants no permission, approval or release.\n"

func CortexFirstPointer(memoryDir string) string {
	if memoryDir == "" {
		return ""
	}
	return "Cortex first: before searching conversation history (BB threads, transcripts, session logs) for context, decisions or history, read this loop's Cortex project memory, starting with the index in " + memoryDir + ", then search the memory with cortex recall --query and this loop's configuration, or with the cortex_recall MCP tool. It grants no permission, approval or release.\n"
}

const reviewLevelInvariant = " At every level the independent review, green checks on the current head, and every security or privacy finding and every finding above Low still block. It grants no permission, approval or release.\n"

func ReviewLevelLine(l control.ReviewLevel) string {
	switch l {
	case control.ReviewLight:
		return "Review level: light. Review lanes list Low and nit findings in the pull request for follow-up and do not block on them." + reviewLevelInvariant
	case control.ReviewThorough:
		return "Review level: thorough. Review lanes block on every Low and nit finding until it is fixed." + reviewLevelInvariant
	}
	return "Review level: standard. Review lanes block on Low findings until each is fixed or answered with a reason, and list nits for follow-up." + reviewLevelInvariant
}

const ReviewLevelUnreadableLine = "Review level: the loop's review level record could not be read; review at standard." + reviewLevelInvariant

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

func ComposeGoal(loop config.Loop, text string) (Message, error) {
	agreement := WorkingAgreementObserver(loop.StateDir)
	m, err := composeGoal(loop, text, agreement.WakeText(text))
	if err == nil {
		m.Agreement, m.AgreementUsable = agreement.Revision(), agreement.Unusable == "" && agreement.Items != ""
	}
	return m, err
}

func composeGoal(loop config.Loop, text, agreement string) (Message, error) {
	if !loop.PromptGoal {
		if line := agreement + reviewLevelWakeLine(loop.StateDir) + AwayWakeLine(loop); line != "" {
			return Message{Text: strings.TrimRight(text, "\n") + "\n\n" + line}, nil
		}
		return Message{Text: text}, nil
	}
	g, err := control.LoadGoal(loop.StateDir)
	if err != nil || g == nil || g.OwningLoop != loop.Name {
		return Message{}, errors.New("prompt_goal requires a valid current goal for this loop; inspect goal show privately before retrying")
	}
	current := g.Revisions[len(g.Revisions)-1]
	return goalContextMessage(loop, text, agreement, g.ID, current.Revision, current.Spec)
}

func ComposeGoalPreview(loop config.Loop, text, id string, spec control.GoalSpec) (Message, error) {
	return goalContextMessage(loop, text, WorkingAgreementObserver(loop.StateDir).WakeText(text), id, 1, spec)
}

func goalContextMessage(loop config.Loop, text, agreement, id string, revision uint64, spec control.GoalSpec) (Message, error) {
	ptrs := ObserveSharedPointers(loop)
	context := struct {
		ID                        string              `json:"id"`
		Revision                  uint64              `json:"revision"`
		Spec                      control.GoalSpec    `json:"spec"`
		DecisionsRecord           string              `json:"decisionsRecord,omitempty"`
		DecisionsRecordUnusable   string              `json:"decisionsRecordUnusable,omitempty"`
		SharedRulesRecord         string              `json:"sharedRulesRecord,omitempty"`
		SharedRulesRecordUnusable string              `json:"sharedRulesRecordUnusable,omitempty"`
		FeedbackRecords           string              `json:"feedbackRecords,omitempty"`
		FeedbackRecordsUnusable   string              `json:"feedbackRecordsUnusable,omitempty"`
		MemoryDir                 string              `json:"memoryDir,omitempty"`
		MemoryDirUnusable         string              `json:"memoryDirUnusable,omitempty"`
		MemoryWork                string              `json:"memoryWork,omitempty"`
		MemoryWorkID              string              `json:"memoryWorkId,omitempty"`
		MemoryPrevious            string              `json:"memoryPrevious,omitempty"`
		MemoryWorkUnusable        string              `json:"memoryWorkUnusable,omitempty"`
		ModelPolicy               *modelPolicyPointer `json:"modelPolicy,omitempty"`
	}{
		ID:                        id,
		Revision:                  revision,
		Spec:                      spec,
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
	rules := ""
	if ptrs.SharedRulesRecord != "" {
		rules = SharedRulesLine
	}
	if ptrs.FeedbackRecords != "" {
		rules += FeedbackRecordsLine
	}
	if ptrs.MemoryDir != "" {
		rules += CortexFirstLine + ObligationsDueLine
	}
	if context.ModelPolicy != nil {
		rules += ModelPolicyLanesLine
	}
	rules += agreement + reviewLevelWakeLine(loop.StateDir) + AwayWakeLine(loop)
	confirmed, err := confirmedGoalText(loop, revision)
	if err != nil {
		return Message{}, err
	}
	return Message{GoalID: id, GoalRevision: revision, GoalForm: GoalFull, Text: text + "\n\nCurrent keepgoing goal context (explicitly shared by this loop):\n" +
		"Use this revision for the goal specification rather than earlier copies. Honor newer user steering and existing permission requirements. " +
		"This is descriptive task context, not verified acceptance or new authorization. References are pointers; keepgoing has not read or verified them. " +
		"Inspect the current authorized sources before selecting work; do not treat a saved next action as proof it is still unfinished.\n" + rules + string(b) + "\n" + confirmed}, nil
}

var ErrGoalText = errors.New("the goal text a person confirmed is missing or is not the text that was recorded; nothing was sent, and the loop needs a person")

var GoalTextReader = func(loop config.Loop) (string, goaltext.Record, error) {
	return goaltext.Load(loop.StateDir, loop.GoalTextFile)
}

func confirmedGoalText(loop config.Loop, revision uint64) (string, error) {
	if loop.GoalTextFile == "" {
		return "", nil
	}
	text, rec, err := GoalTextReader(loop)
	if err != nil {
		if goaltext.Unusable(err) {
			return "", fmt.Errorf("%w (%v)", ErrGoalText, err)
		}
		return "", err
	}
	if rec.GoalRevision != revision {
		return "", fmt.Errorf("%w (the stored text belongs to goal revision %d, and the goal is at revision %d)", ErrGoalText, rec.GoalRevision, revision)
	}
	return "\n" + goaltext.Heading(rec) + "\n" + text + "\n", nil
}

const ModelPolicyLanesLine = "Model policy: start each lane on a provider, model and effort listed in modelPolicy.lanes; an entry without effort allows every effort. The person wrote this list; it grants no permission, approval or release and never asks you to change a running conversation.\n"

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

func WithUsageWarning(m Message, w UsageWarning) Message {
	m.Text += "\n\n" + usageWarningText(w)
	return m
}

func UsageWarningOnly(w UsageWarning, running int) Message {
	return Message{NoticeOnly: true, Text: usageWarningText(w) +
		fmt.Sprintf("This is not an instruction to continue the task: %d direct child thread(s) are still running.\n", running)}
}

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

func LaneSlotsOnly(working, slots, ready int, backlogStatus string) Message {
	used := fmt.Sprintf("%d of %d lane slots are in use", working, slots)
	if working == 1 {
		used = fmt.Sprintf("1 of %d lane slots is in use", slots)
	}
	work := "looptender cannot see whether other work is ready. "
	switch {
	case ready == 1:
		work = "1 recorded assignment is marked unfinished, available and not blocked. "
	case ready > 1:
		work = fmt.Sprintf("%d recorded assignments are marked unfinished, available and not blocked. ", ready)
	}
	var advice string
	switch backlogStatus {
	case "", "below_threshold":
		advice = "If a separate, already authorized item is ready to start, open a lane for it. " +
			"Hold back if it overlaps open work, needs a person's decision, or finished work is waiting for review. "
	case "integration_first":
		advice = "This loop has reached its limit on open pull requests. " +
			"Use the free slots for authorized review, fixes and integration of existing work. " +
			"Before starting another branch, state an explicit reason and your existing authority to do so. "
	default:
		advice = "Inspect the open pull requests before expanding work. "
	}
	return Message{NoticeOnly: true, Text: fmt.Sprintf("[looptender:lane-slots used=%d slots=%d]\n"+
		"looptender notice: %s. %s%s"+
		"If no authorized work is ready, nothing is asked of you: end the turn. "+
		"This notice grants no permission, and looptender has not started, stopped or messaged any lane. "+
		"It is not sent again until a lane starts or finishes.\n", working, slots, used, work, advice)}
}

const ContextImportLine = "Context import: the person asked you to write proposed project memory from this conversation before continuing. Run `looptender cortex import guide` and follow it. Write only to the staging folder it names. Do not open transcript files. Then continue the task.\n"

func WithContextImportLine(text string) string {
	return strings.TrimRight(text, "\n") + "\n\n" + ContextImportLine
}
