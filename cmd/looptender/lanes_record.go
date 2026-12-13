package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/textfile"
)

func init() { nativelane.BuildVersion = version }

func lanesRecordCommand(e env, args []string) int {
	fs, path := lanesNativeFlags("record")
	publishable := fs.Bool("publishable", false, "the form that leaves out the route ID, paths and the remote URL")
	asJSON := fs.Bool("json", false, "the stored canonical bytes, unchanged")
	bundle := fs.Bool("bundle", false, "the signed draft-5 bundle for the publishable form, unchanged, for a person to publish beside it")
	cfg, code := lanesNativeParse(e, "record", fs, path, args)
	if code >= 0 {
		return code
	}
	id := ""
	if fs.NArg() > 0 {
		id = fs.Arg(0)
		if fs.Parse(fs.Args()[1:]) != nil || fs.NArg() != 0 {
			id = ""
		}
	}
	if id == "" || (*bundle && (*publishable || *asJSON)) {
		e.errf("usage: looptender lanes record -c CONFIG LANE [--publishable] [--json] | --bundle")
		return exitUsage
	}
	f, _, err := nativelane.Load(cfg.Loop.StateDir)
	if err != nil {
		e.errf("lanes record: %v", err)
		return exitFailed
	}
	l, ok := f.Find(id)
	if !ok {
		e.errf("lanes record: no lane %q in %s", id, cfg.Loop.Name)
		return exitFailed
	}
	if *bundle {
		return lanesWriteBundle(e, cfg.Loop.StateDir, l)
	}
	b, err := nativelane.ReadRecord(cfg.Loop.StateDir, l.ID, *publishable)
	if err != nil {
		if errors.Is(err, textfile.ErrNotExist) {
			e.errf("lanes record: lane %s has no record; %s", l.ID, nativelane.DescribeRecordState(nativelane.RecordStatus(cfg.Loop.StateDir, l.ID), l.Finished()))
		} else {
			e.errf("lanes record: lane %s: the record file could not be read", l.ID)
		}
		return exitFailed
	}
	if *asJSON {
		e.stdout.Write(b)
		return exitOK
	}
	return lanesWriteRecord(e, l.ID, b, *publishable, nativelane.SignStatus(cfg.Loop.StateDir, l.ID))
}

func lanesWriteBundle(e env, stateDir string, l nativelane.Lane) int {
	st := nativelane.SignStatus(stateDir, l.ID)
	if !st.Signed {
		e.errf("lanes record: lane %s has no signed bundle; %s", l.ID, nativelane.DescribeSignState(st))
		return exitFailed
	}
	b, err := nativelane.ReadBundle(stateDir, l.ID)
	if err != nil {
		e.errf("lanes record: lane %s: the bundle file could not be read", l.ID)
		return exitFailed
	}
	e.stdout.Write(b)
	return exitOK
}

func lanesWriteRecord(e env, id string, b []byte, publishable bool, sig nativelane.SignState) int {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var r map[string]any
	if dec.Decode(&r) != nil {
		e.errf("lanes record: lane %s: the record file is not valid JSON", id)
		return exitFailed
	}
	sum := sha256.Sum256(b)
	form := "local"
	if publishable {
		form = "publishable"
	}
	w := e.stdout
	fmt.Fprintf(w, "record of lane %s, %s form (%v, draft, %s)\n", id, form, r["recordVersion"], recordSignedHeader(sig))
	reasons, _ := r["nullReasons"].(map[string]any)
	val := func(path string) string {
		var cur any = r
		for _, p := range strings.Split(path, ".") {
			m, _ := cur.(map[string]any)
			cur = m[p]
		}
		if cur == nil {
			if why, ok := reasons[path].(string); ok {
				return "unknown (" + why + ")"
			}
			return "none"
		}
		return fmt.Sprint(cur)
	}
	rows := [][2]string{
		{"repository", "sha256 " + val("repository.urlSha256") + ", url " + val("repository.url")},
		{"base", val("base.commit")},
		{"head", val("head.commit")},
		{"branch", val("head.branch") + ", still on it: " + val("head.onSpawnedBranch")},
		{"pull request", val("pullRequest")},
		{"loop", val("loop")},
		{"lane", val("lane")},
		{"route", val("route.provider") + ", model " + val("route.model")},
		{"started", val("startedAt") + " (claimed by Looptender, not proved)"},
		{"settled", val("settledAt")},
		{"observed", val("observedAt")},
		{"outcome", lanesRecordOutcome(r["outcome"])},
		{"handoff", "sha256 " + val("handoffSha256")},
		{"report", "sha256 " + val("reportSha256")},
		{"looptender", val("looptender.version") + ", commit " + val("looptender.commit")},
	}
	if local, ok := r["local"].(map[string]any); ok {
		keys := make([]string, 0, len(local))
		for k := range local {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			rows = append(rows, [2]string{"local " + k, fmt.Sprint(local[k])})
		}
	}
	rows = append(rows, [2]string{"bytes sha256", hex.EncodeToString(sum[:])})
	rows = append(rows, [2]string{"signature", strings.TrimPrefix(nativelane.DescribeSignState(sig), "signature: ")})
	if sig.Signed {
		rows = append(rows, [2]string{"", "of the publishable form; it shows nothing about who wrote the code, whether the work"},
			[2]string{"", "is right, or when anything happened; check it with Traceweave's checker (lanes record --bundle)"})
	}
	for _, row := range rows {
		fmt.Fprintf(w, "  %-15s %s\n", row[0], row[1])
	}
	return exitOK
}

func lanesRecordOutcome(v any) string {
	o, _ := v.(map[string]any)
	s := fmt.Sprint(o["state"])
	if x, ok := o["outcome"].(string); ok {
		s += ", " + x
	}
	if x, ok := o["errorClass"].(string); ok {
		s += " (" + x + ")"
	}
	return s
}

func lanesRecordsCommand(e env, args []string) int {
	fs, path := lanesNativeFlags("records")
	commit := fs.String("commit", "", "a head commit, full or at least 7 hex digits")
	asJSON := fs.Bool("json", false, "versioned JSON")
	cfg, code := lanesNativeParse(e, "records", fs, path, args)
	if code >= 0 {
		return code
	}
	want := strings.ToLower(strings.TrimSpace(*commit))
	if fs.NArg() != 0 || !nativelane.ValidCommitPrefix(want) {
		e.errf("usage: looptender lanes records -c CONFIG --commit SHA [--json]; SHA is 7 to 64 hex digits")
		return exitUsage
	}
	f, _, err := nativelane.Load(cfg.Loop.StateDir)
	if err != nil {
		e.errf("lanes records: %v", err)
		return exitFailed
	}
	found := nativelane.FindByCommit(cfg.Loop.StateDir, f, want)
	if *asJSON {
		if found == nil {
			found = []nativelane.CommitMatch{}
		}
		out := map[string]any{"version": 1, "loop": cfg.Loop.Name, "commit": want, "records": found}
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
		return exitOK
	}
	if len(found) == 0 {
		fmt.Fprintf(e.stdout, "no lane record of %s names head %s\n", cfg.Loop.Name, want)
		return exitOK
	}
	for _, m := range found {
		fmt.Fprintf(e.stdout, "%s\thead %s\tsettled %v\t%s\trecord sha256 %s\n", m.Lane, m.HeadCommit, m.SettledAt, lanesRecordOutcome(m.Outcome), m.RecordSha256)
	}
	return exitOK
}

type lanesSignView struct {
	nativelane.SignState
	Text string `json:"text"`
}

type lanesRecordState struct {
	nativelane.RecordState
	Text      string         `json:"text"`
	Signature *lanesSignView `json:"signature,omitempty"`
}

func lanesRecordView(stateDir string, l nativelane.Lane) lanesRecordState {
	s := nativelane.RecordStatus(stateDir, l.ID)
	v := lanesRecordState{RecordState: s, Text: nativelane.DescribeRecordState(s, l.Finished())}
	if s.Written {
		g := nativelane.SignStatus(stateDir, l.ID)
		v.Signature = &lanesSignView{SignState: g, Text: nativelane.DescribeSignState(g)}
	}
	return v
}

func recordSignedHeader(sig nativelane.SignState) string {
	switch {
	case !sig.Signed:
		return "unsigned"
	case sig.KeyOrigin == nativelane.KeyThisDevice:
		return "signed by this device's key"
	case sig.KeyOrigin == nativelane.KeyRetiredDevice:
		return "signed by a key this device retired"
	case sig.KeyOrigin == nativelane.KeyOther:
		return "signed by a key that is not this device's"
	}
	return "signed; this device has no key to compare"
}
