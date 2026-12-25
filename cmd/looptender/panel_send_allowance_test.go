package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

func allowanceFixture(t *testing.T) (*panelChanges, registry.Entry) {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	d, _ := dockFixtureReader(t)
	c, err := newPanelChanges(context.Background(), d.directory, d, time.Now(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	all, err := registry.Load(d.directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range all.Entries {
		if e.Loop != "billing-api-migration" {
			continue
		}
		if err := os.WriteFile(filepath.Join(e.StateDir, state.SendsName), []byte(`{"version":1,"used":40,"seq":40,"settled":40}`), 0600); err != nil {
			t.Fatal(err)
		}
		return c, e
	}
	t.Fatal("missing fictional loop")
	return nil, registry.Entry{}
}

func TestPanelSendAllowanceKeepsCountAndHold(t *testing.T) {
	c, e := allowanceFixture(t)
	if _, err := control.Update(e.StateDir, func(f *control.File) { f.AwaitingUser = true; f.Paused = true }); err != nil {
		t.Fatal(err)
	}
	beforeControl, err := os.ReadFile(filepath.Join(e.StateDir, control.FileName))
	if err != nil {
		t.Fatal(err)
	}
	beforeLedger, _ := os.ReadFile(filepath.Join(e.StateDir, state.SendsName))
	key := dockKey(e.ID)
	review, err := c.sendAllowanceChange(key, 500, nil)
	if err != nil {
		t.Fatal(err)
	}
	if review.used != 40 {
		t.Fatal("used attempts were lost")
	}
	if _, err := c.sendAllowanceChange(key, 500, review); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(e.ConfigPath)
	if err != nil || cfg.Loop.Limits.MaxSends != 500 {
		t.Fatal("allowance not saved", err)
	}
	afterControl, _ := os.ReadFile(filepath.Join(e.StateDir, control.FileName))
	afterLedger, _ := os.ReadFile(filepath.Join(e.StateDir, state.SendsName))
	if !bytes.Equal(beforeControl, afterControl) || !bytes.Equal(beforeLedger, afterLedger) {
		t.Fatal("control or accounting changed")
	}
	if _, err := c.sendAllowanceChange(key, 500, review); err == nil {
		t.Fatal("replay accepted")
	}
}

func TestPanelSendAllowanceRefusesChangedEvidence(t *testing.T) {
	for _, kind := range []string{"caller", "ledger", "control", "source", "missing-ledger", "malformed-ledger", "busy"} {
		t.Run(kind, func(t *testing.T) {
			c, e := allowanceFixture(t)
			key := dockKey(e.ID)
			review, err := c.sendAllowanceChange(key, 500, nil)
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "caller":
				c.caller = "thr_example_owner"
			case "ledger":
				err = os.WriteFile(filepath.Join(e.StateDir, state.SendsName), []byte(`{"version":1,"used":41,"seq":41}`), 0600)
			case "missing-ledger":
				err = os.Remove(filepath.Join(e.StateDir, state.SendsName))
			case "malformed-ledger":
				err = os.WriteFile(filepath.Join(e.StateDir, state.SendsName), []byte(`{}`), 0600)
			case "control":
				_, err = control.Update(e.StateDir, func(f *control.File) { f.Paused = !f.Paused })
			case "source":
				var b []byte
				b, err = os.ReadFile(e.ConfigPath)
				if err == nil {
					err = os.WriteFile(e.ConfigPath, append(b, []byte("\n# edited\n")...), 0600)
				}
			case "busy":
				var held *lock.Lock
				held, err = lock.Acquire(e.StateDir)
				if err == nil {
					defer held.Release()
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(e.ConfigPath)
			if _, err := c.sendAllowanceChange(key, 500, review); err == nil {
				t.Fatal("changed evidence accepted")
			}
			after, _ := os.ReadFile(e.ConfigPath)
			if !bytes.Equal(before, after) {
				t.Fatal("refusal wrote config")
			}
		})
	}
}

func TestPanelSendAllowanceFormIsSingleUse(t *testing.T) {
	c, e := allowanceFixture(t)
	key := dockKey(e.ID)
	first := reviewAllowance(c, "page", key)
	if first.Preview == nil {
		t.Fatal(first)
	}
	if got := saveAllowance(c, "other-page", key, first.Preview.Form); got.Result == nil || got.Result.Outcome != "review_again" {
		t.Fatal(got)
	}
	if got := saveAllowance(c, "page", key, first.Preview.Form); got.Result == nil || got.Result.Outcome != "review_again" {
		t.Fatal("mismatched use did not spend form", got)
	}
	second := reviewAllowance(c, "page", key)
	if second.Preview == nil {
		t.Fatal(second)
	}
	if got := saveAllowance(c, "page", key, second.Preview.Form); got.Result == nil || got.Result.Outcome != "done" {
		t.Fatal(got)
	}
}

func TestPanelSendAllowanceRefusesReplacedConfigurationAfterReview(t *testing.T) {
	c, e := allowanceFixture(t)
	key := dockKey(e.ID)
	reply := reviewAllowance(c, "page", key)
	if reply.Preview == nil {
		t.Fatalf("prepare: %+v", reply)
	}
	before, err := os.ReadFile(e.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(e.ConfigPath, e.ConfigPath+".reviewed"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.ConfigPath, before, 0600); err != nil {
		t.Fatal(err)
	}
	result := saveAllowance(c, "page", key, reply.Preview.Form)
	if result.Result == nil || result.Result.Outcome != "review_again" {
		t.Fatalf("replaced configuration accepted: %+v", result)
	}
	after, err := os.ReadFile(e.ConfigPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("refusal changed replacement: %v", err)
	}
}

func reviewAllowance(c *panelChanges, session, key string) panelChangeReply {
	allowance := int64(500)
	reply, _ := c.prepareStudioRoute(session, studioRouteActionRequest{Action: panelSendAllowanceAction, Loop: key, Allowance: &allowance})
	return reply
}

func saveAllowance(c *panelChanges, session, key, form string) panelChangeReply {
	reply, _ := c.confirmStudioRoute(session, studioRouteActionRequest{Action: panelSendAllowanceAction, Loop: key}, form)
	return reply
}

func TestStudioSendAllowanceExactInput(t *testing.T) {
	const loop = `"loop":"l0123456789ab"`
	for _, body := range []string{
		`{"action":"set_send_allowance",` + loop + `,"allowance":500,"allowance":600}`,
		`{"Action":"set_send_allowance",` + loop + `,"allowance":500}`,
		`{"action":"set_send_allowance",` + loop + `,"allowance":0}`,
		`{"action":"set_send_allowance",` + loop + `,"allowance":500.5}`,
		`{"action":"set_send_allowance",` + loop + `,"allowance":null}`,
		`{"action":"set_send_allowance",` + loop + `,"allowance":500,"resume":true}`,
		`{"action":"set_send_allowance",` + loop + `,"allowance":500} {}`,
		`{"action":"set_send_allowance","allowance":500}`,
	} {
		if _, ok := decodeStudioRouteRequest(strings.NewReader(body), true); ok {
			t.Errorf("accepted %s", body)
		}
	}
	good := `{"action":"set_send_allowance",` + loop + `,"allowance":500}`
	if req, ok := decodeStudioRouteRequest(strings.NewReader(good), true); !ok || req.Allowance == nil || *req.Allowance != 500 {
		t.Fatal(req, ok)
	}
	if _, ok := decodeStudioRouteRequest(strings.NewReader(good), false); ok {
		t.Fatal("confirmation supplied a new allowance")
	}
}
