package sharedpaths

import "strconv"

// Request is supplied protocol data, not proof of host enrollment, current
// sources, ownership or a permitted native profile. Those checks follow parsing.
type Request struct {
	Mode, Attempt, Executable, Host          string
	Record                                   Reference
	BudgetMS                                 uint64
	Selection                                []int
	DescribeToken, Sources, MembershipDigest string
	Bases                                    []Base
	Membership                               Membership
	digest                                   string
}

// Digest binds the complete admitted request, including its remaining budget.
func (r Request) Digest() string { return r.digest }

// Reference preserves the saved reference fields used by the frozen contract.
// Optional strings are nonempty when present, and optional booleans allow only
// true. The request digest retains original absence rather than marshaling these
// zero-valued Go fields back into the protocol.
type Reference struct {
	ID, ThreadID, EnvironmentID, ProjectID, HostID string
	Project, Provider, ConfigPath, Loop            string
	RegistryID, RegistryStateDir, StartJSONBin     string
	StartJSON, FollowsStandard                     bool
	Publication                                    *Publication
}

type Publication struct{ State, Source, ID string }
type Base struct {
	Repo int
	OID  string
}
type Membership struct {
	Members  []Member
	Excluded []ExcludedMember
}
type Member struct {
	Label, Role, ThreadID, ProjectID, EnvironmentID, HostID, Path, Status string
	ParentThreadID                                                        *string
}
type ExcludedMember struct {
	ThreadID, ParentThreadID, ProjectID string
	ArchivedAt, DeletedAt               *uint64
}

// ParseRequest performs raw, exact-field and supplied-data relationship checks
// without IO. It does not validate the descriptor against live host state.
// Every failure returns an empty request and the same opaque protocol error.
func ParseRequest(mode string, raw []byte) (Request, error) {
	value, err := parseBindingValue(raw)
	if err != nil {
		return Request{}, errWireValue
	}
	r, err := parseRequest(mode, value)
	if err != nil {
		return Request{}, errWireValue
	}
	return r, nil
}

func parseRequest(mode string, value any) (Request, error) {
	keys := []string{"version", "attempt", "record", "executable", "host", "budgetMs"}
	switch mode {
	case "describe":
	case "validate":
		keys = append(keys, "selection")
	case "collect":
		keys = append(keys, "selection", "describeToken", "sources", "bases", "membership", "membershipDigest")
	default:
		return Request{}, errWireValue
	}
	o, ok := wireObject(value, keys, nil)
	if !ok || o["version"] != uint64(1) {
		return Request{}, errWireValue
	}
	r := Request{Mode: mode}
	var err error
	r.Record, err = parseReference(o["record"])
	if err != nil {
		return Request{}, err
	}
	if r.Attempt, ok = wireText(o["attempt"]); !ok || !attemptText(r.Attempt) {
		return Request{}, errWireValue
	}
	if r.Executable, ok = wireText(o["executable"]); !ok {
		return Request{}, errWireValue
	}
	if r.Host, ok = wireText(o["host"]); !ok || r.Host != r.Record.HostID {
		return Request{}, errWireValue
	}
	if r.BudgetMS, ok = wireUint(o["budgetMs"], 1, 20000); !ok {
		return Request{}, errWireValue
	}
	if mode != "describe" {
		r.Selection, err = parseSelection(o["selection"])
		if err != nil {
			return Request{}, err
		}
	}
	if mode == "collect" {
		for _, field := range []struct {
			key string
			dst *string
		}{
			{"describeToken", &r.DescribeToken}, {"sources", &r.Sources}, {"membershipDigest", &r.MembershipDigest},
		} {
			*field.dst, ok = wireText(o[field.key])
			if !ok || !lowerHex(*field.dst, 64) {
				return Request{}, errWireValue
			}
		}
		r.Bases, err = parseBases(o["bases"], r.Selection)
		if err != nil {
			return Request{}, err
		}
		r.Membership, err = parseMembership(o["membership"], r.Record)
		if err != nil {
			return Request{}, err
		}
		digest, err := bindingDigest(o["membership"])
		if err != nil || digest != r.MembershipDigest {
			return Request{}, errWireValue
		}
	}
	r.digest, err = bindingDigest(value)
	return r, err
}

func wireObject(value any, required, optional []string) (map[string]any, bool) {
	o, ok := value.(map[string]any)
	if !ok || len(o) < len(required) || len(o) > len(required)+len(optional) {
		return nil, false
	}
	allowed := make(map[string]bool, len(required)+len(optional))
	for _, k := range required {
		if _, exists := o[k]; !exists {
			return nil, false
		}
		allowed[k] = true
	}
	for _, k := range optional {
		allowed[k] = true
	}
	for k := range o {
		if !allowed[k] {
			return nil, false
		}
	}
	return o, true
}

func wireText(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok && len(s) > 0 && len(s) <= 4096
}

func wireUint(v any, min, max uint64) (uint64, bool) {
	n, ok := v.(uint64)
	return n, ok && n >= min && n <= max
}

func lowerHex(s string, length int) bool {
	if len(s) != length {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func attemptText(s string) bool {
	if len(s) < 1 || len(s) > 128 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func registryText(s string) bool { return len(s) == 37 && s[:5] == "loop_" && lowerHex(s[5:], 32) }

func parseReference(value any) (Reference, error) {
	r := Reference{}
	fields := []struct {
		key string
		dst *string
	}{
		{"id", &r.ID}, {"threadId", &r.ThreadID}, {"environmentId", &r.EnvironmentID},
		{"projectId", &r.ProjectID}, {"hostId", &r.HostID}, {"project", &r.Project},
		{"provider", &r.Provider}, {"configPath", &r.ConfigPath}, {"loop", &r.Loop},
	}
	keys := make([]string, 0, len(fields))
	for _, f := range fields {
		keys = append(keys, f.key)
	}
	o, ok := wireObject(value, keys, []string{"publication", "registryId", "registryStateDir", "startJson", "startJsonBin", "followsStandard"})
	if !ok {
		return Reference{}, errWireValue
	}
	for _, f := range fields {
		*f.dst, ok = wireText(o[f.key])
		if !ok {
			return Reference{}, errWireValue
		}
	}
	for _, f := range []struct {
		key string
		dst *string
	}{
		{"registryId", &r.RegistryID}, {"registryStateDir", &r.RegistryStateDir}, {"startJsonBin", &r.StartJSONBin},
	} {
		if v, exists := o[f.key]; exists {
			*f.dst, ok = wireText(v)
			if !ok {
				return Reference{}, errWireValue
			}
		}
	}
	if r.RegistryID != "" && !registryText(r.RegistryID) {
		return Reference{}, errWireValue
	}
	for _, f := range []struct {
		key string
		dst *bool
	}{{"startJson", &r.StartJSON}, {"followsStandard", &r.FollowsStandard}} {
		if v, exists := o[f.key]; exists {
			if v != true {
				return Reference{}, errWireValue
			}
			*f.dst = true
		}
	}
	if v, exists := o["publication"]; exists {
		pub, ok := v.(map[string]any)
		if !ok {
			return Reference{}, errWireValue
		}
		keys := []string{"state", "source"}
		if pub["state"] == "registered" {
			keys = append(keys, "id")
		}
		p, ok := wireObject(v, keys, nil)
		if !ok || p["source"] != "cli_registry" {
			return Reference{}, errWireValue
		}
		r.Publication = &Publication{Source: "cli_registry"}
		switch p["state"] {
		case "registered":
			r.Publication.State = "registered"
			r.Publication.ID, ok = wireText(p["id"])
			if !ok || !registryText(r.Publication.ID) {
				return Reference{}, errWireValue
			}
		case "repair_needed":
			r.Publication.State = "repair_needed"
		default:
			return Reference{}, errWireValue
		}
	}
	encoded, err := bindingBytes(value)
	if err != nil || len(encoded) > 65536 {
		return Reference{}, errWireValue
	}
	return r, nil
}

func parseSelection(value any) ([]int, error) {
	a, ok := value.([]any)
	if !ok || len(a) < 1 || len(a) > 16 {
		return nil, errWireValue
	}
	out := make([]int, len(a))
	for i, v := range a {
		if v != uint64(i+1) {
			return nil, errWireValue
		}
		out[i] = i + 1
	}
	return out, nil
}

func parseBases(value any, selection []int) ([]Base, error) {
	a, ok := value.([]any)
	if !ok || len(a) != len(selection) {
		return nil, errWireValue
	}
	out := make([]Base, len(a))
	for i, v := range a {
		o, ok := wireObject(v, []string{"repo", "oid"}, nil)
		if !ok || o["repo"] != uint64(selection[i]) {
			return nil, errWireValue
		}
		oid, ok := wireText(o["oid"])
		if !ok || !lowerHex(oid, 40) {
			return nil, errWireValue
		}
		out[i] = Base{Repo: selection[i], OID: oid}
	}
	return out, nil
}

func nullableText(v any) (*string, bool) {
	if v == nil {
		return nil, true
	}
	s, ok := wireText(v)
	return &s, ok
}

func nullableTime(v any) (*uint64, bool) {
	if v == nil {
		return nil, true
	}
	n, ok := wireUint(v, 0, 9007199254740991)
	return &n, ok
}

func parseMembership(value any, record Reference) (Membership, error) {
	o, ok := wireObject(value, []string{"members", "excluded"}, nil)
	if !ok {
		return Membership{}, errWireValue
	}
	a, ok := o["members"].([]any)
	if !ok || len(a) < 1 || len(a) > 32 {
		return Membership{}, errWireValue
	}
	excluded, ok := o["excluded"].([]any)
	if !ok || len(excluded)+len(a)-1 > 200 {
		return Membership{}, errWireValue
	}
	out := Membership{Members: make([]Member, len(a)), Excluded: make([]ExcludedMember, len(excluded))}
	seen := make(map[string]bool, len(a)+len(excluded))
	for i, v := range a {
		m := &out.Members[i]
		fields := []struct {
			key string
			dst *string
		}{
			{"label", &m.Label}, {"role", &m.Role}, {"threadId", &m.ThreadID}, {"projectId", &m.ProjectID},
			{"environmentId", &m.EnvironmentID}, {"hostId", &m.HostID}, {"path", &m.Path}, {"status", &m.Status},
		}
		keys := []string{"parentThreadId"}
		for _, f := range fields {
			keys = append(keys, f.key)
		}
		row, ok := wireObject(v, keys, nil)
		if !ok {
			return Membership{}, errWireValue
		}
		for _, f := range fields {
			*f.dst, ok = wireText(row[f.key])
			if !ok {
				return Membership{}, errWireValue
			}
		}
		m.ParentThreadID, ok = nullableText(row["parentThreadId"])
		if !ok || m.Label != "L"+strconv.Itoa(i+1) || m.Status != "open" || m.ProjectID != record.ProjectID || m.HostID != record.HostID || seen[m.ThreadID] {
			return Membership{}, errWireValue
		}
		seen[m.ThreadID] = true
		if i == 0 {
			if m.Role != "primary" || m.ThreadID != record.ThreadID || m.EnvironmentID != record.EnvironmentID {
				return Membership{}, errWireValue
			}
		} else {
			if m.Role != "child" || m.ParentThreadID == nil || *m.ParentThreadID != record.ThreadID {
				return Membership{}, errWireValue
			}
			if i > 1 && out.Members[i-1].ThreadID >= m.ThreadID {
				return Membership{}, errWireValue
			}
		}
	}
	for i, v := range excluded {
		m := &out.Excluded[i]
		row, ok := wireObject(v, []string{"threadId", "parentThreadId", "projectId", "archivedAt", "deletedAt"}, nil)
		if !ok {
			return Membership{}, errWireValue
		}
		if m.ThreadID, ok = wireText(row["threadId"]); !ok || seen[m.ThreadID] {
			return Membership{}, errWireValue
		}
		seen[m.ThreadID] = true
		if m.ParentThreadID, ok = wireText(row["parentThreadId"]); !ok || m.ParentThreadID != record.ThreadID {
			return Membership{}, errWireValue
		}
		if m.ProjectID, ok = wireText(row["projectId"]); !ok || m.ProjectID != record.ProjectID {
			return Membership{}, errWireValue
		}
		if m.ArchivedAt, ok = nullableTime(row["archivedAt"]); !ok {
			return Membership{}, errWireValue
		}
		if m.DeletedAt, ok = nullableTime(row["deletedAt"]); !ok || m.ArchivedAt == nil && m.DeletedAt == nil {
			return Membership{}, errWireValue
		}
		if i > 0 && out.Excluded[i-1].ThreadID >= m.ThreadID {
			return Membership{}, errWireValue
		}
	}
	return out, nil
}
