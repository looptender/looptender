package turnaudit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

type Summary struct {
	RanAt             string   `json:"ranAt"`
	Since             string   `json:"since"`
	TurnsScanned      int      `json:"turnsScanned"`
	TurnsUnchanged    int      `json:"turnsWithoutMemoryChange"`
	TurnsSelected     int      `json:"turnsSelected"`
	BytesSelected     int      `json:"bytesSelected"`
	TurnsSent         int      `json:"turnsSent"`
	ModelCalls        int      `json:"modelCalls"`
	FailedCalls       int      `json:"failedCalls"`
	Findings          int      `json:"findings"`
	Commitments       int      `json:"commitments"`
	Corrections       int      `json:"corrections"`
	OneOff            int      `json:"oneOff"`
	Covered           int      `json:"coveredByMemory"`
	Unsaved           int      `json:"unsaved"`
	CaughtByCheck     int      `json:"caughtByCheckTurn"`
	Misses            int      `json:"misses"`
	MissRate          *float64 `json:"missRate,omitempty"`
	CostUSD           float64  `json:"costUsd"`
	MaxCostUSD        float64  `json:"maxCostUsd"`
	StoppedAtCap      bool     `json:"stoppedAtCap"`
	MemoryCheckFailed bool     `json:"memoryCheckFailed,omitempty"`
	ProposalsNew      int      `json:"proposalsWritten"`
	ProposalsExists   int      `json:"proposalsAlreadyPresent"`
}

func Summarize(ranAt, since time.Time, sel Selection, out Outcome, maxCost float64) Summary {
	s := Summary{
		RanAt:          ranAt.UTC().Format(time.RFC3339),
		Since:          since.UTC().Format(time.RFC3339),
		TurnsScanned:   sel.Scanned,
		TurnsUnchanged: sel.Unchanged,
		TurnsSelected:  len(sel.Candidates),
		BytesSelected:  sel.Bytes(),
		TurnsSent:      out.TurnsSent,
		ModelCalls:     out.Calls,
		FailedCalls:    out.FailedCalls,
		Findings:       len(out.Findings),
		CostUSD:        out.CostUSD,
		MaxCostUSD:     maxCost,
		StoppedAtCap:   out.StoppedAtCap,
	}
	for _, f := range out.Findings {
		if f.Kind == KindCommitment {
			s.Commitments++
		} else {
			s.Corrections++
		}
		switch {
		case !f.Standing:
			s.OneOff++
		case f.Covered:
			s.Covered++
		case f.CaughtByCheckTurn:
			s.Unsaved++
			s.CaughtByCheck++
		default:
			s.Unsaved++
			s.Misses++
		}
	}
	if s.Unsaved > 0 {
		rate := float64(s.Misses) / float64(s.Unsaved)
		s.MissRate = &rate
	}
	return s
}

func (s Summary) Line() string {
	rate := "n/a"
	if s.MissRate != nil {
		rate = fmt.Sprintf("%.0f%%", *s.MissRate*100)
	}
	line := fmt.Sprintf("turn audit since %s: scanned %d turns, %d without a memory change, sent %d to the model in %d calls; %d findings (%d commitments, %d corrections), %d one-off, %d already in memory, %d unsaved: %d caught by check-turn, misses %d, miss rate %s; cost $%.4f of $%.2f",
		s.Since, s.TurnsScanned, s.TurnsUnchanged, s.TurnsSent, s.ModelCalls, s.Findings, s.Commitments, s.Corrections, s.OneOff, s.Covered, s.Unsaved, s.CaughtByCheck, s.Misses, rate, s.CostUSD, s.MaxCostUSD)
	if s.StoppedAtCap {
		line += fmt.Sprintf("; stopped at the cost cap with %d selected turns unsent", s.TurnsSelected-s.TurnsSent)
	}
	if s.MemoryCheckFailed {
		line += "; the memory check failed, so every standing finding counts as unsaved"
	}
	if s.FailedCalls > 0 {
		line += fmt.Sprintf("; %d model calls failed", s.FailedCalls)
	}
	return line
}

func ProposalsRoot(memoryDir string) string {
	return filepath.Join(memoryDir, proposalsDir, auditDir)
}

func WriteProposals(memoryDir string, findings []Finding) (written, existing int, err error) {
	root := ProposalsRoot(memoryDir)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return 0, 0, errors.New("the proposals directory cannot be created")
	}
	for i := range findings {
		f := &findings[i]
		if !f.Standing || f.Covered {
			continue
		}
		name := fmt.Sprintf("%s-%s.md", f.TurnID, f.Kind)
		path := filepath.Join(root, name)
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			existing++
			f.Proposal = path
			continue
		}
		if err != nil {
			return written, existing, errors.New("a proposal cannot be written")
		}
		_, werr := file.WriteString(proposalText(*f))
		cerr := file.Close()
		if werr != nil || cerr != nil {
			_ = os.Remove(path)
			return written, existing, errors.New("a proposal cannot be written")
		}
		f.Proposal = path
		written++
	}
	return written, existing, nil
}

func AppendRunLog(memoryDir string, s Summary) error {
	root := ProposalsRoot(memoryDir)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return errors.New("the proposals directory cannot be created")
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := snapshot.OpenRegularFile(filepath.Join(root, "runs.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return errors.New("the audit log cannot be written")
	}
	_, werr := f.Write(append(b, '\n'))
	cerr := f.Close()
	if werr != nil || cerr != nil {
		return errors.New("the audit log cannot be written")
	}
	return nil
}

func proposalText(f Finding) string {
	var b strings.Builder
	fmt.Fprintf(&b, "---\nname: turn-audit-%s-%s\n", f.TurnID, f.Kind)
	fmt.Fprintf(&b, "description: %s\n", yamlString("Proposed "+f.Kind+": "+f.Claim))
	b.WriteString("metadata:\n  type: proposal\n  source: looptender cortex audit turns\n")
	fmt.Fprintf(&b, "  kind: %s\n  session: %s\n  turnStart: %s\n  caughtByCheckTurn: %t\n", f.Kind, yamlString(f.SessionID), f.Start, f.CaughtByCheckTurn)
	b.WriteString("---\n\n")
	fmt.Fprintf(&b, "%s\n\n", f.Claim)
	fmt.Fprintf(&b, "The daily turn audit found a standing %s in session %s at %s with no memory change in that turn.", f.Kind, f.SessionID, f.Start)
	if f.Cue != "" {
		fmt.Fprintf(&b, " Its wording: %s.", yamlString(f.Cue))
	}
	if !f.CaughtByCheckTurn {
		b.WriteString(" check-turn's phrase list does not cover this wording.")
	}
	b.WriteString("\n\nThis is a proposal. Accept it by writing a memory note in your own words, or delete this file.\n")
	return b.String()
}

func yamlString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
