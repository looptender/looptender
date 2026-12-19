package away

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/looptender/looptender/internal/snapshot"
)

type ProgressStage string

const (
	StageVerifiedLive ProgressStage = "verified_live"
	StageInstalled    ProgressStage = "installed"
	StageMerged       ProgressStage = "merged"
	StageTodo         ProgressStage = "todo"

	WriterPerson = "person"
	WriterAgent  = "agent"

	ProgressName = "progress.json"
)

type ProgressItem struct {
	ID             string        `json:"id"`
	Label          string        `json:"label"`
	Stage          ProgressStage `json:"stage"`
	MovedWhileAway bool          `json:"movedWhileAway,omitempty"`
	EvidenceWriter string        `json:"evidenceWriter,omitempty"`
	WriterKind     string        `json:"writerKind,omitempty"`
	MergedAt       *time.Time    `json:"mergedAt,omitempty"`
	Commit         string        `json:"commit,omitempty"`
}

type ProgressBar struct {
	Release      string         `json:"release,omitempty"`
	StartLabel   string         `json:"startLabel,omitempty"`
	Items        []ProgressItem `json:"items"`
	VerifiedLive int            `json:"verifiedLive"`
	Installed    int            `json:"installed"`
	Merged       int            `json:"merged"`
	Todo         int            `json:"todo"`
	MovedCount   int            `json:"movedCount"`
	SummaryText  string         `json:"summaryText"`
	AltText      string         `json:"altText"`
}

type ProgressInput struct {
	Release          string
	StartLabel       string
	IsLooptenderRepo bool
	RunningCommits   map[string]bool
	Items            []ProgressItem
}

type ProgressRecord struct {
	AwayID           string         `json:"awayId"`
	Release          string         `json:"release,omitempty"`
	IsLooptenderRepo bool           `json:"isLooptenderRepo,omitempty"`
	RunningCommits   []string       `json:"runningCommits,omitempty"`
	Items            []ProgressItem `json:"items"`
}

func (b ProgressBar) Full() bool {
	return len(b.Items) > 0 && b.VerifiedLive == len(b.Items)
}

func BuildProgressBar(in ProgressInput) ProgressBar {
	release := cleanProgressText(in.Release)
	startLabel := cleanProgressText(in.StartLabel)
	items := make([]ProgressItem, 0, len(in.Items))
	for _, raw := range in.Items {
		item := normalizeProgressItem(raw, in.IsLooptenderRepo, in.RunningCommits)
		if release == "" && item.Stage == StageTodo {
			continue
		}
		items = append(items, item)
	}
	if release != "" {
		sort.SliceStable(items, func(i, j int) bool {
			return progressReleaseGroup(items[i]) < progressReleaseGroup(items[j])
		})
	} else {
		sort.SliceStable(items, func(i, j int) bool {
			ai, aj := items[i].MergedAt, items[j].MergedAt
			if ai == nil || aj == nil {
				return false
			}
			return ai.Before(*aj)
		})
	}
	bar := ProgressBar{
		Release:    release,
		StartLabel: startLabel,
		Items:      items,
	}
	for _, item := range bar.Items {
		switch item.Stage {
		case StageVerifiedLive:
			bar.VerifiedLive++
		case StageInstalled:
			bar.Installed++
		case StageMerged:
			bar.Merged++
		default:
			bar.Todo++
		}
		if item.MovedWhileAway && item.Stage != StageTodo {
			bar.MovedCount++
		}
	}
	bar.SummaryText = progressSummaryText(bar)
	bar.AltText = progressAltText(bar)
	return bar
}

func normalizeProgressItem(raw ProgressItem, isLooptenderRepo bool, runningCommits map[string]bool) ProgressItem {
	item := ProgressItem{
		ID:             cleanProgressText(raw.ID),
		Label:          cleanProgressText(raw.Label),
		Stage:          raw.Stage,
		MovedWhileAway: raw.MovedWhileAway,
		EvidenceWriter: cleanProgressText(raw.EvidenceWriter),
		WriterKind:     strings.ToLower(cleanProgressText(raw.WriterKind)),
		Commit:         cleanProgressText(raw.Commit),
	}
	if raw.MergedAt != nil {
		t := raw.MergedAt.UTC()
		item.MergedAt = &t
	}
	switch item.Stage {
	case StageVerifiedLive, StageInstalled, StageMerged, StageTodo:
	default:
		item.Stage = StageTodo
	}
	if item.Stage == StageVerifiedLive {
		if item.EvidenceWriter == "" {
			item.Stage = StageInstalled
		} else if item.WriterKind == WriterAgent {
			if !strings.HasPrefix(strings.ToLower(item.EvidenceWriter), "agent:") {
				item.EvidenceWriter = "agent: " + item.EvidenceWriter
			}
		}
	}
	if item.Stage == StageInstalled {
		if !isLooptenderRepo || item.Commit == "" || !runningCommits[item.Commit] {
			item.Stage = StageMerged
		}
	}
	if item.Stage != StageVerifiedLive {
		item.EvidenceWriter = ""
		item.WriterKind = ""
	}
	if item.Stage == StageTodo {
		item.MovedWhileAway = false
	}
	return item
}

func progressReleaseGroup(item ProgressItem) int {
	if item.Stage == StageTodo {
		return 2
	}
	if item.MovedWhileAway {
		return 1
	}
	return 0
}

func progressSummaryText(bar ProgressBar) string {
	done := bar.VerifiedLive + bar.Installed + bar.Merged
	if bar.Release != "" {
		noun := "items"
		if len(bar.Items) == 1 {
			noun = "item"
		}
		base := fmt.Sprintf("%d of %d %s %s", done, len(bar.Items), bar.Release, noun)
		if bar.MovedCount > 0 {
			return fmt.Sprintf("%s · +%d", base, bar.MovedCount)
		}
		return base
	}
	return fmt.Sprintf("%d shipped", done)
}

func progressLegendText(bar ProgressBar) string {
	if bar.Release != "" || bar.Todo > 0 {
		return fmt.Sprintf("%d verified live, %d installed, %d merged, %d to do", bar.VerifiedLive, bar.Installed, bar.Merged, bar.Todo)
	}
	return fmt.Sprintf("%d verified live, %d installed, %d merged", bar.VerifiedLive, bar.Installed, bar.Merged)
}

func progressAltText(bar ProgressBar) string {
	if bar.StartLabel != "" {
		return fmt.Sprintf("%s since %s (%s)", bar.SummaryText, bar.StartLabel, progressLegendText(bar))
	}
	return fmt.Sprintf("%s (%s)", bar.SummaryText, progressLegendText(bar))
}

func cleanProgressText(s string) string {
	s = strings.TrimSpace(s)
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func stageLabel(s ProgressStage) string {
	switch s {
	case StageVerifiedLive:
		return "verified live"
	case StageInstalled:
		return "installed"
	case StageMerged:
		return "merged"
	default:
		return "to do"
	}
}

func stageFill(s ProgressStage) string {
	switch s {
	case StageVerifiedLive:
		return "#2563eb"
	case StageInstalled:
		return "#60a5fa"
	case StageMerged:
		return "url(#away-merged-hatch)"
	default:
		return "#e5e7eb"
	}
}

func RenderProgressBarSVG(bar ProgressBar, reducedMotion bool) string {
	const (
		svgWidth  = 480
		svgHeight = 88
		padX      = 12
		barY      = 30
		barH      = 16
		barW      = svgWidth - padX*2
		gap       = 3
		legendY   = 72
	)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" role="img" aria-label="%s" viewBox="0 0 %d %d" width="%d" height="%d">`,
		xmlEscape(bar.AltText), svgWidth, svgHeight, svgWidth, svgHeight)
	b.WriteString(`<defs><pattern id="away-merged-hatch" width="8" height="8" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">`)
	b.WriteString(`<rect width="8" height="8" fill="#dbeafe"/>`)
	b.WriteString(`<line x1="0" y1="0" x2="0" y2="8" stroke="#2563eb" stroke-width="3"/>`)
	b.WriteString(`</pattern></defs>`)
	if !reducedMotion {
		b.WriteString(`<style>.away-seg-moved{animation-name:away-seg-fill;animation-duration:360ms;animation-timing-function:ease-out;animation-fill-mode:both;transform-box:fill-box;transform-origin:left center}@keyframes away-seg-fill{from{opacity:0.25;transform:scaleX(0)}to{opacity:1;transform:scaleX(1)}}@media (prefers-reduced-motion: reduce){.away-seg-moved{animation:none !important;opacity:1 !important;transform:none !important}}</style>`)
	}
	fmt.Fprintf(&b, `<text x="%d" y="16" font-family="ui-sans-serif, system-ui, sans-serif" font-size="12" font-weight="600" fill="#111827">%s</text>`,
		padX, xmlEscape(bar.SummaryText))

	n := len(bar.Items)
	if n == 0 {
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" rx="3" fill="#e5e7eb"/>`, padX, barY, barW, barH)
	} else {
		totalGap := gap * (n - 1)
		segW := float64(barW-totalGap) / float64(n)
		if segW < 2 {
			segW = 2
		}
		movedIdx := 0
		firstMovedX := -1.0
		for i, item := range bar.Items {
			x := float64(padX) + float64(i)*(segW+gap)
			if item.MovedWhileAway && firstMovedX < 0 {
				firstMovedX = x - float64(gap)/2
			}
			title := item.Label
			if title == "" {
				title = item.ID
			}
			title = fmt.Sprintf("%s: %s", title, stageLabel(item.Stage))
			if item.Stage == StageVerifiedLive && item.EvidenceWriter != "" {
				title = fmt.Sprintf("%s (%s)", title, item.EvidenceWriter)
			}
			classAttr := ""
			styleAttr := ""
			if item.MovedWhileAway && !reducedMotion {
				classAttr = ` class="away-seg-moved"`
				styleAttr = fmt.Sprintf(` style="animation-delay:%dms"`, movedIdx*60)
				movedIdx++
			}
			fmt.Fprintf(&b, `<rect x="%.2f" y="%d" width="%.2f" height="%d" rx="2" fill="%s"%s%s><title>%s</title></rect>`,
				x, barY, segW, barH, stageFill(item.Stage), classAttr, styleAttr, xmlEscape(title))
		}
		if bar.StartLabel != "" {
			divX := float64(padX)
			if firstMovedX >= float64(padX) {
				divX = firstMovedX
			}
			fmt.Fprintf(&b, `<line x1="%.2f" y1="%d" x2="%.2f" y2="%d" stroke="#374151" stroke-width="1.5"/>`,
				divX, barY-4, divX, barY+barH+4)
			anchor := "start"
			labelX := divX + 3
			if divX > float64(svgWidth-80) {
				anchor = "end"
				labelX = divX - 3
			}
			fmt.Fprintf(&b, `<text x="%.2f" y="%d" text-anchor="%s" font-family="ui-monospace, monospace" font-size="10" fill="#4b5563">%s</text>`,
				labelX, barY-6, anchor, xmlEscape(bar.StartLabel))
		}
	}

	type legendItem struct {
		fill  string
		label string
	}
	legend := []legendItem{
		{fill: stageFill(StageVerifiedLive), label: fmt.Sprintf("%d verified live", bar.VerifiedLive)},
		{fill: stageFill(StageInstalled), label: fmt.Sprintf("%d installed", bar.Installed)},
		{fill: stageFill(StageMerged), label: fmt.Sprintf("%d merged", bar.Merged)},
	}
	if bar.Release != "" || bar.Todo > 0 {
		legend = append(legend, legendItem{fill: stageFill(StageTodo), label: fmt.Sprintf("%d to do", bar.Todo)})
	}
	lx := padX
	for _, entry := range legend {
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="10" height="10" rx="2" fill="%s"/>`, lx, legendY-9, entry.fill)
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="ui-sans-serif, system-ui, sans-serif" font-size="11" fill="#374151">%s</text>`,
			lx+14, legendY, xmlEscape(entry.label))
		lx += 112
	}
	b.WriteString(`</svg>`)
	return b.String()
}

func SaveProgress(dir string, rec ProgressRecord) error {
	if !ValidID(rec.AwayID) {
		return errors.New("progress record needs a valid away id")
	}
	if err := checkDir(dir, true); err != nil {
		return err
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(filepath.Join(dir, ProgressName), append(b, '\n'), 0o600, true)
}

func LoadProgress(dir, awayID string) (*ProgressRecord, error) {
	if err := checkDir(dir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	b, err := snapshot.ReadRecord(filepath.Join(dir, ProgressName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var rec ProgressRecord
	if err != nil || len(b) > maxBytes || json.Unmarshal(b, &rec) != nil || !ValidID(rec.AwayID) {
		return nil, ErrUnreadable
	}
	if awayID != "" && rec.AwayID != awayID {
		return nil, nil
	}
	return &rec, nil
}

func BuildProgressFromRecord(rec ProgressRecord, since time.Time) *ProgressBar {
	running := make(map[string]bool, len(rec.RunningCommits))
	for _, c := range rec.RunningCommits {
		if c = cleanProgressText(c); c != "" {
			running[c] = true
		}
	}
	startLabel := ""
	if !since.IsZero() {
		startLabel = since.Local().Format("15:04")
	}
	bar := BuildProgressBar(ProgressInput{
		Release:          rec.Release,
		StartLabel:       startLabel,
		IsLooptenderRepo: rec.IsLooptenderRepo,
		RunningCommits:   running,
		Items:            rec.Items,
	})
	if len(bar.Items) == 0 {
		return nil
	}
	return &bar
}
