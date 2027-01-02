//go:build unix

package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/winbatch"
)

func TestStatusAndDoctorSayWhyNoTurnCanBeStarted(t *testing.T) {
	f := newFixture(t)
	schedulerConfig(t, f, "")
	f.run("enable")
	if code, out, errs := f.run("tick"); code != exitOK {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	dir := filepath.Join(f.dir, "state")
	if _, status, _ := f.run("status"); strings.Contains(status, "turns:") {
		t.Fatalf("status reports a refusal that is not recorded:\n%s", status)
	}
	if _, doctor, _ := f.run("doctor", "--json"); strings.Contains(doctor, `"runner.wrapper"`) {
		t.Fatalf("doctor reports a refusal that is not recorded:\n%s", doctor)
	}
	st, err := state.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	since := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	st.StartRefused = &state.StartRefused{Since: since, Reason: runner.ReasonWrapperDiffers}
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	_, status, _ := f.run("status")
	if !strings.Contains(status, "turns:     none can be started, since 2026-11-09T12:00:00Z: "+runner.ReasonWrapperDiffers) || !strings.Contains(status, "Nothing is sent or counted") {
		t.Fatalf("status does not say why no turn can be started:\n%s", status)
	}
	_, doctor, _ := f.run("doctor", "--json")
	if !strings.Contains(doctor, `"runner.wrapper"`) || !strings.Contains(doctor, runner.ReasonWrapperDiffers) || !strings.Contains(doctor, "start the daemon again") {
		t.Fatalf("doctor does not say why no turn can be started:\n%s", doctor)
	}
	st.StartRefused.Reason = fmt.Sprintf("%v: a line break or another control character", winbatch.ErrUnsafe)
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	_, doctor, _ = f.run("doctor", "--json")
	if !strings.Contains(doctor, winbatch.ErrUnsafe.Error()) || !strings.Contains(doctor, "Correct what the reason names") || strings.Contains(doctor, "start the daemon again") {
		t.Fatalf("doctor does not say what to correct:\n%s", doctor)
	}
	st.StartRefused.Reason = sessionpipe.ReasonLimitUnconfirmed
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	_, status, _ = f.run("status")
	if !strings.Contains(status, "turns:     none can be started, since 2026-11-09T12:00:00Z: "+sessionpipe.ReasonLimitUnconfirmed) {
		t.Fatalf("status does not say the saved limit was not confirmed:\n%s", status)
	}
	_, doctor, _ = f.run("doctor", "--json")
	if !strings.Contains(doctor, "this check could not confirm") || !strings.Contains(doctor, "tier-1 limits file is still written") || strings.Contains(doctor, "start the daemon again") {
		t.Fatalf("doctor does not say what to check for an unconfirmed limit:\n%s", doctor)
	}
}
