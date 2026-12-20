package control

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalControlWire(t *testing.T) {
	dir := t.TempDir()
	owner := LocalOwner{Kind: "local", Principal: "example-coordinator", Incarnation: strings.Repeat("a", 32), Generation: 9, EnrollmentRef: "example:decision", Coordinator: LocalCoordinator{SelectedConfig: filepath.Join(dir, "selected"), CanonicalConfig: filepath.Join(dir, "canonical"), Runtime: dir, Target: "primary", Sources: strings.Repeat("b", 64)}}
	own, _ := json.Marshal(owner)
	payload := `{"enabled":false,"paused":false,"stop":false,"awaitingUser":true,"completed":true,"episodeHold":true,"note":"example","stopLanesAt":"2030-01-01T00:00:00Z","stopLanesDropQueued":true,"briefHold":[{"action":"handoff","target":"example"}],"openQuestion":{"at":"2030-01-01T00:00:00Z"},"completion":{"declared_at":"2030-01-01T00:00:00Z"},"question":{"version":1,"id":"example","kind":"example","raisedAt":"2030-01-01T00:00:00Z","build":"fixture","holds":"loop","basis":"example","evidence":[],"options":[],"answerers":[]},"updatedAt":"2030-01-01T00:00:00Z","ownership":` + string(own) + `}`
	wire := `["` + LocalControlTag + `",` + payload + `]`
	r, err := DecodeLocalControl([]byte(wire))
	if err != nil {
		t.Fatal(err)
	}
	data, err := r.Restrict("stop", time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	after, err := DecodeLocalControl(data)
	if err != nil || after.Owner != owner {
		t.Fatal(after, err)
	}
	var before map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payload), &before); err != nil {
		t.Fatal(err)
	}
	for k, v := range before {
		if k != "stop" && k != "updatedAt" && !bytes.Equal(v, after.fields[k]) {
			t.Errorf("changed %s", k)
		}
	}
	if string(after.fields["stop"]) != "true" || !after.updated.Equal(r.updated.Add(time.Nanosecond)) {
		t.Fatal("stop/time")
	}
	for _, s := range []string{
		"null", payload, wire + " true", strings.Replace(wire, LocalControlTag, "unknown", 1), wire[:len(wire)-1] + ",0]",
		strings.Replace(wire, `"paused":false`, `"paused":true,"paused":false`, 1),
		strings.Replace(wire, `"paused":false`, `"Paused":false`, 1),
		strings.Replace(wire, `"paused":false,`, "", 1),
		strings.Replace(wire, `"stop":false`, `"stop":null`, 1),
		strings.Replace(wire, `"generation":9`, `"generation":0`, 1),
		strings.Replace(wire, `"generation":9`, `"generation":8,"generation":9`, 1),
		strings.Replace(wire, `"target":"primary"`, `"target":"primary","unknown":1`, 1),
		strings.Replace(wire, `"enabled":false`, `"enabled":false,"bbTarget":null`, 1),
		strings.Replace(wire, `"kind":"local"`, `"kind":"local","threadId":"thr_example"`, 1),
		strings.Replace(wire, `"principal":"example-coordinator"`, `"principal":null`, 1),
		strings.Replace(wire, `"kind":"example"`, `"kind":"a","kind":"b"`, 1),
		strings.Repeat(" ", LocalControlLimit) + wire,
	} {
		if got, e := DecodeLocalControl([]byte(s)); e == nil || got != nil {
			t.Fatal("invalid local encoding admitted")
		}
	}
	for _, s := range []string{wire, payload} {
		p := filepath.Join(dir, FileName)
		if err := os.WriteFile(p, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := UpdateChecked(dir, func(*File) error { t.Fatal("generic update entered"); return nil }); err == nil {
			t.Fatal("generic update succeeded")
		}
		got, err := os.ReadFile(p)
		if err != nil || string(got) != s {
			t.Fatal("refusal replaced control")
		}
	}
}

func TestLoadInvalidLegacyControl(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
	}{
		{"empty", ""},
		{"truncated", `{"enabled":true,`},
		{"garbage Z", "Z-fictional-control"},
		{"garbage Q", "Q-fictional-control"},
		{"timestamp", `{"enabled":true,"updatedAt":"fictional-time-sentinel"}`},
		{"shape", `{"enabled":"fictional-value"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, FileName)
			if err := os.WriteFile(path, []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := Load(dir)
			if err == nil || err.Error() != "control.json: invalid control record" || f.Enabled {
				t.Errorf("enabled %t, error %v", f.Enabled, err)
			}
			var syntax *json.SyntaxError
			var shape *json.UnmarshalTypeError
			switch tc.name {
			case "timestamp":
				var parse *time.ParseError
				if errors.As(err, &parse) {
					t.Error("retained raw timestamp error")
				}
			case "shape":
				if !errors.As(err, &shape) || shape.Offset != int64(len(tc.raw)-1) {
					t.Error("lost type error or offset")
				}
			default:
				wantOffset := int64(len(tc.raw))
				if strings.HasPrefix(tc.name, "garbage") {
					wantOffset = 1
				}
				if !errors.As(err, &syntax) || syntax.Offset != wantOffset || syntax.Error() != "" {
					t.Error("expected only the syntax error class and offset")
				}
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != tc.raw {
				t.Error("load changed damaged evidence")
			}
		})
	}
}

func TestLoadLegacyLocalBindingRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(`{"ownership":{"kind":"local"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); !errors.Is(err, ErrLocalControl) {
		t.Fatalf("expected local control refusal, got %v", err)
	}
}
