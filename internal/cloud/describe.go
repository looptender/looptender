package cloud

import (
	"encoding/json"
	"fmt"
	"strings"
)

func Describe(body []byte, m Masking) (string, error) {
	var p Payload
	if err := json.Unmarshal(body, &p); err != nil {
		return "", fmt.Errorf("describe payload: %w", err)
	}
	lanes := 0
	for _, l := range p.Loops {
		lanes += len(l.Lanes)
	}
	s := p.Summary
	var b strings.Builder
	fmt.Fprintf(&b, "The next push would send (masking: %s, %d bytes):\n", m, len(body))
	fmt.Fprintf(&b, "  Counts: %d loops, %d working, %d need you, %d at a limit, %d lanes, %d inactive, %d archived.\n", s.Loops, s.Working, s.NeedsYou, s.AtLimit, s.Lanes, s.Inactive, s.Archived)
	switch m {
	case MaskCounts:
		b.WriteString("  Per loop: nothing; only the counts and the device's build and system.\n")
	case MaskNames:
		fmt.Fprintf(&b, "  Per loop, for %d loops and %d lanes: name, state, whether it needs you, supervisor, hold codes, last check, provider, model and sends.\n", len(p.Loops), lanes)
	default:
		fmt.Fprintf(&b, "  Per loop, for %d loops and %d lanes: state, whether it needs you, supervisor, hold codes, last check, provider and sends. Names are replaced by \"Loop 1\", \"Lane 1\" and \"%s\".\n", len(p.Loops), lanes, p.Device.DeviceName)
	}
	b.WriteString("  Archived and inactive loops are counted, not listed, unless one needs you.\n")
	b.WriteString("  Never sent: prompts, transcripts, notes, paths, repositories, accounts or credentials.\n")
	return b.String(), nil
}
