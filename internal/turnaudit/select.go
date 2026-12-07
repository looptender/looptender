package turnaudit

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/turncheck"
)

const (
	maxPersonBytes    = 1500
	maxExcerptBytes   = 1500
	maxFutureExcerpts = 8
	maxMemoryEntries  = 50000
	writeGrace        = 2 * time.Second
	proposalsDir      = ".proposals"
	auditDir          = "turn-audit"
)

var standingWordsRE = regexp.MustCompile(`(?i)\b(?:from now on|going forward|from here on|starting now|in (?:the )?future|next time|always|never|every time|whenever|habit|lesson|again)\b`)

var correctionCueRE = regexp.MustCompile(`(?i)\bwhy\b|\bdo(?:n'?t| not)\b|\bnever\b|\bstop\b|\bwrong\b|\btold (?:you|u)\b|\bI said\b|\bforg[oe]t\b|\bagain\b|\bshould(?:'?ve| have| not|n'?t)\b|\bkeep \w+ing\b|\binstead\b|\bnot what\b|\bremember\b|\brule\b|\balways\b|\bmissed\b|\bignored?\b`)

type Candidate struct {
	ID                 string    `json:"id"`
	SessionID          string    `json:"sessionId"`
	Start              time.Time `json:"start"`
	Person             string    `json:"-"`
	Assistant          string    `json:"-"`
	CaughtCommitments  []string  `json:"caughtCommitments"`
	CaughtCorrections  []string  `json:"caughtCorrections"`
	CommitmentPossible bool      `json:"commitmentPossible"`
	CorrectionPossible bool      `json:"correctionPossible"`
}

type Selection struct {
	Scanned    int
	Unchanged  int
	Candidates []Candidate
}

type MemoryTimes []time.Time

func ScanMemoryTimes(paths []string) MemoryTimes {
	var out MemoryTimes
	seen := 0
	for _, root := range paths {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			seen++
			if seen > maxMemoryEntries {
				return filepath.SkipAll
			}
			if d.IsDir() && d.Name() == auditDir && filepath.Base(filepath.Dir(p)) == proposalsDir {
				return filepath.SkipDir
			}
			if info, err := d.Info(); err == nil {
				out = append(out, info.ModTime())
			}
			return nil
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

func (m MemoryTimes) ChangedWithin(start, end time.Time) bool {
	i := sort.Search(len(m), func(i int) bool { return !m[i].Before(start) })
	return i < len(m) && !m[i].After(end.Add(writeGrace))
}

func Select(turns []turncheck.RecordedTurn, since time.Time, memoryPaths []string, times MemoryTimes) Selection {
	var sel Selection
	seen := map[string]bool{}
	for _, t := range turns {
		if t.Start.Before(since) {
			continue
		}
		id := TurnID(t)
		if seen[id] {
			continue
		}
		seen[id] = true
		sel.Scanned++
		if t.TouchedAny(memoryPaths) || times.ChangedWithin(t.Start, t.End) {
			continue
		}
		sel.Unchanged++
		person := turncheck.PersonProse(t.Person)
		futures := standingSentences(t.Assistant)
		c := Candidate{
			ID:                 id,
			SessionID:          t.SessionID,
			Start:              t.Start,
			CommitmentPossible: len(futures) > 0,
			CorrectionPossible: person != "" && correctionCueRE.MatchString(person),
			CaughtCommitments:  turncheck.Commitments(t.Assistant),
			CaughtCorrections:  turncheck.Corrections(t.Person),
		}
		if !c.CommitmentPossible && !c.CorrectionPossible {
			continue
		}
		if person != "" {
			c.Person = clip(person, maxPersonBytes)
		}
		if len(futures) > maxFutureExcerpts {
			futures = futures[:maxFutureExcerpts]
		}
		c.Assistant = clip(strings.Join(futures, "\n"), maxExcerptBytes)
		sel.Candidates = append(sel.Candidates, c)
	}
	sort.SliceStable(sel.Candidates, func(i, j int) bool { return sel.Candidates[i].Start.Before(sel.Candidates[j].Start) })
	return sel
}

func (s Selection) Bytes() int {
	n := 0
	for _, c := range s.Candidates {
		n += len(c.Person) + len(c.Assistant)
	}
	return n
}

func standingSentences(text string) []string {
	var out []string
	for _, s := range turncheck.ProseSentences(text) {
		if turncheck.FirstPersonFuture(s) || standingWordsRE.MatchString(s) {
			out = append(out, s)
		}
	}
	return out
}

func TurnID(t turncheck.RecordedTurn) string {
	sum := sha256.Sum256([]byte(t.Start.UTC().Format(time.RFC3339Nano) + "\x00" + t.Person))
	return hex.EncodeToString(sum[:6])
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func utf8Start(b byte) bool {
	return b&0xC0 != 0x80
}
