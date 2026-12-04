package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func referenceServiceInputs(t *testing.T, platform string) (serviceHost, string, string) {
	t.Helper()
	base := t.TempDir()
	h := serviceHost{platform: platform, home: filepath.Join(base, "fictional-home"), configHome: filepath.Join(base, "config"), uid: 1001, executable: filepath.Join(base, "bin", "looptender"), searchPath: "private-do-not-display"}
	return h, filepath.Join(base, "state"), filepath.Join(base, "space 中文", "loop.yaml")
}

func referenceServiceFixture(t *testing.T, platform string) (serviceHost, servicePlan, []byte) {
	t.Helper()
	h, dir, cfg := referenceServiceInputs(t, platform)
	p, e := newServicePlan(h, dir, cfg)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	return h, p, raw
}
func TestMemoryInventoryReferencesServiceDecoder(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		t.Run(platform, func(t *testing.T) {
			if runtime.GOOS == "windows" && platform == "linux" {
				// Native clean Windows paths contain backslashes, which the
				// systemd executable policy refuses. Assert that boundary rather
				// than inventing a positive cross-host systemd plan. The darwin
				// model still runs the entire decoder corpus on Windows.
				h, dir, cfg := referenceServiceInputs(t, platform)
				referenceServiceSystemdPathRefusal(t, h, dir, cfg)
				return
			}
			h, p, raw := referenceServiceFixture(t, platform)
			decoded, e := parseMemoryReferenceService(raw, h, p.StateDir)
			if e != nil || decoded != p {
				t.Fatal("valid plan changed", e)
			}
			aliasValue, _ := json.Marshal(p.Config)
			cases := map[string]string{
				"unknown":           strings.TrimSuffix(string(raw), "}") + `,"unknown":true}`,
				"case-alias":        strings.TrimSuffix(string(raw), "}") + `,"CONFIG":` + string(aliasValue) + `}`,
				"duplicate":         strings.TrimSuffix(string(raw), "}") + `,"config":"anything"}`,
				"escaped-duplicate": strings.TrimSuffix(string(raw), "}") + `,"confi\u0067":"anything"}`,
				"trailing":          string(raw) + ` {}`, "nonobject": `[]`, "null": `null`,
			}
			for _, key := range []string{"schemaVersion", "backend", "uid", "label", "definition", "stateDir", "config", "executable", "searchPath"} {
				for _, val := range []string{"null", "true", "[]", "{}"} {
					var obj map[string]json.RawMessage
					_ = json.Unmarshal(raw, &obj)
					obj[key] = json.RawMessage(val)
					b, _ := json.Marshal(obj)
					cases[key+val] = string(b)
				}
			}
			for _, key := range []string{"backend", "uid", "stateDir", "label", "definition", "config"} {
				var obj map[string]any
				_ = json.Unmarshal(raw, &obj)
				obj[key] = "wrong"
				b, _ := json.Marshal(obj)
				cases["wrong-"+key] = string(b)
			}
			for name, b := range cases {
				t.Run(name, func(t *testing.T) {
					if _, e := parseMemoryReferenceService([]byte(b), h, p.StateDir); e == nil {
						t.Fatal("invalid service admitted")
					}
				})
			}
			padded := append(append([]byte{}, raw...), []byte(strings.Repeat(" ", 65536-len(raw)))...)
			if _, e = parseMemoryReferenceService(padded, h, p.StateDir); e != nil {
				t.Fatal("exact64KiB refused")
			}
			if _, e = parseMemoryReferenceService(append(padded, ' '), h, p.StateDir); e == nil {
				t.Fatal("overflow admitted")
			}
			p.Config = filepath.Join(h.home, strings.Repeat("x", 4096))
			b, _ := json.Marshal(p)
			if _, e = parseMemoryReferenceService(b, h, p.StateDir); e == nil {
				t.Fatal("unrepresentable path admitted")
			}
		})
	}
}

// This portable fixture exercises the same refusal on Unix too, where a
// backslash can be a literal filename character. No executable is created/run.
func TestMemoryInventoryReferencesServiceSystemdPathRefusal(t *testing.T) {
	h, dir, cfg := referenceServiceInputs(t, "linux")
	if runtime.GOOS != "windows" {
		h.executable = filepath.Join(filepath.Dir(h.executable), `loop\tender`)
	}
	referenceServiceSystemdPathRefusal(t, h, dir, cfg)
}

func referenceServiceSystemdPathRefusal(t *testing.T, h serviceHost, dir, cfg string) {
	t.Helper()
	if !strings.Contains(h.executable, `\`) {
		t.Fatal("fixture must exercise a backslash-containing executable")
	}
	// First prove native path/type/identity validity under the other modeled
	// backend, so an unrelated malformed fixture cannot satisfy the refusal.
	compatible := h
	compatible.platform = "darwin"
	if _, err := newServicePlan(compatible, dir, cfg); err != nil {
		t.Fatal("native paths must be valid before testing systemd refusal", err)
	}
	const want = "systemd executable path must not contain quotes or backslashes; install the binary at a stable path"
	p, err := newServicePlan(h, dir, cfg)
	if err == nil || err.Error() != want {
		t.Fatalf("systemd native-path refusal: got %v, want %q", err, want)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := parseMemoryReferenceService(raw, h, dir)
	if !errors.Is(err, errMemoryReferences) || decoded != (servicePlan{}) {
		t.Fatalf("decoder must refuse the whole systemd plan: got %+v, %v", decoded, err)
	}
}

func TestMemoryInventoryReferencesServiceCapture(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native private service acquisition unsupported; no-IO refusal covered")
	}
	base := referenceNativeFixture(t)
	var e error
	state := filepath.Join(base, "state")
	if e = os.Mkdir(state, 0700); e != nil {
		t.Fatal(e)
	}
	uid, _ := memoryCurrentUID()
	h := serviceHost{platform: runtime.GOOS, home: base, uid: int(uid), configHome: filepath.Join(base, "config"), executable: filepath.Join(base, "not-executed"), searchPath: "secret-fixture-path"}
	p, e := newServicePlan(h, state, filepath.Join(base, "missing-config.yaml"))
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(p)
	path := filepath.Join(state, h.recordName())
	if e = os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	req := memoryReferenceRequest{ConfigHome: filepath.Join(base, "absent-config"), SavedServices: []memoryReferenceService{{"service", "selected", state, h.platform, h.home, h.configHome, h.uid}}}
	access := memoryReferenceAccess()
	calls := 0
	access.inventory = referenceTestCapture(t, &calls)
	r, e := captureMemoryReferenceInventory(context.Background(), req, access)
	if e != nil || calls != 1 || len(r.Producer.References) != 1 {
		t.Fatalf("service declaration lost %+v %v", r.Producer, e)
	}
	digest := sha256.Sum256(raw)
	found := false
	for _, o := range r.Producer.Observations {
		if o.Kind == "saved_service" {
			found = true
			if o.SHA256 != hex.EncodeToString(digest[:]) || o.Path != path {
				t.Fatal("digest/acquisition provenance mismatch")
			}
		}
	}
	if !found {
		t.Fatal("service observation missing")
	}
	public, _ := json.Marshal(r)
	if strings.Contains(string(public), "secret-fixture-path") || strings.Contains(string(public), path) {
		t.Fatal("private service leak")
	}
	original, _ := os.ReadFile(path)
	if string(original) != string(raw) {
		t.Fatal("service mutated")
	}
	// Actual descriptor permissions are checked before raw bytes are accepted.
	if e = os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	if b, e := readMemoryReferenceService(path); e == nil || b != nil {
		t.Fatal("nonprivate service admitted")
	}
}
func TestMemoryInventoryReferencesServiceIsolation(t *testing.T) {
	req, access, _ := referenceDirectoryFixture(t, nil)
	uid, _ := memoryCurrentUID()
	h, p, raw := referenceServiceFixture(t, access.platform)
	h.uid = int(uid)
	p, e := newServicePlan(h, p.StateDir, p.Config)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ = json.Marshal(p)
	req.SavedServices = []memoryReferenceService{{"s", "bad", p.StateDir, h.platform, h.home, h.configHome, h.uid}, {"s", "good", p.StateDir, h.platform, h.home, h.configHome, h.uid}, {"s", "wrong-user", p.StateDir, h.platform, h.home, h.configHome, h.uid + 1}, {"s", "other-device", p.StateDir, "windows", h.home, h.configHome, h.uid}}
	count := 0
	access.readService = func(string) ([]byte, error) {
		count++
		if count == 1 {
			return []byte(`{"CONFIG":"wrong"}`), nil
		}
		return raw, nil
	}
	r, e := captureMemoryReferences(context.Background(), req, access)
	if e != nil || count != 2 || len(r.References) != 1 || !r.UnresolvedSelection {
		t.Fatalf("service failure poisoned other selection: %+v %v", r, e)
	}
	if r.References[0].ConfigPath != p.Config {
		t.Fatal("selected config bytes changed")
	}
}

type referenceFile struct {
	reader              io.Reader
	info                os.FileInfo
	closeErr, errorRead error
	reads, closes       int
}

func (f *referenceFile) Stat() (os.FileInfo, error) { return f.info, nil }
func (f *referenceFile) Close() error               { f.closes++; return f.closeErr }
func (f *referenceFile) Read(b []byte) (int, error) {
	f.reads++
	if f.errorRead != nil {
		return 0, f.errorRead
	}
	return f.reader.Read(b)
}

type referenceMode struct {
	os.FileInfo
	mode os.FileMode
}

func (f referenceMode) Mode() os.FileMode { return f.mode }
func TestMemoryInventoryReferencesServiceReadFaults(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native UID/file identity injection; unsupported-platform no-IO tested")
	}
	path := filepath.Join(t.TempDir(), "record.json")
	if e := os.WriteFile(path, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"good", "read", "close", "growth", "nonprivate", "nonregular", "missing-info", "path-replaced"} {
		t.Run(name, func(t *testing.T) {
			f := &referenceFile{reader: bytes.NewReader([]byte("{}")), info: info}
			current := info
			switch name {
			case "read":
				f.errorRead = errors.New("injected read")
			case "close":
				f.closeErr = errors.New("injected close")
			case "growth":
				f.reader = bytes.NewReader(bytes.Repeat([]byte("x"), 65537))
			case "nonprivate":
				f.info = referenceMode{info, 0644}
			case "nonregular":
				f.info = referenceMode{info, os.ModeNamedPipe | 0600}
			case "missing-info":
				f.info = nil
			case "path-replaced":
				p := filepath.Join(t.TempDir(), "other")
				if e := os.WriteFile(p, []byte("{}"), 0600); e != nil {
					t.Fatal(e)
				}
				current, e = os.Stat(p)
				if e != nil {
					t.Fatal(e)
				}
			}
			raw, e := readMemoryReferenceServiceWith(path, func(string) (memoryReferenceServiceFile, error) { return f, nil }, func(string) (os.FileInfo, error) { return current, nil })
			if name == "good" {
				if e != nil || string(raw) != "{}" {
					t.Fatal("whole-file positive", e)
				}
			} else if e == nil || raw != nil {
				t.Fatal("failed read exposed bytes")
			}
			if f.closes != 1 {
				t.Fatal("descriptor not closed exactly once")
			}
			if (name == "nonprivate" || name == "nonregular" || name == "missing-info") && f.reads != 0 {
				t.Fatal("admission after byte read")
			}
		})
	}
}

func TestMemoryInventoryReferencesServiceBudgetVersions(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		t.Run(platform, func(t *testing.T) {
			if runtime.GOOS == "windows" && platform == "linux" {
				h, dir, cfg := referenceServiceInputs(t, platform)
				referenceServiceSystemdPathRefusal(t, h, dir, cfg)
				return
			}
			h, p, _ := referenceServiceFixture(t, platform)
			p.SchemaVersion = 2
			p.BudgetMax = 5
			p.BudgetWindow = 1800
			p.BudgetClock = serviceBudgetClock(platform)
			p.BudgetEpoch = strings.Repeat("a", 64)
			raw, e := json.Marshal(p)
			if e != nil {
				t.Fatal(e)
			}
			got, e := parseMemoryReferenceService(raw, h, p.StateDir)
			if e != nil || got != p || got.Config != p.Config {
				t.Fatal("schema2 writer/reader mismatch", e)
			}
			var fields map[string]json.RawMessage
			if json.Unmarshal(raw, &fields) != nil {
				t.Fatal("fixture")
			}
			for key := range fields {
				t.Run("missing_"+key, func(t *testing.T) {
					var row map[string]json.RawMessage
					json.Unmarshal(raw, &row)
					delete(row, key)
					b, _ := json.Marshal(row)
					if _, e := parseMemoryReferenceService(b, h, p.StateDir); e == nil {
						t.Fatal("missing schema2 writer field accepted", key)
					}
				})
			}
			cases := map[string][]string{"budgetMax": {"0", "-1", "21", "1.5", `"5"`, "null"}, "budgetWindow": {"0", "59", "86401", "1.5", `"1800"`, "null"}, "budgetClock": {`""`, `"fictional-clock"`, "1", "null"}, "budgetEpoch": {`""`, `"invalid"`, `"` + strings.Repeat("A", 64) + `"`, "1", "null"}}
			for key, values := range cases {
				for _, value := range values {
					var row map[string]json.RawMessage
					json.Unmarshal(raw, &row)
					row[key] = json.RawMessage(value)
					b, _ := json.Marshal(row)
					if _, e := parseMemoryReferenceService(b, h, p.StateDir); e == nil {
						t.Fatal("invalid policy field accepted", key, value)
					}
				}
				value := string(fields[key])
				for _, bad := range []string{strings.TrimSuffix(string(raw), "}") + `,"` + key + `":` + value + `}`, strings.Replace(string(raw), `"`+key+`"`, `"`+strings.ToUpper(key)+`"`, 1)} {
					if _, e := parseMemoryReferenceService([]byte(bad), h, p.StateDir); e == nil {
						t.Fatal("duplicate/alias accepted", key)
					}
				}
			}
			legacy := p
			legacy.SchemaVersion = 1
			legacy.BudgetMax = 0
			legacy.BudgetWindow = 0
			legacy.BudgetClock = ""
			legacy.BudgetEpoch = ""
			base, _ := json.Marshal(legacy)
			for _, key := range []string{"budgetMax", "budgetWindow", "budgetClock", "budgetEpoch"} {
				value := "0"
				if key == "budgetClock" || key == "budgetEpoch" {
					value = `""`
				}
				bad := strings.TrimSuffix(string(base), "}") + `,"` + key + `":` + value + `}`
				if _, e := parseMemoryReferenceService([]byte(bad), h, p.StateDir); e == nil {
					t.Fatal("schema1 expanded", key)
				}
			}
		})
	}
}
