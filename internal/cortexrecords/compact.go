package cortexrecords

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CompactFormat names the compact text form of packet v3 (CXL-P in the .ctx
// redesign): the same selected packet, one line per record, short field keys
// and a fixed legend, in place of the indented JSON. It is a rendering, not a second record system: it is built from the
// same evaluated records, inventories and binding as ScopePacket, and it
// decodes back to the identical packet v3 bytes or refuses.
const CompactFormat = "cxl-p/1"

// RefusalCompactPacket is the one refusal for compact text that does not
// decode to a packet v3 value: malformed, truncated, reordered or unknown.
const RefusalCompactPacket RefusalCode = "invalid_compact_packet"

// compactPreamble is fixed text. The decoder requires it byte for byte, so a
// changed trust statement or legend is a refusal, never a silent variant.
var compactPreamble = fmt.Sprintf(`Cortex scope packet v%d, compact form %s
Supplied claims, unverified (%s); runtime authority %s; no record grants permission.
Limits: %s
Legend: "@id kind status" starts a record. Fields: t observed, p provenance (agent|person|control|receipt), src source ref, by recorded by, v record schema version (shown when not 1), ap appliesTo, via requested scopes matched through appliesTo, sup supersedes, sby asserted superseded by, cw conflicts with, cp conflict peers, ev evidence kind, evref evidence ref, fb feedback JSON, b block index (shown when not previous+1). "|" lines: the claim verbatim. "v|" lines: the recorded person statement verbatim. "~ file" and "# scope" apply to the records that follow. Quoted values are Go string literals. resolved means completion is claimed, not verified, and needs review; a person decision with sby is preserved for review; conflicts are unresolved.
`, PacketVersion, CompactFormat, TrustBoundary, RuntimeAuthority, packetLimitations)

var (
	compactKinds = map[RecordKind]string{KindCoordinatorIdentity: "coordinator", KindLaneObligation: "obligation", KindWorkArtifact: "artifact",
		KindControlNote: "control", KindPersonDecision: "decision", KindFact: "fact"}
	compactStatuses = map[RecordStatus]string{StatusActive: "active", StatusSuperseded: "superseded", StatusResolved: "resolved",
		StatusUnknown: "unknown", StatusConflict: "conflict", StatusNeedsReview: "review"}
	compactProvenance = map[ProvenanceKind]string{ProvenanceAgentClaim: "agent", ProvenanceRecordedPersonStatement: "person",
		ProvenanceControlReference: "control", ProvenanceArtifactReceipt: "receipt"}
)

func reverse[K comparable](m map[K]string) map[string]K {
	r := make(map[string]K, len(m))
	for k, v := range m {
		r[v] = k
	}
	return r
}

// CompactPacket selects exactly as ScopePacket does and renders the packet in
// the compact form. Output is PRIVATE, like the packet. Before returning, it
// decodes its own output and refuses unless that equals the packet v3 value,
// so a field the form cannot carry is a refusal, never a silent loss. The
// request budget bounds the compact bytes.
func CompactPacket(files []MarkdownFile, req PacketRequest) ([]byte, error) {
	p, err := buildScopePacket(files, req)
	if err != nil {
		return nil, err
	}
	out, err := renderCompact(p)
	if err != nil {
		return nil, err
	}
	back, err := decodeCompact(out)
	if err != nil {
		return nil, err
	}
	want, err1 := json.Marshal(p)
	got, err2 := json.Marshal(back)
	if err1 != nil || err2 != nil || !bytes.Equal(want, got) {
		return nil, failure(RefusalCompactPacket)
	}
	if len(out) > req.MaxBytes {
		return nil, failure(RefusalPacketOverflow)
	}
	return out, nil
}

// DecodeCompactPacket parses compact text back into the packet v3 bytes that
// ScopePacket writes for the same files and request. The request budget is
// not applied: the v3 form is the larger one.
func DecodeCompactPacket(b []byte) ([]byte, error) {
	p, err := decodeCompact(b)
	if err != nil {
		return nil, err
	}
	body, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return nil, failure(RefusalCompactPacket)
	}
	if !p.Request.JSON {
		body = append([]byte(fmt.Sprintf(packetTextHeader, PacketVersion)), body...)
	}
	return append(body, '\n'), nil
}

// derived holds the evaluated fields that Evaluate computes from a record's
// own fields and relations. The form writes a field only when the record's
// value differs from this, so drift between the two costs bytes, not meaning.
func derived(rec EvaluatedRecord) EvaluatedRecord {
	d := EvaluatedRecord{TrustState: TrustStateUnverified, EvidenceState: EvidenceStateNone}
	if rec.Verification != nil && rec.Verification.Kind != EvidenceNone {
		d.EvidenceState = EvidenceStateSuppliedUnverified
		switch rec.Verification.Kind {
		case EvidenceSupervisorIdle, EvidenceSupervisorCompleted, EvidenceLaneCompleted:
			d.EvidenceState = EvidenceStateNotCorrectnessEvidence
			d.ReviewReasons = append(d.ReviewReasons, ReviewSupervisorNotCorrectness)
		}
	}
	switch rec.Status {
	case StatusActive:
		d.PresentationState = PresentActive
	case StatusResolved:
		d.PresentationState = PresentResolvedUnverified
		d.ReviewReasons = append(d.ReviewReasons, ReviewUnverifiedCompletion)
	case StatusUnknown:
		d.PresentationState = PresentUnknown
	case StatusNeedsReview:
		d.PresentationState = PresentNeedsReview
		d.ReviewReasons = append(d.ReviewReasons, ReviewExplicitNeedsReview)
	}
	if len(rec.AssertedSupersededBy) > 0 {
		d.PresentationState = PresentAssertedSuperseded
		if rec.Kind == KindPersonDecision {
			d.DecisionPreserved = true
			d.ReviewReasons = append(d.ReviewReasons, ReviewAssertedSupersessionOfPersonChoice)
		}
	}
	if rec.Status == StatusConflict || len(rec.ConflictPeers) > 0 {
		d.PresentationState = PresentUnresolvedConflict
		d.ReviewReasons = append(d.ReviewReasons, ReviewUnresolvedConflict)
	}
	d.ReviewNeeded = len(d.ReviewReasons) > 0
	return d
}

// bare reports whether a value can be written without quoting.
func bare(v string) bool {
	if v == "" || v == "-" || v[0] == '"' {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c <= ' ' || c >= 0x7f || c == ',' || c == '"' || c == '\\' || c == '=' {
			return false
		}
	}
	return true
}

func enc(v string) string {
	if bare(v) {
		return v
	}
	return strconv.Quote(v)
}

func encList(vs []string) string {
	parts := make([]string, len(vs))
	for i, v := range vs {
		parts[i] = enc(v)
	}
	return strings.Join(parts, ",")
}

func flag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func textLines(buf *strings.Builder, prefix, text string) {
	for _, line := range strings.Split(text, "\n") {
		buf.WriteString(prefix)
		if line != "" {
			buf.WriteByte(' ')
			buf.WriteString(line)
		}
		buf.WriteByte('\n')
	}
}

func renderCompact(p scopePacket) ([]byte, error) {
	var b strings.Builder
	b.WriteString(compactPreamble)
	b.WriteString("binding " + enc(p.Binding) + "\n")
	b.WriteString("request scopes=" + encList(p.Request.Scopes) + " max=" + strconv.Itoa(p.Request.MaxBytes))
	if p.Request.JSON {
		b.WriteString(" json=1")
	}
	b.WriteString("\nrecords " + strconv.Itoa(len(p.Records)) + "\n")
	via := map[string][]string{}
	for _, a := range p.AppliedAcross {
		via[a.ID] = a.MatchedScopes
	}
	file, scope, next := "", "", 0
	for i, rec := range p.Records {
		kind, ok1 := compactKinds[rec.Kind]
		status, ok2 := compactStatuses[rec.Status]
		prov, ok3 := compactProvenance[rec.Provenance.Kind]
		if !ok1 || !ok2 || !ok3 || (rec.SchemaVersion != SchemaVersion && rec.SchemaVersion != FeedbackSchemaVersion) || rec.GrantsPermission || rec.TrustState != TrustStateUnverified {
			return nil, failure(RefusalCompactPacket)
		}
		if i == 0 || rec.RelativePath != file {
			file, next = rec.RelativePath, 1
			b.WriteString("~ " + enc(file) + "\n")
		}
		if i == 0 || rec.Scope != scope {
			scope = rec.Scope
			b.WriteString("# " + enc(scope) + "\n")
		}
		fmt.Fprintf(&b, "@%s %s %s t=%s p=%s src=%s", enc(rec.ID), kind, status, rec.ObservedAt.Format(time.RFC3339Nano), prov, enc(rec.Provenance.SourceRef))
		if rec.Provenance.RecordedBy != "" {
			b.WriteString(" by=" + enc(rec.Provenance.RecordedBy))
		}
		if rec.SchemaVersion != SchemaVersion {
			b.WriteString(" v=" + strconv.Itoa(rec.SchemaVersion))
		}
		for _, f := range []struct {
			key  string
			vals []string
		}{{"ap", rec.AppliesTo}, {"via", via[rec.ID]}, {"sup", rec.Supersedes}, {"sby", rec.AssertedSupersededBy}, {"cw", rec.ConflictsWith}, {"cp", rec.ConflictPeers}} {
			if len(f.vals) > 0 {
				b.WriteString(" " + f.key + "=" + encList(f.vals))
			}
		}
		if rec.Verification != nil {
			b.WriteString(" ev=" + enc(string(rec.Verification.Kind)))
			if rec.Verification.Ref != "" {
				b.WriteString(" evref=" + enc(rec.Verification.Ref))
			}
		}
		if rec.Feedback != nil {
			fb, err := json.Marshal(rec.Feedback)
			if err != nil {
				return nil, failure(RefusalCompactPacket)
			}
			b.WriteString(" fb=" + strconv.Quote(string(fb)))
		}
		if rec.BlockIndex != next {
			b.WriteString(" b=" + strconv.Itoa(rec.BlockIndex))
		}
		next = rec.BlockIndex + 1
		d := derived(rec)
		if rec.PresentationState != d.PresentationState {
			b.WriteString(" state=" + enc(string(rec.PresentationState)))
		}
		if rec.EvidenceState != d.EvidenceState {
			b.WriteString(" es=" + enc(string(rec.EvidenceState)))
		}
		if rec.DecisionPreserved != d.DecisionPreserved {
			b.WriteString(" dp=" + flag(rec.DecisionPreserved))
		}
		if !slices.Equal(rec.ReviewReasons, d.ReviewReasons) {
			if len(rec.ReviewReasons) == 0 {
				b.WriteString(" rr=-")
			} else {
				rr := make([]string, len(rec.ReviewReasons))
				for j, r := range rec.ReviewReasons {
					rr[j] = string(r)
				}
				b.WriteString(" rr=" + encList(rr))
			}
		}
		if rec.ReviewNeeded != (len(rec.ReviewReasons) > 0) {
			b.WriteString(" rn=" + flag(rec.ReviewNeeded))
		}
		b.WriteByte('\n')
		textLines(&b, "|", rec.Claim)
		if rec.Provenance.VerbatimStatement != "" {
			textLines(&b, "v|", rec.Provenance.VerbatimStatement)
		}
	}
	b.WriteString("omitted-open " + strconv.Itoa(len(p.OmittedOpen)) + " (open obligations and decisions outside the requested scopes; first line of claim)\n")
	for _, o := range p.OmittedOpen {
		kind, ok := compactKinds[o.Kind]
		if !ok || o.WhyOmitted != OmittedOpenReason {
			return nil, failure(RefusalCompactPacket)
		}
		b.WriteString("- " + enc(o.ID) + " " + kind + " " + enc(o.Scope) + " |")
		if o.Claim != "" {
			b.WriteString(" " + o.Claim)
		}
		b.WriteByte('\n')
	}
	b.WriteString("end\n")
	return []byte(b.String()), nil
}

// compactReader walks the text line by line and refuses on the first
// deviation; it never skips or guesses a line.
type compactReader struct {
	lines []string
	i     int
}

func (r *compactReader) peek() (string, bool) {
	if r.i >= len(r.lines) {
		return "", false
	}
	return r.lines[r.i], true
}

func (r *compactReader) take(prefix string) (string, bool) {
	line, ok := r.peek()
	if !ok || !strings.HasPrefix(line, prefix) {
		return "", false
	}
	r.i++
	return line[len(prefix):], true
}

// value reads one value or comma-separated list at s[i:], returning the items
// and the index after them.
func value(s string, i int) ([]string, int, bool) {
	var items []string
	for {
		if i < len(s) && s[i] == '"' {
			q, err := strconv.QuotedPrefix(s[i:])
			if err != nil {
				return nil, 0, false
			}
			v, err := strconv.Unquote(q)
			if err != nil {
				return nil, 0, false
			}
			items, i = append(items, v), i+len(q)
		} else {
			j := i
			for j < len(s) && s[j] != ',' && s[j] != ' ' {
				j++
			}
			if j == i || !bare(s[i:j]) && s[i:j] != "-" {
				return nil, 0, false
			}
			items, i = append(items, s[i:j]), j
		}
		if i < len(s) && s[i] == ',' {
			i++
			continue
		}
		return items, i, true
	}
}

// fields parses " key=value" pairs; keys may not repeat.
func fields(s string) (map[string][]string, []string, bool) {
	m, order := map[string][]string{}, []string{}
	i := 0
	for i < len(s) {
		if s[i] != ' ' {
			return nil, nil, false
		}
		eq := strings.IndexByte(s[i:], '=')
		if eq < 2 {
			return nil, nil, false
		}
		key := s[i+1 : i+eq]
		if _, dup := m[key]; dup || strings.ContainsAny(key, " \"") {
			return nil, nil, false
		}
		vals, j, ok := value(s, i+eq+1)
		if !ok {
			return nil, nil, false
		}
		m[key], order, i = vals, append(order, key), j
	}
	return m, order, true
}

func one(m map[string][]string, key string) (string, bool) {
	v, ok := m[key]
	if !ok || len(v) != 1 {
		return "", false
	}
	return v[0], true
}

func readText(r *compactReader, prefix string) string {
	var lines []string
	for {
		line, ok := r.peek()
		if !ok || (line != prefix && !strings.HasPrefix(line, prefix+" ")) {
			return strings.Join(lines, "\n")
		}
		r.i++
		lines = append(lines, strings.TrimPrefix(strings.TrimPrefix(line, prefix), " "))
	}
}

func decodeCompact(b []byte) (scopePacket, error) {
	bad := func() (scopePacket, error) { return scopePacket{}, failure(RefusalCompactPacket) }
	if len(b) > MaxPacketBytes || !bytes.HasPrefix(b, []byte(compactPreamble)) || !bytes.HasSuffix(b, []byte("\nend\n")) {
		return bad()
	}
	r := &compactReader{lines: strings.Split(strings.TrimSuffix(string(b[len(compactPreamble):]), "\n"), "\n")}
	p := scopePacket{Version: PacketVersion, TrustBoundary: TrustBoundary, RuntimeAuthority: RuntimeAuthority, Limitations: packetLimitations,
		IncludedIDs: []string{}, AppliedAcross: []AppliedAcross{}, OmittedOpen: []OmittedOpen{}, Records: []EvaluatedRecord{}}
	line, ok := r.take("binding ")
	if !ok {
		return bad()
	}
	if v, j, ok := value(line, 0); !ok || j != len(line) || len(v) != 1 {
		return bad()
	} else {
		p.Binding = v[0]
	}
	line, ok = r.take("request")
	if !ok {
		return bad()
	}
	m, _, ok := fields(line)
	maxStr, okMax := one(m, "max")
	maxBytes, err := strconv.Atoi(maxStr)
	if !ok || !okMax || err != nil || strconv.Itoa(maxBytes) != maxStr || len(m["scopes"]) == 0 {
		return bad()
	}
	p.Request = PacketRequest{Scopes: m["scopes"], MaxBytes: maxBytes}
	if j, has := one(m, "json"); has {
		if j != "1" {
			return bad()
		}
		p.Request.JSON = true
	}
	if len(m) != 2+boolInt(p.Request.JSON) {
		return bad()
	}
	line, ok = r.take("records ")
	count, err := strconv.Atoi(line)
	if !ok || err != nil || count < 0 || count > MaxPacketRecords || strconv.Itoa(count) != line {
		return bad()
	}
	kinds, statuses, provs := reverse(compactKinds), reverse(compactStatuses), reverse(compactProvenance)
	file, scope, next, haveFile, haveScope := "", "", 0, false, false
	for n := 0; n < count; n++ {
		if line, ok := r.take("~ "); ok {
			v, j, ok := value(line, 0)
			if !ok || j != len(line) || len(v) != 1 {
				return bad()
			}
			file, next, haveFile = v[0], 1, true
		}
		if line, ok := r.take("# "); ok {
			v, j, ok := value(line, 0)
			if !ok || j != len(line) || len(v) != 1 {
				return bad()
			}
			scope, haveScope = v[0], true
		}
		line, ok := r.take("@")
		if !haveFile || !haveScope || !ok {
			return bad()
		}
		head := strings.SplitN(line, " ", 4)
		if len(head) != 4 {
			return bad()
		}
		ids, j, ok := value(head[0], 0)
		kind, okK := kinds[head[1]]
		status, okS := statuses[head[2]]
		if !ok || j != len(head[0]) || len(ids) != 1 || !okK || !okS {
			return bad()
		}
		m, order, ok := fields(" " + head[3])
		if !ok {
			return bad()
		}
		rec := EvaluatedRecord{Record: Record{SchemaVersion: SchemaVersion, ID: ids[0], Kind: kind, Scope: scope, Status: status},
			RelativePath: file, BlockIndex: next, TrustState: TrustStateUnverified}
		var matched []string
		var rrSet, rnSet, stateSet, esSet, dpSet bool
		for _, key := range order {
			vals := m[key]
			v := vals[0]
			single := len(vals) == 1
			switch key {
			case "t":
				ts, err := time.Parse(time.RFC3339Nano, v)
				if !single || err != nil || ts.Format(time.RFC3339Nano) != v {
					return bad()
				}
				rec.ObservedAt = ts
			case "p":
				k, ok := provs[v]
				if !single || !ok {
					return bad()
				}
				rec.Provenance.Kind = k
			case "src":
				rec.Provenance.SourceRef = v
			case "by":
				rec.Provenance.RecordedBy = v
			case "v":
				if !single || v != strconv.Itoa(FeedbackSchemaVersion) {
					return bad()
				}
				rec.SchemaVersion = FeedbackSchemaVersion
			case "ap":
				rec.AppliesTo = vals
			case "via":
				matched = vals
			case "sup":
				rec.Supersedes = vals
			case "sby":
				rec.AssertedSupersededBy = vals
			case "cw":
				rec.ConflictsWith = vals
			case "cp":
				rec.ConflictPeers = vals
			case "ev":
				rec.Verification = &Verification{Kind: EvidenceKind(v)}
			case "evref":
				if rec.Verification == nil {
					return bad()
				}
				rec.Verification.Ref = v
			case "fb":
				var fb Feedback
				if !single || json.Unmarshal([]byte(v), &fb) != nil {
					return bad()
				}
				rec.Feedback = &fb
			case "b":
				bi, err := strconv.Atoi(v)
				if !single || err != nil || bi < 0 || strconv.Itoa(bi) != v || bi == next {
					return bad()
				}
				rec.BlockIndex = bi
			case "state":
				rec.PresentationState, stateSet = PresentationState(v), true
			case "es":
				rec.EvidenceState, esSet = EvidenceState(v), true
			case "dp":
				if v != "0" && v != "1" {
					return bad()
				}
				rec.DecisionPreserved, dpSet = v == "1", true
			case "rr":
				rrSet = true
				if !(single && v == "-") {
					for _, x := range vals {
						rec.ReviewReasons = append(rec.ReviewReasons, ReviewReason(x))
					}
				}
			case "rn":
				if v != "0" && v != "1" {
					return bad()
				}
				rec.ReviewNeeded, rnSet = v == "1", true
			default:
				return bad()
			}
			if !single && key != "ap" && key != "via" && key != "sup" && key != "sby" && key != "cw" && key != "cp" && key != "rr" {
				return bad()
			}
		}
		if _, ok := m["t"]; !ok {
			return bad()
		}
		if _, ok := m["p"]; !ok {
			return bad()
		}
		if _, ok := m["src"]; !ok {
			return bad()
		}
		d := derived(rec)
		if !stateSet {
			rec.PresentationState = d.PresentationState
		}
		if !esSet {
			rec.EvidenceState = d.EvidenceState
		}
		if !dpSet {
			rec.DecisionPreserved = d.DecisionPreserved
		}
		if !rrSet {
			rec.ReviewReasons = d.ReviewReasons
		}
		if !rnSet {
			rec.ReviewNeeded = len(rec.ReviewReasons) > 0
		}
		next = rec.BlockIndex + 1
		if l, ok := r.peek(); !ok || (l != "|" && !strings.HasPrefix(l, "| ")) {
			return bad()
		}
		rec.Claim = readText(r, "|")
		rec.Provenance.VerbatimStatement = readText(r, "v|")
		p.Records = append(p.Records, rec)
		p.IncludedIDs = append(p.IncludedIDs, rec.ID)
		if len(matched) > 0 {
			p.AppliedAcross = append(p.AppliedAcross, AppliedAcross{rec.ID, rec.Scope, matched})
		}
	}
	line, ok = r.take("omitted-open ")
	if !ok {
		return bad()
	}
	nStr, rest, _ := strings.Cut(line, " ")
	omitted, err := strconv.Atoi(nStr)
	if err != nil || omitted < 0 || omitted > MaxInputRecords || strconv.Itoa(omitted) != nStr ||
		rest != "(open obligations and decisions outside the requested scopes; first line of claim)" {
		return bad()
	}
	for n := 0; n < omitted; n++ {
		line, ok := r.take("- ")
		if !ok {
			return bad()
		}
		head, claim, found := strings.Cut(line, " |")
		parts := strings.Split(head, " ")
		if !found || len(parts) != 3 || (claim != "" && !strings.HasPrefix(claim, " ")) {
			return bad()
		}
		id, j1, ok1 := value(parts[0], 0)
		sc, j2, ok2 := value(parts[2], 0)
		kind, okK := kinds[parts[1]]
		if !ok1 || !ok2 || !okK || j1 != len(parts[0]) || j2 != len(parts[2]) || len(id) != 1 || len(sc) != 1 {
			return bad()
		}
		p.OmittedOpen = append(p.OmittedOpen, OmittedOpen{id[0], kind, sc[0], strings.TrimPrefix(claim, " "), OmittedOpenReason})
	}
	if _, ok := r.take("end"); !ok || r.i != len(r.lines) {
		return bad()
	}
	// Accept only the canonical spelling: what the renderer writes for this
	// packet. Reordered fields, needless quoting and explicit fields equal to
	// their derivation decode to the same value but are refused.
	if canon, err := renderCompact(p); err != nil || !bytes.Equal(canon, b) {
		return bad()
	}
	return p, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
