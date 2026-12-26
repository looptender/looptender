//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func TestSendLimitCLIResumeAndStatus(t *testing.T) {
	f := newFixture(t)
	original, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, string(original)+"  limits: {max_sends: 1}\n", 0600)
	if code, _, err := f.run("enable"); code != 0 {
		t.Fatal(err)
	}
	if got := f.tick(); got["action"] != "wake" {
		t.Fatalf("%v", got)
	}
	calls := f.read("calls")
	probes := f.read("probes")
	for _, cmd := range []string{"resume", "disable", "enable", "resume"} {
		if code, _, err := f.run(cmd); code != 0 {
			t.Fatal(err)
		}
		f.tick()
	}
	if f.read("calls") != calls || f.read("probes") != probes {
		t.Fatal("exhausted loop called provider")
	}
	code, out, errs := f.run("status", "--json")
	var st statusOut
	if code != 0 || json.Unmarshal([]byte(out), &st) != nil || st.SendAllowance == nil || *st.SendAllowance.Used != 1 || *st.SendAllowance.Remaining != 0 || !st.SendAllowance.Reached || !st.Control.AwaitingUser {
		t.Fatalf("%s %s", out, errs)
	}
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	ledger := filepath.Join(cfg.Loop.StateDir, state.SendsName)
	write(t, ledger, "private broken data", 0600)
	code, out, errs = f.run("status", "--json")
	if code != 0 || json.Unmarshal([]byte(out), &st) != nil || st.SendAllowance.Error == "" || strings.Contains(out, "private broken data") {
		t.Fatalf("%s %s", out, errs)
	}
	var raw map[string]any
	json.Unmarshal([]byte(out), &raw)
	if _, ok := raw["sendAllowance"].(map[string]any)["used"]; ok {
		t.Fatal("unknown shown as known")
	}
}

func TestInitMaxSendsPreviewAndValidation(t *testing.T) {
	f := newSetupFixture(t)
	args := append(f.args(), "--max-sends", "8", "--json")
	for _, preview := range []bool{true, false} {
		invocation := append([]string{}, args...)
		if preview {
			invocation = append(invocation, "--dry-run")
		}
		code, out, errs := f.run(t, invocation, "")
		if code != 0 {
			t.Fatal(errs)
		}
		report := decodeInitReport(t, out)
		if report.Limits.MaxSends != 8 {
			t.Fatalf("%+v", report.Limits)
		}
		if !preview {
			cfg, err := config.Load(report.ConfigPath)
			if err != nil || cfg.Loop.Limits.MaxSends != 8 {
				t.Fatalf("%+v %v", cfg, err)
			}
		}
	}
	bad := newSetupFixture(t)
	code, _, errs := bad.run(t, append(bad.args(), "--max-sends", "-1"), "")
	if code == 0 || !strings.Contains(errs, "max_sends") {
		t.Fatal(errs)
	}
	if _, err := os.Stat(bad.destination); !os.IsNotExist(err) {
		t.Fatal("invalid setup wrote files")
	}
}

func TestStatusShowsARenewedSendAllowance(t *testing.T) {
	f := newFixture(t)
	original, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, string(original)+"  limits: {max_sends: 20}\n", 0600)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfg.Loop.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(cfg.Loop.StateDir, state.SendsName), `{"version":1,"used":20}`+"\n", 0600)
	at := time.Date(2026, 12, 11, 1, 0, 0, 0, time.UTC)
	if err := state.RenewSendWindow(cfg.Loop.StateDir, decide.SendWindowTransfer, at, 2); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(cfg.Loop.StateDir, state.SendsName), `{"version":1,"used":3,"seq":1}`+"\n", 0600)
	code, out, errs := f.run("status", "--json")
	var st statusOut
	if code != 0 || json.Unmarshal([]byte(out), &st) != nil || st.SendAllowance == nil || st.SendAllowance.Reserve != 2 {
		t.Fatalf("%s %s", out, errs)
	}
	w := st.SendAllowance.Window
	if w == nil || w.Number != 1 || w.Cause != decide.SendWindowTransfer || w.OpenedAt == nil || !w.OpenedAt.Equal(at) || w.Lifetime == nil || *w.Lifetime != 23 {
		t.Fatalf("%s", out)
	}
	code, out, errs = f.run("status")
	if code != 0 || !strings.Contains(out, "renewed 1 time(s), last at 2026-12-11T01:00:00Z by a transfer to a new owner; 23 attempts in all") || strings.Contains(out, "holding back idle wakes") {
		t.Fatalf("%s %s", out, errs)
	}
	if err := state.Save(cfg.Loop.StateDir, state.File{LastCheck: &state.Check{At: at, Action: "none", Reason: decide.EarlierSendReserveReason}}); err != nil {
		t.Fatal(err)
	}
	if !holdingIdleWakes(cfg.Loop.StateDir) {
		t.Fatal("Studio does not recognise the wording an earlier build recorded")
	}
	if _, out, _ := f.run("status"); !strings.Contains(out, "holding back idle wakes") {
		t.Fatalf("status does not recognise the wording an earlier build recorded: %s", out)
	}
	if err := state.Save(cfg.Loop.StateDir, state.File{LastCheck: &state.Check{At: at, Action: "none", Reason: decide.SendReserveReason}}); err != nil {
		t.Fatal(err)
	}
	code, out, errs = f.run("status")
	if code != 0 || !strings.Contains(out, "holding back idle wakes after no commit or tracked-file change was seen (files Git does not track yet are not counted): the last 2 sends are kept for useful wakes") {
		t.Fatalf("%s %s", out, errs)
	}
	code, out, errs = f.run("status", "--json")
	if code != 0 || json.Unmarshal([]byte(out), &st) != nil || !st.SendAllowance.Holding {
		t.Fatalf("%s %s", out, errs)
	}
	sa := studioLoopSendAllowance(cfg)
	if sa.Reserve != 2 || !sa.HoldingIdleWakes || sa.Renewals != 1 || sa.RenewedBy != decide.SendWindowTransfer || sa.RenewedAt == nil || !sa.RenewedAt.Equal(at) || sa.Lifetime != 23 {
		t.Fatalf("Studio does not show the reserve and renewal: %+v", sa)
	}
}
