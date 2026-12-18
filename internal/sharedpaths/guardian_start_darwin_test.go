package sharedpaths

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestGuardianStartBoundary(t *testing.T) {
	for _, tc := range []struct {
		name              string
		started, admitted bool
	}{
		{"stopped", false, false},
		{"closed-before", false, false},
		{"expired-before", false, false},
		{"closed-during", true, false},
		{"expired-during", true, false},
		{"start-error", true, true},
		{"open", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				gate := make(guardianStartGate, 1)
				if tc.name == "stopped" {
					gate.stop(func() {})
				}
				open := tc.name != "closed-before"
				end := time.Now().Add(time.Second)
				if tc.name == "expired-before" {
					end = time.Now()
				}
				var startErr error
				if tc.name == "start-error" {
					startErr = errors.New("worker unavailable")
				}
				started := false
				admitted, err := gate.start(end, func() bool { return open }, func() error {
					started = true
					switch tc.name {
					case "closed-during":
						open = false
					case "expired-during":
						time.Sleep(time.Second)
					}
					return startErr
				})
				if started != tc.started || admitted != tc.admitted || err != startErr {
					t.Fatalf("started %v, admitted %v, error %v", started, admitted, err)
				}
			})
		})
	}
}

func TestGuardianEmergencyDuringStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(guardianStartGate, 1)
		emergency := make(chan struct{})
		begin := time.Now()
		_, _ = gate.start(begin.Add(time.Second), func() bool { return true }, func() error {
			go gate.stop(func() { close(emergency) })
			synctest.Wait()
			select {
			case <-emergency:
				t.Error("emergency reached group during Start")
			default:
			}
			return nil
		})
		<-emergency
		if !time.Now().Equal(begin) {
			t.Fatal("emergency delayed after Start returned")
		}
	})
}

func TestGuardianBlockedStartWatchdog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(guardianStartGate, 1)
		begin := time.Now()
		_, _ = gate.start(begin.Add(time.Second), func() bool { return true }, func() error {
			emergency := make(chan struct{})
			go gate.stop(func() { close(emergency) })
			<-emergency
			if time.Since(begin) != time.Second {
				t.Fatal("blocked Start did not use bounded emergency wait")
			}
			return nil
		})
	})
}
