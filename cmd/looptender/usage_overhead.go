package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/laneoverhead"
)

const usageOverheadHelp = `usage-overhead --evidence FILE
usage-overhead --baseline FILE --candidate FILE
usage-overhead --export --assignments FILE --bindings FILE
Build a version 1 export on stdout from a pinned private BB assignment capture
and explicit coordinator bindings. See docs/design/usage-measurement.md for the
input format. Use --evidence on the saved export to see the report.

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

func exportLaneWork(e env, capturePath, bindingsPath string) int {
	raw, err := readUsageRankFile(bindingsPath)
	var b laneoverhead.Bindings
	if err != nil || !usageTypedFields(raw, reflect.TypeOf(b)) || json.Unmarshal(raw, &b) != nil {
		e.errf("usage-overhead: invalid or unreadable bindings")
		return exitFailed
	}
	capture, err := readUsageRankFile(capturePath)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(capture)) != b.CaptureSHA256 || !utf8.Valid(capture) || !duplicateGoalUnicode(capture) {
		e.errf("usage-overhead: unreadable assignment capture or digest mismatch")
		return exitFailed
	}
	rows, err := control.LaneOverheadRows(capture, b.Record, b.RecordRevision)
	if err != nil {
		e.errf("usage-overhead: invalid, unsupported or stale assignment capture")
		return exitFailed
	}
	owners := make(map[string]laneoverhead.Owner, len(rows))
	for _, row := range rows {
		owners[row.Spec.ID] = laneoverhead.Owner{Lane: row.Spec.Lane, Revision: row.Revision}
	}
	x, err := laneoverhead.BuildExport(b, owners)
	if err != nil {
		e.errf("usage-overhead: %v", err)
		return exitFailed
	}
	out, err := json.Marshal(x)
	if err != nil || len(out)+1 > usageEvidenceLimit || laneoverhead.Attribute(parseLaneWorkExport(out)).Status != "attributed" {
		e.errf("usage-overhead: invalid or oversized lane work export")
		return exitFailed
	}
	if _, err := e.stdout.Write(append(out, '\n')); err != nil {
		return exitFailed
	}
	return exitOK
}

func usageOverheadCommand(e env, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprint(e.stdout, usageOverheadHelp)
		return 0
	}
	out := usageOverheadReport{Version: 1, AsOf: time.Now().UTC(), Limits: usageOverheadLimits}
	switch {
	case len(args) == 5 && args[0] == "--export" && args[1] == "--assignments" && args[2] != "" && args[3] == "--bindings" && args[4] != "":
		return exportLaneWork(e, args[2], args[4])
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
