package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"time"

	"github.com/looptender/looptender/internal/laneoverhead"
)

const usageOverheadHelp = `usage-overhead --evidence FILE
usage-overhead --baseline FILE --candidate FILE
Attribute recorded lane tokens in an explicit, coordinator-written lane work export
(version 1: attempts with assignment, revision, lane, recorded owner, kind, retry link,
outcome, times and token counters) to work, retries, duplicate assignments and lane
startup, review and handoff overhead, with acceptance, rework and latency beside them.
JSON only. No configuration, provider query, transcript read or runtime write; paths
are never output. With --baseline and --candidate, compare two equivalent workloads.
`

const usageOverheadLimits = "Attribution of author-supplied, recorded token counters to structured categories. Repeated or misassigned work is attributed, not shown to be avoidable at a lower cost. A recorded difference between two workloads is not a measured subscription saving and is withheld when useful work, review quality or counter coverage differs. Unresolved categories mean the structured evidence cannot tell duplication from useful work. No transcript text, account attribution or quota price is used."

type usageOverheadReport struct {
	Version    int                      `json:"version"`
	AsOf       time.Time                `json:"asOf"`
	Report     *laneoverhead.Report     `json:"attribution,omitempty"`
	Comparison *laneoverhead.Comparison `json:"comparison,omitempty"`
	Limits     string                   `json:"limits"`
}

// readLaneWorkExport reads one explicit export with the same bounded,
// nonblocking regular-file boundary as usage-rank. Unknown fields, repeated
// keys and case-insensitive aliases are refused, so a misspelled or doubled
// ownership or retry field cannot read as absent or last-wins.
func readLaneWorkExport(path string) laneoverhead.Export {
	b, err := readUsageRankFile(path)
	if err != nil {
		return laneoverhead.Export{}
	}
	return parseLaneWorkExport(b)
}

func parseLaneWorkExport(b []byte) laneoverhead.Export {
	var x laneoverhead.Export
	if !usageTypedFields(b, reflect.TypeOf(x)) {
		return x
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&x) != nil || d.Decode(new(any)) != io.EOF {
		return laneoverhead.Export{}
	}
	return x
}

func usageOverheadCommand(e env, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprint(e.stdout, usageOverheadHelp)
		return 0
	}
	out := usageOverheadReport{Version: 1, AsOf: time.Now().UTC(), Limits: usageOverheadLimits}
	switch {
	case len(args) == 2 && args[0] == "--evidence" && args[1] != "":
		r := laneoverhead.Attribute(readLaneWorkExport(args[1]))
		out.Report = &r
	case len(args) == 4 && args[0] == "--baseline" && args[2] == "--candidate" && args[1] != "" && args[3] != "":
		c := laneoverhead.Compare(readLaneWorkExport(args[1]), readLaneWorkExport(args[3]))
		out.Comparison = &c
	default:
		fmt.Fprint(e.stderr, usageOverheadHelp)
		return exitUsage
	}
	if json.NewEncoder(e.stdout).Encode(out) != nil {
		return 1
	}
	return 0
}
