package contextimport

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	Version           = 1
	StagingDir        = ".proposals/import"
	ManifestName      = "manifest.json"
	ReviewName        = "review.json"
	MaxProposals      = 40
	MaxProposalBytes  = 2 << 10
	MaxTotalBytes     = 64 << 10
	MaxVerbatimBytes  = 300
	MaxRequestsPerDay = 3
	RequestWindow     = 24 * time.Hour
	SourcePrefix      = "import:"
)

var (
	ErrNotPerson       = errors.New("requesting a context import is a person's step: run it from an ordinary terminal outside BB, with no supervised-loop marker, or use Import context in Studio")
	ErrNoConversation  = errors.New("this loop observes a session and never wakes it, so no conversation can write the import")
	ErrPending         = errors.New("an import is already pending for this project: review it, or wait until the loop's next full wake has carried the request")
	ErrDailyCap        = fmt.Errorf("this project already had %d import requests in the last 24 hours", MaxRequestsPerDay)
	ErrMemoryDirAbsent = errors.New("this loop has no usable project memory directory; run looptender cortex init first")
)

type RequestFacts struct {
	Person       bool
	Conversation bool
	MemoryDir    bool
	Pending      bool
	Recent       int
}

func DecideRequest(f RequestFacts) error {
	switch {
	case !f.Person:
		return ErrNotPerson
	case !f.Conversation:
		return ErrNoConversation
	case !f.MemoryDir:
		return ErrMemoryDirAbsent
	case f.Pending:
		return ErrPending
	case f.Recent >= MaxRequestsPerDay:
		return ErrDailyCap
	}
	return nil
}

func RecentRequests(times []time.Time, now time.Time) int {
	n := 0
	for _, t := range times {
		if !t.After(now) && now.Sub(t) < RequestWindow {
			n++
		}
	}
	return n
}

func TrimRequests(times []time.Time, now time.Time) []time.Time {
	var out []time.Time
	for _, t := range times {
		if !t.After(now) && now.Sub(t) < RequestWindow {
			out = append(out, t.UTC())
		}
	}
	return out
}

var runIDPattern = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z$`)

func RunID(at time.Time) string {
	return at.UTC().Format("20060102T150405Z")
}

func ValidRunID(s string) bool {
	return runIDPattern.MatchString(s)
}

func StagingPath(runID string) string {
	return StagingDir + "/" + runID
}

func SourceRef(harness, digest string, at time.Time) string {
	if digest == "" {
		digest = "unknown"
	}
	return SourcePrefix + harness + ":" + digest + "@" + at.UTC().Format("2006-01-02")
}

type Manifest struct {
	Version            int       `json:"version"`
	RunID              string    `json:"runId"`
	Harness            string    `json:"harness"`
	ConversationDigest string    `json:"conversationDigest"`
	WrittenAt          time.Time `json:"writtenAt"`
	RequestRevision    string    `json:"requestRevision"`
	Proposals          int       `json:"proposals"`
	Bytes              int       `json:"bytes"`
	Compacted          bool      `json:"compacted"`
}

func Guide(stagingPath, sourceRef, scope string) string {
	var b strings.Builder
	b.WriteString("Context import guide\n\n")
	b.WriteString("You are writing proposed project memory from the conversation you are in. The person reviews every proposal before any of it is saved. Nothing you write here is accepted memory.\n\n")
	b.WriteString("Where to write\n")
	fmt.Fprintf(&b, "  Write only to this folder: %s\n", stagingPath)
	b.WriteString("  One Markdown note per proposal, named like decision-short-name.md (lower case letters, digits and hyphens).\n")
	b.WriteString("  Each note is exactly one ```cortex-record block and nothing else: no heading, no text before or after it. Anything outside the block is rejected.\n")
	b.WriteString("  Do not open transcript files, session logs or conversation exports, even if your context was compacted. Write from what is in front of you.\n\n")
	b.WriteString("What to propose\n")
	b.WriteString("  person_decision  a decision the person made. provenance.kind recorded_person_statement, provenance.verbatimStatement the person's own sentence that decided it (at most 300 bytes, nothing around it), observedAt the date it was said. If it replaced an earlier decision, propose both: the earlier one with status superseded, the later one with the earlier id in supersedes. The person accepts or rejects the pair together.\n")
	b.WriteString("  fact             a standing rule or working practice, or a correction the person gave (their words in verbatimStatement). Say in the claim who stated it and whether it holds for later sessions.\n")
	b.WriteString("  work_artifact    a pointer: what it points to and why it matters, never its contents. Use paths relative to the repository.\n")
	b.WriteString("  lane_obligation  open work. It must carry fireOn with paths, commands or wake: an obligation without a trigger is not acted on.\n\n")
	b.WriteString("Every record\n")
	fmt.Fprintf(&b, "  schemaVersion 1; scope %q; status active (or superseded); a unique id (lower case, digits, hyphens).\n", scope)
	fmt.Fprintf(&b, "  provenance.sourceRef exactly %q.\n", sourceRef)
	b.WriteString("  provenance.kind agent_claim, or recorded_person_statement for the person's words.\n")
	b.WriteString("  Before each decision, run looptender cortex recall --query with a few words of it; when a record says otherwise, list its id in conflictsWith.\n\n")
	b.WriteString("Never write\n")
	b.WriteString("  Secrets, tokens, keys, passwords or connection strings; names other than \"the person\"; email addresses, phone numbers or postal addresses; account names; paths under a home directory; anything said about a third party; transcript excerpts or a summary of the conversation as a whole; a generated overview of the code.\n")
	b.WriteString("  Holds, approvals, grants, routes, permissions or loop configuration. A decision about authority is a person_decision; it changes nothing by itself.\n")
	b.WriteString("  control_note, coordinator_identity and control_reference are refused.\n\n")
	b.WriteString("Caps\n")
	fmt.Fprintf(&b, "  At most %d proposals, %d bytes each, %d bytes in all. Pick the ones a fresh session would most need.\n\n", MaxProposals, MaxProposalBytes, MaxTotalBytes)
	b.WriteString("When you are done\n")
	b.WriteString("  Run looptender cortex import done with this loop's configuration. It writes the manifest and checks the folder; fix or remove what it rejects and run it again. Then continue the task.\n")
	b.WriteString("  If your context was compacted during this conversation, add --compacted, so the person is told older context may be missing.\n\n")
	b.WriteString("Example\n")
	fmt.Fprintf(&b, "  ```cortex-record\n  {\"schemaVersion\":1,\"id\":\"use-monorepo\",\"kind\":\"person_decision\",\"scope\":%q,\"claim\":\"Keep the CLI and the site in one repository\",\"status\":\"active\",\"observedAt\":\"2030-01-04T00:00:00Z\",\"provenance\":{\"kind\":\"recorded_person_statement\",\"sourceRef\":%q,\"verbatimStatement\":\"Use a monorepo; keep the CLI and the site in one repository\"}}\n  ```\n", scope, sourceRef)
	return b.String()
}
