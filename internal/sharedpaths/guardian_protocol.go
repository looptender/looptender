package sharedpaths

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	guardianDescriptorLimit = 65536
	guardianStatusSize      = 76
	guardianGo              = byte(0x47)
)

type guardianRepository struct {
	Admin string `json:"admin"`
	Work  string `json:"work"`
}
type guardianDescriptor struct {
	Version    uint64              `json:"version"`
	Nonce      string              `json:"nonce"`
	BudgetMS   uint64              `json:"budgetMs"`
	Operation  string              `json:"operation"`
	Scratch    string              `json:"scratch"`
	Repository *guardianRepository `json:"repository"`
	Index      string              `json:"index"`
	Config     string              `json:"config"`
	Base       string              `json:"base"`
	Head       string              `json:"head"`
}
type guardianBinding struct{ Nonce, Digest [32]byte }
type guardianStatus struct {
	Type, Kind byte
	Code       uint32
}

func guardianPath(s string) bool {
	return len(s) > 0 && len(s) <= 4096 && strings.HasPrefix(s, "/") && path.Clean(s) == s && !strings.ContainsRune(s, 0)
}
func guardianSlot(s, root, prefix string) bool {
	for i := 0; i < 32; i++ {
		if s == path.Join(root, prefix+strconv.Itoa(i)) {
			return true
		}
	}
	return false
}
func parseGuardianDescriptor(raw []byte) (guardianDescriptor, error) {
	var zero guardianDescriptor
	if len(raw) == 0 || len(raw) > guardianDescriptorLimit {
		return zero, errWireValue
	}
	v, e := parseBindingValue(raw)
	if e != nil {
		return zero, errWireValue
	}
	o, ok := wireObject(v, []string{"version", "nonce", "budgetMs", "operation", "scratch", "repository", "index", "config", "base", "head"}, nil)
	if !ok || o["version"] != uint64(1) {
		return zero, errWireValue
	}
	d := guardianDescriptor{Version: 1}
	if d.BudgetMS, ok = wireUint(o["budgetMs"], 1, 5000); !ok {
		return zero, errWireValue
	}
	for _, f := range []struct {
		k string
		p *string
	}{{"nonce", &d.Nonce}, {"operation", &d.Operation}, {"scratch", &d.Scratch}, {"index", &d.Index}, {"config", &d.Config}, {"base", &d.Base}, {"head", &d.Head}} {
		s, yes := o[f.k].(string)
		if !yes {
			return zero, errWireValue
		}
		*f.p = s
	}
	if !lowerHex(d.Nonce, 64) || !guardianPath(d.Scratch) {
		return zero, errWireValue
	}
	if o["repository"] != nil {
		r, yes := wireObject(o["repository"], []string{"admin", "work"}, nil)
		if !yes {
			return zero, errWireValue
		}
		a, aok := r["admin"].(string)
		w, wok := r["work"].(string)
		if !aok || !wok || !guardianPath(a) || !guardianPath(w) {
			return zero, errWireValue
		}
		d.Repository = &guardianRepository{a, w}
	}
	switch d.Operation {
	case "version":
		if d.Repository != nil || d.Index != "" || d.Config != "" || d.Base != "" || d.Head != "" {
			return zero, errWireValue
		}
	case "config":
		if d.Repository != nil || d.Index != "" || !guardianSlot(d.Config, d.Scratch, "config-") || d.Base != "" || d.Head != "" {
			return zero, errWireValue
		}
	case "cat-file", "ancestor", "tree", "diff":
		if d.Repository == nil || !guardianSlot(d.Index, d.Scratch, "index-") || d.Config != "" || !lowerHex(d.Base, 40) {
			return zero, errWireValue
		}
		if d.Operation == "ancestor" {
			if !lowerHex(d.Head, 40) {
				return zero, errWireValue
			}
		} else if d.Head != "" {
			return zero, errWireValue
		}
	default:
		return zero, errWireValue
	}
	return d, nil
}
func marshalGuardianDescriptor(d guardianDescriptor) ([]byte, error) {
	values := []string{d.Nonce, d.Operation, d.Scratch, d.Index, d.Config, d.Base, d.Head}
	if d.Repository != nil {
		values = append(values, d.Repository.Admin, d.Repository.Work)
	}
	for _, v := range values {
		if !utf8.ValidString(v) {
			return nil, errWireValue
		}
	}
	raw, e := json.Marshal(d)
	if e != nil {
		return nil, errWireValue
	}
	if _, e = parseGuardianDescriptor(raw); e != nil {
		return nil, e
	}
	return raw, nil
}
func guardianDescriptorBinding(raw []byte) (guardianBinding, error) {
	d, e := parseGuardianDescriptor(raw)
	if e != nil {
		return guardianBinding{}, e
	}
	b := guardianBinding{Digest: sha256.Sum256(raw)}
	n, _ := hex.DecodeString(d.Nonce)
	copy(b.Nonce[:], n)
	return b, nil
}
func validGuardianStatus(s guardianStatus) bool {
	if s.Type == 1 {
		return s.Kind == 0 && s.Code == 0
	}
	if s.Type != 2 {
		return false
	}
	switch s.Kind {
	case 1:
		return s.Code <= 255
	case 2:
		return s.Code >= 1 && s.Code <= 31
	case 3, 4:
		return s.Code == 0
	}
	return false
}
func encodeGuardianStatus(s guardianStatus, b guardianBinding) ([guardianStatusSize]byte, error) {
	var raw [guardianStatusSize]byte
	if !validGuardianStatus(s) {
		return raw, errWireValue
	}
	copy(raw[:4], "FCG1")
	raw[4] = s.Type
	raw[5] = s.Kind
	binary.BigEndian.PutUint32(raw[8:12], s.Code)
	copy(raw[12:44], b.Nonce[:])
	copy(raw[44:], b.Digest[:])
	return raw, nil
}
func decodeGuardianStatus(raw []byte, b guardianBinding) (guardianStatus, error) {
	if len(raw) != guardianStatusSize || string(raw[:4]) != "FCG1" || raw[6] != 0 || raw[7] != 0 {
		return guardianStatus{}, errWireValue
	}
	var got guardianBinding
	copy(got.Nonce[:], raw[12:44])
	copy(got.Digest[:], raw[44:])
	if got != b {
		return guardianStatus{}, errWireValue
	}
	s := guardianStatus{raw[4], raw[5], binary.BigEndian.Uint32(raw[8:12])}
	if !validGuardianStatus(s) {
		return guardianStatus{}, errWireValue
	}
	return s, nil
}

// Feed latches any refusal and never retains more than the two fixed records.
// Complete does not establish worker/guardian settlement or output completeness.
type guardianStatusReader struct {
	raw        [2 * guardianStatusSize]byte
	n, decoded int
	failed     bool
	binding    guardianBinding
	bound      bool
}

func (r *guardianStatusReader) Feed(raw []byte, b guardianBinding) ([]guardianStatus, error) {
	if r.failed || len(raw) > len(r.raw)-r.n || (r.bound && r.binding != b) {
		r.failed = true
		return nil, errWireValue
	}
	r.bound = true
	r.binding = b
	copy(r.raw[r.n:], raw)
	r.n += len(raw)
	var out []guardianStatus
	for r.decoded < 2 && r.n >= (r.decoded+1)*guardianStatusSize {
		s, e := decodeGuardianStatus(r.raw[r.decoded*guardianStatusSize:(r.decoded+1)*guardianStatusSize], b)
		if e != nil || s.Type != byte(r.decoded+1) {
			r.failed = true
			return nil, errWireValue
		}
		r.decoded++
		out = append(out, s)
	}
	return out, nil
}
func (r *guardianStatusReader) Complete() bool {
	return !r.failed && r.n == len(r.raw) && r.decoded == 2
}
