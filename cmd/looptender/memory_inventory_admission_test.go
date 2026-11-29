package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/textfile"
)

func TestMemoryInventorySetupJSONAdmission(t *testing.T) {
	dir, path, entry, good := memoryInventoryFixture(t)
	entries, _ := json.Marshal([]registry.Entry{entry})
	empty := `{"schemaVersion":1,"entries":[]}`
	prefix := strings.TrimSuffix(string(good), "}")
	cases := []struct {
		name, raw     string
		strictInvalid bool
	}{
		{"valid", string(good), false}, {"empty", empty, false},
		{"equal", prefix + `,"entries":` + string(entries) + `}`, true},
		{"nonempty then empty", prefix + `,"entries":[]}`, true},
		{"empty then nonempty", strings.TrimSuffix(empty, "}") + `,"entries":` + string(entries) + `}`, true},
		{"equal empty", strings.TrimSuffix(empty, "}") + `,"entries":[]}`, true},
		{"escaped", prefix + `,"entr\u0069es":[]}`, true},
		{"escaped first", `{"schemaVersion":1,"entr\u0069es":[],"entries":` + string(entries) + `}`, true},
		{"case alias", prefix + `,"Entries":[]}`, false},
		{"trailing", string(good) + ` {}`, true},
	}
	for _, tc := range cases {
		for _, strict := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{true: "/strict", false: "/default"}[strict], func(t *testing.T) {
				req := inventoryRequest(dir, path)
				req.SetupAdmission = strict
				req.Registries = append(req.Registries, memoryInventoryRegistry{"second", filepath.Join(filepath.Dir(dir), "not-on-disk"), true})
				reads := map[string]int{}
				configs := 0
				report, e := collectMemoryInventory(context.Background(), req, memoryInventoryIO{
					registry: func(p string) ([]byte, error) {
						reads[p]++
						if p == dir {
							return []byte(tc.raw), nil
						}
						return good, nil
					},
					config: func(p string, o config.CaptureOptions) (config.CapturedConfig, error) {
						configs++
						if o.PrivateNoFollow != strict {
							t.Fatal("setup policy not forwarded")
						}
						return config.LoadCaptured(p, config.CaptureOptions{})
					},
				})
				if e != nil || len(report.Sources) != 2 || reads[dir] != 1 || reads[req.Registries[1].Directory] != 1 {
					t.Fatalf("single capture violated: %+v %v", reads, e)
				}
				canonical, parseErr := registry.Parse([]byte(tc.raw))
				invalid := parseErr != nil || (strict && tc.strictInvalid)
				wantCount := 2 // one good registry entry plus explicit occurrence
				if !invalid {
					wantCount += len(canonical.Entries)
				}
				if len(report.Occurrences) != wantCount || configs != wantCount {
					t.Fatal("invalid source lost other exact occurrences")
				}
				tail := report.Occurrences[len(report.Occurrences)-2:]
				if tail[0].Ref != inventoryRef("second", entry.ID) || tail[1].Ref != inventoryRef("explicit", "one") {
					t.Fatal("other occurrence identities lost")
				}
				if invalid {
					if report.Sources[0].Status != "invalid" || report.Sources[0].Entries != nil || report.Sources[0].SHA256 != "" || report.EnumerationComplete || report.ConfigCoverageComplete {
						t.Fatal("invalid source became empty/captured")
					}
				} else if report.Sources[0].Status != "captured" || report.Sources[0].Entries == nil || *report.Sources[0].Entries != len(canonical.Entries) {
					t.Fatal("default/positive parsing changed")
				}
				if report.Sources[1].Status != "captured" || report.ReservedBytes != 2*(inventoryRegistryMax+1)+int64(wantCount)*2*(config.CaptureMaxBytes+1) {
					t.Fatal("reservation or good source changed")
				}
			})
		}
	}
}

func TestMemoryInventorySetupAcquisitionFailure(t *testing.T) {
	dir, path, _, raw := memoryInventoryFixture(t)
	for _, fail := range []error{textfile.ErrClose, errors.Join(textfile.ErrNotExist, textfile.ErrClose), textfile.ErrRead} {
		req := inventoryRequest(dir, path)
		req.SetupAdmission = true
		got, e := collectMemoryInventory(context.Background(), req, memoryInventoryIO{
			registry: func(string) ([]byte, error) { return raw, fail },
			config: func(p string, o config.CaptureOptions) (config.CapturedConfig, error) {
				return config.LoadCaptured(p, config.CaptureOptions{})
			},
		})
		if e != nil || got.Sources[0].Status != "unavailable" || got.Sources[0].Entries != nil || len(got.Occurrences) != 1 || got.Occurrences[0].Ref != inventoryRef("explicit", "one") {
			t.Fatal("error prefix or close failure yielded registry membership")
		}
	}
}

func TestMemoryInventorySetupProductionAdmission(t *testing.T) {
	dir, path, _, _ := memoryInventoryFixture(t)
	req := inventoryRequest(dir, path)
	req.SetupAdmission = true
	got, e := captureMemoryInventory(context.Background(), req)
	supported := runtime.GOOS == "darwin" || runtime.GOOS == "linux"
	if !supported {
		if e != nil || got.Sources[0].Status != "unavailable" || got.Sources[0].Entries != nil || len(got.Occurrences) != 1 || got.Occurrences[0].Status != "unavailable" {
			t.Fatal("unsupported strict capture escaped")
		}
		return
	}
	if e != nil || !got.ConfigCoverageComplete || len(got.Occurrences) != 2 {
		t.Fatal("private production control", e)
	}
	if e = os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	got, e = captureMemoryInventory(context.Background(), req)
	if e != nil || len(got.Occurrences) != 2 {
		t.Fatal(e)
	}
	for _, r := range got.Occurrences {
		if r.Status != "unavailable" || r.Capture.Config != nil || r.Capture.Sources[0].SHA256 != "" {
			t.Fatal("strict config policy not applied")
		}
	}
	req.SetupAdmission = false
	ordinary, e := captureMemoryInventory(context.Background(), req)
	if e != nil || !ordinary.ConfigCoverageComplete {
		t.Fatal("ordinary mode changed")
	}
	req.SetupAdmission = true
	if e = os.Chmod(filepath.Join(dir, registry.FileName), 0644); e != nil {
		t.Fatal(e)
	}
	got, e = captureMemoryInventory(context.Background(), req)
	if e != nil || got.Sources[0].Status != "unavailable" || got.Sources[0].Entries != nil || len(got.Occurrences) != 1 {
		t.Fatal("strict registry privacy refused after membership escaped")
	}
}
