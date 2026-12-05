package sharedpaths

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// No process is started: failure occurs while acquiring the executable, before
// the collector has installed its successful-acquisition cleanup defer.
func TestSharedPathsGuardianFailedAcquisitionCleanup(t *testing.T) {
	for _, stage := range []string{"stat", "type", "mode", "identity"} {
		for _, closeFails := range []bool{false, true} {
			for _, late := range []string{"none", "cancel", "deadline"} {
				t.Run(fmt.Sprintf("%s/close-error=%t/%s", stage, closeFails, late), func(t *testing.T) {
					v, root := descriptorFixture(t)
					var described struct{ Outcome, Token, Sources string }
					if e := json.Unmarshal(PrepareOperation(context.Background(), "describe", requestJSON(t, v), time.Now()), &described); e != nil || described.Outcome != "available" {
						t.Fatal("fixture describe failed", e)
					}
					c := requestFixture(t, "collect")
					c["record"] = v["record"]
					c["describeToken"] = described.Token
					c["sources"] = described.Sources
					path := filepath.Join(root, "fictional-program")
					if stage == "type" {
						if e := os.Mkdir(path, 0700); e != nil {
							t.Fatal(e)
						}
					} else {
						mode := os.FileMode(0700)
						if stage == "mode" {
							mode = 0600
						}
						if e := os.WriteFile(path, []byte("fictional executable bytes, never executed"), mode); e != nil {
							t.Fatal(e)
						}
					}
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					started := time.Now()
					current := started
					stats, checks, closes, acquisitions := 0, 0, 0, 0
					var held *os.File
					admission := guardianProgramAdmission{
						stat: func(f *os.File) (os.FileInfo, error) {
							stats++
							info, e := f.Stat()
							if e != nil {
								t.Fatal(e)
							}
							if stage == "stat" {
								return nil, errors.New("fictional stat failure")
							}
							return info, nil
						},
						check: func(p *guardianExecutable) error {
							checks++
							if e := p.check(); e != nil {
								t.Fatal(e)
							}
							return errors.New("fictional identity refusal")
						},
						close: func(f *os.File) error {
							closes++
							held = f
							if e := f.Close(); e != nil {
								t.Fatal(e)
							}
							if late == "cancel" {
								cancel()
							}
							if late == "deadline" {
								current = started.Add(20 * time.Second)
							}
							if closeFails {
								return errors.New("fictional close failure after actual close")
							}
							return nil
						},
					}
					collect := func(ctx context.Context, b budget, repos []repositoryInput, members []memberInput) ([]memberPaths, error) {
						return collectWithProgram(ctx, b, repos, members, func() (*guardianExecutable, error) {
							acquisitions++
							p, e := openGuardianExecutableWith(path, admission)
							if p != nil || !errors.Is(e, errUnavailable) || errors.Is(e, errCleanupUnknown) != closeFails {
								t.Fatalf("failed acquisition classification: program=%v error=%v", p != nil, e)
							}
							return p, e
						})
					}
					run := func(ctx context.Context, r Request, value map[string]any, b budget) (operationResult, string) {
						return runAdmittedOperation(ctx, r, value, b, collect)
					}
					got := prepareOperation(ctx, "collect", requestJSON(t, c), started, func() time.Time { return current }, run)
					want := "internal_unknown"
					if late == "cancel" {
						want = "cancelled"
					}
					if late == "deadline" {
						want = "deadline"
					}
					if closeFails {
						want = "cleanup_unknown"
					}
					if string(got) != string(refusal(want)) {
						t.Fatalf("outer precedence: got %s want %s", got, want)
					}
					wantChecks := 0
					if stage == "identity" {
						wantChecks = 1
					}
					if acquisitions != 1 || stats != 1 || checks != wantChecks || closes != 1 || held == nil {
						t.Fatal("incorrect acquisition/check/close sequence", acquisitions, stats, checks, closes)
					}
					if _, e := held.Stat(); !errors.Is(e, os.ErrClosed) {
						t.Fatal("owned descriptor was not actually closed", e)
					}
				})
			}
		}
	}
}
