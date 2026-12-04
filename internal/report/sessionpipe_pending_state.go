package report

// The pending mode is a report-local journal, not supervision state or a
// general outbox. Its receiver must preserve the qualified deduplication store.
import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const pendingStage = ".sessionpipe.pending-stage"
const pendingMaxState = 16 << 10
const pendingMaxBody = 8 << 10
const pendingMaxCounter = (1 << 53) - 1

var ErrSessionpipePending = errors.New("Sessionpipe pending report retained or unavailable; inspect private state; only explicit qualified report flush can replay")
var ErrSessionpipeAccepted = errors.New("Sessionpipe receiver accepted the batch; local settlement or diagnostics failed; no new delivery authorized")
var ErrSessionpipePlatform = errors.New("Sessionpipe pending mode requires Darwin or Linux; nothing attempted")

func pendingSupported() bool { return runtime.GOOS == "darwin" || runtime.GOOS == "linux" }

type pipeJournal struct {
	Version    int          `json:"version"`
	ID         string       `json:"id"`
	Next       uint64       `json:"next"`
	Generation uint64       `json:"generation"`
	Pending    *pipePending `json:"pending"`
}
type pipePending struct {
	Event       string `json:"event"`
	Body        []byte `json:"body"`
	Target      string `json:"target"`
	Endpoint    string `json:"endpoint"`
	Created     int64  `json:"created"`
	LastAttempt int64  `json:"last_attempt"`
	NotBefore   int64  `json:"not_before"`
	Attempts    int    `json:"attempts"`
	Phase       string `json:"phase"`
	Auth        bool   `json:"auth"`
	Protocol    bool   `json:"protocol"`
	Expired     bool   `json:"expired"`
}

// exactJSON rejects aliases, duplicates, absent fields and null scalar/array
// values, including nested structs. Only pointers explicitly admit JSON null.
func exactJSON(b []byte, dst any) error {
	if err := exactShape(b, reflect.TypeOf(dst).Elem()); err != nil {
		return errSessionpipe
	}
	if json.Unmarshal(b, dst) != nil {
		return errSessionpipe
	}
	return nil
}
func exactObject(b []byte) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	tok, e := d.Token()
	if e != nil || tok != json.Delim('{') {
		return nil, errSessionpipe
	}
	out := map[string]json.RawMessage{}
	for d.More() {
		tok, e = d.Token()
		k, ok := tok.(string)
		if e != nil || !ok || out[k] != nil {
			return nil, errSessionpipe
		}
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return nil, errSessionpipe
		}
		out[k] = v
	}
	tok, e = d.Token()
	if e != nil || tok != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return nil, errSessionpipe
	}
	return out, nil
}
func exactShape(b []byte, t reflect.Type) error {
	if t == reflect.TypeOf(json.RawMessage{}) {
		return nil
	}
	if t.Kind() == reflect.Pointer {
		if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
			return nil
		}
		return exactShape(b, t.Elem())
	}
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return errSessionpipe
	}
	switch t.Kind() {
	case reflect.Struct:
		m, e := exactObject(b)
		if e != nil || len(m) != t.NumField() {
			return errSessionpipe
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			k := strings.Split(f.Tag.Get("json"), ",")[0]
			v, ok := m[k]
			if !ok || exactShape(v, f.Type) != nil {
				return errSessionpipe
			}
		}
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			var v []byte
			return json.Unmarshal(b, &v)
		}
		var a []json.RawMessage
		if json.Unmarshal(b, &a) != nil {
			return errSessionpipe
		}
		for _, v := range a {
			if exactShape(v, t.Elem()) != nil {
				return errSessionpipe
			}
		}
	}
	return nil
}

type pendingRecord struct {
	journal pipeJournal
	raw     []byte
	info    os.FileInfo
}

func pendingReadFile(path string, limit int) ([]byte, os.FileInfo, error) {
	i, e := snapshot.LstatRecord(path)
	if e != nil || !i.Mode().IsRegular() || i.Mode().Perm() != 0600 || i.Size() > int64(limit) {
		return nil, nil, ErrSessionpipePending
	}
	f, e := snapshot.OpenRecord(path)
	if e != nil {
		return nil, nil, ErrSessionpipePending
	}
	opened, e := f.Stat()
	if e != nil || !os.SameFile(i, opened) {
		f.Close()
		return nil, nil, ErrSessionpipePending
	}
	b, e := io.ReadAll(io.LimitReader(f, int64(limit+1)))
	ce := f.Close()
	if e != nil || ce != nil || len(b) > limit {
		return nil, nil, ErrSessionpipePending
	}
	return b, i, nil
}
func noPendingStage(dir string) bool {
	_, e := os.Lstat(filepath.Join(dir, pendingStage))
	return errors.Is(e, os.ErrNotExist)
}
func loadPipeJournal(dir string) (pendingRecord, error) {
	if !filepath.IsAbs(dir) || !noPendingStage(dir) {
		return pendingRecord{}, ErrSessionpipePending
	}
	b, i, e := pendingReadFile(filepath.Join(dir, sessionpipeFile), pendingMaxState)
	if e != nil {
		return pendingRecord{}, e
	}
	m, e := exactObject(b)
	if e != nil {
		return pendingRecord{}, ErrSessionpipePending
	}
	var version int
	if json.Unmarshal(m["version"], &version) != nil {
		return pendingRecord{}, ErrSessionpipePending
	}
	r := pendingRecord{raw: b, info: i}
	if version == 1 {
		var s pipeState
		if exactJSON(b, &s) != nil {
			return r, ErrSessionpipePending
		}
		r.journal = pipeJournal{Version: 1, ID: s.ID, Next: s.Next}
	} else if version == 2 {
		if exactJSON(b, &r.journal) != nil {
			return r, ErrSessionpipePending
		}
	} else {
		return r, ErrSessionpipePending
	}
	j := r.journal
	id, e := hex.DecodeString(j.ID)
	if e != nil || len(id) != 16 || strings.ToLower(j.ID) != j.ID || j.Next == 0 || j.Next > pendingMaxCounter {
		return r, ErrSessionpipePending
	}
	if j.Version == 2 && (j.Generation == 0 || j.Generation > pendingMaxCounter) {
		return r, ErrSessionpipePending
	}
	if p := j.Pending; p != nil {
		if p.Event != eventName(p.Event) || len(p.Body) == 0 || len(p.Body) > pendingMaxBody || p.Created <= 0 || p.Attempts < 0 || p.Attempts > 16 || p.LastAttempt < 0 || p.NotBefore < 0 || len(p.Target) != 64 || len(p.Endpoint) != 64 {
			return r, ErrSessionpipePending
		}
		if p.Phase != "prepared" && p.Phase != "uncertain" && p.Phase != "accepted" {
			return r, ErrSessionpipePending
		}
		if (p.Phase == "prepared") != (p.Attempts == 0) || p.Attempts == 0 && (p.LastAttempt != 0 || p.NotBefore != 0) || p.Attempts > 0 && (p.LastAttempt < p.Created || p.NotBefore < p.LastAttempt) {
			return r, ErrSessionpipePending
		}
		if validatePendingBody(j) != nil {
			return r, ErrSessionpipePending
		}
	}
	return r, nil
}
func presentPipeGate(dir string) (SessionpipeGate, error) {
	if _, _, e := pendingReadFile(filepath.Join(dir, SessionpipeGateFile), 1024); e != nil {
		return SessionpipeGate{}, e
	}
	return LoadSessionpipeGate(dir)
}
func pendingHash(s string) string { b := sha256.Sum256([]byte(s)); return hex.EncodeToString(b[:]) }

// Validate the closed tier-0 serializer vocabulary, not arbitrary stored JSON.
func validatePendingBody(j pipeJournal) error {
	p := j.Pending
	var batch struct {
		Events []json.RawMessage `json:"events"`
	}
	if exactJSON(p.Body, &batch) != nil || len(batch.Events) < 1 || len(batch.Events) > 2 {
		return errSessionpipe
	}
	if j.Next < 3 {
		return errSessionpipe
	}
	first := j.Next - 2
	seenID := map[string]bool{}
	expected := pipeKind(p.Event)
	for n, b := range batch.Events {
		var e struct {
			Protocol int    `json:"protocol"`
			ID       string `json:"id"`
			Type     string `json:"type"`
			Time     string `json:"time"`
			Tier     int    `json:"tier"`
			Harness  struct {
				Name string `json:"name"`
			} `json:"harness"`
			Session struct {
				ID  string `json:"id"`
				Seq uint64 `json:"seq"`
			} `json:"session"`
			Privacy struct {
				Rulesets []string `json:"rulesets"`
				PII      bool     `json:"pii"`
			} `json:"privacy"`
			Data json.RawMessage `json:"data"`
		}
		if exactJSON(b, &e) != nil {
			return errSessionpipe
		}
		data := e.Data
		if e.Protocol != 1 || e.Tier != 0 || e.Harness.Name != "looptender" || e.Session.ID != j.ID || len(e.Privacy.Rulesets) != 0 || e.Privacy.PII || len(e.ID) != 26 || strings.Trim(e.ID, "0123456789ABCDEFGHJKMNPQRSTVWXYZ") != "" || e.ID[0] > '7' || seenID[e.ID] {
			return errSessionpipe
		}
		seenID[e.ID] = true
		if _, err := time.Parse("2006-01-02T15:04:05.000Z", e.Time); err != nil {
			return errSessionpipe
		}
		want := first + 1
		if len(batch.Events) == 2 && n == 0 {
			if first != 1 || e.Type != "session.started" || e.Session.Seq != 1 {
				return errSessionpipe
			}
			var d struct {
				Source string `json:"source"`
			}
			if exactJSON(data, &d) != nil || d.Source != "startup" {
				return errSessionpipe
			}
			continue
		}
		if e.Type != expected || e.Session.Seq != want {
			return errSessionpipe
		}
		switch expected {
		case "attention.needed":
			var d struct {
				Kind string `json:"kind"`
				ID   string `json:"attention_id"`
			}
			if exactJSON(data, &d) != nil || d.Kind != "error" || d.ID != e.ID {
				return errSessionpipe
			}
		case "session.ended":
			var d struct {
				Reason string `json:"reason"`
			}
			if exactJSON(data, &d) != nil || d.Reason != "other" {
				return errSessionpipe
			}
		default:
			d, err := exactObject(data)
			if err != nil || len(d) != 0 {
				return errSessionpipe
			}
		}
	}
	if first == 1 && len(batch.Events) != 2 {
		return errSessionpipe
	}
	return nil
}
func pipeKind(event string) string {
	switch event {
	case "complete", "stop":
		return "session.ended"
	case "await_user", "error", "child_error", "hung_turn", "refusal_streak":
		return "attention.needed"
	}
	return "looptender." + eventName(event)
}
